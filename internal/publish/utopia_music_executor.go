package publish

import (
	"context"
	"fmt"
	"strings"
	"time"

	"go.uber.org/zap"

	"github.com/ranfish/pt-forward/internal/model"
	"github.com/ranfish/pt-forward/internal/pusher"
)

// §59.485 刀2: 音乐种发布分支（乌托邦第一站）。
//
// 分流自 Execute（音乐种提前分流·影视链零触碰——见 executor.go 分流点
// 注释）。翻译层=utopia_music.go 纯函数；上传/结果段内联自主链
// （dedup 双路/§59.470 超时复查/§59.159 existing 分流/加种/落库）。
//
// ⚠️ 主链同步债：主链上传段行为变更时需同步本函数（稳定后收敛公共函数）。
func (e *PublishExecutor) executeMusicPublish(ctx context.Context, in ExecuteInput,
	meta *model.TorrentMetadata, rv *ResourceView, cfg *model.PublishFormConfig,
	torrentData []byte, mm *model.MusicMeta) *ExecuteResult {

	fail := func(status, msg string) *ExecuteResult {
		return &ExecuteResult{Status: status, Message: msg}
	}
	failRec := func(status, msg string) *ExecuteResult {
		if !in.DryRun {
			e.recordResultFull(ctx, in, meta, rv, status, msg, "", "", false)
		}
		return fail(status, msg)
	}

	// ① R7 音乐版（决策点⑤：最小预检集——R7 禁转拦+reviewed 门）
	if blocked, reason := utopiaMusicR7Blocked(meta, mm); blocked {
		return failRec("ineligible", reason)
	}

	// ② 翻译层组装（utopia_music.go 纯函数）
	groupName := utopiaMusicGroupName(meta, mm)
	name := utopiaMusicName(meta, mm, groupName)
	if strings.TrimSpace(name) == "" {
		return failRec("failed", "音乐标题组装失败（artist/album 全空）——检查获取数据")
	}
	subtitle := utopiaMusicSubtitle(mm)
	descr := utopiaMusicDescr(meta, mm)

	form := utopiaMusicFormValues(meta, mm, torrentData)
	form["name"] = name
	if subtitle != "" {
		form["small_descr"] = subtitle
	}
	form["descr"] = descr

	// tags[4][] + logtexts[]（TagArrayFields 同名重复通道 §59.156）
	var tagArray []model.TagKV
	for _, v := range utopiaMusicTags(meta, mm, groupName) {
		tagArray = append(tagArray, model.TagKV{Key: "tags[4][]", Value: v})
	}
	for _, seg := range utopiaMusicLogTexts(mm) {
		tagArray = append(tagArray, model.TagKV{Key: "logtexts[]", Value: seg})
	}

	// ③ 必选域 fail-fast（audiocodec——映射不出不发出去·§59.289 同语义）
	if form["audiocodec_sel[4]"] == "" {
		return failRec("failed", fmt.Sprintf(
			"音频编码映射缺失：format=%q 不在乌托邦值集——检查获取数据 format 字段", mm.Format))
	}

	// ③b log 硬拦门（§59.492 刀2：乌托邦站规——种内无 .log 硬拦·
	// 朱孝天案实测拦截文案。fail-close：解析失败同拦（torrentData
	// 是下载器导出真种·解析失败≈数据异常·防误发）。DryRun 同拦
	// （预检可见——无 log 素材 DryRun 即红·不烧上传）。
	if logs, lErr := utopiaMusicLogCount(torrentData); lErr != nil {
		return failRec("ineligible", fmt.Sprintf(
			"种子文件解析失败（log 预检 fail-close）: %v", lErr))
	} else if logs == 0 {
		return failRec("ineligible",
			"乌托邦站规：种子包内未找到抓轨 LOG 文件（.log 数=0）——"+
				"源种无 log 无法发布该站（朱孝天案实证站方硬拦）")
	}

	// ④ DryRun 检查点（组装后·上传前——完整表单形态验证）
	// §59.492 刀3：L1 表单全览+L2 值集校验（miss→Message 可见）+
	// L3 站规预检（log 门在前·DryRun 同拦）。L4 站方解析挂账
	// （真实上传站方内嵌 parse_torrent 自动跑——增量仅剩回显·按需生长）。
	if in.DryRun {
		dryForm := map[string]string{}
		for k, v := range form {
			dryForm[k] = v
		}
		for _, kv := range tagArray {
			dryForm["["+kv.Key+"]"+fmt.Sprint(len(dryForm))] = kv.Value
		}
		msg := "表单 " + fmt.Sprint(len(form)) + " 域"
		if logs, lErr := utopiaMusicLogCount(torrentData); lErr == nil {
			msg += fmt.Sprintf(" · 种内 .log=%d", logs)
		}
		if w := utopiaMusicValueSetAudit(form, tagArray); len(w) > 0 {
			msg += " · ⚠ 值集校验 " + fmt.Sprint(len(w)) + " 项miss: " + strings.Join(w, "；")
		} else {
			msg += " · 值集校验 ✓（编码/媒介/组/标签全在白名单）"
		}
		return &ExecuteResult{
			Status:  "dry_run_ok",
			Message: msg,
			Form:    dryForm,
			Tags:    utopiaMusicTags(meta, mm, groupName),
		}
	}

	// ⑤ 审核门（§59.273 同款收口——音乐种 reviewed 必须 true·§59.484
	// 强制审核过审的种同样满足）
	if !meta.Reviewed {
		return failRec("unreviewed", "种子未审核（reviewed=false）——请先在种子详情页完成审核")
	}

	// ⑥ pubReq 构造
	if cfg.Anonymous {
		in.Anonymous = true
	}
	pubReq := &model.PublishRequest{
		TorrentData:    torrentData,
		FormFields:     form,
		TagArrayFields: tagArray,
		Title:          name,
		Subtitle:       subtitle,
		Description:    descr,
		Anonymous:      in.Anonymous,
		SourceSite:     meta.SiteName,
		SourceInfoHash: in.InfoHash,
		TargetSite:     in.TargetSite,
		ClientUID:      rv.ClientUID,
	}

	// ⑦ 上传+结果段（内联自主链——dedup 双路/上传/超时复查/existing/
	// 加种/落库。⚠️ 主链同步债见文件头注释）
	adapter, aErr := e.pipe.siteProvider.GetAdapter(ctx, in.TargetSite)
	if aErr != nil {
		return failRec("failed", fmt.Sprintf("获取站点适配器失败: %v", aErr))
	}
	siteConfig, scErr := e.pipe.siteProvider.GetSiteConfig(ctx, in.TargetSite)
	if scErr != nil {
		return failRec("failed", fmt.Sprintf("获取站点配置失败: %v", scErr))
	}

	piecesHash := fingerprintPiecesHash(torrentData)
	if piecesHash != "" {
		var rec model.PublishResultRecord
		if err := e.db.WithContext(ctx).
			Where("target_site = ? AND pieces_hash = ? AND status IN ?", in.TargetSite, piecesHash,
				model.PublishSkipStatuses).
			Order("id DESC").First(&rec).Error; err == nil {
			msg := "本地记忆命中（站上已有同内容种）: " + piecesHash
			e.recordResult(ctx, in, meta, rv, "duplicate", msg, rec.TorrentID, detailURLOf(siteConfig, rec.TorrentID), piecesHash)
			return fail("duplicate", msg)
		}
	}
	if dup, dupMsg, mTID := e.pipe.dedupByPiecesHashFull(ctx, adapter, siteConfig, torrentData); dup {
		msg := "目标站已存在同内容种子: " + dupMsg
		tidShown := ""
		if mTID > 0 {
			tidShown = fmt.Sprintf("%d", mTID)
		}
		e.recordResult(ctx, in, meta, rv, "duplicate", msg, tidShown, detailURLOf(siteConfig, tidShown), piecesHash)
		return fail("duplicate", msg)
	}

	resp, upErr := adapter.UploadTorrent(ctx, siteConfig, pubReq)
	timeoutRecheckMsg := ""
	if upErr != nil {
		// §59.776〔V-2005-01 整改〕: 超时先复查（pieces-hash）——命中转
		// 成功〔IsExisting·上传成功语义即清零〕；复查不可用才计数失败
		// 〔对齐主链 §59.769——超时是站方挂起主形态，计入熔断连败〕。
		if isUploadTimeoutErr(upErr) {
			recheckCtx, recheckCancel := context.WithTimeout(context.WithoutCancel(ctx), 60*time.Second)
			dup, dupMsg, mTID := e.pipe.dedupByPiecesHashFull(recheckCtx, adapter, siteConfig, torrentData)
			recheckCancel()
			if dup && mTID > 0 {
				tidShown := fmt.Sprintf("%d", mTID)
				if e.logger != nil {
					e.logger.Info("music upload timeout but site recheck hit",
						zap.String("site", in.TargetSite), zap.String("tid", tidShown), zap.Error(upErr))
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
				// §59.776: 超时计入熔断连败〔对齐 executor_upload:233〕
				e.recordCircuitFailure(in.TargetSite)
				return failRec("failed", fmt.Sprintf("上传超时且站方复查不可用（%v）——超时已计入站点熔断连败，请先上站核验是否已发布再决定重试", upErr))
			}
			// §59.776: 站方类失败唯一汇聚点〔对齐 executor_upload:261〕
			e.recordCircuitFailure(in.TargetSite)
			return failRec("failed", fmt.Sprintf("上传失败: %v", upErr))
		}
	}
	if !resp.Success {
		if resp.ErrorMessage != "" {
			return failRec("failed", resp.ErrorMessage)
		}
		return failRec("failed", "上传未成功: "+resp.DetailURL)
	}
	// §59.776: 上传成功即熔断清零〔对齐 finalize:304——含超时复查确认
	// IsExisting 形态；站方业务失败不计〔非连通性·对齐主链〕〕
	e.recordCircuitSuccess(in.TargetSite)

	// §59.159 同款：已存在分流
	uploadedStatus := "uploaded"
	if resp.IsExisting {
		if resp.ExistingID == "" && resp.TorrentID == "" {
			msg2 := "站上已有同种（未定位站内 ID，未推种——辅种业务范畴）"
			e.recordResult(ctx, in, meta, rv, "existing", msg2, "", "")
			return &ExecuteResult{Status: "existing", Message: msg2, TargetTorrentURL: resp.DetailURL}
		}
		uploadedStatus = "uploaded_existing"
		if resp.ExistingID != "" && resp.TorrentID == "" {
			resp.TorrentID = resp.ExistingID
		}
	}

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
			ClientUID: rv.ClientUID,
			SiteName:  in.TargetSite,
			TorrentID: resp.TorrentID,
			InfoHash:  in.InfoHash,
			Title:     meta.Title,
			SavePath:  rv.SavePath,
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
				result.PushedInfoHash = pr.InfoHash // §59.814
			case pr.AlreadyExist:
				result.Status = "pushed_existing"
				result.Message = mergeMsg("下载器已有该种子（已做种）")
				result.PushedInfoHash = pr.InfoHash // §59.814
			default:
				if pr.Error != nil {
					result.Message = mergeMsg("加种失败: " + pr.Error.Error())
				}
			}
		}
	}

	seeded := result.Status == "pushed" || result.Status == "pushed_existing"
	e.recordResultFullWithLogs(ctx, in, meta, rv, result.Status,
		result.Message, resp.TorrentID, result.TargetTorrentURL, seeded, piecesHash, "", result.PushedInfoHash)
	return result
}
