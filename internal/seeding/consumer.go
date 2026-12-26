package seeding

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"time"

	"github.com/ranfish/pt-forward/internal/model"
	"github.com/ranfish/pt-forward/internal/pusher"
	"go.uber.org/zap"
	"gorm.io/gorm/clause"
)

type pendingCandidate struct {
	Event     *pusher.PushedEvent
	Score     float64
	CreatedAt time.Time
}

func (e *Engine) SetPusher(p *pusher.Pusher) {
	e.pusher = p
}

// LoadActiveClientConfig 按 clientUID 加载启用的客户端配置。
// 合并后统一查 seeding_client_configs（含 Role=download 的原 download_client_configs 数据）。
func (e *Engine) LoadActiveClientConfig(ctx context.Context, clientUID uint) (model.SeedingClientConfig, bool) {
	var cfg model.SeedingClientConfig
	if err := e.db.WithContext(ctx).Where("client_uid = ? AND enabled = ?", clientUID, true).First(&cfg).Error; err == nil {
		if cfg.Role == "" {
			cfg.Role = "seeding"
		}
		return cfg, true
	}
	return model.SeedingClientConfig{}, false
}

func (e *Engine) OnPushed(ctx context.Context, event *pusher.PushedEvent) {
	if event == nil {
		return
	}

	// 统一查 seeding_client_configs（合并后含 Role=download 的配置）。
	// §59.256 b：准入拒绝不再静默——Warn 日志（243/243 排查实证：漏建下载/刷流
	// 配置时零痕迹，error 级日志下完全不可见，用户无从得知为何不推）。
	if _, ok := e.LoadActiveClientConfig(ctx, event.ClientUID); !ok {
		e.logger.Warn("event dropped: downloader has no active download/seeding config",
			zap.Uint("client_uid", event.ClientUID),
			zap.String("site", event.SiteName),
			zap.String("torrent_id", event.TorrentID),
			zap.String("hint", "到下载管理/刷流管理为该下载器创建并启用配置"),
		)
		return
	}

	select {
	case e.pendingEvents <- event:
	default:
		e.logger.Warn("pending events channel full, dropping event",
			zap.Uint("client_uid", event.ClientUID),
			zap.String("info_hash", event.InfoHash))
	}
}

func (e *Engine) consumeLoop(ctx context.Context) {
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()

	batch := make([]*pusher.PushedEvent, 0, 100)

	for {
		select {
		case <-ctx.Done():
			if len(batch) > 0 {
				e.scoreAndPush(ctx, batch)
			}
			return
		case event := <-e.pendingEvents:
			batch = append(batch, event)
		case <-ticker.C:
			if len(batch) > 0 {
				e.scoreAndPush(ctx, batch)
				batch = batch[:0]
			}
		}
	}
}

func (e *Engine) scoreAndPush(ctx context.Context, events []*pusher.PushedEvent) {
	type groupKey struct {
		clientUID      uint
		subscriptionID string
	}
	groups := make(map[groupKey][]*pendingCandidate)
	for _, ev := range events {
		key := groupKey{clientUID: ev.ClientUID, subscriptionID: ev.SubscriptionID}
		groups[key] = append(groups[key], &pendingCandidate{
			Event:     ev,
			CreatedAt: ev.PushedAt,
		})
	}

	for key, candidates := range groups {
		e.scoreAndPushForClient(ctx, key.clientUID, key.subscriptionID, candidates)
	}
}

func (e *Engine) scoreAndPushForClient(ctx context.Context, clientUID uint, subscriptionID string, candidates []*pendingCandidate) {
	// §59.721: role 分流——前移到函数开头〔四门+评分统一按 role 判定〕
	// role=seeding → 走刷流域全门〔准入/时间窗/max_active/磁盘〕
	// role≠seeding〔如 download〕→ 跳全门〔RSS 普通下载不属刷流域管理〕
	var roleClient model.ClientConfig
	isSeedingRole := true
	if err := e.db.WithContext(ctx).Where("id = ?", clientUID).First(&roleClient).Error; err == nil {
		isSeedingRole = roleClient.Role == "seeding"
	}

	remaining := len(candidates) // role≠seeding 默认全部可推

	if isSeedingRole {
		clientCfg, ok := e.LoadActiveClientConfig(ctx, clientUID)
		if !ok {
			return
		}

		if !IsWithinActiveWindow(clientCfg.ActiveTimeWindows) {
			e.logger.Debug("scoreAndPush: outside active time windows",
				zap.Uint("client_uid", clientUID))
			return
		}

		activeCount := e.GetActiveCount(clientUID)
		maxActive := 100
		if clientCfg.MaxActiveSeeding != 0 {
			maxActive = clientCfg.MaxActiveSeeding
		}
		if maxActive < 0 {
			maxActive = 999999
		}
		remaining = maxActive - activeCount
		if remaining <= 0 {
			e.logger.Info("scoreAndPush: max active reached, skipping",
				zap.Uint("client_uid", clientUID),
				zap.Int("active", activeCount),
				zap.Int("max", maxActive))
			return
		}

		if clientCfg.DiskProtectEnabled && e.clientProvider != nil {
			dlClient, err := e.clientProvider.Get(clientUID)
			if err == nil && dlClient != nil {
				freeSpace, _ := dlClient.GetFreeSpace(ctx)
				totalSpace := int64(0)
				if md, mdErr := dlClient.GetMainData(ctx); mdErr == nil && md != nil {
					totalSpace = md.TotalDiskSpace
				}
				minBytes := calcDiskMinBytes(&clientCfg, totalSpace)
				if minBytes > 0 && freeSpace >= 0 && freeSpace < minBytes {
					e.logger.Warn("scoreAndPush: disk space insufficient, pausing push",
						zap.Uint("client_uid", clientUID),
						zap.Int64("free_space", freeSpace),
						zap.Int64("min_bytes", minBytes),
						zap.Float64("min_gb", clientCfg.MinDiskSpaceGB))
					// §59.174: 拦截 ≠ 终态——候选标 blocked（可重试态），
					// 空间恢复后 rss 引擎 retryBlocked 通道自动重推。
					marked := int64(0)
					for _, c := range candidates {
						if c.Event == nil || c.Event.SubscriptionID == "" {
							continue
						}
						res := e.db.WithContext(ctx).Model(&model.RSSTorrentSeen{}).
							Where("subscription_id = ? AND site_name = ? AND torrent_id = ? AND status = ?",
								c.Event.SubscriptionID, c.Event.SiteName, c.Event.TorrentID, "seen").
							Update("status", "blocked")
						if res.Error == nil {
							marked += res.RowsAffected
						}
					}
					e.logger.Info("scoreAndPush: disk blocked candidates marked",
						zap.Uint("client_uid", clientUID),
						zap.Int("candidates", len(candidates)),
						zap.Int64("marked", marked))
					return
				}
			}
		}
	}

	// §59.721: role 判断已前移到函数开头〔门段+评分统一判定〕
	// §55.14 阶段3 的旧 role 查询段已移除
	scoringCfg := model.SeedingScoringConfig{Enabled: false}
	if isSeedingRole {
		scoringCfg = e.loadScoringConfig(ctx, subscriptionID)
		siteWeights := e.parseSiteWeights(scoringCfg.SiteWeightsJSON)
		e.scoreCandidatesFull(ctx, candidates, scoringCfg, siteWeights)
	} else {
		// role≠seeding：不评分，Score=1.0 顺序推送（普通下载不挑种子）
		for _, c := range candidates {
			c.Score = 1.0
		}
	}

	sort.Slice(candidates, func(i, j int) bool {
		return candidates[i].Score > candidates[j].Score
	})

	topN := remaining
	if topN > len(candidates) {
		topN = len(candidates)
	}

	pushed := 0
	recordFailed := 0
	for i := 0; i < topN && pushed < remaining; i++ {
		c := candidates[i]

		if scoringCfg.Enabled && c.Score < scoringCfg.MinScore {
			// §55.19: Debug 改 Info——评分跳过是种子命运决定点，
			// 必须在生产 Info 级可见，否则同类 bug 会再次因日志缺失而漏诊。
			e.logger.Info("scoreAndPush: candidate below min score, skipping",
				zap.String("info_hash", c.Event.InfoHash),
				zap.Float64("score", c.Score),
				zap.Float64("min_score", scoringCfg.MinScore))
			continue
		}

		key := recordKey(clientUID, c.Event.InfoHash)
		e.mu.RLock()
		_, exists := e.recordMap[key]
		e.mu.RUnlock()
		if exists {
			continue
		}

		req := e.buildPushRequest(ctx, clientUID, c.Event)
		if req == nil {
			continue
		}

		result := e.pusher.Push(ctx, req)
		if !result.Success {
			if result.Error != nil {
				e.logger.Warn("scoreAndPush: push failed",
					zap.Uint("client_uid", clientUID),
					zap.String("info_hash", c.Event.InfoHash),
					zap.Float64("score", c.Score),
					zap.Error(result.Error))
				// §59.731/§59.752 V-1934-01: 404 终态化提取为函数（原内联
				// SQL——测试只能复写手写 SQL 形状，改坏 consumer 条件
				// 测试仍绿）。仅动 blocked/seen 态。
				e.markExpiredIfTorrentGone(ctx, c.Event, result)
			} else if result.SkipReason != "" {
				// §59.321: SkipReason 可观测化——原分支零日志（243 keepfrds
				// 十种 recheck failed 静默滞留 seen 案，grep 计数=0 才暴露）
				e.logger.Info("scoreAndPush: push skipped",
					zap.Uint("client_uid", clientUID),
					zap.String("site", c.Event.SiteName),
					zap.String("torrent_id", c.Event.TorrentID),
					zap.String("reason", result.SkipReason),
					zap.Bool("retryable", result.Retryable))
			}
			if result.Retryable {
				// §59.321: 复检失败（网络）≠不免费——seen→blocked 升级，
				// retryBlocked 通道自动重推（§59.174 磁盘守卫同模式，
				// 仅动 seen 态，不碰 pushed/expired 终态）。
				if c.Event.SubscriptionID != "" {
					res := e.db.WithContext(ctx).Model(&model.RSSTorrentSeen{}).
						Where("subscription_id = ? AND site_name = ? AND torrent_id = ? AND status = ?",
							c.Event.SubscriptionID, c.Event.SiteName, c.Event.TorrentID, "seen").
						Update("status", "blocked")
					if res.Error == nil && res.RowsAffected > 0 {
						e.logger.Info("scoreAndPush: recheck-failed candidate marked blocked for retry",
							zap.String("torrent_id", c.Event.TorrentID),
							zap.Int64("marked", res.RowsAffected))
					}
				}
			}
			continue
		}

		if err := e.createRecordFromPush(ctx, clientUID, c.Event, result.InfoHash); err != nil {
			// §59.813: 正向检测——推送成功但记录落库失败（种子已在下载器）。
			e.logger.Error("push succeeded but seeding record creation failed",
				zap.Uint("client_uid", clientUID),
				zap.String("site", c.Event.SiteName),
				zap.String("torrent_id", c.Event.TorrentID),
				zap.String("expected_hash", c.Event.InfoHash),
				zap.String("actual_hash", result.InfoHash),
				zap.Bool("is_free", c.Event.IsFree),
				zap.Error(err))
			recordFailed++
		}
		pushed++
	}

	e.logger.Info("scoreAndPush: batch complete",
		zap.Uint("client_uid", clientUID),
		zap.Int("candidates", len(candidates)),
		zap.Int("pushed", pushed),
		zap.Int("record_failed", recordFailed),
		zap.Int("remaining_capacity", remaining-pushed))
}

func (e *Engine) scoreCandidatesFull(ctx context.Context, candidates []*pendingCandidate, scoringCfg model.SeedingScoringConfig, siteWeights map[string]float64) {
	if !scoringCfg.Enabled {
		for _, c := range candidates {
			c.Score = 1.0
		}
		return
	}

	// §55.19: 总是抓 SL 数据（不再按 IsFree/Discount 跳过）。
	// 评分公式 CalculateScore 必须靠 leechers/seeders 算 demandScore，
	// 免费种（刷流主力）也有 SL 数据，跳过会导致 score=0 < min_score 全过滤。
	// 与 flush.go 的 fetchBatchSLData 行为一致。
	needSLData := len(candidates) > 0 && e.siteProvider != nil

	var slDataMap map[string]*model.SLData
	if needSLData {
		siteGroups := make(map[string][]string)
		for _, c := range candidates {
			siteGroups[c.Event.SiteName] = append(siteGroups[c.Event.SiteName], c.Event.TorrentID)
		}
		slDataMap = make(map[string]*model.SLData)
		for site, ids := range siteGroups {
			adapter, err := e.siteProvider.GetAdapter(ctx, site)
			if err != nil || adapter == nil {
				continue
			}
			siteCfg, cfgErr := e.siteProvider.GetSiteConfig(ctx, site)
			if cfgErr != nil || siteCfg == nil {
				continue
			}
			slCtx, slCancel := context.WithTimeout(ctx, 15*time.Second)
			batch, slErr := adapter.GetBatchSLData(slCtx, siteCfg, ids)
			slCancel()
			if slErr == nil && batch != nil {
				for id, sl := range batch {
					if sl != nil {
						slDataMap[site+"|"+id] = sl
					}
				}
			}
		}
	}

	now := time.Now()
	for _, c := range candidates {
		ev := c.Event
		// §55.19 根本修复：优先用 event 自带 SL（detect 阶段顺便提取），
		// 缺失（=0）才 fallback 到 GetBatchSLData 二次抓取的 slDataMap。
		seeders, leechers := ev.Seeders, ev.Leechers
		if seeders == 0 && leechers == 0 {
			if sl, ok := slDataMap[ev.SiteName+"|"+ev.TorrentID]; ok && sl != nil {
				seeders = sl.Seeders
				leechers = sl.Leechers
			}
		}

		ageHours := 0.0
		if !ev.PushedAt.IsZero() {
			ageHours = now.Sub(ev.PushedAt).Hours()
		}

		discount := ev.Discount
		if discount == "" {
			discount = model.DiscountNone
		}

		siteWeight := 1.0
		if w, ok := siteWeights[ev.SiteName]; ok && w > 0 {
			siteWeight = w
		}

		input := ScoreInput{
			Seeders:       seeders,
			Leechers:      leechers,
			AgeHours:      ageHours,
			Size:          ev.Size,
			Discount:      discount,
			HalfLifeHours: scoringCfg.HalfLifeHours,
			SiteWeight:    siteWeight,
		}

		result := CalculateScore(input)
		c.Score = result.EffectiveScore
	}
}

func (e *Engine) loadScoringConfig(ctx context.Context, subscriptionID string) model.SeedingScoringConfig {
	if subscriptionID == "" {
		return model.SeedingScoringConfig{Enabled: false, MaxActiveSeeding: 0}
	}
	var sub model.RSSSubscription
	if err := e.db.WithContext(ctx).Where("id = ?", subscriptionID).First(&sub).Error; err != nil {
		return model.SeedingScoringConfig{Enabled: false}
	}
	// §55.10 评分配置是 RSSSubscription 的 embedded 字段（gorm:"embedded"），
	// 平铺存储于 rss_subscriptions 表（scoring_enabled/half_life_hours 等），
	// 不是独立表。直接返回 sub.ScoringConfig，避免查询不存在的 seeding_scoring_configs 表。
	return sub.ScoringConfig
}

func (e *Engine) parseSiteWeights(jsonStr string) map[string]float64 {
	weights := make(map[string]float64)
	if jsonStr == "" {
		return weights
	}
	if err := json.Unmarshal([]byte(jsonStr), &weights); err != nil {
		return weights
	}
	return weights
}

func (e *Engine) buildPushRequest(ctx context.Context, clientUID uint, event *pusher.PushedEvent) *pusher.PushRequest {
	req := &pusher.PushRequest{
		ClientUID:   clientUID,
		SiteName:    event.SiteName,
		TorrentID:   event.TorrentID,
		InfoHash:    event.InfoHash,
		Title:       event.Title,
		HasHR:       event.HasHR,
		Discount:    event.Discount,
		IsFree:      event.IsFree,
		FreeEndAt:   event.FreeEndAt,
		DownloadURL: event.DownloadURL,
	}

	if event.SubscriptionID != "" {
		var sub model.RSSSubscription
		if err := e.db.WithContext(ctx).Where("id = ?", event.SubscriptionID).First(&sub).Error; err == nil {
			req.SavePath = sub.SavePath
			req.Category = sub.Category
			if len(sub.Tags) > 0 {
				tagsStr := ""
				for i, t := range sub.Tags {
					if i > 0 {
						tagsStr += ","
					}
					tagsStr += t
				}
				req.Tags = tagsStr
			}
			// §59.752/V-1919-01: 四字段断链（AddPaused/AutoTMM/
			// UploadLimitKB/DownloadLimitKB——UI/API 已删 json:"-"·
			// 存量非零值不可见/不可清理的隐藏行为。置零值断链+
			// migration 212 清零存量。推种行为回归下载器侧/下载规则决定）。
		}
	}

	return req
}

// createRecordFinalizeTimeout §59.813: 推送成功后记录落库的 Finalize 超时
// （一次 Create 最坏 5s busy_timeout + 失败后 blocked 回写最坏 5s，10s 卡
// 边界，15s 留余量；附录A Finalize=Background+短超时）。
const createRecordFinalizeTimeout = 15 * time.Second

// createRecordFromPush §59.813: 推送成功后建 seeding_torrent_records——
// 正向检测（写入失败返回 error 而非静默 Warn）。
// DB 为真相源：去掉 recordMap 短路（§59.227 Ashes 幽灵案——内存有/DB 无
// 不再掩盖写入缺失）；推送前的 recordMap 预检查（scoreAndPushForClient）
// 保留——DB 有 deleted/archived 记录时不进 map，靠本函数 OnConflict 复活。
// 失败时（仅免费种 event.IsFree）回写 seen→blocked（status='seen' 门——
// 不重置 updated_at 的 7 天 blockedRetryMaxAge、不碰终态），走 retryBlocked
// 重推（幂等：TR duplicate/qB 重复 add 均走成功返回）。非免费保留 seen
// （retryBlocked 无条件免费门会标 expired——§59.813 已知限制 4）。
func (e *Engine) createRecordFromPush(ctx context.Context, clientUID uint, event *pusher.PushedEvent, actualHash string) error {
	if event == nil {
		return fmt.Errorf("nil event")
	}
	infoHash := actualHash
	if infoHash == "" {
		infoHash = event.InfoHash
	}
	key := recordKey(clientUID, infoHash)

	// §59.813: Finalize ctx——推送已成功（种子在下载器），后续 DB 写入不被
	// 停机 ctx 取消打断（consumeLoop 在 ctx.Done 时仍调 scoreAndPush——
	// 原 ctx 已取消 → 记录落库必败）。
	fctx, cancel := context.WithTimeout(context.Background(), createRecordFinalizeTimeout)
	defer cancel()

	// §55.14 阶段2：查下载器 role 存入 record（consumeLoop 据此决定是否评分）
	var dlClient model.ClientConfig
	clientRole := ""
	if err := e.db.WithContext(fctx).Where("id = ?", clientUID).First(&dlClient).Error; err == nil {
		clientRole = dlClient.Role
	}

	record := &model.SeedingTorrentRecord{
		ClientUID:          clientUID,
		SiteName:           event.SiteName,
		TorrentID:          event.TorrentID,
		InfoHash:           infoHash,
		HasHR:              event.HasHR,
		Source:             "rss",
		Status:             model.SeedingStatusSeeding,
		IsFree:             event.IsFree,
		FreeEndAt:          event.FreeEndAt,
		TorrentSize:        event.Size,
		SubscriptionID:     event.SubscriptionID,
		AutoTransfer:       event.AutoTransfer,
		TransferClientUIDs: event.TransferClientUIDs,
		Role:               clientRole,
	}
	if event.Discount != "" {
		record.Discount = event.Discount
	}

	now := time.Now()
	record.FlushedAt = &now

	result := e.db.WithContext(fctx).Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "client_uid"}, {Name: "info_hash"}},
		DoNothing: true,
	}).Create(record)
	if result.Error != nil {
		e.markSeenBlockedOnRecordFailure(fctx, event, infoHash)
		return fmt.Errorf("create seeding record: %w", result.Error)
	}

	if result.RowsAffected == 0 {
		var loaded model.SeedingTorrentRecord
		if err := e.db.WithContext(fctx).
			Where("client_uid = ? AND info_hash = ?", clientUID, infoHash).
			First(&loaded).Error; err != nil {
			e.markSeenBlockedOnRecordFailure(fctx, event, infoHash)
			return fmt.Errorf("load conflicting record: %w", err)
		}
		if loaded.Status == model.SeedingStatusDeleted {
			if err := e.db.WithContext(fctx).Model(&loaded).Updates(map[string]interface{}{
				"status":         model.SeedingStatusSeeding,
				"flushed_at":     now,
				"last_action_by": "",
				"updated_at":     now,
			}).Error; err != nil {
				e.markSeenBlockedOnRecordFailure(fctx, event, infoHash)
				return fmt.Errorf("restore deleted record: %w", err)
			}
			loaded.Status = model.SeedingStatusSeeding
			loaded.FlushedAt = &now
		}
		record = &loaded
	}

	e.mu.Lock()
	e.recordMap[key] = record
	e.mu.Unlock()

	if e.freeEndMonitor != nil && record.FreeEndAt != nil {
		e.freeEndMonitor.Schedule(record)
	}

	e.logger.Debug("createRecordFromPush: record created",
		zap.Uint("client_uid", clientUID),
		zap.String("info_hash", infoHash))

	// §55.5 P1 修复：推送成功后回写 rss_torrent_seen.status="pushed"，避免下轮 RSS 重复投递。
	// 仅在 pusher.Push 成功（即调用 createRecordFromPush）后执行；推送失败保持 seen，下轮重试。
	// §55.19 补丁：同时回写 push_time（之前只写 status，导致诊断时看不到推送时间）。
	if err := e.db.WithContext(fctx).Model(&model.RSSTorrentSeen{}).
		Where("site_name = ? AND torrent_id = ? AND subscription_id = ?", event.SiteName, event.TorrentID, event.SubscriptionID).
		Updates(map[string]interface{}{
			"status":    "pushed",
			"push_time": now,
		}).Error; err != nil {
		e.logger.Warn("mark rss seen as pushed failed",
			zap.String("site", event.SiteName),
			zap.String("torrent_id", event.TorrentID),
			zap.Error(err))
	}
	return nil
}

// markSeenBlockedOnRecordFailure §59.813: 建记录失败时 best-effort 回写
// seen→blocked（免费种限定——retryBlocked 无条件免费门会对非免费标
// expired 虚假终态；status='seen' 门——GORM Update 自动刷 updated_at，
// 已是 blocked 不重写以保 7 天 blockedRetryMaxAge 不被重置，终态
// pushed/expired 不碰）。回写失败仅 Error 日志（DB 不可用时唯一可
// 见信号——正向检测主体）。
func (e *Engine) markSeenBlockedOnRecordFailure(fctx context.Context, event *pusher.PushedEvent, infoHash string) {
	if event.SubscriptionID == "" || !event.IsFree {
		return
	}
	res := e.db.WithContext(fctx).Model(&model.RSSTorrentSeen{}).
		Where("site_name = ? AND torrent_id = ? AND subscription_id = ? AND status = ?",
			event.SiteName, event.TorrentID, event.SubscriptionID, "seen").
		Update("status", "blocked")
	if res.Error != nil {
		e.logger.Error("mark seen blocked on record failure failed",
			zap.String("site", event.SiteName),
			zap.String("torrent_id", event.TorrentID),
			zap.String("info_hash", infoHash),
			zap.Error(res.Error))
	}
}

// markExpiredIfTorrentGone §59.731/§59.752 V-1934-01: 404 终态化单点
// 〔下载「种子不存在」=同 tid 永久终局→blocked/seen 标 expired——
// retryBlocked 不再回锅。原内联 SQL 提取为函数：测试可走真实路径
// 而非复写 SQL 形状〕。幂等：仅 blocked/seen 态·已 expired 零操作。
func (e *Engine) markExpiredIfTorrentGone(ctx context.Context, event *pusher.PushedEvent, result *pusher.PushResult) {
	if event.SubscriptionID == "" || result.Error == nil || !pusher.IsNotFoundDownloadErr(result.Error) {
		return
	}
	res := e.db.WithContext(ctx).Model(&model.RSSTorrentSeen{}).
		Where("subscription_id = ? AND site_name = ? AND torrent_id = ? AND status IN ?",
			event.SubscriptionID, event.SiteName, event.TorrentID, []string{"blocked", "seen"}).
		Update("status", "expired")
	if res.Error == nil && res.RowsAffected > 0 {
		e.logger.Info("scoreAndPush: push 404 candidate marked expired (torrent gone)",
			zap.String("torrent_id", event.TorrentID),
			zap.Int64("marked", res.RowsAffected))
	}
}
