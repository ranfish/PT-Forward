package watcher

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/ranfish/pt-forward/internal/client"
	"github.com/ranfish/pt-forward/internal/model"
	"github.com/ranfish/pt-forward/internal/publish"
	"go.uber.org/zap"
	"gorm.io/gorm"
)

type watchEntry struct {
	candidateID uint
	submittedAt time.Time
	// §59.635: 移动观察锚（首拦时刻——独立于 submittedAt 的 2h 上限防
	// 无限顺延泄漏：TTL 顺延仅作用于移动等待·真下载不完仍走 48h 兜底）
	movingSince *time.Time
}

// movingObserveTimeout §59.635: 移动观察上限（2h——500GB HDD 慢移场景覆盖；
// 超时 orphan+日志注明——移动卡死〔磁盘错误〕的显性化而非无限等）。
const movingObserveTimeout = 2 * time.Hour

type CompletionWatcher struct {
	db        *gorm.DB
	clientMgr *client.Manager
	pipeline  *publish.Pipeline
	logger    *zap.Logger

	watchStore   sync.Map
	pollInterval time.Duration
	watchTTL     time.Duration
}

func NewCompletionWatcher(db *gorm.DB, clientMgr *client.Manager, pipeline *publish.Pipeline, logger *zap.Logger) *CompletionWatcher {
	return &CompletionWatcher{
		db:           db,
		clientMgr:    clientMgr,
		pipeline:     pipeline,
		logger:       logger,
		pollInterval: 30 * time.Second,
		watchTTL:     48 * time.Hour,
	}
}

func (w *CompletionWatcher) SetPollInterval(d time.Duration) {
	w.pollInterval = d
}

func (w *CompletionWatcher) Start(ctx context.Context) error {
	w.recoverPendingWatches(ctx)

	go w.watchLoop(ctx)

	w.logger.Info("completion watcher started")
	return nil
}

func (w *CompletionWatcher) Stop() {
	w.logger.Info("completion watcher stopped")
}

func (w *CompletionWatcher) Watch(_ context.Context, clientUID uint, infoHash string, candidateID uint) error {
	if clientUID == 0 || infoHash == "" {
		return &model.AppError{Code: 40001, Message: "client_name and info_hash are required"}
	}
	key := fmt.Sprintf("%d|%s", clientUID, infoHash)
	w.watchStore.Store(key, watchEntry{candidateID: candidateID, submittedAt: time.Now()})
	w.logger.Debug("watch registered",
		zap.Uint("client_uid", clientUID),
		zap.String("info_hash", infoHash),
		zap.Uint("candidate_id", candidateID),
	)
	return nil
}

func (w *CompletionWatcher) SubmitCandidate(ctx context.Context, candidate model.PublishCandidate) error {
	if candidate.SourceSite == "" || candidate.SourceTorrentID == "" {
		return &model.AppError{Code: 40001, Message: "source_site and source_torrent_id are required"}
	}

	var existing model.PublishCandidate
	err := w.db.WithContext(ctx).
		Where("source_site = ? AND source_torrent_id = ? AND publish_status IN ?",
			candidate.SourceSite, candidate.SourceTorrentID,
			[]model.PublishCandidateStatus{model.CandidatePending, model.CandidateDownloading, model.CandidatePublishing},
		).First(&existing).Error
	if err == nil {
		w.logger.Debug("candidate already exists, skipping",
			zap.String("source_site", candidate.SourceSite),
			zap.String("torrent_id", candidate.SourceTorrentID),
			zap.Uint("existing_id", existing.ID),
		)
		return nil
	}

	if candidate.PublishStatus == "" {
		candidate.PublishStatus = model.CandidatePending
	}
	if candidate.Role == "" {
		candidate.Role = model.RoleDownload
	}

	if err := w.db.WithContext(ctx).Create(&candidate).Error; err != nil {
		return &model.AppError{Code: 50001, Message: "创建发布候选失败", Cause: err}
	}

	if candidate.ClientUID != 0 && candidate.InfoHash != "" {
		if err := w.Watch(ctx, candidate.ClientUID, candidate.InfoHash, candidate.ID); err != nil {
			w.logger.Warn("failed to register watch for candidate",
				zap.Uint("candidate_id", candidate.ID),
				zap.Error(err),
			)
		}
	}

	w.logger.Info("candidate submitted",
		zap.Uint("id", candidate.ID),
		zap.String("source_site", candidate.SourceSite),
		zap.String("torrent_id", candidate.SourceTorrentID),
	)

	return nil
}

func (w *CompletionWatcher) watchLoop(ctx context.Context) {
	ticker := time.NewTicker(w.pollInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			w.pollOnce(ctx)
		}
	}
}

// §59.566 刀3 定性：多步写无事务=周期自愈型（ticker 循环重处理·部分写
// 失败下轮 poll 重收敛·事务收益低于循环重试成本——05 篇 §2.4 分类 B）。
func (w *CompletionWatcher) pollOnce(ctx context.Context) {
	if w.clientMgr == nil {
		return
	}

	w.watchStore.Range(func(key, value any) bool {
		if ctx.Err() != nil {
			return false
		}

		keyStr := key.(string)
		entry, ok := value.(watchEntry)
		if !ok {
			w.watchStore.Delete(key)
			return true
		}
		candidateID := entry.candidateID

		if time.Since(entry.submittedAt) > w.watchTTL {
			w.logger.Warn("watch TTL expired, marking orphan",
				zap.Uint("candidate_id", candidateID),
				zap.Duration("ttl", w.watchTTL),
			)
			w.watchStore.Delete(key)
			w.markCandidateOrphan(ctx, candidateID)
			return true
		}

		parts := strings.SplitN(keyStr, "|", 2)
		if len(parts) != 2 {
			w.watchStore.Delete(key)
			return true
		}
		uidNum, _ := strconv.ParseUint(parts[0], 10, 64)
		clientUID, infoHash := uint(uidNum), parts[1]

		dl, err := w.clientMgr.Get(clientUID)
		if err != nil {
			w.logger.Debug("watch: downloader not available",
				zap.Uint("client_uid", clientUID),
				zap.Error(err),
			)
			return true
		}

		torrent, err := dl.GetTorrentByHash(ctx, infoHash)
		if err != nil {
			w.logger.Debug("watch: get torrent failed",
				zap.Uint("client_uid", clientUID),
				zap.String("info_hash", infoHash),
				zap.Error(err),
			)
			return true
		}

		if torrent == nil {
			w.logger.Warn("watch: torrent not found in downloader (orphan)",
				zap.Uint("client_uid", clientUID),
				zap.String("info_hash", infoHash),
			)
			w.watchStore.Delete(key)
			w.markCandidateOrphan(ctx, candidateID)
			return true
		}

		if torrent.IsFinished {
			// §59.635 移动中门：下载完成≠货物就位（缓存→保存移动窗口）——
			// 移动中/探测错误保守等待（TTL 顺延+moving 超时上限）
			moving, err := dl.IsStorageMoving(ctx, torrent)
			if moving || err != nil {
				if err != nil {
					w.logger.Debug("storage move probe failed, waiting",
						zap.Uint("client_uid", clientUID), zap.Error(err))
				}
				now := time.Now()
				if entry.movingSince == nil {
					entry.movingSince = &now
				} else if now.Sub(*entry.movingSince) > movingObserveTimeout {
					w.logger.Warn("storage move observe timeout, marking orphan",
						zap.Uint("candidate_id", candidateID),
						zap.Duration("timeout", movingObserveTimeout))
					w.watchStore.Delete(key)
					w.markCandidateOrphan(ctx, candidateID)
					return true
				}
				entry.submittedAt = now // TTL 顺延（移动等待不计入下载兜底计时）
				w.watchStore.Store(keyStr, entry)
				return true // 留 watch·下轮再查
			}
			w.watchStore.Delete(key)
			w.onWatchCompleted(ctx, candidateID, torrent)
		}

		return true
	})
}

func (w *CompletionWatcher) onWatchCompleted(ctx context.Context, candidateID uint, torrent *model.TorrentInfo) {
	var candidate model.PublishCandidate
	if err := w.db.WithContext(ctx).First(&candidate, candidateID).Error; err != nil {
		w.logger.Error("failed to load candidate for completion", zap.Uint("candidate_id", candidateID), zap.Error(err))
		return
	}

	if candidate.Role == model.RoleSource && candidate.ClientUID != 0 {
		sourceClient, err := w.clientMgr.Get(candidate.ClientUID)
		if err != nil {
			w.logger.Error("failed to get source client for transfer", zap.Error(err))
		} else if sourceClient.GetTransferTargetUID() != 0 {
			reseedClientUID, reseedHash, err := w.transferToReseed(ctx, &candidate, sourceClient, torrent)
			if err != nil {
				w.logger.Error("transfer to reseed failed, continuing with source client",
					zap.Uint("candidate_id", candidateID),
					zap.Error(err),
				)
			} else {
				w.logger.Info("transfer to reseed completed",
					zap.Uint("candidate_id", candidateID),
					zap.Uint("transfer_client_uid", reseedClientUID),
					zap.String("reseed_hash", reseedHash),
				)
				candidate.ClientUID = reseedClientUID
				candidate.InfoHash = reseedHash
				candidate.SourceClientUID = sourceClient.GetID()
			}
		}
	}

	w.logger.Info("download completed, triggering publish",
		zap.Uint("candidate_id", candidateID),
		zap.String("save_path", torrent.SavePath),
	)

	now := time.Now()
	updates := map[string]interface{}{
		"download_completed": true,
		"completed_at":       &now,
		"local_save_path":    torrent.SavePath,
		"publish_status":     model.CandidateCompleted,
		"updated_at":         now,
	}
	if candidate.ClientUID != 0 {
		updates["client_uid"] = candidate.ClientUID
	}
	if candidate.InfoHash != "" {
		updates["info_hash"] = candidate.InfoHash
	}
	if candidate.SourceClientUID != 0 {
		updates["source_client_uid"] = candidate.SourceClientUID
	}

	if err := w.db.WithContext(ctx).Model(&model.PublishCandidate{}).
		Where("id = ?", candidateID).
		Updates(updates).Error; err != nil {
		w.logger.Error("failed to update candidate completion status",
			zap.Uint("candidate_id", candidateID),
			zap.Error(err),
		)
		return
	}

}

func (w *CompletionWatcher) transferToReseed(ctx context.Context, candidate *model.PublishCandidate, sourceClient model.DownloaderClient, torrent *model.TorrentInfo) (uint, string, error) {
	reseedClient, err := w.clientMgr.Get(sourceClient.GetTransferTargetUID())
	if err != nil {
		return 0, "", fmt.Errorf("get reseed client %d: %w", sourceClient.GetTransferTargetUID(), err)
	}

	torrentData, err := sourceClient.ExportTorrent(ctx, candidate.InfoHash)
	if err != nil {
		return 0, "", fmt.Errorf("export torrent from source: %w", err)
	}

	reseedPath := client.MapPath(torrent.SavePath, sourceClient.GetSharedPaths())

	reseedCategory := torrent.Category
	if reseedCategory == "" {
		reseedCategory = "reseed"
	}

	opts := model.AddTorrentOptions{
		SavePath: reseedPath,
		Category: reseedCategory,
		Tags:     torrent.Tags,
		Paused:   false,
	}

	addResult, err := reseedClient.AddFromFile(ctx, torrentData, opts)
	if err != nil {
		return 0, "", fmt.Errorf("add torrent to reseed client: %w", err)
	}

	if err := sourceClient.DeleteTorrent(ctx, candidate.InfoHash, false); err != nil {
		w.logger.Warn("failed to remove torrent from source after transfer (reseed already added)",
			zap.String("source_client", sourceClient.GetName()),
			zap.String("hash", candidate.InfoHash),
			zap.Error(err),
		)
	}

	return sourceClient.GetTransferTargetUID(), addResult.InfoHash, nil
}

func (w *CompletionWatcher) markCandidateOrphan(ctx context.Context, candidateID uint) {
	if err := w.db.WithContext(ctx).Model(&model.PublishCandidate{}).
		Where("id = ? AND download_completed = ?", candidateID, false).
		Updates(map[string]interface{}{
			"publish_status": model.CandidateOrphan,
			"skip_reason":    "种子在下载器中不存在",
			"updated_at":     time.Now(),
		}).Error; err != nil {
		w.logger.Error("failed to mark candidate as orphan",
			zap.Uint("candidate_id", candidateID),
			zap.Error(err),
		)
	}
}

func (w *CompletionWatcher) recoverPendingWatches(ctx context.Context) {
	var candidates []model.PublishCandidate
	if err := w.db.WithContext(ctx).
		Where("download_completed = ? AND publish_status IN ?",
			false,
			[]model.PublishCandidateStatus{model.CandidatePending, model.CandidateDownloading},
		).Find(&candidates).Error; err != nil {
		w.logger.Warn("failed to recover pending watches", zap.Error(err))
		return
	}

	recovered := 0
	for _, c := range candidates {
		if c.ClientUID != 0 && c.InfoHash != "" {
			key := fmt.Sprintf("%d|%s", c.ClientUID, c.InfoHash)
			w.watchStore.Store(key, watchEntry{candidateID: c.ID, submittedAt: time.Now()})
			recovered++
		}
	}

	if recovered > 0 {
		w.logger.Info("recovered pending watches", zap.Int("count", recovered))
	}
}

func (w *CompletionWatcher) ActiveWatchCount() int {
	count := 0
	w.watchStore.Range(func(_, _ any) bool {
		count++
		return true
	})
	return count
}

func (w *CompletionWatcher) IsWatching(clientUID uint, infoHash string) bool {
	key := fmt.Sprintf("%d|%s", clientUID, infoHash)
	_, ok := w.watchStore.Load(key)
	return ok
}

func fmtCandidate(candidateID uint) string {
	return fmt.Sprintf("candidate-%d", candidateID)
}
