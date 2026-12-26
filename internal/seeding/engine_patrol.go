package seeding

import (
	"context"
	"strings"

	"go.uber.org/zap"

	"github.com/ranfish/pt-forward/internal/client"
	"github.com/ranfish/pt-forward/internal/model"
)

// checkAutoTransfer 检测下载完成的 record，触发自动转移（§55.11 方案B）。
// 在 refreshMaindataOnce 里调用，复用已有的 torrentMap（10s 轮询），零额外网络成本。
func (e *Engine) checkAutoTransfer(ctx context.Context, clientUID uint, torrentMap map[string]*model.TorrentInfo, dlClient model.DownloaderClient) {
	if dlClient == nil {
		return
	}
	deadStates := map[string]bool{"stalledDL": true, "missingFiles": true, "error": true, "unknown": true}

	e.mu.RLock()
	var pending []string
	for key, rec := range e.recordMap {
		if rec.ClientUID != clientUID || !rec.AutoTransfer || rec.Status != model.SeedingStatusSeeding || len(rec.TransferClientUIDs) == 0 {
			continue
		}
		ti, ok := torrentMap[strings.ToLower(rec.InfoHash)]
		if !ok || ti == nil || ti.Progress < 1.0 || deadStates[ti.State] {
			continue
		}
		pending = append(pending, key)
	}
	e.mu.RUnlock()

	for _, key := range pending {
		// CAS 状态 seeding→transferring（防 refreshMaindataLoop 重复触发）
		e.mu.Lock()
		rec, ok := e.recordMap[key]
		if !ok || rec.Status != model.SeedingStatusSeeding {
			e.mu.Unlock()
			continue
		}
		rec.Status = model.SeedingStatusTransferring
		e.mu.Unlock()
		e.db.WithContext(ctx).Model(&model.SeedingTorrentRecord{}).Where("id = ?", rec.ID).Update("status", model.SeedingStatusTransferring)

		ti := torrentMap[strings.ToLower(rec.InfoHash)]
		if ti == nil {
			e.revertTransferring(ctx, key, rec.ID)
			continue
		}
		recCopy := *rec
		// §59.562 刀4: 转移任务派生自巡检 loop ctx（refreshCtx 族）——
		// 停机/Stop cancel 中止在途转移；transferring 中断回退 seeding
		// 是既有设计（Start 回滚+下轮重试）·非新增风险面。
		go e.transferRecord(ctx, recCopy, key)
	}
}

// transferRecord 转移种子到目标下载器：遍历目标 client.TransferTorrent → 删源(deleteData=false) → 删 record
func (e *Engine) transferRecord(ctx context.Context, rec model.SeedingTorrentRecord, key string) {
	if e.clientProvider == nil {
		e.logger.Warn("auto transfer: clientProvider nil", zap.String("hash", rec.InfoHash))
		e.revertTransferring(ctx, key, rec.ID)
		return
	}
	sourceClient, err := e.clientProvider.Get(rec.ClientUID)
	if err != nil {
		e.logger.Warn("auto transfer: get source client failed", zap.Uint("client_uid", rec.ClientUID), zap.Error(err))
		e.revertTransferring(ctx, key, rec.ID)
		return
	}

	successCount := 0
	for _, targetID := range rec.TransferClientUIDs {
		targetClient, err := e.clientProvider.Get(targetID)
		if err != nil {
			e.logger.Warn("auto transfer: get target client failed", zap.Uint("target_uid", targetID), zap.Error(err))
			continue
		}
		result, terr := client.TransferTorrent(ctx, sourceClient, targetClient, rec.InfoHash)
		if terr != nil {
			e.logger.Warn("auto transfer: transfer to target failed", zap.Uint("target_uid", targetID), zap.String("hash", rec.InfoHash), zap.Error(terr))
			continue
		}
		// §59.814: 目标端补建 DownloadTask(source="transfer")——幂等
		if result != nil && result.InfoHash != "" {
			var cnt int64
			e.db.WithContext(ctx).Model(&model.DownloadTask{}).
				Where("client_uid = ? AND info_hash = ? AND status != ?", targetID, result.InfoHash, model.DownloadStatusDeleted).
				Count(&cnt)
			if cnt == 0 {
				e.db.WithContext(ctx).Create(&model.DownloadTask{
					Source:      model.DownloadSourceTransfer,
					ClientUID:   targetID,
					InfoHash:    result.InfoHash,
					TorrentName: rec.SiteName,
					Status:      model.DownloadStatusCompleted,
				})
			}
		}
		successCount++
		e.logger.Info("auto transfer: added to target", zap.Uint("target_uid", targetID), zap.String("hash", rec.InfoHash))
	}

	if successCount == 0 {
		e.logger.Warn("auto transfer: all targets failed, reverting", zap.String("hash", rec.InfoHash))
		e.revertTransferring(ctx, key, rec.ID)
		return
	}

	// 删除源种子（deleteData=false！数据已移交目标下载器，不能删文件）
	if err := sourceClient.DeleteTorrent(ctx, rec.InfoHash, false); err != nil {
		e.logger.Warn("auto transfer: delete source failed (targets already added)", zap.String("hash", rec.InfoHash), zap.Error(err))
	}

	// 删 record（源种子已移交，seedingEngine 不再管理）
	e.mu.Lock()
	delete(e.recordMap, key)
	e.mu.Unlock()
	e.db.WithContext(ctx).Where("id = ?", rec.ID).Delete(&model.SeedingTorrentRecord{})

	e.logger.Info("auto transfer: completed",
		zap.String("hash", rec.InfoHash),
		zap.Uint("source", rec.ClientUID),
		zap.Int("targets", successCount))
}

// revertTransferring 转移失败回退 seeding，下轮 refreshMaindataLoop 重试
func (e *Engine) revertTransferring(ctx context.Context, key string, recID uint) {
	e.mu.Lock()
	if rec, ok := e.recordMap[key]; ok && rec.Status == model.SeedingStatusTransferring {
		rec.Status = model.SeedingStatusSeeding
	}
	e.mu.Unlock()
	e.db.WithContext(ctx).Model(&model.SeedingTorrentRecord{}).Where("id = ?", recID).Update("status", model.SeedingStatusSeeding)
}
