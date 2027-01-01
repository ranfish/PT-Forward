// Package publish 新发布执行器（§59.156 切片 2，2026-08-31）。
//
// §59.147 配置中心消费流：发布链 DB 优先——切读 sites.publish_form_config，
// 替代 §59.146 灰度 flag（tagConfigFromFlag/settings tag_applier_sites 随本切片退役）。
// 复用组件（§59.148 保留清单）：renderDescription / dedupByPiecesHash /
// CheckPublishEligibility / adapter UploadTorrent / pusher 加种链 / ResourceResolver。
//
// 铁律对齐：零拉取（源 .torrent 走下载器 ExportTorrent 本地导出；元数据走
// torrent_metadata 落库数据 + PTGen 缓存兜底）；pre-audit=推数据拿判定（发布动作前置组成）。
package publish

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"github.com/ranfish/pt-forward/internal/compliance"
	dbpkg "github.com/ranfish/pt-forward/internal/db"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/ranfish/pt-forward/internal/setting"

	"github.com/ranfish/pt-forward/internal/metadata"

	"go.uber.org/zap"
	"gorm.io/gorm"

	"github.com/ranfish/pt-forward/internal/httpclient"
	"github.com/ranfish/pt-forward/internal/metrics"
	"github.com/ranfish/pt-forward/internal/model"
	sitepkg "github.com/ranfish/pt-forward/internal/site"
)

// ExecuteInput 执行入参（API 层构造）。
type ExecuteInput struct {
	InfoHash   string // 簇内任一 hash（ResourceResolver 定位资源）
	TargetSite string
	Anonymous  bool
	// TagOverrides 人工勾选标签（standard_key 形态；追加到推断结果——auto:false 条目只能经此进入）
	TagOverrides []string
	// DryRun 只组装+预检不上传不加种（预检修正循环 / 冒烟验证）
	DryRun bool
	// PushOnly §59.159: 跳过上传/dedup 直接推送指定 TorrentID（补推——发布成功
	// 但推送环节失败/误跳过的修复通道，如 53511-53516 实战）
	PushOnly bool
	// TorrentID PushOnly 模式的目标站种子 ID
	TorrentID string
	// BatchGroupID 批次分组（批量端点生成 UUID——发布日志页按批次分组）
	BatchGroupID string
	// PushClientID/PushSavePath 补推直给（记录回放——发布记录落库值；缺省回落
	// ResolveResource 资源定位）
	PushClientID uint
	PushSavePath string
	// §59.728: 发布推种分类/标签（qB Category+Tags / TR 合并 labels）——
	// 手动发布页面级配置/自动发布任务级配置/补推从记录回放。空=现状零标。
	PushCategory string
	PushTags     []string
	// Trigger §59.747: 发布记录触发来源（manual/batch/auto——空默认 manual）。
	// 根修：原 executor 写死 "manual"（auto 链记录全误标——242 铁证零例外）。
	Trigger string
}

// triggerOfInput §59.747: 触发来源归一（空默认 manual——历史调用方零改动）。
func triggerOfInput(in ExecuteInput) string {
	if in.Trigger == "" {
		return "manual"
	}
	return in.Trigger
}

// PreAuditDetail 预检明细（幸运官方结构 §59.150）。
type PreAuditDetail struct {
	RuleType  string `json:"ruleType"`
	ErrorCode string `json:"errorCode"`
	Message   string `json:"message"`
	Level     string `json:"level"`
}

// PreAuditResult 预检结果。
type PreAuditResult struct {
	Passed     bool             `json:"passed"`
	TotalScore int              `json:"totalScore"`
	Details    []PreAuditDetail `json:"details"`
}

// ExecuteResult 执行结果（状态机：每个短路点一个 Status）。
type ExecuteResult struct {
	Status   string            `json:"status"` // disabled/ ineligible/ duplicate/ existing/ uploaded/ uploaded_existing/ pushed/ pushed_existing/ failed/ dry_run_ok
	Message  string            `json:"message"`
	PreAudit *PreAuditResult   `json:"pre_audit,omitempty"`
	Form     map[string]string `json:"form,omitempty"` // 组装产物（DryRun 供人工核对）
	// §59.310: 字段名→友好展示（"域名 · 值label"）——audiocodec_sel[4]=12 →
	// "音频编码 · DTS"（form 键是站方字段名+值是站方枚举值，用户不可读）
	FormLabels map[string]string `json:"form_labels,omitempty"`
	// §59.311: 标签资产（canonical 键——Tab1 ③ 同源 meta.Tags；区别于 tags 字段
	// 的站方枚举值形态。用户语义定案：弹窗=系统计算资产+按站投递双通道展示）
	TagAssets []string `json:"tag_assets,omitempty"`
	// §59.312: 标签投递可读化——tags 枚举值 → 站方 label（与 tags 索引对齐；
	// 投递 6/10 → 完结/英语——预检人工查看语义）
	TagsLabels       []string               `json:"tags_labels,omitempty"`
	Tags             []string               `json:"tags,omitempty"`
	Upload           *model.PublishResponse `json:"upload,omitempty"`
	LocalAudit       []LocalAuditFinding    `json:"local_audit,omitempty"` // §59.166 内部规范提示（advisory)
	TargetTorrentURL string                 `json:"target_torrent_url,omitempty"`
	// §59.814: 实际推入下载器的 info_hash（pusher.Push 成功后回填——
	// 转发场景源种 hash ≠ 推种 hash；scope=managed 判据消费）
	PushedInfoHash string `json:"pushed_info_hash,omitempty"`
}

// PublishExecutor 新发布执行器。
type PublishExecutor struct {
	db       *gorm.DB
	logger   *zap.Logger
	pipe     *Pipeline
	resolver *ResourceResolver
	inferer  *MediaTagInferer

	// executing §59.759 刀A: 单颗发布在跑计数——OTA busy 门控消费
	// 〔atomic：Execute 跨多 goroutine 并发；defer 递减保 panic 安全〕。
	executing atomic.Int64

	// shotCleanMu §59.859 B'': 截图终检 per-hash singleflight（67 站并发
	// ——首站做功转存+写回，余站锁内重读采纳——全站共享一次）。
	shotCleanMu sync.Map
	// shotDownload/shotUpload §59.859: 凭证下载/上传注入点（NewPublishExecutor
	// 装生产实现 shotDownloadImage/shotUploadImage；测试替身注入）。
	shotDownload func(ctx context.Context, rawURL string, s *model.Site) ([]byte, string, error)
	shotUpload   func(ctx context.Context, data []byte, filename string) (string, error)
}

// NewPublishExecutor 创建执行器（pipe 提供复用组件：siteProvider/clientProvider/pusher/dedup/render）。
func NewPublishExecutor(pipe *Pipeline) *PublishExecutor {
	ex := &PublishExecutor{
		db:       pipe.db,
		logger:   pipe.logger,
		pipe:     pipe,
		resolver: NewResourceResolver(pipe.db),
		inferer:  &MediaTagInferer{},
	}
	// §59.859 B'': 生产实现装配（测试替身可覆写）。
	ex.shotDownload = ex.shotDownloadImage
	ex.shotUpload = ex.shotUploadImage
	return ex
}

// ActiveCount §59.759 刀A: 当前 Execute 在跑数——BusyTaskDesc 汇报单颗发布活跃态。
func (e *PublishExecutor) ActiveCount() int64 { return e.executing.Load() }

// Execute 单站发布主流程。
// PreflightBlocked §59.630 刀2：preflightNoTransfer 的公共出口（五重门纯
// 判定——自动发布 worker 预判层复用〔api 包跨包不可达私有〕·只判不执行。
func (e *PublishExecutor) PreflightBlocked(ctx context.Context, meta *model.TorrentMetadata, targetSite string) (bool, string) {
	return e.preflightNoTransfer(ctx, meta, targetSite)
}

// preflightNoTransfer §59.409 附二: 发布行为前置检查——禁转/互斥/排除
// 家族单点（用户语义定案两层：获取链打标与目标无关；发布链拦"转载/
// 发布行为本身"与目标相关）。原挂 Pipeline.CheckPublishEligibility——
// §59.147 拆自动发布流后零生产调用（死代码），全家族从未在发布页链路
// 生效；用户"一站多种官种混选是否被阻塞"问出系统性缺口，本次搬家激活。
// 粒度=单颗×单目标（批量逐颗独立 Execute 不连坐——官种颗拦名单站，
// 同批非官种颗/官种颗发其它站均正常）：
//
//	① 种子禁转标记（获取链落库 flags）：绝对禁转族拦全部目标站；限时
//	   禁转窗内拦全部、窗外放行；深度站限转名单站永久拦+窗内全站拦
//	   （checkFlagsFromMetadata 单点）
//	② 定向禁转名单（优堡官种→PTTime 等——checkOfficialDirectedNoTransfer 单点）
//	③ 互斥转载站点对（HardcodedExclusionPairs）
//	④ 用户自定义排除规则（双保险——candidate 创建层已查，单发/重放路径）
func (e *PublishExecutor) preflightNoTransfer(ctx context.Context, meta *model.TorrentMetadata, targetSite string) (bool, string) {
	if targetSite == "" || meta == nil {
		return false, ""
	}
	sourceSite := meta.SiteName
	if sourceSite == "" {
		return false, ""
	}
	if blocked, reason := e.pipe.checkFlagsFromMetadata(ctx, meta.InfoHash, sourceSite, targetSite); blocked {
		return true, reason
	}
	if blocked, reason := e.pipe.checkOfficialDirectedNoTransfer(ctx, sourceSite, meta.Title, targetSite); blocked {
		return true, reason
	}
	if IsHardcodedExclusion(sourceSite, targetSite) {
		return true, fmt.Sprintf("源站 %s → 目标站 %s 为互斥站点（禁止互相转载）", sourceSite, targetSite)
	}
	// §59.539: 硬编码单向互斥（深度→{时间,肉丝,家园}·站规定向禁转
	// 第二重防御·用户定案）。
	if IsHardcodedOneWayExclusion(sourceSite, targetSite) {
		return true, fmt.Sprintf("源站 %s → 目标站 %s 为单向禁转站点（站规定向名单）", sourceSite, targetSite)
	}
	var exclusion model.PublishExclusion
	if err := e.db.WithContext(ctx).
		Where("target_site = ? AND source_site = ?", targetSite, sourceSite).
		First(&exclusion).Error; err == nil {
		return true, fmt.Sprintf("源站 %s → 目标站 %s 存在发布排除规则", sourceSite, targetSite)
	}
	// ⑤ compliance 系统禁转（§59.143"红标不隐藏+提交兜底"设计的兜底层——
	// 原挂死代码 Eligibility 从未生效，§59.409 附三同族补全）。nil 跳过
	// （列表层先例——装配点 main 无条件注入，nil 仅测试构造）。判定输入=
	// meta.Title 站方标题（发布消费权威——与列表用下载器名相比更严一格）。
	if e.pipe.complianceChecker != nil {
		// §59.489: 音乐种分流（音乐不存在成人内容·用户定案——School Rumble
		// 案 [YYYY.MM.DD] 日期前缀误判 bracket_date）。禁转词/组保留。
		// §59.638: 豆瓣判据（发布链 meta 在手——hasDouban=meta.DoubanURL 非空）
		if r := e.pipe.complianceChecker.CheckWithSiteOpts(ctx, meta.Title, sourceSite, compliance.CheckOptions{
			IsMusic:   metadata.HasMusic(meta.DetailSourceJSON),
			HasDouban: meta.DoubanURL != "",
		}); r != nil && !r.Passed {
			return true, fmt.Sprintf("系统禁转（compliance %s）：%s", r.Category, r.Reason)
		}
	}
	// ⑥ §59.511 官组种禁回流源站（全站通用——组→mappings(is_official=1)
	// 归属站==目标站→拦截·251 组自动生效。与②定向禁转正交：②=官种→
	// 特定站名单驱动·⑥=组→归属站数据驱动）
	if blocked, reason := e.checkOfficialGroupBackflow(ctx, meta, targetSite); blocked {
		return true, reason
	}
	// ⑦ §59.843 不可说站规小组禁发门（特化 13 组+源站单向 4 站·
	// targetSite=="不可说" 门控——站点特化规则必须门控〔碟粉回归教训：
	// 漏门控拦所有站〕）。拦即 ineligible·补推同拦（本函数在
	// executePushOnly 之前——「推送也属转载行为」用户定案）。
	if targetSite == "不可说" {
		if blocked, reason := e.ssdGroupBlocked(ctx, meta); blocked {
			return true, reason
		}
	}
	return false, ""
}

// exportClusterFallback §59.519: 导出失败时按资源键（rv.Hashes=同 client+
// path+name 的全部活跃 hash）逐副本尝试导出——毒副本（Flight/BoyMeetsGirl 案：
// TR 4.0.5 Malformed benc·.torrent 不落盘且 metainfo rpc 空）由簇内健康
// 副本兜底。首字节 'd' 校验与主路径同源（bencode 嗅探）。返回 nil=全败。
func (e *PublishExecutor) exportClusterFallback(ctx context.Context, client model.DownloaderClient, rv *ResourceView, failedHash string) ([]byte, string) {
	for _, alt := range rv.Hashes {
		if alt == failedHash {
			continue
		}
		data, err := client.ExportTorrent(ctx, alt)
		if err != nil || len(data) == 0 || data[0] != 'd' {
			continue
		}
		return data, alt
	}
	return nil, ""
}

func (e *PublishExecutor) Execute(ctx context.Context, in ExecuteInput) *ExecuteResult {
	// §59.759 刀A: 单颗发布 active 计数〔defer 递减——panic 安全〕。
	// Execute 全程=上传/加种不可中断窗口，OTA 停机门控依赖此计数防腰斩。
	e.executing.Add(1)
	defer e.executing.Add(-1)

	fail := func(status, msg string) *ExecuteResult {
		return &ExecuteResult{Status: status, Message: msg}
	}

	// §59.768: 站点熔断判定〔三链+repush+auto 一处全覆盖——拒发不
	// 计数防死循环计数器；DryRun 同拦=试跑如实展示冷却态〕
	if e.pipe != nil && e.pipe.siteCircuit != nil {
		if ok, cooldownMin := e.pipe.siteCircuit.AllowPublish(in.TargetSite); !ok {
			return fail("site_paused", fmt.Sprintf("站点发布熔断冷却中（约 %d 分钟后恢复——可在站点熔断面板手动重置）", cooldownMin))
		}
	}

	// ① 簇数据（ResourceResolver——数据权威层出口）
	rv := e.resolver.ResolveResource(ctx, in.InfoHash)
	if rv == nil || rv.Meta == nil {
		// 用户定案文案（249 案：种子已删场景「未获取」误导——统一为
		// 「资源不存在」指向下载器自查·覆盖未获取/已删两态）
		return fail("ineligible", "资源不存在，请自行检查下载器")
	}
	meta := rv.Meta

	// §59.164: 落库版 fail（上传失败等终态此前不落库——修道院首例实战暴露：
	// 发布日志页看不到失败记录，用户误读为旧记录）。meta 就绪后的失败全部走此路径。
	failRec := func(status, msg string) *ExecuteResult {
		// DryRun 不落库（适配工具语义——失败记录污染发布日志；§59.164 回归审核补）
		if !in.DryRun {
			e.recordResultFull(ctx, in, meta, rv, status, msg, "", "", false)
		}
		return fail(status, msg)
	}

	// ② 目标站配置（C1 处方开关）
	var site model.Site
	if err := e.db.WithContext(ctx).Where("name = ?", in.TargetSite).First(&site).Error; err != nil {
		return failRec("disabled", "目标站不存在")
	}
	cfg := model.ParseFormConfig(site.PublishFormConfig)
	if cfg == nil || !cfg.Enabled {
		return failRec("disabled", "目标站未启用发布配置")
	}

	// §59.409 附二: 发布行为前置检查（禁转/互斥/排除——拦"转载/发布
	// 行为本身"）。DryRun 同样生效（适配预览可见拦截）；PushOnly 补推
	// 通道同拦（推送也属转载行为）。
	if blocked, reason := e.preflightNoTransfer(ctx, meta, in.TargetSite); blocked {
		return failRec("ineligible", reason)
	}

	// §59.558 PR-5: PushOnly 补推通道抽为 executePushOnly（executor_stages.go）
	if in.PushOnly {
		if res, fs, fm := e.executePushOnly(ctx, in, meta, rv); fs != "" {
			return failRec(fs, fm)
		} else if res != nil {
			return res
		}
	}

	// ③ 源 .torrent 本地导出（零拉取）
	if e.pipe.clientProvider == nil {
		return failRec("failed", "clientProvider 未注入")
	}
	client, err := e.pipe.clientProvider.Get(rv.ClientUID)
	if err != nil {
		return failRec("failed", fmt.Sprintf("获取下载器 %d 失败: %v", rv.ClientUID, err))
	}
	torrentData, err := client.ExportTorrent(ctx, in.InfoHash)
	if err != nil || len(torrentData) == 0 {
		// §59.519 簇内健康副本 fallback：毒副本（TR 4.0.5 Malformed benc——
		// .torrent 不落盘+metainfo 空）导出失败时·用同资源键（client+path+
		// name=文件树同构）其它副本导出。与 pusher「using actual hash」
		// 同族语义（推送链早已按本地实际 hash 推·导出链对齐）。
		alt, altHash := e.exportClusterFallback(ctx, client, rv, in.InfoHash)
		if alt != nil {
			torrentData = alt
			if e.logger != nil {
				e.logger.Info("export fallback: cluster sibling used",
					zap.String("hash", in.InfoHash), zap.String("alt_hash", altHash),
					zap.Uint("client", rv.ClientUID), zap.String("site", in.TargetSite))
			}
		} else {
			return failRec("failed", fmt.Sprintf(
				"本地导出种子失败: %v（簇内共 %d 个副本均不可导出——若为 404 请刷新列表确认种子是否已被删除规则移除；TR metainfo 异常见 TR 日志）", err, len(rv.Hashes)))
		}
	}
	// §59.159 源头嗅探：导出数据必须是 bencode（实战排查——.torrent 无效时
	// 站方静默回表单页，错误不可见）
	if torrentData[0] != 'd' && torrentData[0] != 'l' && torrentData[0] != 'i' {
		e.logger.Warn("exported torrent data is not bencode",
			zap.Uint("client", rv.ClientUID), zap.Int("len", len(torrentData)),
			zap.Uint8("first_byte", torrentData[0]))
		return failRec("failed", fmt.Sprintf("导出数据非 bencode 种子（首字节 %q）——路径/内容异常", torrentData[0]))
	}

	// §59.758: 馒头站规门——种子文件树含字幕文件即拦（內嵌字幕檔案應改用
	// 站方字幕庫上傳）。种子内容×目标站维度（区别于 preflight 站间关系门）；
	// DryRun 同拦（预览可见）。解析失败降级放行（零证据不拦）。
	if blocked, reason := e.mteamEmbeddedSubtitleGuard(in.TargetSite, torrentData); blocked {
		return failRec("ineligible", reason)
	}

	// §59.485 刀2: 音乐种独立发布分支——表单语义/标题组装与影视链完全
	// 不同（type=408 恒定/name 四段式/无 MI 无截图·影视标题重组对音乐
	// 必挂"MI 缺失"）。提前分流·影视链零触碰。目标站收口：音乐种当前
	// 仅乌托邦（§59.469 附九前端门的后端单点）。
	if mm := musicMetaOfMeta(meta); mm != nil {
		if in.TargetSite != "乌托邦" {
			return failRec("ineligible", "音乐种目标站未适配（当前仅乌托邦）——音乐发布链 §59.485")
		}
		return e.executeMusicPublish(ctx, in, meta, rv, cfg, torrentData, mm)
	}

	// §59.558 PR-5: 表单段抽为 buildExecuteForm（executor_stages.go）
	fb, fs, fm, useRec := e.buildExecuteForm(ctx, in, meta, rv, &site, cfg, torrentData)
	if fb == nil {
		if useRec {
			return failRec(fs, fm)
		}
		return fail(fs, fm)
	}
	form, tp, publishTitle := fb.form, fb.tp, fb.publishTitle
	arbNotes, jobs := fb.arbNotes, fb.jobs
	applied := fb.applied

	// ⑦ pre-audit（§59.159 六轮定案：适配工具非发布门控——结果记录不阻断；
	// 历史：§59.150"passed 才提交"为单站验证期设计，多站架构下门控语义不成立）
	var preAudit *PreAuditResult
	if cfg.PreAuditURL != "" {
		if pa, errMsg := e.callPreAudit(ctx, &site, cfg, meta, form, jobs, fb.tagArrayFields, publishTitle); pa != nil {
			preAudit = pa
		} else {
			preAudit = &PreAuditResult{Passed: false, TotalScore: -1,
				Details: []PreAuditDetail{{Level: "WARN", Message: "预检请求失败: " + errMsg}}}
		}
	}

	// §59.166 LocalAudit 内部重组审核规范（advisory 全 WARN 不阻塞——规则未实战
	// 验证前不拦发布，用户定案；提示走 DryRun/成功 message/logs 三出口）
	// §59.504: 删 PublishTitle/AppliedTags 传参（消费者随规则删减归零）
	localFindings := RunLocalAudit(localAuditInput{
		TargetSite:   in.TargetSite,
		TP:           tp,
		Form:         form,
		Cfg:          cfg,
		TagOverrides: in.TagOverrides,
		Meta:         meta,
	})

	// §59.558 PR-5: DryRun 检查点抽为 dryRunCheckpoint（executor_stages.go）
	if in.DryRun {
		return e.dryRunCheckpoint(ctx, in, meta, torrentData, cfg, form, preAudit, localFindings, applied, arbNotes)
	}

	// §59.559 PR-C: 上传/dedup/落库段抽为 executeUploadAndDedup + finalizeExecuteResult
	uc := &executeUploadContext{in: in, meta: meta, rv: rv, cfg: cfg, form: form, fb: fb,
		torrentData: torrentData, publishTitle: publishTitle}
	resp, timeoutMsg, fs, fm := e.executeUploadAndDedup(ctx, uc)
	if fs != "" {
		if fs == existingStatusSentinel {
			// §59.159 existing 终态：信文案不信页面 ID（recordResult 已在函数内落库）
			// §59.769〔观察项修〕: 早退前补熔断清零〔站方活着=existing——
			// 半开恢复确认语义；原绕过 finalize 使残留计数/不发 resumed〕
			e.recordCircuitSuccess(in.TargetSite)
			return &ExecuteResult{Status: "existing", Message: fm, TargetTorrentURL: resp.DetailURL}
		}
		// §59.704 刀B 回归发现修复：duplicate 终态的四个调点（本地记忆/
		// pieces-hash/check 预查重/海豹查格式 15002）全部先 recordResult
		// 落库再返回 failStatus——走 failRec=二次落库（表无唯一索引·
		// CreateResult 纯 insert）→ 每次去重命中产生双份记录。特判绕过
		// failRec（existing 哨兵同语义：函数内已落库·主函数只构造结果）。
		if fs == "duplicate" {
			return fail(fs, fm)
		}
		return failRec(fs, fm)
	}
	uploadedStatus := "uploaded"
	if resp.IsExisting {
		uploadedStatus = "uploaded_existing"
	}
	return e.finalizeExecuteResult(ctx, uc, resp, uploadedStatus, timeoutMsg, preAudit, localFindings)
}

// paNoteOf 预检摘要（未过时——§59.160 非门控但记录）。
func paNoteOf(pa *PreAuditResult) string {
	if pa != nil && !pa.Passed {
		return fmt.Sprintf("预检 %d 分未过（已继续提交——非门控）", pa.TotalScore)
	}
	return ""
}

// recordResult 短路终态落库（duplicate/existing——§59.160 回归审核补：发布历史完整性）。
func (e *PublishExecutor) recordResult(ctx context.Context, in ExecuteInput, meta *model.TorrentMetadata,
	rv *ResourceView, status, msg, torrentID, url string, piecesHash ...string) {
	if len(piecesHash) > 0 {
		e.recordResultFull(ctx, in, meta, rv, status, msg, torrentID, url, false, piecesHash[0])
		return
	}
	e.recordResultFull(ctx, in, meta, rv, status, msg, torrentID, url, false)
}

// createResultLogged §59.564 刀A: 发布结果落库——失败 Warn 日志化（审计 03 §2.1 P1）。
// 语义（用户定案 2026-11-24）：发布动作已完成·落库失败不反转终态（副作用更大）
// ·纯审计面观测（定位字段九项）；后续若确认强一致依赖再评估重试/返回策略。
func (e *PublishExecutor) createResultLogged(ctx context.Context, rec *model.PublishResultRecord) {
	// §59.832 刀B：RetryOnce 接线——最高危数据丢失点（242 实证 48h 内 348
	// 起「已发布无记录」，§59.832 七轮回归）。重试后仍败保持原语义：
	// §59.564 终态不反转（发布动作已完成·副作用更大）+§59.667 metrics。
	if err := dbpkg.RetryOnce(func() error { return e.pipe.CreateResult(ctx, rec) }); err != nil {
		// §59.667 审计72 V-04: 失败计数（/metrics 暴露——「已发布无记录」
		// 缺口的可观测面；终态不反转=§59.564 用户定案保持）
		metrics.PublishResultPersistFailures.WithLabelValues(rec.TargetSite, string(rec.Status)).Inc()
		e.logger.Warn("publish result persist failed",
			zap.String("target_site", rec.TargetSite),
			zap.String("source_site", rec.SourceSite),
			zap.String("source_info_hash", rec.SourceInfoHash),
			zap.String("pieces_hash", rec.PiecesHash),
			zap.String("status", string(rec.Status)),
			zap.String("trigger", rec.Trigger),
			zap.String("batch_group_id", rec.BatchGroupID),
			zap.Error(err))
	}
}

// recordResultFull 统一落库单点（piecesHash §59.166 dedup 本地记忆——一种多站/
// 一站多种发布链公共生效：成功/拦截均落，下次发布 dedup 先查本地零依赖站方 API）。
// pushTagsJoined §59.728: []string → 逗号串（PushRequest.Tags 形态——
// 与 RSS 链 buildPushRequest 同款）。
func pushTagsJoined(tags []string) string {
	if len(tags) == 0 {
		return ""
	}
	out := ""
	for _, t := range tags {
		if t == "" {
			continue
		}
		if out != "" {
			out += ","
		}
		out += t
	}
	return out
}

func (e *PublishExecutor) recordResultFullWithLogs(ctx context.Context, in ExecuteInput, meta *model.TorrentMetadata,
	rv *ResourceView, status, note, torrentID, url string, seeded bool, piecesHash string, logs string, pushedInfoHash string) {
	now := time.Now()
	seedErr := ""
	if strings.Contains(note, "加种失败") {
		seedErr = note
	}
	// §59.728: 「我们上传」终态才落推种标签（pushed/pushed_existing/uploaded）；
	// duplicate 不落〔站上已有——补推不带标·辅种语义——用户定案〕。
	// §59.752/V-1931-02: nil 统一序列化 "[]"（原 nil→"null" 字符串——
	// SQL json_each/统计偏差）。
	pc, pt := in.PushCategory, ""
	if status == "pushed" || status == "pushed_existing" || status == "uploaded" || status == "uploaded_existing" {
		tagsToMarshal := in.PushTags
		if tagsToMarshal == nil {
			tagsToMarshal = []string{}
		}
		if b, err := json.Marshal(tagsToMarshal); err == nil {
			pt = string(b)
		}
	} else {
		pc = ""
	}
	e.createResultLogged(ctx, &model.PublishResultRecord{
		PiecesHash:     piecesHash,
		TargetSite:     in.TargetSite,
		SourceSite:     meta.SiteName,
		SourceInfoHash: in.InfoHash,
		PushedInfoHash: pushedInfoHash, // §59.814: 实际推入下载器的 hash
		SavePath:       rv.SavePath,
		TorrentID:      torrentID,
		Status:         model.PublishResultStatus(status),
		SkipReason:     note,
		PublishURL:     url,
		Logs:           logs,
		Trigger:        triggerOfInput(in),
		BatchGroupID:   in.BatchGroupID,
		Title:          titleForRecord(meta), // §59.653 刀3：记实投值（列=实投·列空回源名——「日志=发出的」）
		DownloaderID:   rv.ClientUID,
		Seeded:         seeded,
		SeedError:      seedErr,
		PushCategory:   pc,
		PushTags:       pt,
		SeededAt: func() *time.Time {
			if seeded {
				return &now
			}
			return nil
		}(),
		CompletedAt: &now,
	})
}

func (e *PublishExecutor) recordResultFull(ctx context.Context, in ExecuteInput, meta *model.TorrentMetadata,
	rv *ResourceView, status, note, torrentID, url string, seeded bool, piecesHash ...string) {
	now := time.Now()
	seedErr := ""
	if strings.Contains(note, "加种失败") {
		seedErr = note
	}
	ph := ""
	if len(piecesHash) > 0 {
		ph = piecesHash[0]
	}
	e.createResultLogged(ctx, &model.PublishResultRecord{
		PiecesHash:     ph,
		TargetSite:     in.TargetSite,
		SourceSite:     meta.SiteName,
		SourceInfoHash: in.InfoHash,
		SavePath:       rv.SavePath,
		TorrentID:      torrentID,
		Status:         model.PublishResultStatus(status),
		SkipReason:     note,
		PublishURL:     url,
		Trigger:        triggerOfInput(in),
		BatchGroupID:   in.BatchGroupID,
		Title:          titleForRecord(meta), // §59.653 刀3：记实投值（列=实投·列空回源名——「日志=发出的」）
		DownloaderID:   rv.ClientUID,
		Seeded:         seeded,
		SeedError:      seedErr,
		SeededAt: func() *time.Time {
			if seeded {
				return &now
			}
			return nil
		}(),
		CompletedAt: &now,
	})
}

// domainJob 域装配任务（主流程与 pre-audit 共用）。
type domainJob struct {
	domain string
	match  *model.FormValueMapping
}

// assembleTags 标签装配：判据引擎推断 → form_config 值映射 → auto:false 过滤 + 人工 overrides。
func (e *PublishExecutor) assembleTags(cfg *model.PublishFormConfig, meta *model.TorrentMetadata, overrides []string) []string {
	// §59.319 附二十七定案（用户）：发布只消费，不推断——
	// 推断唯一发生在 fetch 链（InferFull → DB tags 列），发布读 DB
	// 消费。消除双链分叉（光之子案：fetch 推断 chinese_audio ✓，
	// 发布重新 Infer 缺 Description → 零产出 → TAGS_EMPTY）。
	// 用户在种子配置页编辑的 tags 也存 DB——发布尊重用户编辑。
	var storedTags []string
	if meta.Tags != "" {
		if err := json.Unmarshal([]byte(meta.Tags), &storedTags); err != nil {
			storedTags = nil // 坏 JSON 按空处理（§59.28 G 语义）
		}
	}
	// 站方 tags 域 standard_key → value 映射 + auto:false 排除
	allowed := map[string]string{}
	for _, m := range cfg.ValueMappings[model.FieldDomainTags] {
		if m.Auto != nil && !*m.Auto {
			continue // 条件标签（英语/首发/原创/禁转）——只能经 overrides 进入
		}
		for _, k := range m.StandardKeys {
			allowed[k] = m.Value
			// canonical 双形态（stored 无前缀 "dolby_vision"；standard_key
			// 形态 "tag.dolby_vision"——两者同值）
			if i := strings.Index(k, "."); i > 0 {
				allowed[k[i+1:]] = m.Value
			}
		}
	}
	out := []string{}
	seen := map[string]bool{}
	// §59.518: 调整层工作标签放行——complete/collection/ongoing 是
	// adjustTagsForSite（§59.177/§59.518）的转换原料：值集无 complete 的站
	// （优堡）先滤后转=转的原料没了（243 DryRun 复验抓出：tags=['6'] 无合集
	// 20）。放行进调整层转换·产物再走正常映射（miss 自然蒸发=原行为）。
	adjustSourceTags := map[string]bool{
		"complete": true, "collection": true, "ongoing": true,
	}
	// §59.576（v0.0.1623·馒头 1298316 labels=0 案）：labels 位掩码消费键
	// 放行——mteamLabelsBits（executor_site_rules.go §59.451）在 assembleTags
	// 输出之后消费 fb.tags·而 allowed 过滤按「站方 tags 表单域映射」收键
	// ——馒头标记走 labels 位掩码无 tags 表单域 → chinese_audio/
	// chinese_subtitle/diy 全被过滤杀掉 → labels 恒 0（Zhizn 实证：DB tags
	// 齐·站方 labels=0·副标明写简中字幕）。放行集=位掩码白名单精确同款
	// ——有 tags 域的站 allowed 已覆盖（零变化）；无 tags 域的站键存活至
	// mteamLabelsBits 消费（其余站无消费方·tagArrayFields miss 自然蒸发）。
	bitmaskConsumerTags := map[string]bool{
		"diy": true, "chinese_audio": true, "chinese_subtitle": true,
	}
	for _, t := range storedTags {
		if _, okAll := allowed[t]; (okAll || adjustSourceTags[t] || bitmaskConsumerTags[t]) && !seen[t] {
			out = append(out, t)
			seen[t] = true
		}
	}
	for _, t := range overrides {
		if !seen[t] {
			out = append(out, t)
			seen[t] = true
		}
	}
	return out
}

// callPreAudit 幸运官方预检（§59.150 请求结构——dryrun_luck.py 实调验证 166/166）。
func (e *PublishExecutor) callPreAudit(ctx context.Context, site *model.Site, cfg *model.PublishFormConfig,
	meta *model.TorrentMetadata, form map[string]string, jobs []domainJob, tagArrayFields []model.TagKV,
	auditName string) (*PreAuditResult, string) {

	type idName struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	}
	type auditBody struct {
		Name          string            `json:"name"`
		SmallDescr    string            `json:"small_descr"`
		IMDBURL       string            `json:"imdb_url"`
		Description   string            `json:"description"`
		TechnicalInfo string            `json:"technical_info"`
		Type          *idNameWithMode   `json:"type,omitempty"`
		Quality       map[string]idName `json:"quality,omitempty"`
		Tags          []idName          `json:"tags"`
		UserInfo      map[string]any    `json:"user_info,omitempty"`
		ExportTime    string            `json:"export_time,omitempty"`
		PageURL       string            `json:"page_url,omitempty"`
	}
	// §59.309: 预检 name 消费主管线产物（publishTitle 直传——按构造同源）；
	// 空串=主管线重组失败的兜底场景（真实路径已在上游 fail，此处防御降级）
	if auditName == "" {
		fallback, ok := e.preAuditTitle(meta)
		if !ok {
			return nil, "标题重组失败：数据不完整——重新获取数据后再预检"
		}
		auditName = fallback
	}
	body := auditBody{
		Name:          auditName,
		SmallDescr:    meta.Subtitle, // §59.541 附二: 同 Execute :641——audit 展示面同源直读（form 字面量读五站恒空）
		IMDBURL:       meta.IMDbURL,
		Description:   form[cfg.FormFields[model.FieldDomainDescription]],
		TechnicalInfo: TechTextOf(meta),
		Quality:       map[string]idName{},
		Tags:          []idName{},
		ExportTime:    time.Now().UTC().Format("2006-01-02T15:04:05.000Z"),
		PageURL:       strings.TrimRight(site.BaseURL, "/") + "/upload.php",
	}
	for _, j := range jobs {
		if j.match == nil {
			continue
		}
		body.Quality[j.domain] = idName{ID: j.match.Value, Name: j.match.Label}
	}
	// type 域独立结构：mode 从 data-mode 字段名后缀提取（medium_sel[4] → "4"）
	if t, ok := body.Quality[model.FieldDomainType]; ok && t.ID != "" {
		mode := ""
		if mf := cfg.FormFields[model.FieldDomainMedium]; mf != "" {
			if i := strings.Index(mf, "["); i >= 0 && strings.HasSuffix(mf, "]") {
				mode = mf[i+1 : len(mf)-1]
			}
		}
		body.Type = &idNameWithMode{ID: t.ID, Name: t.Name, Mode: mode}
		delete(body.Quality, model.FieldDomainType)
	}
	// §59.309: tags 消费上传真相源 TagArrayFields（同一产物按构造同源）；
	// label 反查 miss 不丢（label=value 兜底——原 applied 表示层静默丢的分叉防）
	for _, kv := range tagArrayFields {
		name := kv.Value
		for _, m := range cfg.ValueMappings[model.FieldDomainTags] {
			if m.Value == kv.Value {
				name = m.Label
				break
			}
		}
		body.Tags = append(body.Tags, idName{ID: kv.Value, Name: name})
	}

	if site.UserID > 0 || site.Username != "" {
		body.UserInfo = map[string]any{
			"id": site.UserID, "username": site.Username,
		}
	}
	siteConfig, err := e.pipe.siteProvider.GetSiteConfig(ctx, site.Name)
	if err != nil {
		return nil, err.Error()
	}
	url := strings.TrimRight(site.BaseURL, "/") + cfg.PreAuditURL
	payload, _ := json.Marshal(body)
	req, _ := http.NewRequestWithContext(ctx, "POST", url, bytes.NewReader(payload))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("X-Requested-With", "XMLHttpRequest")
	req.Header.Set("Cookie", siteConfig.Cookie)
	// §59.156: 站点代理解析公共单点（site.ResolveSiteProxy——与 adapter 同源；
	// "尊重站点配置而非强制代理"）
	proxyURL := sitepkg.ResolveSiteProxy(e.db, ctx, site)
	httpClient := httpclient.NewSiteHTTPClient(httpclient.SiteHTTPConfig{
		ProxyURL:      proxyURL,
		SkipSSLVerify: site.SkipSSLVerify,
		Timeout:       40 * time.Second,
		TLSPretend:    site.TLSPretend, // §59.333
	})
	resp, err := httpClient.Do(req)
	if err != nil {
		return nil, err.Error()
	}
	defer func() { _ = resp.Body.Close() }()
	raw, readErr := httpclient.ReadBody(resp)
	if readErr != nil {
		return nil, fmt.Sprintf("pre-audit 响应读取失败: %v", readErr)
	}
	var envelope struct {
		Data *PreAuditResult `json:"data"`
	}
	if err := json.Unmarshal(raw, &envelope); err != nil || envelope.Data == nil {
		return nil, fmt.Sprintf("响应解析失败(%d): %.200s", resp.StatusCode, string(raw))
	}
	return envelope.Data, ""
}

// AssembleTagArrayForSite §59.531: 目标站 tags 组装单源——发布链 Execute ⑤段
// 与站上标签修复工具（tools/fix-site-tags）同源消费（防双链分叉）。
// 返回三元组：tags（canonical 列表——M-Team labels 位等消费）·
// tagArrayFields（上传真相源：field+value·§59.529 同域同值去重）·
// applied（表示层值——DryRun Tags/labels 显示）。
// 行为零变化：段整体自 Execute 迁移（§59.309 构造同源/§59.400 财神喜剧/
// §59.277 幸运英语/§59.273 中字启发/§59.278 HDR 对齐全链随迁）。
func (e *PublishExecutor) AssembleTagArrayForSite(meta *model.TorrentMetadata,
	cfg *model.PublishFormConfig, targetSite, hdrProfile string,
	overrides []string) ([]string, []model.TagKV, []string) {
	tags := adjustTagsForSite(e.assembleTags(cfg, meta, overrides),
		targetSite, meta.Title, meta.Subtitle)
	// §59.273: 幸运中字启发（站方种审判据——MI 无中文字幕但产地为华语区且
	// 副标题带硬字幕/中英字幕说明时仍须选中字；The Furious/I Know Who You
	// Are 八案。站点特化——统一方法待其它站适配时再议，用户定案）
	tags = luckptChineseSubtitleHeuristic(targetSite, meta, tags)
	// §59.278: HDR 标签标题对齐——组装标题的 HDR token（tp.HDR 标题/DOM 源）
	// 与标签勾选一致（幸运种审判据"标题包含 HDR10→勾 HDR10 标签"）。MI 缺
	// HDR 行时推断器（§59.151 MI 唯一真相）不产 HDR 族标签——标题/DOM 源
	// 证据补位；站方无对应标签选项时 applier 自然丢弃（跨站安全）。
	tags = syncHDRTagFromProfile(hdrProfile, tags)
	tagCfg := &model.SiteTagConfig{
		Mode:      model.TagModeTaglist,
		Tags:      map[string]string{},
		SpanField: cfg.FormFields[model.FieldDomainTags],
	}
	if cfg.TagConfig != nil && cfg.TagConfig.Mode != "" {
		tagCfg.Mode = cfg.TagConfig.Mode
	} else if fieldName := cfg.FormFields[model.FieldDomainTags]; strings.Contains(fieldName, "[") {
		// §59.269 兜底: TagConfig 缺失但字段名是数组形态（tags[4][]）→ 推断
		// checkbox_span（推断源=显式 FormFields 数据派生；空配置现状=默认
		// taglist → 字段名硬编码 tagList → 标签全丢，兜底严格更好）
		tagCfg.Mode = model.TagModeCheckboxSpan
		if e.logger != nil {
			e.logger.Info("tag config missing, inferred checkbox_span from field name",
				zap.String("field", fieldName))
		}
	}
	// Tags map 从 ValueMappings 构造（双形态键——standard_key + canonical）
	// §59.711 implied 反查表：value → 联动投递 value 集（投 A 时连带投
	// B——青蛙 13/HDR10+ 联动 7/HDR）。推导层统一 canonical 不变——
	// 投递层站点规则的消费点。
	impliedOf := map[string][]string{}
	for _, m := range cfg.ValueMappings[model.FieldDomainTags] {
		if len(m.ImpliedValues) > 0 {
			impliedOf[m.Value] = append(impliedOf[m.Value], m.ImpliedValues...)
		}
	}
	for _, m := range cfg.ValueMappings[model.FieldDomainTags] {
		if m.Auto != nil && !*m.Auto {
			continue
		}
		// §59.164 转存发布禁勾"首发"（PT 圈通用铁律：圈首次发布=站管/压制组
		// 官方专属，转载人员不允许使用——用户 2026-09-02 权威定义，全站适用）
		if m.Label == "首发" {
			continue
		}
		// §59.664 支线三站（优堡案·用户 2026-12-10 定案）：高分国剧=官方
		// 专属标签（站规 tags 21「限官方资源」——非官种不可选择；我们转发
		// 非以官方身份发布官种——永不投递。首发同型 label 全局匹配〔该
		// label 仅优堡表单存在〕。根因：推断链 high_rating〔tag_inferer
		// 评分判据〕经 tag.high_rating 键误投该槽——本门+migration202 摘键
		// 双层防线）。
		if m.Label == "高分国剧" {
			continue
		}
		for _, k := range m.StandardKeys {
			tagCfg.Tags[k] = m.Value
			if i := strings.Index(k, "."); i > 0 {
				tagCfg.Tags[k[i+1:]] = m.Value
			}
		}
	}
	applier := NewTagApplier(tagCfg)
	applied := []string{}
	appliedSeen := map[string]bool{}
	emitApplied := func(v string) {
		if v == "" || appliedSeen[v] {
			return
		}
		appliedSeen[v] = true
		applied = append(applied, v)
	}
	for _, t := range tags {
		if applier.IsSupported(t) {
			if v, ok := tagCfg.Tags[t]; ok {
				// §59.711: 主值+联动值（implied——投 13 时连带 7）
				emitApplied(v)
				for _, iv := range impliedOf[v] {
					emitApplied(iv)
				}
			} else {
				emitApplied(t) // taglist 模式直出标准键
			}
		}
	}
	// §59.277: 幸运英语标签站规注入——TAGS_MISSING_ENGLISH_AUDIO 判据（无
	// 国语/粤语/中字且英语音轨→必须选英语）。§59.151 附7 的 lucky_english_audio
	// 通道被"英语选项 auto:false × 无 standard_keys"双卡断（allowed/tagCfg.Tags
	// 均按 StandardKeys 构建，英语选项零键恒 miss）——站规强制属 auto:false
	// 例外路径，Label 直配注入 applied。
	if v := luckptEnglishTagValue(cfg, targetSite, meta, tags); v != "" {
		dup := false
		for _, a := range applied {
			if a == v {
				dup = true
				break
			}
		}
		if !dup {
			applied = append(applied, v)
		}
	}
	// §59.400/§59.805: 财神题材标签注入（喜剧/儿童——◎类别行同源消费·多值双投）
	for _, v := range csptGenreTagValues(cfg, targetSite, meta) {
		dup := false
		for _, a := range applied {
			if a == v {
				dup = true
				break
			}
		}
		if !dup {
			applied = append(applied, v)
		}
	}
	// §59.309: TagArrayFields（上传 tags 真相源——预检与 pubReq 同一产物，
	// 按构造同源。原预检消费 applied 表示层（值反查 label miss 静默丢）+上传独立
	// applier.Apply=双链分叉三案病根：§59.304 英语注入、§59.308 标题、本次审计）
	// §59.529: 同域同值去重——双 canonical 映射同 value（财神双 11：dolby_vision
	// 与 dolby_atmos 都命中「杜比」词条）时只投一次。站方表单对重复 checkbox 值
	// 会整栏作废（Ip Man 实证：标签全丢+Bot 拒）——投递层兜底防御，键层修正之外
	// 的第二道防线。
	var tagArrayFields []model.TagKV
	tagValueSeen := map[string]bool{}
	applier.Apply(tags, func(field, value string) {
		// §59.711: 主值+联动值同回调发射（implied——投 13 时连带 7；
		// tagValueSeen 去重天然覆盖——§59.529 重复 checkbox 站方整栏作废防线）
		emit := func(v string) {
			dedup := field + "\x00" + v
			if tagValueSeen[dedup] {
				return
			}
			tagValueSeen[dedup] = true
			tagArrayFields = append(tagArrayFields, model.TagKV{Key: field, Value: v})
		}
		emit(value)
		for _, iv := range impliedOf[value] {
			emit(iv)
		}
	})
	if v := luckptEnglishTagValue(cfg, targetSite, meta, tags); v != "" {
		dup := false
		for _, kv := range tagArrayFields {
			if kv.Value == v {
				dup = true
				break
			}
		}
		if field := cfg.FormFields[model.FieldDomainTags]; !dup && field != "" {
			tagArrayFields = append(tagArrayFields, model.TagKV{Key: field, Value: v})
		}
	}
	// §59.400/§59.805: 财神题材标签注入（喜剧/儿童）——上传真相源同构
	for _, v := range csptGenreTagValues(cfg, targetSite, meta) {
		dup := false
		for _, kv := range tagArrayFields {
			if kv.Value == v {
				dup = true
				break
			}
		}
		if field := cfg.FormFields[model.FieldDomainTags]; !dup && field != "" {
			tagArrayFields = append(tagArrayFields, model.TagKV{Key: field, Value: v})
		}
	}
	return tags, tagArrayFields, applied
}

// recordCircuitFailure §59.768: 熔断计数+配置读取〔settings 版本化缓存
// 读——threshold=0 禁用门在 RecordFailure 内〕。
func (e *PublishExecutor) recordCircuitFailure(site string) {
	if e.pipe == nil || e.pipe.siteCircuit == nil || e.pipe.runtimeCfg == nil {
		return
	}
	ctx := context.Background()
	threshold := e.pipe.runtimeCfg.GetIntDefault(ctx, setting.KeyPublishCircuitThreshold, 3, 0, 100)
	cooldownMin := e.pipe.runtimeCfg.GetIntDefault(ctx, setting.KeyPublishCircuitCooldown, 30, 1, 1440)
	e.pipe.siteCircuit.RecordFailure(site, threshold, time.Duration(cooldownMin)*time.Minute)
}

// recordCircuitSuccess §59.768: 成功清零+恢复确认〔finalize 成功分支消费〕。
func (e *PublishExecutor) recordCircuitSuccess(site string) {
	if e.pipe == nil || e.pipe.siteCircuit == nil {
		return
	}
	e.pipe.siteCircuit.RecordSuccess(site)
}

// Circuit §59.768: 熔断器暴露〔API handler 消费——经 pipe〕。
func (e *PublishExecutor) Circuit() *SiteCircuit {
	if e.pipe == nil {
		return nil
	}
	return e.pipe.siteCircuit
}
