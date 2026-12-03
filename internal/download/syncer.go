package download

import (
	"context"
	"fmt"
	"net/url"
	"path/filepath"
	"strings"
	"time"

	"github.com/ranfish/pt-forward/internal/client"
	"github.com/ranfish/pt-forward/internal/model"
	"github.com/ranfish/pt-forward/internal/rule"
	"github.com/ranfish/pt-forward/internal/site"
	"github.com/ranfish/pt-forward/internal/setting"
	"github.com/ranfish/pt-forward/internal/util"
	"go.uber.org/zap"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type Syncer struct {
	db         *gorm.DB
	repo       *Repository
	clientMgr  *client.Manager
	ruleModule *rule.Module
	fitTimer   *rule.FitTimer
	runtimeCfg *setting.RuntimeConfig
	logger     *zap.Logger
	schedules  map[uint]*clientSchedule // §59.251: 键=client UID
	// §59.603 刀3: hidden 化重算回调（闭包注入——§59.577 SetGroupKindChecker
	// 先例·main 装配期注入 api 层 ReclassifyByHashes；nil 容忍——单测）
	onHiddenReclassify func(ctx context.Context, hashes []string)
	// §59.631 刀2：统一动作分派引擎（lazy 构造）
	actionExecutor *rule.ActionExecutor
}

// SetOnHiddenReclassify §59.603 刀3: hidden 化重算回调注入（nil 容忍）。
func (s *Syncer) SetOnHiddenReclassify(f func(ctx context.Context, hashes []string)) {
	s.onHiddenReclassify = f
}

type clientSchedule struct {
	lastSync     time.Time
	lastEval     time.Time
	lastTransfer time.Time
}

func NewSyncer(db *gorm.DB, clientMgr *client.Manager, runtimeCfg *setting.RuntimeConfig, logger *zap.Logger) *Syncer {
	return &Syncer{
		db:         db,
		repo:       NewRepository(db),
		clientMgr:  clientMgr,
		ruleModule: rule.NewModule(db),
		fitTimer:   rule.NewFitTimer(),
		runtimeCfg: runtimeCfg,
		logger:     logger,
		schedules:  make(map[uint]*clientSchedule),
	}
}

func (s *Syncer) Run(ctx context.Context) {
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()

	s.restoreFitTimer(ctx)
	s.logger.Info("download syncer started")
	s.runOnce(ctx)

	for {
		select {
		case <-ctx.Done():
			s.logger.Info("download syncer stopped")
			return
		case <-ticker.C:
			s.runOnce(ctx)
		}
	}
}

func (s *Syncer) runOnce(ctx context.Context) {
	now := time.Now()
	clientUIDs := s.clientMgr.ListClients()

	for _, clientUID := range clientUIDs {
		c, err := s.clientMgr.Get(clientUID)
		if err != nil {
			continue
		}
		if c.GetRole() == "seeding" {
			continue
		}

		sched := s.schedules[clientUID]
		if sched == nil {
			sched = &clientSchedule{}
			s.schedules[clientUID] = sched
		}

		var cfg model.SeedingClientConfig
		hasCfg := s.db.WithContext(ctx).Where("client_uid = ? AND role = ?", clientUID, "download").First(&cfg).Error == nil

		syncInterval := 20 * time.Second
		evalInterval := 30 * time.Second
		transferInterval := 20 * time.Second

		if hasCfg {
			if d := cronToInterval(cfg.MainDataCron); d > 0 {
				syncInterval = d
			}
			if d := cronToInterval(cfg.AutoDeleteCron); d > 0 {
				evalInterval = d
			}
		}

		if sched.lastSync.IsZero() || now.Sub(sched.lastSync) >= syncInterval {
			s.syncClient(ctx, c)
			sched.lastSync = now
		}

		if hasCfg && cfg.Enabled && (sched.lastEval.IsZero() || now.Sub(sched.lastEval) >= evalInterval) {
			s.evaluateClientRules(ctx, c, &cfg)
			sched.lastEval = now
		}

		if sched.lastTransfer.IsZero() || now.Sub(sched.lastTransfer) >= transferInterval {
			s.processClientTransfers(ctx, clientUID)
			sched.lastTransfer = now
		}
	}
}

func cronToInterval(cron string) time.Duration {
	parts := splitCSVSpace(cron)
	if len(parts) < 5 {
		return 0
	}

	// "*/N * * * *" → every N seconds
	if len(parts[0]) > 2 && parts[0][:2] == "*/" {
		if n, err := parseSimpleInt(parts[0][2:]); err == nil && n > 0 {
			return time.Duration(n) * time.Second
		}
	}

	// "0 */N * * * *" → every N minutes
	if parts[0] == "0" && len(parts[1]) > 2 && parts[1][:2] == "*/" {
		if n, err := parseSimpleInt(parts[1][2:]); err == nil && n > 0 {
			return time.Duration(n) * time.Minute
		}
	}

	// "0 0 */N * * *" → every N hours
	if parts[0] == "0" && parts[1] == "0" && len(parts[2]) > 2 && parts[2][:2] == "*/" {
		if n, err := parseSimpleInt(parts[2][2:]); err == nil && n > 0 {
			return time.Duration(n) * time.Hour
		}
	}

	return 0
}

func parseSimpleInt(s string) (int, error) {
	if s == "" {
		return 0, fmt.Errorf("empty")
	}
	n := 0
	for _, c := range s {
		if c < '0' || c > '9' {
			return 0, fmt.Errorf("not a number")
		}
		n = n*10 + int(c-'0')
	}
	return n, nil
}

func splitCSVSpace(s string) []string {
	var result []string
	current := ""
	for _, c := range s {
		if c == ' ' || c == '\t' {
			if current != "" {
				result = append(result, current)
				current = ""
			}
		} else {
			current += string(c)
		}
	}
	if current != "" {
		result = append(result, current)
	}
	return result
}

func (s *Syncer) restoreFitTimer(ctx context.Context) {
	var tasks []model.DownloadTask
	s.db.WithContext(ctx).
		Where("first_matched_at IS NOT NULL AND status != ?", model.DownloadStatusDeleted).
		Find(&tasks)
	for _, t := range tasks {
		s.fitTimer.MarkMatched(0, t.InfoHash, *t.FirstMatchedAt)
	}
	if len(tasks) > 0 {
		s.logger.Info("fit timer restored", zap.Int("entries", len(tasks)))
	}
}

func (s *Syncer) syncClient(ctx context.Context, c model.DownloaderClient) {
	clientUID := c.GetID()

	torrents, err := c.GetAllTorrents(ctx)
	if err != nil {
		s.logger.Warn("failed to get torrents from client",
			zap.Uint("client_uid", clientUID),
			zap.Error(err))
		return
	}

	// 同步种子快照（含 save_path，用于种子配置页路径选择）
	s.syncSnapshots(ctx, clientUID, torrents)

	torrentMap := make(map[string]*model.TorrentInfo, len(torrents))
	for _, t := range torrents {
		torrentMap[t.Hash] = t
	}

	existingHashes, err := s.repo.FindExistingHashes(ctx, clientUID)
	if err != nil {
		s.logger.Debug("failed to get existing hashes",
			zap.Uint("client_uid", clientUID),
			zap.Error(err))
		return
	}

	for hash, ti := range torrentMap {
		if existingHashes[hash] {
			s.updateTaskProgress(ctx, clientUID, ti)
		} else {
			s.importTask(ctx, clientUID, ti)
		}
	}

	for hash := range existingHashes {
		if _, ok := torrentMap[hash]; !ok {
			task, err := s.repo.FindByClientAndHash(ctx, clientUID, hash)
			if err == nil && task != nil && task.Status != model.DownloadStatusDeleted {
				if err := s.repo.MarkDeleted(ctx, task.ID, "external"); err != nil {
					s.logger.Warn("MarkDeleted failed", zap.Uint("id", task.ID), zap.Error(err))
				}
				s.logger.Info("task auto-deleted (torrent removed externally)",
					zap.Uint("id", task.ID),
					zap.Uint("client_uid", clientUID),
					zap.String("hash", hash))
			}
		}
	}
}

// syncSnapshots 将下载器全量种子同步到 torrent_snapshots 表（含 save_path）。
// UPSERT by (hash, client_id)，消失的种子标记 is_hidden=true。
func (s *Syncer) syncSnapshots(ctx context.Context, clientUID uint, torrents []*model.TorrentInfo) {
	now := time.Now()
	seenHashes := make(map[string]bool, len(torrents))

	// §59.144: 空≠跳过——下载器清空（0 种子）恰恰意味着全部消失，必须走到
	// 尾部 hidden 标记（原早退致 QB0 清空后残留快照永冻 is_hidden=0，
	// 真人快打2 残留簇混入 ready 计数实锤）。UPSERT 循环对空列表天然无操作。
	records := make([]model.TorrentSnapshot, 0, len(torrents))
	for _, t := range torrents {
		seenHashes[t.Hash] = true
		// §59.44: 路径规范化——TR 上报可能带尾斜杠（"PT6/SSD/" vs "PT6/SSD"），
		// 字符串差异会劈裂三元组资源键，Clean 统一形态
		records = append(records, model.TorrentSnapshot{
			Hash:          t.Hash,
			ClientUID:     clientUID,
			Name:          t.Name,
			SavePath:      filepath.Clean(t.SavePath),
			Size:          t.TotalSize,
			State:         t.State,
			Progress:      t.Progress,
			Uploaded:      t.Uploaded,
			IsHidden:      false,
			LastSeen:      now,
			Comment:       t.Comment,                                     // §59.61: 簇直达判据凭证
			TrackerDomain: firstTrackerHost(t.TrackerURL, t.TrackerURLs), // §59.296: 下载来源站首域
		})
	}

	for i := range records {
		s.db.WithContext(ctx).Clauses(clause.OnConflict{
			Columns: []clause.Column{
				{Name: "hash"}, {Name: "client_uid"},
			},
			DoUpdates: clause.AssignmentColumns([]string{
				"name", "save_path", "size", "state", "progress", "uploaded",
				"is_hidden", "last_seen", "updated_at", "comment", // §59.61
				"tracker_domain", // §59.296
			}),
		}).Create(&records[i])
	}

	// §59.603 刀3: hidden 化触发物化重算（判定输入变化：幸存行选择/簇 metas
	// hash 集变化）——hidden 化行做种子行（扩簇子查询经 hash→三元组·判定
	// 重新选幸存行）。防陈旧值残留（GTR 案根族：hidden 化无钩）。
	hiddenQ := s.db.WithContext(ctx).Model(&model.TorrentSnapshot{}).
		Where("client_uid = ? AND last_seen < ? AND is_hidden = ?", clientUID, now, false)
	var hiding []string
	hiddenQ.Pluck("hash", &hiding)

	s.db.WithContext(ctx).Model(&model.TorrentSnapshot{}).
		Where("client_uid = ? AND last_seen < ? AND is_hidden = ?", clientUID, now, false).
		Update("is_hidden", true)

	if s.onHiddenReclassify != nil && len(hiding) > 0 {
		s.onHiddenReclassify(ctx, hiding)
	}
}

// torrentStatusOf §59.508 刀1: 种子状态判定单点（updateTaskProgress 与
// importTask 双消费——此前两处各自 IsPaused 优先分支同型缺陷）。
// 完成优先于暂停：qb「完成」态（stoppedUP=进度100%+暂停）判 completed
// ——完成是事实·暂停是临时状态，完成的暂停种应进转移链。
func torrentStatusOf(ti *model.TorrentInfo) (string, float64) {
	progress := ti.Progress * 100
	switch {
	case ti.IsFinished:
		return model.DownloadStatusCompleted, 100
	case ti.IsPaused:
		return model.DownloadStatusPaused, progress
	case ti.Error != "":
		return model.DownloadStatusError, progress
	default:
		return model.DownloadStatusDownloading, progress
	}
}

func (s *Syncer) updateTaskProgress(ctx context.Context, clientUID uint, ti *model.TorrentInfo) {
	task, err := s.repo.FindByClientAndHash(ctx, clientUID, ti.Hash)
	if err != nil || task == nil {
		return
	}

	status, progress := torrentStatusOf(ti)

	if task.Status == model.DownloadStatusDeleted {
		return
	}

	if task.Status == status && task.Progress == progress && task.UploadSpeed == ti.UploadSpeed {
		return
	}

	updates := map[string]interface{}{
		"status":         status,
		"progress":       progress,
		"error_message":  ti.Error,
		"upload_speed":   ti.UploadSpeed,
		"download_speed": ti.DownloadSpeed,
		"ratio":          ti.Ratio,
		"uploaded":       ti.Uploaded,
		"num_seeds":      ti.NumComplete,
		"num_peers":      ti.NumIncomplete,
	}

	if status == model.DownloadStatusCompleted && task.Status != model.DownloadStatusCompleted {
		updates["completed_at"] = time.Now()
		s.logger.Info("download completed",
			zap.Uint("id", task.ID),
			zap.Uint("client_uid", clientUID),
			zap.String("name", ti.Name))
	}

	if err := s.repo.UpdateProgress(ctx, task.ID, updates); err != nil {
		s.logger.Warn("UpdateProgress failed", zap.Uint("id", task.ID), zap.Error(err))
	}
}

func (s *Syncer) importTask(ctx context.Context, clientUID uint, ti *model.TorrentInfo) {
	// §55.14 阶段4：RSS 推送的种子已由 seedingEngine 管（seeding_torrent_records），
	// 跳过导入避免双轨（record + download_task 重叠）
	var recordCount int64
	s.db.WithContext(ctx).Model(&model.SeedingTorrentRecord{}).
		Where("client_uid = ? AND info_hash = ? AND status NOT IN ?", clientUID, ti.Hash,
			[]string{string(model.SeedingStatusDeleted), string(model.SeedingStatusArchived)}).
		Count(&recordCount)
	if recordCount > 0 {
		return
	}

	task := &model.DownloadTask{
		Source:      "import",
		ClientUID:   clientUID,
		InfoHash:    ti.Hash,
		TorrentName: ti.Name,
		SavePath:    ti.SavePath,
		TotalSize:   ti.TotalSize,
		Category:    ti.Category,
		Status:      model.DownloadStatusDownloading,
		Progress:    ti.Progress * 100,
	}

	if ti.IsFinished {
		task.Status = model.DownloadStatusCompleted
		task.Progress = 100
	} else if ti.IsPaused { // §59.508 刀1: 完成优先于暂停（同 torrentStatusOf 单点语义）
		task.Status = model.DownloadStatusPaused
	}
	if ti.Error != "" {
		task.Status = model.DownloadStatusError
		task.ErrorMessage = ti.Error
	}

	if err := s.repo.Create(ctx, task); err != nil {
		s.logger.Debug("failed to import task",
			zap.Uint("client_uid", clientUID),
			zap.String("hash", ti.Hash),
			zap.Error(err))
		return
	}

	s.logger.Info("task auto-imported",
		zap.Uint("id", task.ID),
		zap.Uint("client_uid", clientUID),
		zap.String("name", ti.Name))
}

func (s *Syncer) processClientTransfers(ctx context.Context, clientUID uint) {
	// §59.508 刀1: 未配转移目标的客户端整体跳过（对齐 record 链纯跳过
	// 语义——旧版查询捞到 completed 任务后经 processTransfer :523 标
	// transferred 假账，配置恢复后存量永不转移；且防空捞每轮白查）。
	if c, gerr := s.clientMgr.Get(clientUID); gerr == nil && c != nil && c.GetTransferTargetUID() == 0 {
		return
	}
	var tasks []model.DownloadTask
	query := s.db.WithContext(ctx).
		Where("status = ? AND transfer_status != ? AND client_uid = ?",
			model.DownloadStatusCompleted,
			model.TransferStatusTransferred,
			clientUID)

	if cooldown := s.runtimeCfg.GetInt(ctx, setting.KeyTransferCooldownSeconds); cooldown > 0 {
		cutoff := time.Now().Add(-time.Duration(cooldown) * time.Second).UTC().Format("2006-01-02 15:04:05")
		query = query.Where("(completed_at IS NULL OR datetime(completed_at) < datetime(?))", cutoff)
	}

	query.Find(&tasks)

	for _, task := range tasks {
		s.processTransfer(ctx, &task)
	}

	// §55.16 修复 §55.14 副作用：role≠seeding 的 RSS 种子走 seeding record（不进 download_task），
	// 补一条 record 转移源，让下载器级 transferTargetId 对这类种子也生效
	s.processRecordTransfers(ctx, clientUID)
}

// processRecordTransfers 处理 role≠seeding 的 seeding record 的下载器级转移（§55.16 修复 §55.14 副作用）。
// §55.14 统一引擎让 role≠seeding 种子走 seeding_torrent_records（不建 download_task），但
// processClientTransfers 原本只查 download_task → 下载器级 transferTargetId 永不触发。
// 此函数补这条链路：对 role≠seeding AND auto_transfer=false（订阅没配转移，由下载器级兜底）
// AND 下载器配了 transferTargetId 的 record，完成后转移到 transferTargetId。
// auto_transfer=true 的由订阅级 transferRecord 处理（§55.11 协调，互斥不重复）。
func (s *Syncer) processRecordTransfers(ctx context.Context, clientUID uint) {
	sourceClient, err := s.clientMgr.Get(clientUID)
	if err != nil || sourceClient == nil {
		return
	}
	if sourceClient.GetRole() == "seeding" {
		return // 下载器级转移是 /downloads 体系职责，不碰刷流
	}
	targetUID := sourceClient.GetTransferTargetUID()
	if targetUID == 0 {
		return // 下载器没配转移目标
	}
	targetClient, err := s.clientMgr.Get(targetUID)
	if err != nil || targetClient == nil {
		s.logger.Warn("record transfer: target client unavailable",
			zap.Uint("source", clientUID), zap.Uint("target", targetUID), zap.Error(err))
		return
	}

	var records []model.SeedingTorrentRecord
	s.db.WithContext(ctx).
		Where("client_uid = ? AND role != ? AND status = ? AND auto_transfer = ?",
			clientUID, "seeding", model.SeedingStatusSeeding, false).
		Find(&records)

	for i := range records {
		rec := &records[i]
		ti, err := sourceClient.GetTorrentByHash(ctx, rec.InfoHash)
		if err != nil || ti == nil {
			continue
		}
		if ti.Progress < 1.0 {
			continue // 未完成，跳过
		}

		// DB 层 CAS seeding→transferring（防 syncer 下轮与订阅级 transferRecord 并发）
		res := s.db.WithContext(ctx).Model(&model.SeedingTorrentRecord{}).
			Where("id = ? AND status = ?", rec.ID, model.SeedingStatusSeeding).
			Update("status", model.SeedingStatusTransferring)
		if res.Error != nil || res.RowsAffected == 0 {
			continue // 已被别处改状态，跳过
		}

		result, transferErr := client.TransferTorrent(ctx, sourceClient, targetClient, rec.InfoHash)
		if transferErr != nil {
			s.logger.Warn("record transfer: failed",
				zap.Uint("source", clientUID), zap.Uint("target", targetUID),
				zap.String("hash", rec.InfoHash), zap.Error(transferErr))
			s.db.WithContext(ctx).Model(&model.SeedingTorrentRecord{}).
				Where("id = ?", rec.ID).Update("status", model.SeedingStatusSeeding)
			continue
		}

		if err := sourceClient.DeleteTorrent(ctx, rec.InfoHash, false); err != nil {
			s.logger.Warn("record transfer: delete source failed (target already added)",
				zap.String("hash", rec.InfoHash), zap.Error(err))
		}

		s.db.WithContext(ctx).Model(&model.SeedingTorrentRecord{}).
			Where("id = ?", rec.ID).Update("status", model.SeedingStatusDeleted)

		s.logger.Info("record transfer: completed",
			zap.Uint("source", clientUID), zap.Uint("target", targetUID),
			zap.String("hash", rec.InfoHash),
			zap.Bool("duplicate", result.IsDuplicate))
	}
}

func (s *Syncer) processTransfer(ctx context.Context, task *model.DownloadTask) {
	// §55.11 协调：订阅级转移优先。若该种子被 seeding record 标记 AutoTransfer，由 transferRecord 处理，syncer 跳过。
	var seedingManaged int64
	s.db.WithContext(ctx).Model(&model.SeedingTorrentRecord{}).
		Where("client_uid = ? AND info_hash = ? AND auto_transfer = ? AND status IN ?",
			task.ClientUID, task.InfoHash, true,
			[]string{string(model.SeedingStatusSeeding), string(model.SeedingStatusTransferring)}).
		Count(&seedingManaged)
	if seedingManaged > 0 {
		s.logger.Debug("transfer: skipped (managed by subscription-level transfer)",
			zap.Uint("id", task.ID), zap.String("hash", task.InfoHash))
		return
	}

	sourceClient, err := s.clientMgr.Get(task.ClientUID)
	if err != nil {
		s.logger.Warn("transfer: source client unavailable",
			zap.Uint("id", task.ID), zap.Uint("client_uid", task.ClientUID), zap.Error(err))
		return
	}

	targetUID := sourceClient.GetTransferTargetUID()
	if targetUID == 0 {
		// §59.508 刀2: 对齐 record 链纯跳过语义——未配目标不标记。
		// 旧版此处标 transferred 假账（transfer_client_uid=0 无注入）：
		// 配置恢复后查询条件 transfer_status != 'transferred' 排除
		// → 存量永不转移（65 环境 71 颗卡死案）。正常路径已被
		// processClientTransfers 前置过滤拦截，此处为防御层。
		return
	}

	targetClient, err := s.clientMgr.Get(targetUID)
	if err != nil {
		s.logger.Warn("transfer: target client unavailable",
			zap.Uint("id", task.ID), zap.Uint("target", targetUID), zap.Error(err))
		if uerr := s.repo.UpdateTransfer(ctx, task.ID, model.TransferStatusFailed, targetUID, ""); uerr != nil {
			s.logger.Warn("UpdateTransfer failed", zap.Uint("id", task.ID), zap.Error(uerr))
		}
		return
	}

	if task.TransferStatus != model.TransferStatusPartial {
		if err := s.repo.UpdateTransfer(ctx, task.ID, model.TransferStatusTransferring, targetUID, ""); err != nil {
			s.logger.Warn("UpdateTransfer failed", zap.Uint("id", task.ID), zap.Error(err))
		}

		result, err := client.TransferTorrent(ctx, sourceClient, targetClient, task.InfoHash)
		if err != nil {
			s.logger.Error("transfer: failed",
				zap.Uint("id", task.ID), zap.Uint("target", targetUID), zap.Error(err))
			if uerr := s.repo.UpdateTransfer(ctx, task.ID, model.TransferStatusFailed, targetUID, ""); uerr != nil {
				s.logger.Warn("UpdateTransfer failed", zap.Uint("id", task.ID), zap.Error(uerr))
			}
			return
		}

		if result.IsDuplicate {
			s.logger.Info("transfer: target already has torrent (skip add)",
				zap.Uint("id", task.ID),
				zap.Uint("target", targetUID),
				zap.String("hash", result.InfoHash))
		} else {
			s.logger.Info("transfer: added to target",
				zap.Uint("id", task.ID),
				zap.Uint("target", targetUID),
				zap.String("new_hash", result.InfoHash))
		}

		if err := s.repo.UpdateTransfer(ctx, task.ID, model.TransferStatusTransferring, targetUID, result.InfoHash); err != nil {
			s.logger.Warn("UpdateTransfer failed", zap.Uint("id", task.ID), zap.Error(err))
		}
		task.TransferHash = result.InfoHash
	}

	if err := sourceClient.DeleteTorrent(ctx, task.InfoHash, false); err != nil {
		s.logger.Warn("transfer: delete from source failed (partial)",
			zap.Uint("id", task.ID), zap.Error(err))
		if uerr := s.repo.UpdateTransfer(ctx, task.ID, model.TransferStatusPartial, targetUID, task.TransferHash); uerr != nil {
			s.logger.Warn("UpdateTransfer failed", zap.Uint("id", task.ID), zap.Error(uerr))
		}
		return
	}

	if err := s.repo.UpdateTransfer(ctx, task.ID, model.TransferStatusTransferred, targetUID, task.TransferHash); err != nil {
		s.logger.Warn("UpdateTransfer failed", zap.Uint("id", task.ID), zap.Error(err))
	}
	if err := s.repo.UpdateClientAndHash(ctx, task.ID, targetUID, task.TransferHash); err != nil {
		s.logger.Warn("UpdateClientAndHash failed", zap.Uint("id", task.ID), zap.Error(err))
	}

	s.logger.Info("transfer: completed",
		zap.Uint("id", task.ID),
		zap.Uint("source_uid", task.ClientUID),
		zap.Uint("target", targetUID))
}

func (s *Syncer) evaluateClientRules(ctx context.Context, c model.DownloaderClient, cfg *model.SeedingClientConfig) {
	name := c.GetName()
	now := time.Now()

	ruleIDs := splitRuleIDs(cfg.DeleteRuleIDs)
	if len(ruleIDs) == 0 {
		return
	}

	rules, err := s.ruleModule.ListRulesByIDs(ctx, ruleIDs)
	if err != nil || len(rules) == 0 {
		return
	}

	torrents, err := c.GetAllTorrents(ctx)
	if err != nil {
		return
	}

	var rulePtrs []*model.DeleteRule
	for i := range rules {
		rulePtrs = append(rulePtrs, &rules[i])
	}

	// §59.631 刀4：下载域 Context 补齐——缺口② siteName（tracker 归一 TrackerMatcher）
	// +缺口③ scope（managed=DownloadTask 存在性判据·对齐刷流任务表模式）+
	// PublishedTime enrich（批量查 ResultRecord 最早成功发布时刻）。
	trackerMatcher := site.NewTrackerMatcher(s.db)
	// scope=managed：只评估 DownloadTask 在管的种子（「仅 PT-Forward 推送」语义
	// 落地——原配置存 UI/API 但评估零消费〔缺口③断链〕）。
	scopedTorrents := torrents
	if cfg.Scope == "managed" {
		scopedTorrents = s.filterManagedTorrents(ctx, torrents)
		s.logger.Debug("scope=managed filtered", zap.Int("total", len(torrents)), zap.Int("managed", len(scopedTorrents)))
	}
	// PublishedTime enrich（一轮一次批量查——⑳ 语义）
	pubTime := s.loadEarliestPublishTime(ctx, scopedTorrents)

	var contexts []*rule.Context
	for _, ti := range scopedTorrents {
		rc := rule.ContextFromTorrentInfo(ti, "", 0, now)
		// 缺口②：siteName=tracker 域归一（下载域规则 site_name 条件从此可判定）
		if rc.SiteName == "" && ti.TrackerURL != "" && trackerMatcher != nil {
			if name := trackerMatcher.Match(ti.TrackerURL); name != "" {
				rc.SiteName = name
			}
		}
		rc.PublishedTime = pubTime[ti.Hash]
		contexts = append(contexts, rc)
	}

	activeHashes := make(map[string]bool)
	matchedSet := make(map[string]*model.DeleteRule)
	for _, rc := range contexts {
		for _, r := range rulePtrs {
			if rule.MatchRule(rc, r) {
				activeHashes[rc.InfoHash] = true
				matchedSet[rc.InfoHash] = r
				break
			}
		}
	}

	for _, r := range rulePtrs {
		s.fitTimer.ClearUnmatched(r.ID, activeHashes)
	}

	torrentMap := make(map[string]*model.TorrentInfo, len(torrents))
	for _, ti := range torrents {
		torrentMap[ti.Hash] = ti
	}

	for hash, r := range matchedSet {
		ti := torrentMap[hash]
		if ti == nil {
			continue
		}

		if r.FitTime > 0 {
			if !s.fitTimer.IsFit(r.ID, hash, r.FitTime, now) {
				s.fitTimer.MarkMatched(r.ID, hash, now)
				nowCopy := now
				s.db.WithContext(ctx).Model(&model.DownloadTask{}).
					Where("client_uid = ? AND info_hash = ?", c.GetID(), hash).
					Update("first_matched_at", &nowCopy)
				continue
			}
		}

		s.logger.Info("rule matched, executing",
			zap.String("client", name),
			zap.String("hash", hash),
			zap.String("rule", r.Alias),
			zap.Uint("rule_id", r.ID),
			zap.String("action", r.Action))

		// §59.631 刀2：统一动作分派引擎（种子级指令族——delete/pause/
		// limit_speed/七新动作。下载域缺口①修复：pause/limit_speed 规则
		// 在下载域生效〔原仅 delete 一条路——静默失效存量修复〕）。
		if s.actionExecutor == nil {
			s.actionExecutor = rule.NewActionExecutor(s.db, s.logger)
		}
		ok, reason := s.actionExecutor.Execute(ctx, rule.ActionInput{
			Client:      c,
			ClientUID:   c.GetID(),
			InfoHash:    hash,
			Name:        ti.Name,
			SavePath:    ti.SavePath,
			Rule:        r,
			AllTorrents: torrents,
		})
		if !ok {
			s.logger.Warn("rule action failed",
				zap.String("hash", hash),
				zap.String("action", r.Action),
				zap.String("reason", reason))
			continue
		}

		// 域内状态机副作用（保留——引擎只做指令+记录·域状态在域侧）
		if r.Action == "delete" {
			action := model.DeleteActionWithCompanions
			if !r.DeleteCompanions {
				action = model.DeleteActionSiteOnly
			}
			s.db.WithContext(ctx).Model(&model.DownloadTask{}).
				Where("client_uid = ? AND info_hash = ?", c.GetID(), hash).
				Updates(map[string]interface{}{
					"status":           model.DownloadStatusDeleted,
					"deleted_at":       &now,
					"delete_action":    action,
					"first_matched_at": nil,
				})
			s.fitTimer.Remove(hash)
		}
	}

	for hash := range activeHashes {
		if _, matched := matchedSet[hash]; !matched {
			s.db.WithContext(ctx).Model(&model.DownloadTask{}).
				Where("client_uid = ? AND info_hash = ?", c.GetID(), hash).
				Update("first_matched_at", nil)
		}
	}
}

func splitRuleIDs(s string) []uint {
	if s == "" {
		return nil
	}
	var result []uint
	for _, part := range splitCSV(s) {
		if id, err := parseUint(part); err == nil && id > 0 {
			result = append(result, id)
		}
	}
	return result
}

func splitCSV(s string) []string {
	var result []string
	current := ""
	for _, c := range s {
		if c == ',' {
			if current != "" {
				result = append(result, current)
				current = ""
			}
		} else {
			current += string(c)
		}
	}
	if current != "" {
		result = append(result, current)
	}
	return result
}

// parseUint §59.552: 内部委托 util.ParseUint（手写版溢出静默回绕已修正）；
// 哨兵 errInvalidNumber 保留（包内历史错误域·零 errors.Is 外部依赖）。
func parseUint(s string) (uint, error) {
	v, err := util.ParseUint(s)
	if err != nil {
		return 0, errInvalidNumber
	}
	return v, nil
}

var errInvalidNumber = fmt.Errorf("invalid number")

// firstTrackerHost §59.296: tracker URL → 下载来源站首域 host。
// 主 tracker 优先（qb 仅主域；TR 全量取首），均无返回空。
func firstTrackerHost(main string, all []string) string {
	for _, u := range append([]string{main}, all...) {
		if u == "" {
			continue
		}
		if host := trackerHostOf(u); host != "" {
			return host
		}
	}
	return ""
}

func trackerHostOf(u string) string {
	u = strings.TrimSpace(u)
	if u == "" {
		return ""
	}
	if !strings.Contains(u, "://") {
		u = "http://" + u
	}
	if p, err := url.Parse(u); err == nil && p.Hostname() != "" {
		return strings.ToLower(p.Hostname())
	}
	return ""
}


// filterManagedTorrents §59.631 刀4（缺口③）：scope=managed 的在管种子过滤
// （DownloadTask 存在性判据——「仅 PT-Forward 推送」语义：订阅链+转移+发布
// 加种的 hash 并集。DownloadTask 现覆盖 RSS 订阅链——多源 hash 并集实施
// 时对齐〔㉗ 标注〕）。
func (s *Syncer) filterManagedTorrents(ctx context.Context, torrents []*model.TorrentInfo) []*model.TorrentInfo {
	if s.db == nil {
		return torrents
	}
	managed := map[string]bool{}
	var hashes []string
	for _, t := range torrents {
		if t != nil && t.Hash != "" {
			hashes = append(hashes, t.Hash)
		}
	}
	if len(hashes) == 0 {
		return nil
	}
	// DownloadTask 存在性（在管=有任务行·status!=deleted）
	var rows []string
	s.db.WithContext(ctx).Model(&model.DownloadTask{}).
		Where("info_hash IN ? AND status != ?", hashes, model.DownloadStatusDeleted).
		Pluck("info_hash", &rows)
	for _, h := range rows {
		managed[h] = true
	}
	var out []*model.TorrentInfo
	for _, t := range torrents {
		if t != nil && managed[t.Hash] {
			out = append(out, t)
		}
	}
	return out
}

// loadEarliestPublishTime §59.631 刀4：PublishedTime enrich（批量查每 hash 的
// 最早成功发布时刻——join 形态对齐 covered 面3 先例。一轮一次）。
func (s *Syncer) loadEarliestPublishTime(ctx context.Context, torrents []*model.TorrentInfo) map[string]int64 {
	out := map[string]int64{}
	if s.db == nil || len(torrents) == 0 {
		return out
	}
	now := time.Now()
	hashes := make([]string, 0, len(torrents))
	for _, t := range torrents {
		if t != nil && t.Hash != "" {
			hashes = append(hashes, t.Hash)
		}
	}
	if len(hashes) == 0 {
		return out
	}
	// 注：MIN 聚合列的 *time.Time Scan 零值缺陷（string 实测有值·指针解析
	// 失败——GORM Scan 对聚合列指针 time 的缺陷）——两段式：string 接收再解析。
	var rows []struct {
		InfoHash string
		Earliest string
	}
	s.db.WithContext(ctx).Table("publish_result_records AS prr").
		Select("pc.info_hash AS info_hash, MIN(prr.created_at) AS earliest").
		Joins("JOIN publish_candidates AS pc ON prr.candidate_id = pc.id").
		Where("pc.info_hash IN ? AND prr.status IN ?", hashes, model.PublishSkipStatuses).
		Group("pc.info_hash").
		Scan(&rows)
	for _, r := range rows {
		if t, err := time.Parse("2006-01-02 15:04:05.999999999-07:00", r.Earliest); err == nil {
			out[r.InfoHash] = int64(now.Sub(t).Seconds())
		}
	}
	return out
}
