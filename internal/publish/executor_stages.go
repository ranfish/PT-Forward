package publish

// §59.558 PR-5: Execute 编排拆分产物——三阶段函数（PushOnly 补推通道/
// 表单构建/DryRun 检查点）。失败语义经返回值传递：failStatus 非空时
// 主函数按 useFailRec 选 fail（不落库）或 failRec（落库）闭包。

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/ranfish/pt-forward/internal/fingerprint"
	"github.com/ranfish/pt-forward/internal/metadata"
	"github.com/ranfish/pt-forward/internal/metadata/extract"
	"github.com/ranfish/pt-forward/internal/model"
	"github.com/ranfish/pt-forward/internal/pusher"
	"github.com/ranfish/pt-forward/internal/titleparser"
)

// executePushOnly §59.159 PushOnly 补推通道（原 Execute :236-280 整段抽取）：
// 跳过上传/dedup——推指定 TorrentID。失败经 (failStatus, failMsg) 返回
// （主函数 failRec 落库）。
func (e *PublishExecutor) executePushOnly(ctx context.Context, in ExecuteInput, meta *model.TorrentMetadata, rv *ResourceView) (*ExecuteResult, string, string) {
	if in.TorrentID == "" {
		return nil, "failed", "PushOnly 需 TorrentID"
	}
	if e.pipe.pusher == nil {
		return nil, "failed", "pusher 未注入"
	}
	clientUID, savePath := in.PushClientID, in.PushSavePath
	if clientUID == 0 || savePath == "" {
		clientUID, savePath = rv.ClientUID, rv.SavePath // 回落资源定位
	}
	pushReq := &pusher.PushRequest{
		ClientUID: clientUID,
		SiteName:  in.TargetSite,
		TorrentID: in.TorrentID, // pusher 内部 download.php?id=N 直下
		InfoHash:  in.InfoHash,
		Title:     meta.Title,
		SavePath:  savePath,
		// §59.728: 补推回放（batch-repush 从记录恢复传入——我们上传终态带标/
		// duplicate 空——用户定案）
		Category: in.PushCategory,
		Tags:     pushTagsJoined(in.PushTags),
	}
	res := &ExecuteResult{Status: "uploaded"}
	if pr := e.pipe.pusher.Push(ctx, pushReq); pr != nil {
		switch {
		case pr.Success:
			res.Status = "pushed"
			res.PushedInfoHash = pr.InfoHash // §59.814
			var s2 model.Site
			if err := e.db.WithContext(ctx).Where("name = ?", in.TargetSite).First(&s2).Error; err == nil {
				res.TargetTorrentURL = strings.TrimRight(s2.BaseURL, "/") + "/details.php?id=" + in.TorrentID
			}
		case pr.AlreadyExist:
			res.Status = "pushed_existing"
			res.Message = "下载器已有该种子（已做种）"
			res.PushedInfoHash = pr.InfoHash // §59.814
		default:
			if pr.Error != nil {
				res.Status = "failed"
				res.Message = "加种失败: " + pr.Error.Error()
			}
		}
	}
	// §59.159 回归审核：补推成功回写原记录（同 tid 最新行 Status/Seeded——
	// 否则按钮反复可点[幂等无害但状态不收敛]、发布日志页 seeded 恒 0）
	if res.Status == "pushed" || res.Status == "pushed_existing" {
		e.repushConverge(ctx, in, time.Now())
		// §59.814: 补推成功后回写实际推种 hash 到原记录（scope=managed 判据）
		if res.PushedInfoHash != "" {
			e.db.WithContext(ctx).Model(&model.PublishResultRecord{}).
				Where("target_site = ? AND torrent_id = ?", in.TargetSite, in.TorrentID).
				Order("id DESC").Limit(1).
				Update("pushed_info_hash", res.PushedInfoHash)
		}
	}
	return res, "", ""
}

// executeFormBuild 表单构建产物（原 Execute ④⑤⑥ 段抽取）。
type executeFormBuild struct {
	form           map[string]string
	tp             titleparser.TechProfile
	publishTitle   string
	arbNotes       []string
	jobs           []domainJob
	tags           []string
	tagArrayFields []model.TagKV
	applied        []string
	gpwExtra       map[string]string
	gpwArtists     []model.PublishArtist
	gpwSubs        []string
	// §59.841: 可乐发布桥接 JSON（colaBuildPublish 产物——executeUploadAndDedup
	// 搬运至 pubReq.ExtraFields["cola_publish"]，ColaAdapter 三步消费）
	colaPublish string
}

// buildExecuteForm §59.558 PR-5: 表单段（原 Execute :329-601 抽取）——
// 域值组装/tp 终态/标题锚定/jobs 映射/站点特化注入/tags/描述组装。
// 失败返回 (nil, status, msg, useFailRec)——主函数按 useFailRec 选闭包。
func (e *PublishExecutor) buildExecuteForm(ctx context.Context, in ExecuteInput, meta *model.TorrentMetadata, rv *ResourceView, site *model.Site, cfg *model.PublishFormConfig, torrentData []byte) (*executeFormBuild, string, string, bool) {
	// §59.642 件②：发布侧 PTGen 缓存兜底——必须在 setForm/pubReq 消费前
	// （双通道全覆盖：setForm 域填充 + pubReq.DoubanLink/IMDbLink 直构造）。
	applyPTGenLinkFallback(meta)
	// ④ 域值组装（DB 供给——value_mappings 反查）
	// §59.159 用户定案"发布=填满上传页所有内容"：表单键必须是**站方字段名**
	// （FormFields 映射）——此前用域常量做键（imdb_url=…），站方 input name 是 url → 投递丢失
	form := map[string]string{}
	setForm := func(domain, value string) {
		if field, ok := cfg.FormFields[domain]; ok && field != "" && value != "" {
			form[field] = value
		}
	}
	setForm(model.FieldDomainSmallDescr, meta.Subtitle)
	// §59.164: 修道院 cnname 独立中文名（FormFields 未配站点自然跳过）
	setForm(model.FieldDomainCNName, chineseTitleOf(meta.Title))
	// §59.510: 海报外链 URL 直填（瓷器 cover 表单域——PTGen 简介首行
	// [img]URL[/img] 剥壳得裸地址·hdwing.md 站方文档「海报外链 URL 直填
	// （非 BBCode）」·未配 cover 域的站自然跳过零影响）
	setForm(model.FieldDomainCover, coverURLOfDescription(meta.Description))
	// §59.541 附十一: 截图独立框（劳改所——URL 一行一张；配置此域的站
	// assembleDescription 不再内嵌截图·descr 保持无图形态；未配域自然跳过）
	setForm(model.FieldDomainScreenshot, strings.Join(parseScreenshotsCol(meta.Screenshots), "\n"))
	setForm(model.FieldDomainDescription, meta.Description) // renderDescription 结果后续覆盖
	// §59.319 P2: 原盘 tech 文本源 BDInfo 优先（表单 techinfo 域/推断/审计同源）
	setForm(model.FieldDomainTechInfo, TechTextOf(meta))
	setForm(model.FieldDomainIMDBURL, meta.IMDbURL)
	// §59.159: PT-Gen/豆瓣链接（用户实战指认——发布页面完整投递；PTNexus 同款
	// pt_gen 值=豆瓣链接；FormFields 未配站点自然跳过）
	setForm(model.FieldDomainPTGen, meta.DoubanURL)
	setForm(model.FieldDomainDoubanURL, meta.DoubanURL)
	// §59.806: Bangumi 条目链接（动画类获取侧自动搜索存库——配置此域的
	// 站投递；列空不填天然安全·FormFields 未配站点自然跳过）
	setForm(model.FieldDomainBangumiURL, meta.BangumiURL)
	// §59.399: 编号形态字段（学校站 imdbid/doubanid 仅收编号 tt4154756/24773958——
	// 站方特别要求）——从完整 URL 提取尾部编号；URL 空/形态不匹配不填（站方
	// 非必填不阻断）；DB 值已是纯编号形态直出兼容（Tab4 用户手输 §59.341）。
	// 与 imdb_url/dburl 完整链接域并存——域语义=站方要什么形态配什么域。
	setForm(model.FieldDomainIMDbID, extractIMDbID(meta.IMDbURL))
	setForm(model.FieldDomainDoubanID, extractDoubanID(meta.DoubanURL))

	// §59.166 A 层同源化（§59.653 刀3 终态）：tp 构造=transient 字段现算
	// （季集/年份/主标——§59.103 不落列·标题+MI 是唯一源）+技术值列覆盖
	// （列=单点终态〔刀2 后恒新鲜〕——消费=读列）。BuildTechProfile 现算的
	// 技术值是粗版（无仲裁/PTGen 终态化）——列覆盖后与生产侧一致。
	domMedium, domRes, domVideo, domAudio := titleparser.DOMFieldsFromDetailSource(meta.DetailSourceJSON)
	tp := titleparser.BuildTechProfile(meta.Title, TechTextOf(meta), domMedium, domRes, domVideo, domAudio)
	OverrideProfileFromColumns(&tp, meta)
	// §59.613: 文件树事实二次解析（v2 拦截独立信号——发布链非热路径毫秒
	// 级·arbitrateWithTorrent 已退役·此处独立取）。
	var episodeGateFileTree map[string]int64
	if tm, terr := fingerprint.ComputeFromTorrent(torrentData); terr == nil && tm != nil {
		episodeGateFileTree = tm.FileTree
	}
	// §59.424: 系统级禁发剧集分集（用户定案——所有站点仅允许合集/完结/
	// 全集形态）。挂载点=归一后（tp.SeasonEpisode 已是归一终态）+PushOnly
	// 分支之后（P1 定案：补推豁免——形态恒定检查与时变检查（flags）挂载
	// 策略不同，补推重放重查只误伤存量加种）。DryRun 同拦（预览可见）。
	if blocked, reason := episodeReleaseBlocked(meta, &tp, episodeGateFileTree); blocked {
		return nil, "ineligible", reason, true
	}
	// §59.425: 碟粉站点级双检查（五年规则+禁欧美——用户定案）。挂载
	// PushOnly 分支后（恒定检查同 §59.424 P1 补推豁免）；DryRun 同拦可见。
	// **站点门控（回归修复：首版漏门控——碟粉规则拦了所有站，时光
	// DryRun 被"碟粉站点规则"拦实战抓出）**：仅 targetSite==碟粉 触发。
	if in.TargetSite == "碟粉" {
		if blocked, reason := discfanReleaseBlocked(meta, &tp); blocked {
			return nil, "ineligible", reason, true
		}
	}
	// §财神通知 2026-12-30: 非管理组分类门槛（只能发动漫+儿童——
	// 管理组〔Retiree/Uploader/Moderator/Admin/Sysop/Staff Leader〕不受限。
	// UserClass 从 site 行读（stats 定期同步·发布链零额外请求）。
	if blocked, reason := csptCategoryBlocked(site, meta); blocked {
		return nil, "ineligible", reason, true
	}

	// §59.513 5.7 刀A: 瓷器站点级跨季拦截（用户定案 2026-12-01——剧集
	// 以整季为最小单位·跨季/全系列打包禁发）。碟粉门控同型·DryRun 同拦
	// 可见；动画跨季站规未明不拦（观察项）。
	if in.TargetSite == "瓷器" {
		if blocked, reason := hdwingCrossSeasonBlocked(meta, tp); blocked {
			return nil, "ineligible", reason, true
		}
	}
	// §59.653 刀3：发布标题=纯读列（列/算两源退役——FinalizeTitle 现算+
	// 锚定覆盖+diff 日志全部下线）。列空=拒发+精准引导（§59.254 项4 D
	// 语义承接：重新获取数据→单点刷列→再发）。
	// （§59.166 B2/§59.514 附八的实现描述随本刀终结——纠对语义〔MI 纬错
	// 终态〕与锚定哲学〔列=发布〕不变·实现升级为「生产时算+发布纯读」）
	publishTitle := meta.ReassembledTitle
	if publishTitle == "" {
		return nil, "failed", "重组标题列未刷新——请重新获取数据（单点刷列）后再发布", false
	}
	// §59.822: 馒头标题投递层特化——列恒 v1.05 归一形态（源数据真相·
	// 跨站共享不可按单站改写），投递前按站规变换（词形族+禁用符号）。
	// 变换值写回内存 meta：投递/预检（fallback preAuditTitle 同读列）/
	// 落库（titleForRecord「日志=发出的」§59.653 刀3）三点自动同源。
	// 安全性：①发布链对 torrent_metadata 零列写（定点 Update 不含此列
	// ——DB 列恒 v1.05 形态）；②每次 Execute 独立 load meta
	// （ResolveResource 直查无缓存）不跨站串染。
	publishTitle = e.mteamTitleAdapt(in.TargetSite, publishTitle)
	// §59.844 刀C: 不可说标题投递层特化（空格→点——站规 0day 命名法）。
	// 变换值写回内存 meta（同 mteamTitleAdapt 相邻——DB 列恒 V105 形态）。
	publishTitle = e.ssdTitleAdapt(in.TargetSite, publishTitle)
	if publishTitle != meta.ReassembledTitle {
		meta.ReassembledTitle = publishTitle
	}
	// §59.653 追记四（案 B'）发布门——BDI 铁证就绪门（B 定案：永久拦）
	// isLocal（rv.ClientUID>0=本地资源在场）+isDisc（JSON 双源 OR 判定）
	// +bd_info 空：
	//   未扫描 → 暂时拦（30min 自愈·§59.568 刀1）
	//   扫描失败 → 永久拦（宁缺毋滥——BDScanFailedAt 区分两态）
	//   远程（rv.ClientUID=0）→ 放行（转存合法场景——JSON 源站版兜底）
	if rv != nil && rv.ClientUID > 0 && meta.BDInfo == "" {
		if isDiscResource(meta) {
			if meta.BDScanFailedAt != nil {
				return nil, "failed", "BDInfo 扫描失败（本地铁证缺失）——检查磁盘/权限后重试扫描·铁证就绪后方可发布", false
			}
			return nil, "failed", "BDInfo 扫描未完成（本地铁证待就绪）——等待扫描完成后重试发布", false
		}
	}
	jobs := []domainJob{
		{model.FieldDomainType, e.typeMappingOf(cfg, in.TargetSite, meta, tp)},
		{model.FieldDomainStandard, e.lookupByStdKey(cfg, model.FieldDomainStandard, extract.LookupStandardKey("resolution", tp.Resolution))},
		{model.FieldDomainCodec, e.codecMappingOf(cfg, tp)},
		{model.FieldDomainAudiocodec, e.audioMappingOf(cfg, model.FieldDomainAudiocodec, tp.AudioCodec, tp.AudioTechnology)},
		{model.FieldDomainMedium, e.mediumMappingOf(cfg, in.TargetSite, meta, tp)},
		{model.FieldDomainTeam, e.teamMapping(cfg, meta)},
		// §59.664 支线三站: 来源域（原始载体——配了 source 域的站生效·
		// 未配零影响〔FormFields 查键 miss 不写〕）
		{model.FieldDomainSource, e.sourceMappingOf(cfg, tp)},
		// §59.471: 地区/风格（HDVideo 必填——站特化路由+兜底；其它站未配
		// value_mappings 域时 lookup nil 跳过零影响）
		{model.FieldDomainRegion, e.regionMappingOf(cfg, in.TargetSite, meta)},
		{model.FieldDomainStyle, e.styleMappingOf(cfg, in.TargetSite, meta)},
	}
	for _, j := range jobs {
		if j.match == nil {
			continue
		}
		if field, ok := cfg.FormFields[j.domain]; ok && field != "" {
			form[field] = j.match.Value
		}
	}
	// §59.421: 候选发布站点默认（form_config.Offer——站点配置勾选项）：
	// 开启则提交时勾选站方候选 checkbox（优堡 asoffer/家园 offers——字段名
	// 走 form_fields["offer"] 映射；默认不勾=直接发布）
	if cfg.Offer {
		if fn, ok := cfg.FormFields[model.FieldDomainOffer]; ok && fn != "" {
			form[fn] = "yes"
		}
	}
	// §59.472: 海胆季/集/合集注入（未配置 season 键的站零动作）
	haidanSeasonEpisodeInject(form, cfg, meta, &tp)
	// §59.511: 瓷器固定字段注入（share_rule=3 欢迎/board=1 普通区/
	// is3d=Stereo3D 勾——未配置键零动作）
	hdwingPublishInject(form, cfg, meta, tp)
	// §59.289 fail-fast: 站方表单要求 type（FormFields 有域）但映射不出
	// （元数据 category 无对应选项）——注定失败的上传不发出去，本地精准
	// 拒发（修道院纪录片单复数错位案：type 不发→站方 Invalid integer
	// →未知响应三连）。缺省站（FormFields 无 type 域）不受影响。
	if tf, ok := cfg.FormFields[model.FieldDomainType]; ok && tf != "" {
		if _, filled := form[tf]; !filled {
			return nil, "failed", fmt.Sprintf(
				"类型映射缺失：站点表单要求 type（%s），元数据 category=%q 无对应选项——检查站点发布表单配置 type 域映射", tf, meta.Category), true
		}
	}
	// §59.471 附: region/style 必填域同款 fail-fast（回归审核补——配置异常
	// （兜底项被手改删除）时静默不发→站方"请选择地区"错误循环重蹈；正常
	// 路径有兜底（28/6）不会触发）。
	for _, domain := range []string{model.FieldDomainRegion, model.FieldDomainStyle} {
		if f, ok := cfg.FormFields[domain]; ok && f != "" {
			if _, filled := form[f]; !filled {
				return nil, "failed", fmt.Sprintf(
					"%s 映射缺失：站点表单要求必填域 %s（%s）但映射不出（含兜底）——检查站点发布表单配置 %s 域 value_mappings（含兜底项）", domain, domain, f, domain), true
			}
		}
	}

	// §59.454: 城市站特化注入（题材/字幕四 checkbox/3D/bigname 双填/
	// codec 音频类切换——jobs 段后 DryRun 检查点前，§59.453 挂载教训）。
	// tags 产物依赖（chnize/sub_hard 消费 chinese_subtitle）——城市注入
	// 分两段：标签无关项在 jobs 段后（此处），标签依赖项在 tags 产出后
	// （hdcityTagDependentFill）。
	// §59.458: 肉丝特化注入（genre/region/poster——attributes 数据源；
	// genre/region 非发布链标准域走 form 显示键+ExtraFields 双通道——
	// form 键 DryRun 可见 §59.453 挂载教训；ExtraFields adapter 消费）。
	// §59.462 刀⑤: 海豹（GazellePW）发布翻译层——内容拦截+建组八字段+
	// 版本层特化+剧组+subtitle_type+EditionInfo+8 特性 checkbox。
	// 挂载模式：肉丝/野马同款站点特化（jobs 段后 DryRun 检查点前）。
	// §59.462 附八: 产物走 Execute 局部变量（同函数内两段传递）——
	// 旧 struct 字段桥接在批量并行/HTTP 并发下跨 goroutine 串数据
	// （executor 单例）——回归审核 P1。
	var gpwExtra map[string]string
	var gpwArtists []model.PublishArtist
	var gpwSubs []string
	if in.TargetSite == "海豹" {
		// 2d-① 内容拦截（纯电影站——好学模式+animation S/E 特判）
		if blocked, reason := gpwOnlyMovies(meta); blocked {
			return nil, "ineligible", reason, true
		}
		// 2d-② 截图三要件门 §59.462 附九（格式 PNG/图床白名单/≥3 张——
		// 站规 2.2.1 硬性要求，质量门=拦截+行动指引文案；DryRun 同拦）
		if blocked, reason := gpwScreenshotGate(parseScreenshotsCol(meta.Screenshots)); blocked {
			return nil, "ineligible", reason, true
		}
		// 2d-②b FRDS Remux 门 §59.709（站方规则「FRDS (Remux 允许)」——
		// FRDS 组仅 Remux 可发·123099/123138 删除实证〕。DryRun 同拦。
		if blocked, reason := gpwFRDSRemuxGate(meta, tp); blocked {
			return nil, "ineligible", reason, true
		}
		// 2d-③ IMDb 前置门 §59.704 刀B（P3 定案：IMDb 缺→跳过优于盲建）：
		// 查组链唯一标识（GazellePW torrents_group 以 IMDBID 组织）。
		// 数据源=meta.IMDbURL〔列+applyPTGenLinkFallback PTGen 缓存兜底
		// 已前置〕+gpw_imdb 三层——全缺时站方建组必拒（imdb 必填+
		// fetchMovieData OMDB 无 ID 可抓）→ ineligible 本地精准跳过。
		if meta.IMDbURL == "" {
			return nil, "ineligible", "海豹发布需要 IMDb 标识（查组+建组必填）——种子元数据 IMDb 列与 PT-Gen 缓存均缺，请先完善元数据（重新获取/词条区补录）后再发布", true
		}
		// 翻译注入（三层通道：form 特化覆盖/ExtraFields gpw_/ExtraArtists+SubtitleLangs）
		gpwExtra = map[string]string{}
		gpwSize := e.gpwLookupSize(ctx, in.InfoHash)
		gpwPublishInject(cfg, form, meta, tp, gpwSize, gpwExtra, &gpwArtists, &gpwSubs)
		// DryRun 检查点输出（gpw_ 键进 form 便于预览；§59.462 附八:
		// 剧组/字幕数量一并预览——ExtraArtists/SubtitleLangs 不进 form
		// 主体，无此键 DryRun 看不到剧组组装结果）
		for k, v := range gpwExtra {
			form["[gpw]"+k] = v
		}
		form["[gpw]gpw_artists_n"] = strconv.Itoa(len(gpwArtists))
		if len(gpwSubs) > 0 {
			form["[gpw]gpw_subtitles"] = strings.Join(gpwSubs, ",")
		}
		// §59.704 刀A（F1）：海豹必填域 fail-fast——source/codec/resolution
		// 站方 SetFields '1'（inarray 硬校验）·映射 miss 时静默不发=站方
		// 「Invalid 参数」三连未知错误（§59.289 type 域同型——本地精准拒
		// 发）。container 不拦（adapter 三级推导 Other 兜底）；processing
		// 不拦（站方可选 '0'——WEB/HDTV 投 "---" 合法）。
		for _, domain := range []string{model.FieldDomainSource, model.FieldDomainCodec, model.FieldDomainStandard} {
			if f, ok := cfg.FormFields[domain]; ok && f != "" {
				if _, filled := form[f]; !filled {
					return nil, "failed", fmt.Sprintf(
						"海豹格式映射缺失：必填域 %s（%s）未映射出值——检查站点发布表单配置 %s 域 value_mappings 覆盖度", domain, f, domain), true
				}
			}
		}
	}

	if in.TargetSite == "肉丝" {
		rousiPublishInject(form, meta)
	}
	// §59.541: 二师兄特化注入（section_id 动画组合判据覆写+category_ids
	// 体裁数组+source/processing 域特化组装——form_config 单值映射覆盖
	// 不了的组装逻辑）
	if in.TargetSite == "二师兄" {
		piggoPublishInject(form, cfg, meta, tp)
	}
	// §59.459: 野马特化注入（regionList 产区数组≤3/中文译名/封面 URL）
	if in.TargetSite == "野马" {
		yemaPublishInject(form, meta)
	}
	// §59.826: 馒头 countries 国家级地区注入（PTGen region 拆词→国家 ID
	// ≤3 逗号分隔——非隐藏分类站方必填，审核实抓未投递禁用整改）
	if in.TargetSite == "馒头" {
		mteamCountriesInject(form, cfg, meta)
	}
	if in.TargetSite == "城市" {
		hdcityPrefill(form, cfg, meta, tp)
		// codec 音频类切换（§2.7 编码-媒介对应表——音频类查 codec 域
		// 的 audio.* 键，覆盖通用链视频键 miss 的空值）
		if m := e.hdcityCodecOption(cfg, meta, tp); m != nil {
			if f := cfg.FormFields[model.FieldDomainCodec]; f != "" {
				form[f] = m.Value
			}
		}
	}
	// §59.841: 可乐 automation 三步发布注入（cfg.Framework 门控——piggo
	// 先例防站名漂移）。产物双通道：form["cola_*"] 展示键（DryRun 可见）
	// + fb.colaPublish JSON（executeUploadAndDedup 搬运至 ExtraFields
	// ["cola_publish"]——ColaAdapter 三步消费）。本地门：截图 ≥3
	// 〔§59.841 附三实证：API submit 硬门槛 min:3〕/variety 五键无数据源/
	// category 空态——blockStatus 非空即拒发。media 分支=引用优先+
	// new_media 备用双带（adapter submit 回退链——附三 62932 实证）。
	var colaPublish string
	if cfg.Framework == "cola" {
		// §59.841 附十一: ensure 预查（Web 流程复刻——ensure 200→rc 引用
		// +category 覆盖；404→直接 new_media 建组；失败→双带回退链兜底）
		ensureResult := e.colaEnsureMedia(ctx, in.TargetSite, meta)
		var blockStatus, blockMsg string
		colaPublish, blockStatus, blockMsg = colaBuildPublish(cfg, form, meta, tp, ensureResult)
		if blockStatus != "" {
			return nil, blockStatus, blockMsg, true
		}
	}

	// ⑤ tags（判据引擎 → 站点调整层 → form_config 反查 → auto:false 过滤 + 人工 overrides）
	// §59.531: 段提取为 AssembleTagArrayForSite——发布链与修复工具（tools/fix-site-tags）
	// 同源消费（单源防双链分叉）；行为零变化（§59.309/§59.529 全链随迁）。
	tags, tagArrayFields, applied := e.AssembleTagArrayForSite(meta, cfg, in.TargetSite, tp.HDR, in.TagOverrides)
	// §59.560: 猫站标签 checkbox 注入——站方标签是独立 checkbox（非 tags[]
	// 数组），TagArrayFields 通道空（form_fields 无 tags 域→AssembleTagArrayForSite
	// 产出 nil）——判据走 catTagCheckboxFields（canonical 键+副标词探双通道）。
	if catTagCheckboxSite(cfg) {
		tagArrayFields = append(tagArrayFields, catTagCheckboxFields(meta, applied)...)
	}
	// §59.454: 城市站标签依赖注入（chnize 消费 meta.Tags 的
	// chinese_subtitle——不经 assembleTags 过滤：城市站无 tags 域配置
	// → allowed 空 → 全部标签被滤（首版传 tags 变量恒空实测抓出）；
	// 挂 DryRun 检查点前——§59.453 挂载教训）。
	if in.TargetSite == "城市" {
		hdcityTagDependentFill(form, meta.Tags)
	}

	// §59.844 刀C: 不可说 18 独立 checkbox 标签注入（value=1——独立通道
	// 非 tags[] 数组；11 直映射+mandarin 守卫+animation 双通道+永不投 5 项）。
	if in.TargetSite == "不可说" {
		// §59.845: 截图质量门（数量≥3+PNG 后缀+图床白名单——v0.0.2100
		// 缺口修复：开闸时零代码方案只覆盖投递未覆盖校验·用户预检实测
		// 抓出存量 JPEG 直投问题。DryRun 同拦 §59.409 附二）。
		if blocked, reason := ssdScreenshotGate(parseScreenshotsCol(meta.Screenshots)); blocked {
			return nil, "ineligible", reason, true
		}
		ssdTagInject(form, meta, tp)
	}

	// ⑥ 描述组装——纯本地资产消费（§59.159 白名单：替代 renderDescription
	// [queryPTGen 在线/rehostPoster 图床转存双违规]；零网络依赖）
	if strings.TrimSpace(meta.Title) == "" || strings.TrimSpace(meta.Description) == "" {
		return nil, "ineligible", "资产不完备：name/简介为空（先完成获取-审核）", true
	}
	form[cfg.FormFields[model.FieldDomainDescription]] = assembleDescription(meta, cfg)
	// §59.554 刀2: TNode 站方元数据自渲染（朱雀形态）——descr 域值重组为
	// note 三件套（纯文本声明+IMDb/豆瓣链接行·全角冒号格式），PT-Gen 简介
	// 不投（站方以 TMDb 渲染简介/封面）。判据与工厂路由同源（site.Framework
	// ——factory.Create 同字段·特化面≡适配器面永不漂移）。DescrQuoteOnly
	// （§59.541 劳改所·豆瓣自渲染）同族不同种：朱雀更彻底——链接行替代全部。
	if site.Framework == "tnode" {
		form[cfg.FormFields[model.FieldDomainDescription]] = tnodeNoteOf(meta)
	}
	// §59.541 附四: piggo {{ptgen}} 模板——已填豆瓣/IMDb 时站方要求简介含
	// {{ptgen}} 占位符（站方自营 PTGen 服务端渲染）；自制 PTGen 正文换占位符
	if cfg.Framework == "piggo" {
		form[cfg.FormFields[model.FieldDomainDescription]] = piggoDescrPtgen(form[cfg.FormFields[model.FieldDomainDescription]], meta)
		// §59.541 附八: screenshots[] 独立字段——piggo 专有截图 URL 输入行
		// （站方页面展示走独立字段·descr 内嵌可能不渲染）
		if shots := parseScreenshotsCol(meta.Screenshots); len(shots) > 0 {
			form["__piggo_screenshots"] = strings.Join(shots, "\n")
		}
	}
	// §59.841 附二: 可乐内容四段结构（声明[quote]→简介海报[img] 原位→
	// 正文[quote]→截图[img]×N——Web 05 步口径；assembleDescription 通用链
	// 简介裸投，站点特化覆写——piggoDescrPtgen 同位先例）
	if cfg.Framework == "cola" {
		form[cfg.FormFields[model.FieldDomainDescription]] = colaIntroQuote(form[cfg.FormFields[model.FieldDomainDescription]])
	}

	// DryRun 检查点：组装+渲染+预检之后、上传之前（§59.156——完整表单形态验证，
	// 预检未通过不阻断 dry_run：预检修正循环数据源）
	return &executeFormBuild{form: form, tp: tp, publishTitle: publishTitle, arbNotes: ArbNotesFromColumn(meta),
		jobs: jobs, tags: tags, tagArrayFields: tagArrayFields, applied: applied,
		gpwExtra: gpwExtra, gpwArtists: gpwArtists, gpwSubs: gpwSubs, colaPublish: colaPublish}, "", "", false
}

// dryRunCheckpoint §59.156/§59.515 刀2 E4（原 Execute :602-637 抽取）：
// DryRun 检查点——组装+渲染+预检之后、上传之前。
func (e *PublishExecutor) dryRunCheckpoint(ctx context.Context, in ExecuteInput, meta *model.TorrentMetadata, torrentData []byte,
	cfg *model.PublishFormConfig, form map[string]string, preAudit *PreAuditResult, localFindings []LocalAuditFinding,
	applied []string, arbNotes []string) *ExecuteResult {
	res := &ExecuteResult{Status: "dry_run_ok", Form: form, Tags: applied, PreAudit: preAudit, LocalAudit: localFindings,
		FormLabels: buildFormLabels(cfg, form),
		TagAssets:  parseTagsAssets(meta.Tags),
		TagsLabels: buildTagsLabels(cfg, applied)}
	// §59.515 刀2 E4：check 预查重结果透出（发布前核对闭环核心价值——
	// read scope 零副作用·网络失败降级为提示不阻断）
	if e.pipe.siteProvider != nil {
		if dryAdapter, daErr := e.pipe.siteProvider.GetAdapter(ctx, in.TargetSite); daErr == nil {
			if dryConfig, dcErr := e.pipe.siteProvider.GetSiteConfig(ctx, in.TargetSite); dcErr == nil {
				if checker, ok := dryAdapter.(hdareaPreChecker); ok {
					if pc, pcErr := checker.CheckBeforeUpload(ctx, dryConfig, torrentData); pcErr == nil && pc != nil {
						if !pc.CanUpload {
							if pc.IsBanned {
								res.Message = "⚠ 站方禁发此资源: " + pc.Reason
							} else {
								res.Message = "⚠ 站方已有同内容种 tid=" + pc.ExistingID + "（" + pc.ExistingName + "）可辅种"
							}
						} else if len(pc.ReplaceableDead) > 0 {
							res.Message = "将顶替断种 [" + strings.Join(pc.ReplaceableDead, ",") + "]（站方自动删旧上架）"
						}
					}
				}
			}
		}
	}
	if preAudit != nil && !preAudit.Passed {
		res.Message = "预检未通过（dry_run 不阻断）"
	}
	// §59.514 刀2: 仲裁记录透出（DryRun 人工核对通道——标题与实际
	// 文件一致性的修正明细）
	if len(arbNotes) > 0 {
		res.Message = strings.TrimSpace(res.Message + "\n.torrent 仲裁: " + strings.Join(arbNotes, "；"))
	}
	return res
}

// applyPTGenLinkFallback §59.642 件②：发布侧 PTGen 缓存兜底——§59.156
// executor 头注释设计句「元数据走 torrent_metadata 落库数据 + PTGen 缓存
// 兜底」的通用链接域兑现（此前仅野马/肉丝 region/genre 站点特化直读
// ——链接域发布侧列空即投空零兜底·844102 实证 ptgen_source_json
// 双链接在场+列双空+发布双投空）。
//
// 语义：列空 → 读 ptgen_source_json 结构化字段（内存态零写库——发布=
// 纯消费落库资产铁律对齐·回填写列属采集侧 fetch_postprocess 域）。
// 非空不覆盖——主源拓扑三要素（列胜）：①置信度（词条区人工确认值>
// ptgen 标题模糊匹配）②生命周期（列累积态>快照覆盖写）③可编辑性
// （列=Tab4 用户层>机器缓存层）。
//
// 消费覆盖：调用点在 buildExecuteForm 头部（setForm/pubReq 构造前）——
// 双通道（setForm(FieldDomainDoubanURL/FieldDomainIMDBURL) 域填充 +
// pubReq.DoubanLink/IMDbLink 直构造）+三入口（单颗/批量/自动 worker）
// 全收敛。防御纵深第三道：词条区提取〔主〕→采集回填〔次〕→本兜底〔三〕。
func applyPTGenLinkFallback(meta *model.TorrentMetadata) {
	if meta == nil {
		return
	}
	if meta.DoubanURL != "" && meta.IMDbURL != "" {
		return // 双列非空——零兜底
	}
	src, err := metadata.UnmarshalPTGenSource(meta.PTGenSourceJSON)
	if err != nil || src == nil {
		return // 无缓存/形态异常——维持现状
	}
	if meta.DoubanURL == "" && src.DoubanURL != "" {
		meta.DoubanURL = src.DoubanURL
	}
	if meta.IMDbURL == "" && src.IMDBURL != "" {
		meta.IMDbURL = src.IMDBURL
	}
}
