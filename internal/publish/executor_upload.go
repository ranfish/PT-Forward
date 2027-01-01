package publish

// §59.559 PR-C: Execute 上传/dedup/落库段抽取。
// 前置锚：execute_upload_anchor_test.go（fingerprintPiecesHash/dedupStatusSets）
// + executor_timeout_test.go（isUploadTimeoutErr）——拆分前后双绿。

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/ranfish/pt-forward/internal/model"
	"github.com/ranfish/pt-forward/internal/pusher"
	"go.uber.org/zap"
	"gorm.io/gorm"
)

// anonymousDisableTimeout §59.640 件③：autoDisableAnonymous 落库写超时
// （附录A Finalize 短超时命名常量惯例）。
const anonymousDisableTimeout = 10 * time.Second

// executeUploadContext 上传段输入（Execute 主函数产物汇聚）。
type executeUploadContext struct {
	in           ExecuteInput
	meta         *model.TorrentMetadata
	rv           *ResourceView
	cfg          *model.PublishFormConfig
	form         map[string]string
	fb           *executeFormBuild
	torrentData  []byte
	publishTitle string
}

// existingStatusSentinel §59.559 PR-C 备注定案（2026-11-23 收敛）：
// executeUploadAndDedup 的 failStatus 通道哨兵——站上已有同种且未定位
// 站内 ID 时返回·Execute 主函数识别后映射 existing 终态（信文案不信
// 页面 ID·recordResult 已在函数内落库）。与普通失败 status 语义不同：
// existing=终态非失败。范围局限同包两处（生产 executor_upload.go·
// 消费 executor.go）——后续若再动上传段可升级为显式 result struct
// 字段（当前命名常量形态=魔法字符串消除的最小收敛·零行为变更）。
const existingStatusSentinel = "__existing__"

// executeUploadAndDedup §59.559 PR-C: 上传段（原 Execute :331-566 抽取）——
// 审核门+pubReq 组装+ExtraFields 注入+adapter 获取+dedup 三路+上传+超时复查+已存在分流。
// 失败经 (failStatus, failMsg) 返回（主函数 failRec 落库）·成功返回 (resp, timeoutRecheckMsg)。
func (e *PublishExecutor) executeUploadAndDedup(ctx context.Context, uc *executeUploadContext) (*model.PublishResponse, string, string, string) {
	in, meta, rv, cfg, form, fb := uc.in, uc.meta, uc.rv, uc.cfg, uc.form, uc.fb

	// §59.273: 审核门
	if !meta.Reviewed {
		return nil, "", "unreviewed", "种子未审核（reviewed=false）——请先在种子配置页完成预览审核"
	}
	// §59.859 B'': 截图终检（收口单点）——改写 uc.meta.Screenshots 后四通道
	// （pubReq/表单截图域/desc 内嵌/cola）全吃净列。拦发=failed+错误信息
	// （cola 门 §59.841 附三同型先例·非可重试关键词→簇 terminal failed 人工介入）。
	if failMsg, blocked := e.finalCheckScreenshots(ctx, uc); blocked {
		return nil, "", "failed", failMsg
	}
	if cfg.Anonymous {
		in.Anonymous = true
	}
	pubReq := &model.PublishRequest{
		TorrentData:    uc.torrentData,
		FormFields:     form,
		ExtraArtists:   fb.gpwArtists,
		SubtitleLangs:  fb.gpwSubs,
		Title:          uc.publishTitle,
		Subtitle:       meta.Subtitle,
		Description:    form[cfg.FormFields[model.FieldDomainDescription]],
		MediaInfo:      meta.MediaInfo,
		BDInfo:         meta.BDInfo,
		Screenshots:    parseScreenshotsCol(meta.Screenshots),
		IMDbLink:       meta.IMDbURL,
		DoubanLink:     meta.DoubanURL,
		BangumiLink:    meta.BangumiURL, // §59.806: 馒头 bangumi 字段直构造通道（imdb/douban 同构）
		Anonymous:      in.Anonymous,
		SourceSite:     meta.SiteName,
		SourceInfoHash: in.InfoHash,
		TargetSite:     in.TargetSite,
		ClientUID:      rv.ClientUID,
	}
	pubReq.TagArrayFields = fb.tagArrayFields
	// §59.451: 馒头 labels 位掩码
	if in.TargetSite == "馒头" {
		if bits := mteamLabelsBits(fb.tags); bits > 0 {
			if pubReq.ExtraFields == nil {
				pubReq.ExtraFields = map[string]string{}
			}
			pubReq.ExtraFields["labels"] = strconv.Itoa(bits)
		}
	}
	// §59.462 刀⑤: 海豹 ExtraFields 注入+gpw_image Rehost
	// §59.706: 海豹 rehost 跳过——部署版 image 白名单只认站方数据源域
	// 〔fill Poster〔Amazon〕/kshare〕，pixhost rehost 产物会被站方拒
	// 〔「Image host is not allowed」——白名单实测矩阵〕。fill Poster
	// 直接投递〔站方服务端自动转存 kshare——123138 实证〕；PTGen 海报
	// 直链由 adapter fill 兜底逻辑处理〔fill 失败时 gpw_image 保 PTGen
	// 原值——站方拒时错误文案可见〕。desc 截图〔pixhost〕不受影响
	// 〔站方不校验 desc 图域——tid=123137 站内实证〕。
	if in.TargetSite == "海豹" && len(fb.gpwExtra) > 0 {
		if pubReq.ExtraFields == nil {
			pubReq.ExtraFields = map[string]string{}
		}
		for k, v := range fb.gpwExtra {
			pubReq.ExtraFields[k] = v
		}
	}
	// §59.458: 肉丝 ExtraFields 搬运
	if in.TargetSite == "肉丝" {
		if pubReq.ExtraFields == nil {
			pubReq.ExtraFields = map[string]string{}
		}
		for _, k := range []string{"rs_genre", "rs_region", "rs_poster"} {
			if v := form[k]; v != "" {
				pubReq.ExtraFields[k] = v
			}
		}
	}
	// §59.459: 野马 ExtraFields 搬运
	if in.TargetSite == "野马" {
		if pubReq.ExtraFields == nil {
			pubReq.ExtraFields = map[string]string{}
		}
		for _, k := range []string{"yema_regions", "yema_translated", "yema_poster"} {
			if v := form[k]; v != "" {
				pubReq.ExtraFields[k] = v
			}
		}
	}
	// §59.841: 可乐 cola_publish 桥接搬运（ColaAdapter.UploadTorrent 三步
	// 消费——cfg.Framework 门控与 buildExecuteForm 注入同源，防站名漂移）
	if cfg.Framework == "cola" && fb.colaPublish != "" {
		if pubReq.ExtraFields == nil {
			pubReq.ExtraFields = map[string]string{}
		}
		pubReq.ExtraFields["cola_publish"] = fb.colaPublish
	}

	adapter, aErr := e.pipe.siteProvider.GetAdapter(ctx, in.TargetSite)
	if aErr != nil {
		return nil, "", "failed", fmt.Sprintf("获取站点适配器失败: %v", aErr)
	}
	siteConfig, scErr := e.pipe.siteProvider.GetSiteConfig(ctx, in.TargetSite)
	if scErr != nil {
		return nil, "", "failed", fmt.Sprintf("获取站点配置失败: %v", scErr)
	}

	// dedup 双路（§59.166 本地记忆优先）
	piecesHash := fingerprintPiecesHash(uc.torrentData)
	if piecesHash != "" {
		var rec model.PublishResultRecord
		if err := e.db.WithContext(ctx).
			Where("target_site = ? AND pieces_hash = ? AND status IN ?", in.TargetSite, piecesHash,
				model.PublishSkipStatuses).
			Order("id DESC").First(&rec).Error; err == nil {
			tidShown := rec.TorrentID
			if tidShown == "" {
				if _, mHash, mTID := e.pipe.dedupByPiecesHashFull(ctx, adapter, siteConfig, uc.torrentData); mTID > 0 {
					_ = mHash
					tidShown = fmt.Sprintf("%d", mTID)
				}
			}
			msg := "本地记忆命中（站上已有同内容种）: " + piecesHash
			e.recordResult(ctx, in, meta, rv, "duplicate", msg, tidShown, detailURLOf(siteConfig, tidShown), piecesHash)
			return nil, "", "duplicate", msg
		}
	}
	// ② 站方 pieces-hash API
	if dup, dupMsg, mTID := e.pipe.dedupByPiecesHashFull(ctx, adapter, siteConfig, uc.torrentData); dup {
		msg := "目标站已存在同内容种子: " + dupMsg
		tidShown := ""
		if mTID > 0 {
			tidShown = fmt.Sprintf("%d", mTID)
		}
		e.recordResult(ctx, in, meta, rv, "duplicate", msg, tidShown, detailURLOf(siteConfig, tidShown), piecesHash)
		return nil, "", "duplicate", msg
	}
	// ③ 站方 check 预查重（§59.515 刀2 D1）
	if checker, ok := adapter.(hdareaPreChecker); ok {
		pc, pcErr := checker.CheckBeforeUpload(ctx, siteConfig, uc.torrentData)
		if pcErr != nil {
			e.logger.Warn("check 预查重失败（放行·409 兜底）", zap.String("site", in.TargetSite), zap.Error(pcErr))
		} else if pc != nil && !pc.CanUpload {
			if pc.IsBanned {
				msg := "站方禁发此资源: " + pc.Reason
				e.recordResult(ctx, in, meta, rv, "failed", msg, "", "", piecesHash)
				return nil, "", "failed", msg
			}
			msg := "站方 check 拦截: " + pc.Reason
			if pc.ExistingName != "" {
				msg += "（" + pc.ExistingName + "）"
			}
			e.recordResult(ctx, in, meta, rv, "duplicate", msg, pc.ExistingID, detailURLOf(siteConfig, pc.ExistingID), piecesHash)
			return nil, "", "duplicate", msg
		} else if pc != nil && len(pc.ReplaceableDead) > 0 {
			e.logger.Info("check 顶替断种（站方将自动删旧上架）",
				zap.String("site", in.TargetSite),
				zap.Strings("dead_tids", pc.ReplaceableDead))
		}
	}

	resp, upErr := adapter.UploadTorrent(ctx, siteConfig, pubReq)
	timeoutRecheckMsg := ""
	anonDegradeMsg := "" // §59.640 件③ B：匿名降级成功附注（走 msg 通道·对齐 timeoutRecheckMsg 模式——不早退·resp 正常落穿推种链）
	if upErr != nil {
		// §59.704 刀B（F2）：海豹查格式去重命中（adapter 前置拦截·
		// AppError 15002）→ duplicate 终态——与本地记忆/pieces-hash/
		// check 三处既有去重同族（List+Skip 双含出清口径：该站该
		// 资源同格式同版本已存在·换种重发无意义）。tid 空（查格式
		// API 响应无种子级 ID——组 ID 不可冒充 torrentid 链接）。
		var gpwDup *model.AppError
		if errors.As(upErr, &gpwDup) && gpwDup.Code == 15002 {
			msg := "站方 check 拦截: " + gpwDup.Message
			e.recordResult(ctx, in, meta, rv, "duplicate", msg, "", "", piecesHash)
			return nil, "", "duplicate", msg
		}
		if isUploadTimeoutErr(upErr) {
			recheckCtx, recheckCancel := context.WithTimeout(context.WithoutCancel(ctx), 60*1e9)
			dup, dupMsg, mTID := e.pipe.dedupByPiecesHashFull(recheckCtx, adapter, siteConfig, uc.torrentData)
			recheckCancel()
			if dup && mTID > 0 {
				tidShown := fmt.Sprintf("%d", mTID)
				if e.logger != nil {
					e.logger.Info("upload timeout but site recheck hit (treat as existing)",
						zap.String("site", in.TargetSite),
						zap.String("tid", tidShown),
						zap.Error(upErr))
				}
				timeoutRecheckMsg = "上传超时但站方复查确认已发布（tid=" + tidShown + "）: " + dupMsg
				resp = &model.PublishResponse{
					Success:    true,
					IsExisting: true,
					TorrentID:  tidShown,
					DetailURL:  detailURLOf(siteConfig, tidShown),
				}
				upErr = nil
			}
		}
		if upErr != nil {
			if isUploadTimeoutErr(upErr) {
				// §59.769〔V-2002-02 整改〕: 超时也计入熔断——超时是站方挂起
				// 主形态（243 实测 55/55 含超时——挂站反复超时 30s poll 轰炸
				// 恰是熔断目标场景）。原早退绕过 recordCircuitFailure 与
				// site_circuit.go「超时纳入」声明矛盾（审计探针实证）。
				e.recordCircuitFailure(in.TargetSite)
				return nil, "", "failed", fmt.Sprintf("上传超时且站方复查不可用（%v）——超时已计入站点熔断连败，请先上站核验是否已发布再决定重试", upErr)
			}
			// §59.640 件③ B：匿名被拒降级——错误文案含匿名关键词 +
			// pubReq.Anonymous=true（false 时未发 uplver·不可能因匿名被拒）
			// → 重发不带 uplver → 成功 → 自动关本站匿名开关（同批剩余颗
			// 经查 DB 开关天然承接·零内存状态）。降级成功不早退——resp
			// 正常落穿（推种/记录链不变）·附注走 msg 通道。
			anonRetried := false
			if pubReq.Anonymous && isAnonymousRejected(upErr.Error()) {
				if e.logger != nil {
					e.logger.Info("anonymous rejected, retrying without uplver",
						zap.String("site", in.TargetSite), zap.Error(upErr))
				}
				pubReq.Anonymous = false
				anonRetried = true
				resp, upErr = adapter.UploadTorrent(ctx, siteConfig, pubReq)
				if upErr == nil && resp != nil && resp.Success {
					// 降级成功——自动关开关（写点说明：§59.318 set-anonymous
					// 端点是用户显式操作唯一写点·本写点=运行时发现的客观事实
					// 〔该站当前不支持匿名〕持久化——类比 failMatch 自动状态
					// 回写的语义归属）。
					e.autoDisableAnonymous(ctx, in.TargetSite)
					anonDegradeMsg = "该站等级暂不支持匿名，已自动实名发布并关闭本站匿名开关（等级恢复后可到站点配置重新开启）"
				}
			}
			if upErr != nil {
				// §59.768: 站方类失败计数〔站方类唯一汇聚点——243 实测
				// 55/55 形态：http2 close/Post 失败/超时/404〕
				e.recordCircuitFailure(in.TargetSite)
				if anonRetried {
					return nil, "", "failed", fmt.Sprintf("上传失败: %v（已尝试去除匿名重发仍失败=非匿名原因·未关开关）", upErr)
				}
				return nil, "", "failed", fmt.Sprintf("上传失败: %v", upErr)
			}
			if resp == nil {
				e.recordCircuitFailure(in.TargetSite)
				return nil, "", "failed", "上传失败: 空响应"
			}
		}
	}
	if !resp.Success {
		if resp.ErrorMessage != "" {
			return nil, "", "failed", resp.ErrorMessage
		}
		return nil, "", "failed", "上传未成功: " + resp.DetailURL
	}

	// §59.159: 已存在分流
	if resp.IsExisting {
		if resp.ExistingID == "" && resp.TorrentID == "" {
			msg2 := "站上已有同种（未定位站内 ID，未推种——辅种业务范畴）"
			e.recordResult(ctx, in, meta, rv, "existing", msg2, "", "")
			return &model.PublishResponse{DetailURL: resp.DetailURL}, "", existingStatusSentinel, msg2
		}
		if resp.ExistingID != "" && resp.TorrentID == "" {
			resp.TorrentID = resp.ExistingID
		}
	}
	return resp, timeoutRecheckMsg + anonDegradeMsg, "", ""
}

// finalizeExecuteResult §59.559 PR-C: 落库返回段（原 Execute :567-631 抽取）——
// 已存在分流状态+⑨ 加种+⑩ 落库。
func (e *PublishExecutor) finalizeExecuteResult(ctx context.Context, uc *executeUploadContext,
	resp *model.PublishResponse, uploadedStatus, timeoutRecheckMsg string, preAudit *PreAuditResult,
	localFindings []LocalAuditFinding) *ExecuteResult {
	in, meta, rv := uc.in, uc.meta, uc.rv

	// §59.768: 上传成功即熔断清零〔半开恢复确认——只有熔断→健康转换
	// 时发 site_resumed 通知〕
	e.recordCircuitSuccess(in.TargetSite)

	result := &ExecuteResult{
		Status:           uploadedStatus,
		Upload:           resp,
		TargetTorrentURL: resp.DetailURL,
	}
	if timeoutRecheckMsg != "" {
		result.Message = timeoutRecheckMsg
	}
	if e.pipe.pusher != nil {
		pushReq := &pusher.PushRequest{
			ClientUID:   rv.ClientUID,
			SiteName:    in.TargetSite,
			TorrentID:   resp.TorrentID,
			InfoHash:    in.InfoHash,
			Title:       meta.Title,
			SavePath:    rv.SavePath,
			TorrentData: resp.TorrentData,
			// §59.728: 发布推种分类/标签（qB Category+Tags/TR 合并 labels）
			Category: in.PushCategory,
			Tags:     pushTagsJoined(in.PushTags),
		}
		if pr := e.pipe.pusher.Push(ctx, pushReq); pr != nil {
			mergeMsg := func(m string) string {
				if timeoutRecheckMsg != "" {
					return timeoutRecheckMsg + "；" + m
				}
				return m
			}
			switch {
			case pr.Success:
				if uploadedStatus == "uploaded_existing" {
					result.Status = "pushed_existing"
				} else {
					result.Status = "pushed"
				}
				// §59.814: 实际推入下载器的 info_hash（scope=managed 判据消费）
				result.PushedInfoHash = pr.InfoHash
			case pr.AlreadyExist:
				result.Status = "pushed_existing"
				result.Message = mergeMsg("下载器已有该种子（已做种）")
				// §59.814: 下载器已有该种——pr.InfoHash 即下载器内 hash
				result.PushedInfoHash = pr.InfoHash
			default:
				if pr.Error != nil {
					result.Message = mergeMsg("加种失败: " + pr.Error.Error())
				}
			}
		}
	}

	seeded := result.Status == "pushed" || result.Status == "pushed_existing"
	if len(localFindings) > 0 {
		result.Message = strings.TrimSpace(strings.TrimSuffix(result.Message, "；") +
			"；" + FormatLocalAudit(localFindings))
	}
	e.recordResultFullWithLogs(ctx, in, meta, rv, result.Status,
		joinNotes(paNoteOf(preAudit), result.Message),
		resp.TorrentID, result.TargetTorrentURL, seeded, fingerprintPiecesHash(uc.torrentData),
		SerializeLocalAudit(localFindings), result.PushedInfoHash)
	return result
}

// isAnonymousRejected §59.640 件③ B：错误文案含匿名关键词判定（宽匹配
// ——误判安全：只在降级成功后才关开关·仍失败不关）。关键词：匿名/
// anonymous/uplver/权限/等级（站方措辞不一·宽兜底）。
func isAnonymousRejected(errMsg string) bool {
	lower := strings.ToLower(errMsg)
	for _, kw := range []string{"匿名", "anonymous", "uplver", "权限", "等级"} {
		if strings.Contains(lower, strings.ToLower(kw)) {
			return true
		}
	}
	return false
}

// autoDisableAnonymous §59.640 件③ B：自动关本站匿名开关（DB 直写——
// 写点说明：§59.318 set-anonymous 端点是用户显式操作的唯一写点·本写点
// = 运行时发现的客观事实（该站当前不支持匿名）持久化——类比 failMatch
// 自动状态回写的语义归属。同批剩余颗通过查 DB 开关天然承接（匿名已
// false → 不发 uplver → 零撞墙）。
// 列语义：ident 对齐 GetByDomain（domain OR name 双列——auto worker 传
// name/手动链传 domain 均命中——§59.251 错列查询同族防线）。
// ctx：附录A Finalize 模式（Background+10s 短超时——§59.639 同族防线：
// 上传成功后请求 ctx 可能已取消·开关写失败=同批后续颗继续撞墙）。
func (e *PublishExecutor) autoDisableAnonymous(_ context.Context, siteIdent string) {
	if e.db == nil {
		return
	}
	bgCtx, cancel := context.WithTimeout(context.Background(), anonymousDisableTimeout)
	defer cancel()
	// 先读现值（幂等——已 false 不重复写）
	var site model.Site
	if err := e.db.WithContext(bgCtx).
		Where("domain = ? OR name = ?", siteIdent, siteIdent).
		First(&site).Error; err != nil {
		if e.logger != nil {
			e.logger.Warn("auto disable anonymous: site not found", zap.String("site", siteIdent))
		}
		return
	}
	cfg := model.ParseFormConfig(site.PublishFormConfig)
	if cfg == nil || !cfg.Anonymous {
		return // 已关——幂等
	}
	if err := e.db.WithContext(bgCtx).Model(&model.Site{}).
		Where("id = ?", site.ID).
		Update("publish_form_config",
			gorm.Expr("json_set(?, '$.anonymous', json('false'))", site.PublishFormConfig)).Error; err != nil {
		if e.logger != nil {
			e.logger.Warn("auto disable anonymous: update failed", zap.String("site", siteIdent), zap.Error(err))
		}
		return
	}
	if e.logger != nil {
		e.logger.Info("auto disabled anonymous for site (level requirement changed)",
			zap.String("site", siteIdent))
	}
}
