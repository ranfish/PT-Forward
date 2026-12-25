package seeding

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/ranfish/pt-forward/internal/audit"
	"github.com/ranfish/pt-forward/internal/companion"
	"github.com/ranfish/pt-forward/internal/model"
	rul "github.com/ranfish/pt-forward/internal/rule"
	"github.com/ranfish/pt-forward/internal/util"
	"go.uber.org/zap"
	"gorm.io/gorm"
)

func (e *Engine) CleanupStale(ctx context.Context) (int64, error) {
	cutoff := time.Now().AddDate(0, 0, -30)
	// §59.799 顺刀: SeedingStatusUnregistered 死值清理（无写点——patrol
	// 标记走独立字段/信号源，Status 枚举值为 v2 前历史遗留，CleanupStale
	// 清单死项恒不命中，移除零行为变化）。
	staleStatuses := []string{
		string(model.SeedingStatusPausedFreeEnd),
		string(model.SeedingStatusPausedRule),
		string(model.SeedingStatusDeleted),
	}

	type staleKey struct {
		ClientUID uint
		InfoHash  string
	}
	var stalePairs []staleKey
	if dbErr := e.db.WithContext(ctx).Model(&model.SeedingTorrentRecord{}).
		Where("status IN ? AND updated_at < ?", staleStatuses, cutoff).
		Select("client_uid, info_hash").
		Find(&stalePairs).Error; dbErr != nil {
		return 0, dbErr
	}

	result := e.db.WithContext(ctx).
		Where("status IN ? AND updated_at < ?", staleStatuses, cutoff).
		Delete(&model.SeedingTorrentRecord{})
	if result.Error != nil {
		return 0, &model.AppError{Code: 50001, Message: "cleanup stale seeding records failed", Cause: result.Error}
	}

	e.mu.Lock()
	for _, p := range stalePairs {
		delete(e.recordMap, recordKey(p.ClientUID, p.InfoHash))
	}
	e.mu.Unlock()

	freeExpired := e.db.WithContext(ctx).Model(&model.SeedingTorrentRecord{}).
		Where("status = ? AND is_free = ? AND free_end_at IS NOT NULL AND free_end_at < ?", "seeding", true, time.Now()).
		Updates(map[string]interface{}{
			"is_free":    false,
			"updated_at": time.Now(),
		})
	if freeExpired.Error != nil {
		return result.RowsAffected, &model.AppError{Code: 50001, Message: "mark free-expired records failed", Cause: freeExpired.Error}
	}

	e.mu.Lock()
	for _, r := range e.recordMap {
		if r.Status == model.SeedingStatusSeeding && r.IsFree && r.FreeEndAt != nil && r.FreeEndAt.Before(time.Now()) {
			r.IsFree = false
		}
	}
	activeClients := make(map[uint]bool, len(e.recordMap))
	for _, r := range e.recordMap {
		activeClients[r.ClientUID] = true
	}
	for cid := range e.emaStates {
		if !activeClients[cid] {
			delete(e.emaStates, cid)
		}
	}
	e.mu.Unlock()

	e.maindataMu.Lock()
	for cid := range e.maindataCache {
		if !activeClients[cid] {
			delete(e.maindataCache, cid)
		}
	}
	e.maindataMu.Unlock()

	scoringCutoff := time.Now().Add(-scoringCutoffHours)
	// §59.37: 分批删除——单事务 DELETE 24 万行（243 实证 rows:240936, 2.5s 长事务）
	// 阻塞 WAL checkpoint（WAL 涨至 4.5GB 主因之一）。每批 5 万行循环删至清空，
	// 批间释放锁给 checkpoint 窗口。
	{
		const batch = 50000
		var totalDeleted int64
		for {
			res := e.db.WithContext(ctx).Where("id IN (SELECT id FROM scoring_logs WHERE created_at < ? LIMIT ?)",
				scoringCutoff, batch).Delete(&model.ScoringLog{})
			if res.Error != nil {
				e.logger.Warn("cleanup scoring logs batch failed", zap.Error(res.Error))
				break
			}
			totalDeleted += res.RowsAffected
			if res.RowsAffected < batch {
				break
			}
		}
		if totalDeleted > 0 {
			e.logger.Info("cleanup scoring logs completed", zap.Int64("deleted", totalDeleted))
		}
	}

	e.logger.Info("seeding cleanup completed",
		zap.Int64("deleted_stale", result.RowsAffected),
		zap.Int64("paused_free_expired", freeExpired.RowsAffected),
		zap.Int("purged_from_memory", len(stalePairs)),
	)

	return result.RowsAffected + freeExpired.RowsAffected, nil
}

type EvaluateResult struct {
	Evaluated int
	Deleted   int
	Paused    int
	Limited   int
	// Released §59.670 刀2：解除执行计数（实态门放行的 Clear 指令数）。
	Released int
	Errors   int
}

type evaluateContext struct {
	clientUID  uint
	client     model.DownloaderClient
	records    []model.SeedingTorrentRecord
	torrents   []*model.TorrentInfo
	torrentMap map[string]*model.TorrentInfo
	maindata   *model.Maindata
	freeSpace  int64
	totalSpace int64
	weights    CleanupWeights
	minScore   float64
	minAge     float64
	cfg        *model.SeedingClientConfig
	// §59.655 刀3：任务化规则分组（每任务一份规则集——按任务分组评估
	// 〔每任务独立 rules phase·跨任务后达终态=0b 继承·组内首中即停保留〕）
	taskRules []*taskRuleGroup
}

// taskRuleGroup §59.655 刀3：单任务规则组（task=nil 表示 global 广播
// 模式——全规则无任务归属·执行记录 task_id 零值）。
type taskRuleGroup struct {
	task  *model.RuleTask
	rules []model.DeleteRule
}

func (e *Engine) prepareEvaluateContext(ctx context.Context, clientUID uint, cfg *model.SeedingClientConfig) (*evaluateContext, error) {
	if e.getClientProvider() == nil {
		return nil, &model.AppError{Code: 50001, Message: "client provider not configured"}
	}

	dlClient, err := e.getClientProvider().Get(clientUID)
	if err != nil {
		return nil, &model.AppError{Code: 50001, Message: "failed to get downloader", Cause: err}
	}

	records, err := e.ListByClient(ctx, clientUID)
	if err != nil {
		return nil, &model.AppError{Code: 50001, Message: "查询做种记录失败", Cause: err}
	}

	// §59.799: unregistered 信号单源 enrich（patrol 信号源——record 字段
	// 停写，回填值副本；下游两处 Context 构造〔rule_convert/context.go〕
	// 同源消费）。
	if marks, merr := e.patrol.LoadAllByClient(ctx, clientUID); merr == nil {
		// §59.801 V-2038-01: 双向 enrich——marks 命中设 true，不命中清零
		// 旧残留（原只设不清：fnos timeout 旧 record true 被 migration 过滤
		// 后仍被规则消费→误删）。
		for i := range records {
			if m, ok := marks[strings.ToLower(records[i].InfoHash)]; ok {
				records[i].Unregistered = true
				records[i].UnregisteredMsg = m.Msg
			} else {
				records[i].Unregistered = false
				records[i].UnregisteredMsg = ""
			}
		}
	} else {
		// §59.803 V-2038-01 尾缺口：marks 查询失败保守清零旧 unregistered
		// 残留（fail-closed——不让历史 record true 误删）。
		for i := range records {
			records[i].Unregistered = false
			records[i].UnregisteredMsg = ""
		}
	}

	weights := DefaultCleanupWeights()
	minScore := 0.3
	minAgeHours := 48.0

	if cfg != nil {
		minScore, minAgeHours, weights = e.applyConfig(cfg, minScore, minAgeHours, weights)
	}

	// 评分清理只对 Role=seeding 的下载器生效。
	// Role=download 的下载器（原 download_client_configs）仅执行删除规则，不做评分清理。
	if cfg != nil && cfg.Role != "seeding" {
		minScore = -1
	}

	torrents, err := dlClient.GetAllTorrents(ctx)
	if err != nil {
		return nil, &model.AppError{Code: 50001, Message: "获取种子列表失败", Cause: err}
	}

	torrentMap := make(map[string]*model.TorrentInfo, len(torrents))
	for _, t := range torrents {
		torrentMap[t.Hash] = t
	}

	var maindata *model.Maindata
	freeSpace := int64(-1)
	totalSpace := int64(0)
	if cached := e.getCachedMaindata(clientUID); cached != nil {
		maindata = cached.Maindata
		freeSpace = cached.FreeSpace
		totalSpace = cached.TotalDiskSpace
	} else {
		md, mdErr := dlClient.GetMainData(ctx)
		if mdErr == nil && md != nil {
			maindata = md
			freeSpace = md.FreeSpace
			totalSpace = md.TotalDiskSpace
		}
		e.updateEMA(ctx, clientUID, md, torrentMap)
	}

	var taskRuleGroups []*taskRuleGroup

	// §59.655 刀3：global 开关原地保留（刷流域历史行为·广播模式：全部
	// 启用规则·无任务归属——执行记录 task_id 零值）；关时走任务化绑定
	// （rule_tasks role=seeding·JSON rule_ids·per-task 分组）。
	var globalDeleteRules string
	e.db.Raw("SELECT value FROM system_settings WHERE key = 'seeding_delete_rules_global' LIMIT 1").Scan(&globalDeleteRules)

	if globalDeleteRules == "true" {
		var deleteRules []model.DeleteRule
		if dbErr := e.db.WithContext(ctx).
			Where("enabled = ?", true).
			Order("priority DESC").
			Find(&deleteRules).Error; dbErr != nil {
			e.logger.Warn("load delete rules (global) failed", zap.Uint("client_uid", clientUID), zap.Error(dbErr))
		}
		if len(deleteRules) > 0 {
			taskRuleGroups = append(taskRuleGroups, &taskRuleGroup{task: nil, rules: deleteRules})
		}
	} else {
		// 任务化：该 client 的 role=seeding 任务行（enabled）
		var tasks []model.RuleTask
		if dbErr := e.db.WithContext(ctx).
			Where("client_uid = ? AND role = ? AND enabled = ?", clientUID, model.RuleTaskRoleSeeding, true).
			Find(&tasks).Error; dbErr != nil {
			e.logger.Warn("load rule_tasks (seeding) failed", zap.Uint("client_uid", clientUID), zap.Error(dbErr))
		}
		for i := range tasks {
			t := &tasks[i]
			ruleIDs := parseTaskRuleIDs(t.RuleIDs)
			if len(ruleIDs) == 0 {
				continue
			}
			var rules []model.DeleteRule
			if dbErr := e.db.WithContext(ctx).
				Where("id IN (?) AND enabled = ?", ruleIDs, true).
				Order("priority DESC").
				Find(&rules).Error; dbErr != nil {
				e.logger.Warn("load delete rules failed", zap.Uint("client_uid", clientUID), zap.Uint("task", t.ID), zap.Error(dbErr))
				continue
			}
			if len(rules) > 0 {
				taskRuleGroups = append(taskRuleGroups, &taskRuleGroup{task: t, rules: rules})
			}
		}
		// §59.655 刀3 回归修复：原「兼容窗」（任务行为空回退 CSV 旧绑定）
		// 已删——migration196 收编全部存量（CSV 非空行必有默认任务）后，
		// 「任务行为空+CSV 非空」只剩用户删光任务的形态（意图=停）·
		// 回退=违背意图·且与下载域语义不对称（下载域无兼容窗）。
		// 任务行为空=零规则评估（停）·与下载域对称。
	}

	return &evaluateContext{
		clientUID:  clientUID,
		client:     dlClient,
		records:    records,
		torrents:   torrents,
		torrentMap: torrentMap,
		maindata:   maindata,
		freeSpace:  freeSpace,
		totalSpace: totalSpace,
		weights:    weights,
		minScore:   minScore,
		minAge:     minAgeHours,
		cfg:        cfg,
		taskRules:  taskRuleGroups,
	}, nil
}

// parseTaskRuleIDs §59.655 刀3：rule_tasks.rule_ids JSON 数组解析
// （解析失败返回 nil 保守——对齐 download 域同名先例）。
func parseTaskRuleIDs(raw string) []uint {
	if raw == "" {
		return nil
	}
	var ids []uint
	if err := json.Unmarshal([]byte(raw), &ids); err != nil {
		return nil
	}
	var out []uint
	for _, id := range ids {
		if id > 0 {
			out = append(out, id)
		}
	}
	return out
}

// §59.566 刀3 定性：状态推进多步写无事务=周期自愈型（evaluate 循环每轮
// 重判重写·中间态下轮收敛——05 篇 §2.4 分类 B·事务包状态机反而引入长事务）。
func (e *Engine) evaluateRecord(ctx context.Context, rec *model.SeedingTorrentRecord, ec *evaluateContext, cycleID string) (candidate *CleanupCandidate, evaluated bool, shouldCleanup bool) {
	if rec.Status != model.SeedingStatusSeeding && rec.Status != model.SeedingStatusDeleteFailed && rec.Status != model.SeedingStatusPausedRule && rec.Status != model.SeedingStatusPausedFreeEnd {
		return nil, false, false
	}

	if rec.Status == model.SeedingStatusPausedRule && rec.LastActionBy == "disk_protect" {
		ti, ok := ec.torrentMap[rec.InfoHash]
		if ok && ti != nil && ti.State != "" && ti.State != "pausedUP" && ti.State != "pausedDL" {
			resumedBy := "resumed_in_downloader"
			if ti.Progress < 1.0 {
				resumedBy = "resumed_downloading"
			}
			if err := e.UpdateStatus(ctx, rec.ID, model.SeedingStatusSeeding, resumedBy); err != nil {
				e.logger.Warn("sync paused_rule to seeding failed", zap.Uint("id", rec.ID), zap.Error(err))
			} else {
				rec.Status = model.SeedingStatusSeeding
				e.logger.Info("detected torrent manually restored in downloader, syncing status to seeding",
					zap.String("info_hash", rec.InfoHash),
					zap.String("state", ti.State))
			}
		}
	}

	if rec.Status == model.SeedingStatusDeleteFailed {
		ti, ok := ec.torrentMap[rec.InfoHash]
		if ok && ti != nil {
			return &CleanupCandidate{ID: rec.ID, InfoHash: rec.InfoHash}, true, true
		}
		if err := e.db.WithContext(ctx).Model(rec).Update("status", model.SeedingStatusDeleted).Error; err != nil {
			e.logger.Warn("update delete-failed record status", zap.Uint("id", rec.ID), zap.Error(err))
		}
		return nil, true, false
	}

	evaluated = true

	ti, ok := ec.torrentMap[rec.InfoHash]
	if !ok || ti == nil {
		if rec.FlushedAt != nil && time.Since(*rec.FlushedAt) < 30*time.Minute {
			e.logger.Debug("seeding record: torrent not in downloader but within flush grace period",
				zap.String("info_hash", rec.InfoHash),
				zap.Uint("client_uid", rec.ClientUID),
				zap.Time("flushed_at", *rec.FlushedAt))
			return nil, evaluated, false
		}
		if err := e.db.WithContext(ctx).Model(rec).Update("status", model.SeedingStatusDeleted).Error; err != nil {
			e.logger.Warn("update record status to deleted", zap.Uint("id", rec.ID), zap.Error(err))
		}
		e.mu.Lock()
		delete(e.recordMap, recordKey(rec.ClientUID, rec.InfoHash))
		e.mu.Unlock()
		e.logger.Debug("seeding record cleaned: torrent not in downloader",
			zap.String("info_hash", rec.InfoHash),
			zap.Uint("client_uid", rec.ClientUID))
		return nil, evaluated, false
	}

	if rec.Status == model.SeedingStatusSeeding && ti.Progress < 1.0 {
		return nil, evaluated, false
	}

	ageHours := time.Since(rec.CreatedAt).Hours()
	seedTimeHours := float64(ti.SeedTime) / 3600.0

	hrStrategy := "protect"
	if e.siteProvider != nil && rec.SiteName != "" {
		if siteCfg, err := e.siteProvider.GetSiteConfig(ctx, rec.SiteName); err == nil && siteCfg != nil {
			if siteCfg.HRStrategy == "skip" || siteCfg.HRStrategy == "ignore" {
				hrStrategy = siteCfg.HRStrategy
			}
		}
	}

	candidate = &CleanupCandidate{
		ID:            rec.ID,
		InfoHash:      rec.InfoHash,
		SeedTimeHours: seedTimeHours,
		AgeHours:      ageHours,
		IsFree:        rec.IsFree,
		HasHR:         rec.HasHR,
		HRSeedTimeH:   rec.HRSeedTimeH,
		HRStrategy:    hrStrategy,
		Discount:      rec.Discount,
		FreeEndAt:     rec.FreeEndAt,
		UploadSpeed:   ti.UploadSpeed,
	}

	score := CalculateCleanupScore(*candidate, ec.weights)
	candidate.Score = score

	if score < 5.0 {
		if dbErr := e.db.WithContext(ctx).Create(&model.ScoringLog{
			CycleID:     cycleID,
			ClientUID:   ec.clientUID,
			InfoHash:    rec.InfoHash,
			SiteName:    rec.SiteName,
			TorrentID:   rec.TorrentID,
			ScoreType:   "cleanup", // §55.19 显式标记：这是删种评分（CalculateCleanupScore），不是推送评分
			Score:       score,
			AgeHours:    ageHours,
			Discount:    string(rec.Discount),
			IsFree:      rec.IsFree,
			HasHR:       rec.HasHR,
			UploadSpeed: ti.UploadSpeed,
		}).Error; dbErr != nil {
			e.logger.Warn("create scoring log failed", zap.String("info_hash", rec.InfoHash), zap.Error(dbErr))
		}
		// §59.153: UPSERT 最新评分到 record——rule_evaluator preload 直读列
		e.db.WithContext(ctx).Model(&model.SeedingTorrentRecord{}).
			Where("info_hash = ?", rec.InfoHash).
			Updates(map[string]interface{}{
				"last_score":    score,
				"last_cycle_id": cycleID,
			})
	}

	shouldCleanup = ShouldCleanup(*candidate, ec.minScore, ec.minAge)
	return candidate, evaluated, shouldCleanup
}

func (e *Engine) recoverDiskProtectPaused(ctx context.Context, clientUID uint) {
	var paused []model.SeedingTorrentRecord
	if err := e.db.WithContext(ctx).
		Where("client_uid = ? AND status = ? AND last_action_by = ?", clientUID, model.SeedingStatusPausedRule, "disk_protect").
		Find(&paused).Error; err != nil || len(paused) == 0 {
		return
	}

	for i := range paused {
		rec := &paused[i]

		if rec.IsFree && rec.FreeEndAt != nil && rec.FreeEndAt.Before(time.Now()) {
			stillFree := e.recheckDiscountForRecover(ctx, rec)
			if !stillFree {
				e.logger.Info("disk_protect recovery: free period expired and no longer free, deleting record",
					zap.String("info_hash", rec.InfoHash),
					zap.String("site", rec.SiteName),
					zap.Time("free_end_at", *rec.FreeEndAt))
				if err := e.db.WithContext(ctx).Model(rec).Updates(map[string]interface{}{
					"status":         model.SeedingStatusDeleted,
					"last_action_by": "free_expired_while_paused",
				}).Error; err != nil {
					e.logger.Warn("disk_protect recovery: failed to delete expired record",
						zap.Uint("id", rec.ID), zap.Error(err))
				}
				e.mu.Lock()
				delete(e.recordMap, recordKey(clientUID, rec.InfoHash))
				e.mu.Unlock()
				continue
			}
			e.logger.Info("disk_protect recovery: free period expired but still free, continuing recovery",
				zap.String("info_hash", rec.InfoHash),
				zap.String("site", rec.SiteName))
		}

		rec.FlushedAt = nil
		if err := e.db.WithContext(ctx).Model(rec).Updates(map[string]interface{}{
			"status":         model.SeedingStatusPending,
			"last_action_by": "disk_recover",
			"flushed_at":     nil,
		}).Error; err != nil {
			e.logger.Warn("recover disk_protect paused record failed",
				zap.Uint("id", rec.ID), zap.Error(err))
			continue
		}
		e.mu.Lock()
		key := recordKey(clientUID, rec.InfoHash)
		if r, ok := e.recordMap[key]; ok {
			r.Status = model.SeedingStatusPending
			r.LastActionBy = "disk_recover"
			r.FlushedAt = nil
		}
		e.mu.Unlock()
		e.logger.Info("disk_protect recovery: torrent re-enters pending queue",
			zap.String("info_hash", rec.InfoHash),
			zap.Uint("client_uid", clientUID))
	}
}

func (e *Engine) recheckDiscountForRecover(ctx context.Context, rec *model.SeedingTorrentRecord) bool {
	if e.siteProvider == nil || rec.SiteName == "" {
		return false
	}
	adapter, err := e.siteProvider.GetAdapter(ctx, rec.SiteName)
	if err != nil {
		return false
	}
	siteCfg, err := e.siteProvider.GetSiteConfig(ctx, rec.SiteName)
	if err != nil || siteCfg == nil {
		return false
	}
	recheckCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	result, err := adapter.DetectDiscount(recheckCtx, siteCfg, rec.TorrentID)
	if err != nil {
		return false
	}
	return result != nil && result.Level.IsFree()
}

func (e *Engine) executeCleanup(ctx context.Context, rec *model.SeedingTorrentRecord, ti *model.TorrentInfo, ec *evaluateContext, result *EvaluateResult) {
	isDeleteFiles := true

	e.logger.Debug("executeCleanup: starting delete",
		zap.Uint("client_uid", rec.ClientUID),
		zap.String("info_hash", rec.InfoHash),
		zap.String("site_name", rec.SiteName),
		zap.String("torrent_id", rec.TorrentID),
		zap.String("last_action_by", rec.LastActionBy),
		zap.Bool("delete_files", isDeleteFiles))

	e.reannounceBeforeDelete(ctx, ec.client, rec.InfoHash, ec.cfg)

	e.saveFinalTraffic(ctx, rec, ti)
	if err := e.deleteTorrentWithCompanions(ctx, ec, rec.InfoHash, isDeleteFiles, true); err != nil {
		e.logger.Warn("delete torrent failed",
			zap.String("infoHash", rec.InfoHash),
			zap.Bool("deleteFiles", isDeleteFiles),
			zap.Error(err),
		)
		result.Errors++
		if usErr := e.UpdateStatus(ctx, rec.ID, model.SeedingStatusDeleteFailed, "auto_cleanup"); usErr != nil {
			e.logger.Error("failed to update delete-failed status", zap.Uint("id", rec.ID), zap.Error(usErr))
		}
		return
	}

	e.logger.Info("executeCleanup: torrent deleted successfully",
		zap.Uint("client_uid", rec.ClientUID),
		zap.String("info_hash", rec.InfoHash),
		zap.String("site_name", rec.SiteName),
		zap.String("reason", rec.LastActionBy))

	if err := e.UpdateStatus(ctx, rec.ID, model.SeedingStatusDeleting, "auto_cleanup"); err != nil {
		e.logger.Error("failed to update delete status", zap.Uint("id", rec.ID), zap.Error(err))
	}
	audit.Log("system", "seeding", "delete", "torrent", rec.InfoHash,
		fmt.Sprintf("自动删种 client=%d site=%s reason=%s", rec.ClientUID, rec.SiteName, rec.LastActionBy), "success")
	result.Deleted++
}

func (e *Engine) markRelatedDeleted(ctx context.Context, relatedHashes []string, clientUID uint, actionBy string) {
	if len(relatedHashes) == 0 {
		return
	}
	e.db.WithContext(ctx).Model(&model.SeedingTorrentRecord{}).
		Where("client_uid = ? AND info_hash IN ? AND status = ?", clientUID, relatedHashes, model.SeedingStatusSeeding).
		Updates(map[string]interface{}{
			"status":         model.SeedingStatusDeleting,
			"last_action_by": actionBy,
			"updated_at":     time.Now(),
		})

	e.mu.Lock()
	for _, hash := range relatedHashes {
		key := recordKey(clientUID, hash)
		if r, ok := e.recordMap[key]; ok {
			r.Status = model.SeedingStatusDeleting
		}
	}
	e.mu.Unlock()
}

// deleteTorrentWithCompanions: deletes a torrent and its cross-seeded companions.
// Uses companion.PlanDelete for shared planning logic.
// Companions sharing the same save path as the main torrent are deleted with
// deleteData=true to prevent orphan files; companions with different save
// paths are deleted without data to avoid deleting unrelated files.
func (e *Engine) deleteTorrentWithCompanions(ctx context.Context, ec *evaluateContext, infoHash string, deleteData bool, deleteCompanions bool) error {
	ti := ec.torrentMap[infoHash]
	plan := companion.PlanDelete(ti, ec.torrents, deleteCompanions, deleteData)

	for _, compHash := range plan.CompanionHashes {
		compDeleteData := false
		if plan.DeleteData && ti != nil {
			if compTi, ok := ec.torrentMap[compHash]; ok && compTi != nil {
				if compTi.SavePath == ti.SavePath {
					compDeleteData = true
				}
			}
		}
		if err := ec.client.DeleteTorrent(ctx, compHash, compDeleteData); err != nil {
			e.logger.Warn("companion delete failed (continuing)",
				zap.String("companion_hash", compHash),
				zap.String("main_hash", infoHash),
				zap.Bool("delete_data", compDeleteData),
				zap.Error(err))
		} else {
			e.logger.Info("companion deleted (cascade)",
				zap.String("companion_hash", compHash),
				zap.String("main_hash", infoHash),
				zap.Bool("delete_data", compDeleteData))
		}
	}
	if len(plan.CompanionHashes) > 0 {
		e.markRelatedDeleted(ctx, plan.CompanionHashes, ec.clientUID, "companion_cascade")
	}

	err := ec.client.DeleteTorrent(ctx, plan.MainHash, plan.DeleteData)
	if err == nil {
		allDeleted := append(append([]string{}, plan.CompanionHashes...), plan.MainHash)
		companion.RemoveFromSnapshot(&ec.torrents, ec.torrentMap, allDeleted)
	}
	return err
}

func (e *Engine) reannounceBeforeDelete(ctx context.Context, client model.DownloaderClient, infoHash string, cfg *model.SeedingClientConfig) bool {
	if cfg == nil || !cfg.ReannounceBefore {
		return false
	}

	retries := cfg.ReannounceRetries
	if retries <= 0 {
		retries = 2
	}
	interval := time.Duration(cfg.ReannounceIntervalMs) * time.Millisecond
	if interval <= 0 {
		interval = 3 * time.Second
	}

	for i := 0; i < retries; i++ {
		if ctx.Err() != nil {
			return false
		}

		if err := client.Reannounce(ctx, infoHash); err != nil {
			e.logger.Debug("reannounce failed",
				zap.String("infoHash", infoHash),
				zap.Int("attempt", i+1),
				zap.Error(err))
			continue
		}

		select {
		case <-ctx.Done():
			return false
		case <-time.After(interval):
		}

		ti, err := client.GetTorrentByHash(ctx, infoHash)
		if err != nil || ti == nil {
			continue
		}

		if ti.NumIncomplete > 0 || ti.UploadSpeed > 0 {
			e.logger.Info("reannounce before delete: peers still active, stats reported",
				zap.String("infoHash", infoHash),
				zap.Int("leechers", ti.NumIncomplete),
				zap.Int64("uploadSpeed", ti.UploadSpeed))
			return true
		}
	}

	return false
}

func (e *Engine) Evaluate(ctx context.Context, clientUID uint, cfg *model.SeedingClientConfig) (*EvaluateResult, error) {
	return e.evaluateCore(ctx, clientUID, cfg, false, true)
}

func (e *Engine) DryRunEvaluate(ctx context.Context, clientUID uint, cfg *model.SeedingClientConfig) (int, error) {
	result, err := e.evaluateCore(ctx, clientUID, cfg, true, true)
	if err != nil {
		return 0, err
	}
	return result.Evaluated, nil
}

// EvaluateSharedPhases §59.670 刀3：配置级共享阶段（30min cron 入口——磁盘
// 保护/折扣刷新/pending 清理/评分清理）。任务阶段已剥离至 per-任务调度
// （EvaluateDueTasks）——定时配置只对任务本身生效〔用户定案〕·共享面
// 节奏不变（原全局 30min 行为保持）。
func (e *Engine) EvaluateSharedPhases(ctx context.Context, clientUID uint, cfg *model.SeedingClientConfig) (*EvaluateResult, error) {
	return e.evaluateCore(ctx, clientUID, cfg, false, false)
}

// EvaluateDueTasks §59.670 刀3：per-任务调度入口（1min tick 驱动——每任务
// 自带 eval_cron·到期才评估该任务的规则组〔含刀2 解除评估〕）。聚合：per
// config 一次 context（N 个到期任务共享拉取）。手动评估入口（Evaluate）
// 不受影响——全阶段语义保留。
func (e *Engine) EvaluateDueTasks(ctx context.Context) error {
	configs, err := e.ListConfigs(ctx)
	if err != nil {
		return err
	}
	now := time.Now()
	for _, cfg := range configs {
		e.evaluateDueSeedingTasks(ctx, cfg, now)
	}
	return nil
}

// seedingTaskMark §59.670 刀3：任务评估水位（client 归属+lastEval——
// 孤儿清理的隔离判据·下载域 taskEvalMark 同构）。
type seedingTaskMark struct {
	clientUID uint
	lastEval  time.Time
}

// evaluateDueSeedingTasks §59.670 刀3：单 client 的 per-任务到期评估
// （镜像下载域 evaluateDueTasks：到期判定+水位+孤儿键顺清+聚合评估）。
// eval_cron 空/非法回退 30min（存量行防御——与原全局节奏一致）。
func (e *Engine) evaluateDueSeedingTasks(ctx context.Context, cfg *model.SeedingClientConfig, now time.Time) {
	var tasks []model.RuleTask
	if err := e.db.WithContext(ctx).
		Where("client_uid = ? AND role = ?", cfg.ClientUID, model.RuleTaskRoleSeeding).
		Find(&tasks).Error; err != nil {
		// 附录A 副作用错误不静默——Warn 显性化（下载域同款）
		e.logger.Warn("seeding rule_tasks: query failed, skip this round",
			zap.Uint("client_uid", cfg.ClientUID), zap.Error(err))
		return
	}

	e.taskSchedsMu.Lock()
	var dueIDs []uint
	live := make(map[uint]bool, len(tasks))
	for i := range tasks {
		t := &tasks[i]
		live[t.ID] = true
		if !t.Enabled {
			continue
		}
		interval := cronToIntervalSeeding(t.EvalCron)
		if interval <= 0 {
			interval = 30 * time.Minute
		}
		mark, ok := e.taskScheds[t.ID]
		// 首次无水位=立即首评（任务新建即首评·下载域同语义）
		if !ok || mark.lastEval.IsZero() || now.Sub(mark.lastEval) >= interval {
			e.taskScheds[t.ID] = seedingTaskMark{clientUID: cfg.ClientUID, lastEval: now}
			dueIDs = append(dueIDs, t.ID)
		}
	}
	// 孤儿水位键顺清（任务已删——只清本 client 的键·防多 client 互清）
	for id, mark := range e.taskScheds {
		if mark.clientUID == cfg.ClientUID && !live[id] {
			delete(e.taskScheds, id)
		}
	}
	e.taskSchedsMu.Unlock()
	if len(dueIDs) == 0 {
		return
	}

	// 聚合：一次 context（N 个到期任务共享——taskRules 全组加载·按 ID 取用）
	ec, err := e.prepareEvaluateContext(ctx, cfg.ClientUID, cfg)
	if err != nil {
		e.logger.Warn("seeding due tasks: prepare context failed",
			zap.Uint("client_uid", cfg.ClientUID), zap.Error(err))
		return
	}
	if len(ec.records) == 0 {
		return
	}
	dueSet := make(map[uint]bool, len(dueIDs))
	for _, id := range dueIDs {
		dueSet[id] = true
	}

	// 跨任务 handled 合并（同轮到期多任务：组间首中即停——与原 evaluate
	// 全组循环同语义；跨轮各自评估=时间维度后达为终态〔用户哲学〕）
	result := &EvaluateResult{}
	handledHashes := make(map[string]bool)
	for _, tr := range ec.taskRules {
		if tr.task == nil || !dueSet[tr.task.ID] {
			continue
		}
		taskHandled := e.evaluateRulesPhase(ctx, ec, tr, false, result)
		for h := range taskHandled {
			handledHashes[h] = true
		}
	}
	if result.Evaluated > 0 || result.Paused > 0 || result.Deleted > 0 || result.Limited > 0 || result.Released > 0 || result.Errors > 0 {
		e.logger.Info("seeding rule tasks evaluated",
			zap.Uint("client_uid", cfg.ClientUID),
			zap.Int("due_tasks", len(dueIDs)),
			zap.Int("evaluated", result.Evaluated),
			zap.Int("paused", result.Paused),
			zap.Int("deleted", result.Deleted),
			zap.Int("limited", result.Limited),
			zap.Int("released", result.Released),
			zap.Int("errors", result.Errors))
	}
}

// cronToIntervalSeeding §59.670 刀3：刷流域侧 cron→interval（下载域
// cronToInterval 同构——internal 依赖方向：syncer 的私有函数不跨包引用·
// 刷流域独立实现〔评估器包内小函数·避免跨域耦合〕）。
func cronToIntervalSeeding(cron string) time.Duration {
	parts := strings.Fields(cron)
	if len(parts) != 5 {
		return 0
	}
	// 仅支持 */N 分钟粒度（任务评估节奏域——复杂 cron 交由回退 30min）
	if strings.HasPrefix(parts[0], "*/") {
		if n, err := strconv.Atoi(strings.TrimPrefix(parts[0], "*/")); err == nil && n > 0 && parts[1] == "*" && parts[2] == "*" && parts[3] == "*" && parts[4] == "*" {
			return time.Duration(n) * time.Minute
		}
	}
	return 0
}

func (e *Engine) evaluate(ctx context.Context, clientUID uint, cfg *model.SeedingClientConfig, dryRun bool) (*EvaluateResult, error) {
	return e.evaluateCore(ctx, clientUID, cfg, dryRun, true)
}

// evaluateCore §59.670 刀3：评估核心（includeTaskPhases 门控任务规则阶段——
// 手动/API 入口 true〔全阶段语义〕·30min 共享 cron false〔任务阶段已剥离〕）。
func (e *Engine) evaluateCore(ctx context.Context, clientUID uint, cfg *model.SeedingClientConfig, dryRun bool, includeTaskPhases bool) (*EvaluateResult, error) {
	ec, err := e.prepareEvaluateContext(ctx, clientUID, cfg)
	if err != nil {
		return nil, err
	}

	if len(ec.records) == 0 {
		e.logger.Debug("evaluate: no records to evaluate",
			zap.Uint("client_uid", clientUID))
		return &EvaluateResult{}, nil
	}

	e.logger.Debug("evaluate: starting cycle",
		zap.Uint("client_uid", clientUID),
		zap.Int("records", len(ec.records)),
		zap.Int("torrents_in_downloader", len(ec.torrentMap)),
		zap.Bool("dry_run", dryRun))

	result := &EvaluateResult{}
	cycleID := time.Now().Format("20060102-150405")

	if !dryRun && ec.cfg != nil && ec.cfg.DiskProtectEnabled && ec.cfg.MinDiskSpaceGB > 0 && ec.freeSpace >= 0 {
		minBytes := model.CalcDiskMinBytes(ec.cfg.MinDiskSpaceGB) // §59.735: 换算收口单点
		if ec.freeSpace >= minBytes {
			e.recoverDiskProtectPaused(ctx, ec.clientUID)
		} else {
			e.logger.Warn("disk_protect: insufficient disk space, flush will pause pushing new torrents",
				zap.Int64("freeSpace", ec.freeSpace),
				zap.Float64("minGB", ec.cfg.MinDiskSpaceGB))
		}
	}

	if !dryRun {
		e.refreshDiscountStatus(ctx, ec.records)
	}

	// §59.655 刀3：按任务分组规则阶段——每任务独立 rules phase（组内
	// 首中即停·跨任务后达终态=0b 继承）；handled 合并（任一任务处理过
	// →主循环评分清理跳过·外层语义不变）
	// §59.670 刀3：includeTaskPhases 门控——共享 cron 入口（false）跳过任务
	// 阶段〔任务节奏已剥离至 EvaluateDueTasks per-任务 cron——定时配置只
	// 对任务本身生效〕；手动/API 入口（true）保持全阶段。
	handledHashes := make(map[string]bool)
	if includeTaskPhases {
		for _, tr := range ec.taskRules {
			taskHandled := e.evaluateRulesPhase(ctx, ec, tr, dryRun, result)
			for h := range taskHandled {
				handledHashes[h] = true
			}
		}
	}

	for i := range ec.records {
		rec := &ec.records[i]

		if handledHashes[rec.InfoHash] {
			continue
		}

		if rec.Status == model.SeedingStatusPending {
			pendingMaxAge := 24 * time.Hour
			if rec.CreatedAt.Add(pendingMaxAge).Before(time.Now()) {
				if dryRun {
					result.Deleted++
					continue
				}
				e.logger.Info("pending timeout cleanup",
					zap.Uint("id", rec.ID),
					zap.String("info_hash", rec.InfoHash),
					zap.Uint("client_uid", rec.ClientUID),
					zap.Time("created_at", rec.CreatedAt),
				)
				ti := ec.torrentMap[rec.InfoHash]
				if ti != nil {
					if err := ec.client.DeleteTorrent(ctx, rec.InfoHash, true); err != nil {
						e.logger.Warn("pending timeout cleanup: failed to delete downloader torrent", zap.Error(err))
					}
					// Cascade delete companions for pending timeout
					if ec.torrentMap[rec.InfoHash] != nil {
						companions := FindRelatedByTagOrPath(ec.torrentMap[rec.InfoHash], ec.torrents, 1)
						for _, compHash := range companions {
							if err := ec.client.DeleteTorrent(ctx, compHash, false); err != nil {
								e.logger.Warn("pending cleanup: companion delete failed", zap.String("hash", compHash), zap.Error(err))
							}
						}
						e.markRelatedDeleted(ctx, companions, ec.clientUID, "pending_companion_cascade")
					}
				}
				if err := e.db.WithContext(ctx).Model(rec).Updates(map[string]interface{}{
					"status":         model.SeedingStatusDeleted,
					"last_action_by": "pending_timeout",
				}).Error; err != nil {
					e.logger.Warn("pending timeout cleanup: failed to update status", zap.Uint("id", rec.ID), zap.Error(err))
				}
				e.mu.Lock()
				delete(e.recordMap, recordKey(rec.ClientUID, rec.InfoHash))
				e.mu.Unlock()
				result.Deleted++
			}
			continue
		}

		candidate, evaluated, shouldCleanup := e.evaluateRecord(ctx, rec, ec, cycleID)
		if !evaluated {
			continue
		}

		result.Evaluated++

		if candidate == nil {
			continue
		}

		if !shouldCleanup {
			continue
		}

		if dryRun {
			result.Deleted++
			continue
		}

		ti := ec.torrentMap[rec.InfoHash]
		e.executeCleanup(ctx, rec, ti, ec, result)
	}

	if e.wsBroadcaster != nil && result.Deleted > 0 {
		e.wsBroadcaster.BroadcastWS("seeding.cleanup", map[string]interface{}{
			"client_id": clientUID,
			"deleted":   result.Deleted,
			"errors":    result.Errors,
		})
	}

	return result, nil
}

func (e *Engine) evaluateRulesPhase(ctx context.Context, ec *evaluateContext, tr *taskRuleGroup, dryRun bool, result *EvaluateResult) map[string]bool {
	handled := make(map[string]bool)
	if tr == nil || len(tr.rules) == 0 {
		return handled
	}

	now := time.Now()
	minSeedDur := 1 * time.Hour
	if ec.cfg != nil && ec.cfg.MinSeedHoursBeforeDelete > 0 {
		minSeedDur = time.Duration(ec.cfg.MinSeedHoursBeforeDelete * float64(time.Hour))
	}

	var seedingRecords []model.SeedingTorrentRecord
	for _, rec := range ec.records {
		ti := ec.torrentMap[rec.InfoHash]
		if ti == nil {
			continue
		}
		if rec.Status == model.SeedingStatusSeeding {
			if rec.FlushedAt != nil && now.Sub(*rec.FlushedAt) < minSeedDur {
				continue
			}
			seedingRecords = append(seedingRecords, rec)
		} else if rec.Status == model.SeedingStatusPausedRule && rec.LastActionBy == "disk_protect" {
			seedingRecords = append(seedingRecords, rec)
		} else if rec.Status == model.SeedingStatusPausedFreeEnd {
			seedingRecords = append(seedingRecords, rec)
		} else if rec.Status == model.SeedingStatusPausedRule {
			seedingRecords = append(seedingRecords, rec)
		}
	}
	if len(seedingRecords) == 0 {
		return handled
	}

	evaluator := NewRuleEvaluator(e.db, e.logger)
	matches := evaluator.MatchRules(ctx, tr.rules, seedingRecords, ec.torrentMap, ec.freeSpace, ec.totalSpace)

	for _, match := range matches {
		rule := match.Rule

		activeHashes := make(map[string]bool)
		var matchedIDs []uint
		for _, rec := range match.Records {
			activeHashes[rec.InfoHash] = true
			if e.fitTimer.MarkMatchedAndReturn(rule.ID, rec.InfoHash, now) {
				matchedIDs = append(matchedIDs, rec.ID)
			}
		}
		if len(matchedIDs) > 0 {
			e.db.WithContext(ctx).Model(&model.SeedingTorrentRecord{}).
				Where("id IN ? AND first_matched_at IS NULL", matchedIDs).
				Update("first_matched_at", now)
		}

		unmatchedHashes := e.fitTimer.ClearUnmatchedAndGet(rule.ID, activeHashes)
		if len(unmatchedHashes) > 0 {
			unmatchedIDs := make([]uint, 0)
			for _, hash := range unmatchedHashes {
				for _, rec := range seedingRecords {
					if rec.InfoHash == hash {
						unmatchedIDs = append(unmatchedIDs, rec.ID)
						break
					}
				}
			}
			if len(unmatchedIDs) > 0 {
				e.db.WithContext(ctx).Model(&model.SeedingTorrentRecord{}).
					Where("id IN ?", unmatchedIDs).
					Update("first_matched_at", nil)
			}
		}

		for i := range match.Records {
			rec := &match.Records[i]
			if handled[rec.InfoHash] {
				continue
			}
			if !e.fitTimer.IsFit(rule.ID, rec.InfoHash, rule.FitTime, now) {
				continue
			}
			var matchCtx *rul.Context
			if i < len(match.Contexts) {
				matchCtx = match.Contexts[i]
			}

			result.Evaluated++

			if dryRun {
				switch rule.Action {
				case "delete":
					result.Deleted++
				case "pause":
					result.Paused++
				case "limit_speed":
					result.Limited++
				}
				handled[rec.InfoHash] = true
				continue
			}

			ti := ec.torrentMap[rec.InfoHash]
			e.executeRuleAction(ctx, rec, ti, ec, &rule, tr.task, result, matchCtx)
			handled[rec.InfoHash] = true
		}
	}

	// §59.670 刀2：release 方向——trigger 未中（不在任何 match 集）的记录 ×
	// 限速类规则 × 解除条件命中 → releaseFitTimer（独立实例）→ executeRuleRelease
	// （实态门在执行器内部：未限 skip 无事发生/被限即清——终态哲学只看现状）。
	// trigger 已中的种子不评估解除（首中即停管辖权——发现 E 天然减少振荡面）。
	e.evaluateReleasesPhase(ctx, ec, tr, seedingRecords, matches, dryRun, result, now)

	return handled
}

// evaluateReleasesPhase §59.670 刀2：解除方向评估（镜像 matches 主循环——
// per 限速类规则 × per trigger-未中记录·候选集=seedingRecords 与 trigger 同源）。
// releaseFitTimer 生命周期：MarkMatched 首记/IsFit 保持门槛/ClearUnmatched
// 条件停命中即清；执行后不 RemoveRule（entry 留存语义=「条件持续命中
// FitTime 后·种子被限即解」——重复执行由实态门去重·无冗余 RPC）。
func (e *Engine) evaluateReleasesPhase(ctx context.Context, ec *evaluateContext, tr *taskRuleGroup, seedingRecords []model.SeedingTorrentRecord, matches []RuleMatch, dryRun bool, result *EvaluateResult, now time.Time) {
	// 限速类+解除条件+限速值 有效规则才参与（分派边界：Q3 对等指令只配对出现）
	hasRelease := false
	for _, r := range tr.rules {
		if rul.IsLimitAction(r.Action) && r.ReleaseConditions != "" && rul.ResolveRuleLimitBytes(&r) > 0 {
			hasRelease = true
			break
		}
	}
	if !hasRelease {
		return
	}

	// trigger 已中集合（含 FitTime 未满等待中的——match 即管辖）
	matchedHashes := make(map[string]bool)
	for _, match := range matches {
		for _, rec := range match.Records {
			matchedHashes[rec.InfoHash] = true
		}
	}

	evaluator := NewRuleEvaluator(e.db, e.logger)
	releaseMatches := evaluator.MatchReleases(ctx, tr.rules, seedingRecords, ec.torrentMap, ec.freeSpace, ec.totalSpace)
	for _, match := range releaseMatches {
		rl := match.Rule
		if !rul.IsLimitAction(rl.Action) || rl.ReleaseConditions == "" || rul.ResolveRuleLimitBytes(&rl) <= 0 {
			continue
		}
		releaseActive := make(map[string]bool)
		for i := range match.Records {
			rec := &match.Records[i]
			if matchedHashes[rec.InfoHash] {
				continue
			}
			ti := ec.torrentMap[rec.InfoHash]
			if ti == nil {
				continue
			}
			releaseActive[rec.InfoHash] = true
			if rl.FitTime > 0 {
				if !e.releaseFitTimer.IsFit(rl.ID, rec.InfoHash, rl.FitTime, now) {
					e.releaseFitTimer.MarkMatched(rl.ID, rec.InfoHash, now)
					continue
				}
			}
			if dryRun {
				result.Released++
				continue
			}
			e.executeRuleRelease(ctx, rec, ti, ec, &rl, result)
		}
		// 条件停命中即清计时（对齐 trigger 侧 ClearUnmatchedAndGet 语义）
		e.releaseFitTimer.ClearUnmatched(rl.ID, releaseActive)
	}
}

func (e *Engine) executeRuleAction(ctx context.Context, rec *model.SeedingTorrentRecord, ti *model.TorrentInfo, ec *evaluateContext, rule *model.DeleteRule, task *model.RuleTask, result *EvaluateResult, ruleCtx *rul.Context) {
	switch rule.Action {
	case "delete", "pause", "limit_speed":
		// §59.631 刀2：旧三动作保留域副作用形态（行为等价——域状态机在域侧）
		// §59.631 刀2 回归审核 B 修：旧三动作补 rule_executions 记录（引擎
		// 记录能力单点复用——域副作用形态保持·跨域历史覆盖面补齐）
		prevErr := result.Errors
		prevDel, prevPause, prevLimit := result.Deleted, result.Paused, result.Limited
		skipped := false
		skipReason := ""
		switch rule.Action {
		case "delete":
			skipped, skipReason = e.executeRuleDelete(ctx, rec, ti, ec, rule, ruleCtx, result)
		case "pause":
			e.executeRulePause(ctx, rec, ec, rule, result)
		case "limit_speed":
			e.executeRuleLimitSpeed(ctx, rec, ec, rule, result)
		}
		e.recordRuleExec(ctx, rec, ti, rule, task, result, skipped, skipReason, prevErr, prevDel, prevPause, prevLimit)
	default:
		// §59.631 刀2：七新动作族走统一分派引擎（resume/upload_limit/super_seeding/
		// set_category/set_tags/set_save_path/reannounce/recheck——种子级指令+执行记录）
		if e.actionExecutor == nil {
			e.actionExecutor = rul.NewActionExecutor(e.db, e.logger)
		}
		client := ec.client
		if client == nil {
			e.logger.Warn("rule action: client nil", zap.String("action", rule.Action))
			return
		}
		var allTorrents []*model.TorrentInfo
		for _, t := range ec.torrents {
			allTorrents = append(allTorrents, t)
		}
		var taskID uint
		var taskName string
		if task != nil {
			taskID = task.ID
			taskName = task.Name
		}
		res, reason := e.actionExecutor.ExecuteAction(ctx, rul.ActionInput{
			Client:      client,
			ClientUID:   rec.ClientUID,
			InfoHash:    rec.InfoHash,
			Name:        ti.Name,
			SavePath:    ti.SavePath,
			Rule:        rule,
			AllTorrents: allTorrents,
			Context:     ruleCtx,
			// §59.655 刀3：任务维度（rule_executions 可观测）
			TaskID:   taskID,
			TaskName: taskName,
		})
		if res == rul.ActionResultFail {
			result.Errors++
			e.logger.Warn("rule action failed（新动作族）",
				zap.String("hash", rec.InfoHash[:min(10, len(rec.InfoHash))]),
				zap.String("action", rule.Action),
				zap.String("reason", reason))
		} else {
			result.Evaluated++
		}
	}
}

// executeRuleDelete 返回值：skipped=true 时 reason 为跳过原因；
// skipped=false 时 reason 可携带删前复核失败原因（空=沿用通用失败描述）。
func (e *Engine) executeRuleDelete(ctx context.Context, rec *model.SeedingTorrentRecord, ti *model.TorrentInfo, ec *evaluateContext, rule *model.DeleteRule, ruleCtx *rul.Context, result *EvaluateResult) (skipped bool, reason string) {

	e.logger.Debug("executeRuleDelete: starting rule delete",
		zap.Uint("client_uid", rec.ClientUID),
		zap.String("info_hash", rec.InfoHash),
		zap.String("site_name", rec.SiteName),
		zap.String("rule_alias", rule.Alias),
		zap.Uint("rule_id", rule.ID),
		zap.Bool("delete_companions", rule.DeleteCompanions))

	if rule.ReannounceBefore && ti != nil {
		e.reannounceRuleBeforeDelete(ctx, ec.client, rec.InfoHash, rule)
	}

	// §59.803 删前复核（仅依赖站点删种字段的 delete 规则）：reannounce
	// 之后、真正下发删除之前——用下载器最新 tracker 消息重评估整条规则。
	if rul.NeedsPreDeleteRecheck(rule) {
		rechecker := rul.NewPreDeleteRechecker(e.db, e.logger)
		out := rechecker.Recheck(ctx, ec.client, rec.ClientUID, rec.InfoHash, rule, ruleCtx)
		switch out.Status {
		case rul.RecheckSignalGone, rul.RecheckConditionChanged:
			e.logger.Info("executeRuleDelete: skipped by pre-delete recheck",
				zap.Uint("client_uid", rec.ClientUID),
				zap.String("info_hash", rec.InfoHash),
				zap.String("rule_alias", rule.Alias),
				zap.String("reason", out.Reason))
			// 信号消失：同步当轮内存记录/上下文（防同轮重复匹配复核）；
			// 条件变化时保留 mark，不改内存 unregistered 值。
			if out.Status == rul.RecheckSignalGone {
				rec.Unregistered = false
				rec.UnregisteredMsg = ""
				for i := range ec.records {
					if ec.records[i].ClientUID == rec.ClientUID && strings.EqualFold(ec.records[i].InfoHash, rec.InfoHash) {
						ec.records[i].Unregistered = false
						ec.records[i].UnregisteredMsg = ""
					}
				}
			}
			return true, out.Reason
		case rul.RecheckQueryFailed:
			// 查询失败/超时/清 mark 失败 → fail-closed 不删、保留 mark；
			// 不置 delete_failed（避免绕过规则被评分清理路径直接删除）。
			result.Errors++
			e.logger.Warn("executeRuleDelete: blocked by pre-delete recheck failure",
				zap.Uint("client_uid", rec.ClientUID),
				zap.String("info_hash", rec.InfoHash),
				zap.String("rule_alias", rule.Alias),
				zap.String("reason", out.Reason))
			return false, out.Reason
		}
	}

	e.saveFinalTraffic(ctx, rec, ti)
	if err := e.deleteTorrentWithCompanions(ctx, ec, rec.InfoHash, true, rule.DeleteCompanions); err != nil {
		e.logger.Warn("rule delete failed",
			zap.String("infoHash", rec.InfoHash),
			zap.Bool("deleteCompanions", rule.DeleteCompanions),
			zap.Error(err))
		result.Errors++
		if usErr := e.UpdateStatus(ctx, rec.ID, model.SeedingStatusDeleteFailed, "rule:"+rule.Alias); usErr != nil {
			e.logger.Error("update rule delete fail status error", zap.Uint("id", rec.ID), zap.Error(usErr))
		}
		e.fitTimer.Remove(rec.InfoHash)
		// §59.670 刀2：种子消失·release 计时同步清（对齐 fitTimer 生命周期）
		e.releaseFitTimer.Remove(rec.InfoHash)
		return false, ""
	}
	e.logger.Info("executeRuleDelete: torrent deleted by rule",
		zap.Uint("client_uid", rec.ClientUID),
		zap.String("info_hash", rec.InfoHash),
		zap.String("site_name", rec.SiteName),
		zap.String("rule_alias", rule.Alias))
	if e.wsBroadcaster != nil {
		e.wsBroadcaster.BroadcastWS("seeding.deleted", map[string]interface{}{
			"info_hash":  rec.InfoHash,
			"site_name":  rec.SiteName,
			"rule_alias": rule.Alias,
			"client_id":  rec.ClientUID,
		})
	}
	if err := e.UpdateStatus(ctx, rec.ID, model.SeedingStatusDeleting, "rule:"+rule.Alias); err != nil {
		e.logger.Error("update rule delete status failed", zap.Uint("id", rec.ID), zap.Error(err))
	}
	result.Deleted++

	e.fitTimer.Remove(rec.InfoHash)
	// §59.670 刀2：种子消失·release 计时同步清（对齐 fitTimer 生命周期）
	e.releaseFitTimer.Remove(rec.InfoHash)
	return false, ""
}

func (e *Engine) executeRulePause(ctx context.Context, rec *model.SeedingTorrentRecord, ec *evaluateContext, rule *model.DeleteRule, result *EvaluateResult) {
	if err := ec.client.PauseTorrent(ctx, rec.InfoHash); err != nil {
		e.logger.Warn("rule pause failed",
			zap.String("infoHash", rec.InfoHash),
			zap.Error(err))
		result.Errors++
		return
	}
	if err := e.UpdateStatus(ctx, rec.ID, model.SeedingStatusPausedRule, "rule:"+rule.Alias); err != nil {
		e.logger.Error("update rule pause status failed", zap.Uint("id", rec.ID), zap.Error(err))
	}
	result.Paused++
	// §59.670 刀2（⑥顺修）：Remove→RemoveRule 精确清（原 hash 全清会误清
	// 其它规则的计时——A 暂停后 B 需重等 FitTime；种子仍在·仅本规则计时失效）。
	e.fitTimer.RemoveRule(rule.ID, rec.InfoHash)
}

func (e *Engine) executeRuleLimitSpeed(ctx context.Context, rec *model.SeedingTorrentRecord, ec *evaluateContext, rule *model.DeleteRule, result *EvaluateResult) {
	if rule.LimitSpeedBytes <= 0 {
		return
	}
	actionKey := "limit_speed:" + rule.Alias
	// §59.670 刀2：实态门替代 LastActionBy 门（只看现状——顺修两既有缺陷：
	// ①规则限速值修改后已限种子永远停旧值〔LastActionBy 按别名 skip·值变更
	// 不传播〕②跨规则解除/手动改限后自动收敛）。KB 归一吸收 tr 整除损失；
	// seedingRecords 全集 ti 非 nil（上游过滤保证）——nil 分支防御性放行。
	if ti := ec.torrentMap[rec.InfoHash]; ti != nil && ti.UploadLimit > 0 && ti.UploadLimit/1024 == rule.LimitSpeedBytes/1024 {
		return // 已限同值——目标态达成（不重发·⑬ 同治）
	}
	if err := ec.client.SetUploadLimit(ctx, rec.InfoHash, rule.LimitSpeedBytes); err != nil {
		e.logger.Warn("rule limit speed failed",
			zap.String("infoHash", rec.InfoHash),
			zap.Int64("limit", rule.LimitSpeedBytes),
			zap.Error(err))
		result.Errors++
		return
	}
	e.logger.Info("rule limited speed",
		zap.String("infoHash", rec.InfoHash),
		zap.Int64("limitBytes", rule.LimitSpeedBytes),
		zap.Uint("ruleID", rule.ID))
	e.fitTimer.RemoveRule(rule.ID, rec.InfoHash)
	if err := e.db.WithContext(ctx).Model(&model.SeedingTorrentRecord{}).
		Where("id = ?", rec.ID).
		Updates(map[string]interface{}{
			"last_action_by": actionKey,
			"updated_at":     time.Now(),
		}).Error; err != nil {
		e.logger.Warn("update limit_speed action_by failed", zap.Uint("id", rec.ID), zap.Error(err))
	}
	result.Limited++
}

// executeRuleRelease §59.670 刀2：解除方向执行（刷流域自有执行器族——对齐
// delete/pause/limit_speed 模式：指令+日志+域状态列·不走 ActionExecutor）。
// 实态门：ti 无判据放行（§59.652 哲学——防门自身假阴性）；未限 skip
// （无事发生·不计数不写状态——防冗余 RPC）。
func (e *Engine) executeRuleRelease(ctx context.Context, rec *model.SeedingTorrentRecord, ti *model.TorrentInfo, ec *evaluateContext, rule *model.DeleteRule, result *EvaluateResult) {
	if ti != nil && ti.UploadLimit <= 0 {
		return
	}
	if err := ec.client.ClearUploadLimit(ctx, rec.InfoHash); err != nil {
		e.logger.Warn("rule release limit failed",
			zap.String("infoHash", rec.InfoHash),
			zap.Error(err))
		result.Errors++
		return
	}
	e.logger.Info("rule released upload limit",
		zap.String("infoHash", rec.InfoHash),
		zap.Uint("ruleID", rule.ID),
		zap.String("rule_alias", rule.Alias))
	result.Released++
	// LastActionBy 写 clear_limit:别名（纯可观测「被谁解的」——限速门已实态化
	// 此写非判据；与 limit_speed:别名 形态对偶）。
	if err := e.db.WithContext(ctx).Model(&model.SeedingTorrentRecord{}).
		Where("id = ?", rec.ID).
		Updates(map[string]interface{}{
			"last_action_by": "clear_limit:" + rule.Alias,
			"updated_at":     time.Now(),
		}).Error; err != nil {
		e.logger.Warn("update release action_by failed", zap.Uint("id", rec.ID), zap.Error(err))
	}
}

func (e *Engine) reannounceRuleBeforeDelete(ctx context.Context, client model.DownloaderClient, infoHash string, rule *model.DeleteRule) bool {
	retries := rule.ReannounceRetries
	if retries <= 0 {
		retries = 2
	}
	interval := time.Duration(rule.ReannounceIntervalMs) * time.Millisecond
	if interval <= 0 {
		interval = 3 * time.Second
	}

	for i := 0; i < retries; i++ {
		if ctx.Err() != nil {
			return false
		}
		if err := client.Reannounce(ctx, infoHash); err != nil {
			e.logger.Debug("rule reannounce failed",
				zap.String("infoHash", infoHash),
				zap.Int("attempt", i+1),
				zap.Error(err))
			continue
		}

		select {
		case <-ctx.Done():
			return false
		case <-time.After(interval):
		}

		ti, err := client.GetTorrentByHash(ctx, infoHash)
		if err != nil || ti == nil {
			continue
		}
		if ti.NumIncomplete > 0 || ti.UploadSpeed > 0 {
			e.logger.Info("rule reannounce before delete: peers still active, stats reported",
				zap.String("infoHash", infoHash),
				zap.Int("leechers", ti.NumIncomplete),
				zap.Int64("uploadSpeed", ti.UploadSpeed))
			return true
		}
	}

	return false
}

// recordRuleExec §59.631 刀2 回归审核 B 修：旧三动作的执行记录（rule_executions
// 跨域历史覆盖面——七新动作走引擎自带记录·旧三域副作用形态此处补齐）。
func (e *Engine) recordRuleExec(ctx context.Context, rec *model.SeedingTorrentRecord, ti *model.TorrentInfo, rule *model.DeleteRule, task *model.RuleTask, result *EvaluateResult, skipped bool, recheckReason string, prevErr int, prevDel, prevPause, prevLimit int) {
	if e.db == nil || rule == nil || rec == nil {
		return
	}
	_ = prevErr
	resultStr := "ok"
	reason := ""
	if skipped {
		resultStr = "skip"
		reason = recheckReason
	} else {
		ok := true
		switch rule.Action {
		case "delete":
			if result.Deleted <= prevDel {
				ok = false
				reason = recheckReason
				if reason == "" {
					reason = "delete failed（域状态机未推进——详见引擎日志）"
				}
			}
		case "pause":
			if result.Paused <= prevPause {
				ok, reason = false, "pause failed（域状态机未推进）"
			}
		case "limit_speed":
			if result.Limited <= prevLimit {
				// limit_speed 幂等防抖（LastActionBy actionKey 已执行过跳过——非失败）
				if rec.LastActionBy == "limit_speed:"+rule.Alias {
					return // 幂等跳过——不记录（防抖语义·非执行）
				}
				ok, reason = false, "limit_speed failed（域状态机未推进）"
			}
		}
		if !ok {
			resultStr = "fail"
		}
	}
	name := ""
	hash := rec.InfoHash
	if ti != nil {
		name = ti.Name
	}
	var taskID uint
	var taskName string
	if task != nil {
		taskID = task.ID
		taskName = task.Name
	}
	exec := &model.RuleExecution{
		TaskID:      taskID,
		TaskName:    taskName,
		RuleID:      rule.ID,
		RuleAlias:   rule.Alias,
		ClientUID:   rec.ClientUID,
		InfoHash:    hash,
		TorrentName: name,
		Action:      rule.Action,
		Result:      resultStr,
		Reason:      reason,
		RepeatCount: 1,
	}

	// §59.656 刀3：节流——同日同键不 INSERT·UPDATE repeat_count+1
	// 〔与 ActionExecutor 的 recordExecution 同款——两域统一〕
	// §59.803: 节流键含 result（skip/fail/ok 各计各的轨迹）。
	today := util.LocalDayStart(time.Now()) // §59.656 刀3：日界——16 篇 V-01 门禁
	tomorrow := today.Add(24 * time.Hour)

	var existing model.RuleExecution
	err := e.db.WithContext(ctx).
		Where("info_hash = ? AND rule_id = ? AND action = ? AND result = ? AND task_id = ? AND created_at >= ? AND created_at < ?",
			hash, rule.ID, rule.Action, resultStr, taskID, today, tomorrow).
		First(&existing).Error

	if err == nil {
		// 当日同键 → repeat_count+1
		if err := e.db.WithContext(ctx).Model(&model.RuleExecution{}).
			Where("id = ?", existing.ID).
			Update("repeat_count", gorm.Expr("repeat_count + 1")).Error; err != nil {
			e.logger.Warn("rule exec throttle update failed", zap.Error(err))
		}
		return
	}

	if err := e.db.WithContext(ctx).Create(exec).Error; err != nil {
		e.logger.Warn("rule exec record failed", zap.Error(err))
	}
}
