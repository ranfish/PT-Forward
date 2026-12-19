package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/ranfish/pt-forward/internal/model"
	"github.com/ranfish/pt-forward/internal/publish"
	"github.com/ranfish/pt-forward/internal/util"
	"go.uber.org/zap"
)

// handleSaveSeedData §56.37: PUT /publish/seed-data/{id} 保存用户编辑。
// 写平铺字段 + reviewed=true（遗漏 D：CrossSeedPanel 保存时机）。
func (h *PublishTorrentsHandler) handleSaveSeedData(w http.ResponseWriter, r *http.Request) {
	path := strings.TrimRight(r.URL.Path, "/")
	parts := strings.Split(path, "/")
	idStr := parts[len(parts)-1]
	id, err := strconv.ParseUint(idStr, 10, 64)
	if err != nil {
		Error(w, http.StatusBadRequest, 40001, "无效的 ID")
		return
	}

	var req struct {
		Title       string `json:"title"`
		Subtitle    string `json:"subtitle"`
		Description string `json:"description"`
		Screenshots string `json:"screenshots"`
		Poster      string `json:"poster"`
		MediaInfo   string `json:"mediainfo"`
		Tags        string `json:"tags"`
		// §59.661 审计69 V-03: 保存即审核契约保留但补 9 字段门槛（原固定
		// reviewed=true 零校验——缺字段素材可被旧编辑链直标已审）；
		// force=站方源数据未提供的显式逃生门（种子 PUT 同款语义）
		Force bool `json:"force"`
	}
	if !decodeJSONBody(w, r, &req) {
		return
	}

	// §59.661 审计69 V-03: 保存前门槛——「现有行+请求覆盖」形态校验
	var existing model.TorrentMetadata
	if err := h.db.WithContext(r.Context()).Where("id = ?", id).First(&existing).Error; err != nil {
		Error(w, http.StatusNotFound, 40400, "记录不存在")
		return
	}
	merged := existing
	if req.Title != "" {
		merged.Title = req.Title
	}
	if req.Subtitle != "" {
		merged.Subtitle = req.Subtitle
	}
	if req.Description != "" {
		merged.Description = req.Description
	}
	if req.Screenshots != "" {
		merged.Screenshots = model.NormalizeScreenshotColumn(req.Screenshots)
	}
	if req.Poster != "" {
		merged.Poster = req.Poster
	}
	if req.MediaInfo != "" {
		merged.MediaInfo = req.MediaInfo
	}
	if missing := h.checkRequiredFields(&merged, detailSourceHasMusic(merged.DetailSourceJSON)); len(missing) > 0 && !req.Force {
		Error(w, http.StatusBadRequest, 40001, fmt.Sprintf("审核失败：仍缺 %d 个字段: %s（如确认站方源数据未提供·可 force=true 强制审核）", len(missing), strings.Join(missing, ", ")))
		return
	}

	// §59.94: 空值不覆盖（§59.89 同款——旧编辑链无条件覆盖会清空未传字段）
	updates := map[string]interface{}{"reviewed": true}
	if req.Title != "" {
		updates["title"] = req.Title
	}
	if req.Subtitle != "" {
		updates["subtitle"] = req.Subtitle
	}
	if req.Description != "" {
		updates["description"] = req.Description
	}
	if req.Screenshots != "" {
		updates["screenshots"] = model.NormalizeScreenshotColumn(req.Screenshots) // §59.59 附二: 透传写点归一
	}
	if req.Poster != "" {
		updates["poster"] = req.Poster
	}
	if req.MediaInfo != "" {
		updates["media_info"] = req.MediaInfo // §59.56: 列名笔误同族第四处
	}
	if req.Tags != "" {
		updates["tags"] = req.Tags
	}

	result := h.db.WithContext(r.Context()).
		Model(&model.TorrentMetadata{}).
		Where("id = ?", id).
		Updates(updates)
	if result.Error != nil {
		// §59.565 刀D1
		h.logger.Error("seed data save failed", zap.String("op", "seed_data_save"), zap.Uint64("id", id), zap.Error(result.Error))
		Error(w, http.StatusInternalServerError, 50000, "保存失败，请查看服务端日志")
		return
	}
	if result.RowsAffected == 0 {
		Error(w, http.StatusNotFound, 40400, "记录不存在")
		return
	}
	// §59.94: 审核簇同步（公共方法）
	h.syncClusterReviewedByIDs(context.Background(), []uint{uint(id)}, true)
	// §59.598 钩②: 保存编辑（含 reviewed=true）→重算物化状态
	h.reclassifyByMetaIDs(r.Context(), []uint{uint(id)})
	// §59.661 审计69 V-04: 保存审计（原仅业务日志）
	auditLog(r, "seeds", "seed_data_save", "torrent", existing.InfoHash, "", "success")

	Success(w, map[string]interface{}{"success": true, "id": id})
}

// handleBatchReview §56.40: 批量审核（标记 reviewed）。
// §59.275→§59.288 定位演进: ids 形态=运维内部（簇级批审/数据修复）；
// info_hashes 形态=前端 UI 批量审核（列表行天然主键是 hash——与批量清除同
// 钥匙形态；服务端解析 hash→ids 走原路径，簇同步 §59.94 对两形态统一生效）。
func (h *PublishTorrentsHandler) handleBatchReview(w http.ResponseWriter, r *http.Request) {
	var req struct {
		IDs        []uint   `json:"ids"`
		InfoHashes []string `json:"info_hashes"`
		Reviewed   bool     `json:"reviewed"`
		Force      bool     `json:"force"` // §59.661 审计69 V-03: 强制逃生门（种子 PUT 同款）
	}
	if !decodeJSONBody(w, r, &req) {
		return
	}
	ids := req.IDs
	if len(req.InfoHashes) > 0 {
		// §59.288→§59.316 修订: hash→id 解析走【簇口径】——输入是列表行簇代表 hash，
		// 元数据可能在兄弟 hash 下（列表状态机按 name join 命中=显示待审核；直连
		// info_hash 解析在簇代表换站后失配→空→"ids required"误拒，243 八连案：
		// 簇 9 hash 元数据 1 行在兄弟站）。hash → 快照簇键 → 全簇 hash → ids，
		// 与列表状态机/簇同步 §59.94 同口径。
		clusterSub := h.db.WithContext(r.Context()).
			Table("torrent_snapshots").
			Select("DISTINCT client_uid, save_path, name").
			Where("hash IN ? AND is_hidden = 0 AND name != ''", req.InfoHashes)
		var clusterHashes []string
		if err := h.db.WithContext(r.Context()).
			Table("torrent_snapshots").
			Where("is_hidden = 0 AND name != '' AND (client_uid, save_path, name) IN (?)", clusterSub).
			Pluck("hash", &clusterHashes).Error; err == nil && len(clusterHashes) > 0 {
			req.InfoHashes = clusterHashes
		}
		var resolved []uint
		if err := h.db.WithContext(r.Context()).
			Model(&model.TorrentMetadata{}).
			Where("info_hash IN ?", req.InfoHashes).
			Pluck("id", &resolved).Error; err != nil {
			Error(w, http.StatusInternalServerError, 50000, "db error")
			return
		}
		ids = append(ids, resolved...)
	}
	if len(ids) == 0 {
		Error(w, http.StatusBadRequest, 40001, "ids required")
		return
	}

	// §59.661 审计69 V-03: 批量审核补 9 字段门槛（原直接 UPDATE——批量
	// 把不完整素材标已审）。口径=逐项分类：缺字段项跳过并回报（force=
	// 站方源数据未提供的显式逃生门）；取消审核（false）无需门槛。
	reviewIds := ids
	skippedItems := make([]map[string]interface{}, 0, 8)
	if req.Reviewed && !req.Force {
		var metas []model.TorrentMetadata
		if err := h.db.WithContext(r.Context()).
			Where("id IN ?", ids).Find(&metas).Error; err != nil {
			Error(w, http.StatusInternalServerError, 50000, "db error")
			return
		}
		pass := make([]uint, 0, len(metas))
		for _, m := range metas {
			missing := h.checkRequiredFields(&m, detailSourceHasMusic(m.DetailSourceJSON))
			if len(missing) == 0 {
				pass = append(pass, m.ID)
				continue
			}
			// 同 hash 多行（异站）只报一次
			dup := false
			for _, s := range skippedItems {
				if s["hash"] == m.InfoHash {
					dup = true
					break
				}
			}
			if !dup && len(skippedItems) < 20 {
				skippedItems = append(skippedItems, map[string]interface{}{
					"hash":    m.InfoHash,
					"missing": missing,
				})
			}
		}
		reviewIds = pass
		if len(reviewIds) == 0 {
			Error(w, http.StatusBadRequest, 40001, fmt.Sprintf("批量审核被拒：%d 项全部缺必填字段（首个: %s 缺 %s）——补全后重试或 force=true 强制", len(skippedItems), skippedItems[0]["hash"], strings.Join(skippedItems[0]["missing"].([]string), ", ")))
			return
		}
	}

	result := h.db.WithContext(r.Context()).
		Model(&model.TorrentMetadata{}).
		Where("id IN ?", reviewIds).
		Update("reviewed", req.Reviewed)
	if result.Error != nil {
		h.logger.Warn("batch review failed", zap.Error(result.Error))
		Error(w, http.StatusInternalServerError, 50000, "db error")
		return
	}
	// §59.94: 审核簇同步（公共方法——批量 ID 去重簇键后逐簇传播）
	h.syncClusterReviewedByIDs(context.Background(), reviewIds, req.Reviewed)
	// §59.598 钩②: 审核 meta 变更→重算物化状态（reviewed↔pending）
	h.reclassifyByMetaIDs(r.Context(), reviewIds)
	// §59.661 审计69 V-04: 批量审核审计（detail=规模+跳过数）
	auditLog(r, "seeds", "batch_review", "torrent", "",
		fmt.Sprintf(`{"updated":%d,"reviewed":%v,"skipped":%d}`, result.RowsAffected, req.Reviewed, len(skippedItems)), "success")
	Success(w, map[string]interface{}{
		"updated":       result.RowsAffected,
		"skipped":       len(skippedItems),
		"skipped_items": skippedItems,
	})
}

// backfillRetryInterval §59.599 刀1: count 失败退避重试间隔——包级变量
// 供测试注入缩短（生产 30s；5 次×30s=2.5min 覆盖启动期锁竞争瞬态窗口）。
var backfillRetryInterval = 30 * time.Second

// BackfillClassifyStatus §59.598（migration 首算·用户裁决④）+ §59.599 刀1
// （P0-A 根修）: classify 七态物化 backfill（§59.692 增 group_banned）——启动检测式后台跑。幂等（零
// 标记·count 驱动）。detector 缓存预热（O4：先 Pluck distinct 组名→逐个
// LookupGroup→行循环·避开 N×LOWER 全表扫）。
//
// §59.599 刀1 静默点全谱（22 复验实锤）：原实现 count 错误被吞→pending=0
// 静默早退（启动期锁竞争→goroutine 死亡无痕——「失败可见吗」空态三问
// Q3 违反）。本刀四修：①count 显式 Warn+退避重试+五连败 Error 级放弃
// ②batch Find 错误 Warn 后 break（下次启动 count 驱动幂等续跑）③warmup
// Pluck 错误 Warn（性能降级可见）④done 日志带 processed（半途可见）。
func (h *PublishTorrentsHandler) BackfillClassifyStatus(ctx context.Context, detector *publish.SourceSiteDetector, logger *zap.Logger) {
	if h.db == nil {
		return
	}
	const maxAttempts = 5
	var pending int64
	for attempt := 1; attempt <= maxAttempts; attempt++ {
		if err := h.db.WithContext(ctx).Model(&model.TorrentSnapshot{}).
			Where("status = ''").Count(&pending).Error; err != nil {
			logger.Warn("classify backfill count failed",
				zap.Int("attempt", attempt), zap.Int("max_attempts", maxAttempts), zap.Error(err))
			if attempt == maxAttempts {
				logger.Error("classify backfill gave up: count failed after all attempts",
					zap.Int("attempts", maxAttempts))
				return
			}
			select {
			case <-ctx.Done():
				logger.Warn("classify backfill count retry aborted by shutdown", zap.Error(ctx.Err()))
				return
			case <-time.After(backfillRetryInterval):
			}
			continue
		}
		if pending == 0 {
			return
		}
		break
	}
	logger.Info("classify backfill start", zap.Int64("pending", pending))
	// 预热：物化前快照行 status 全空——先按 name/title 提取组名预热 detector
	var names []string
	if err := h.db.WithContext(ctx).Model(&model.TorrentSnapshot{}).
		Where("status = ''").Limit(100000).Pluck("name", &names).Error; err != nil {
		logger.Warn("classify backfill warmup (names) failed", zap.Error(err))
	}
	groupSet := make(map[string]struct{})
	for _, n := range names {
		if g := util.ExtractGroupName(n); g != "" {
			groupSet[g] = struct{}{}
		}
	}
	var titles []string
	if err := h.db.WithContext(ctx).Model(&model.TorrentMetadata{}).
		Pluck("title", &titles).Error; err != nil {
		logger.Warn("classify backfill warmup (titles) failed", zap.Error(err))
	}
	for _, t := range titles {
		if g := util.ExtractGroupName(t); g != "" {
			groupSet[g] = struct{}{}
		}
	}
	if detector != nil {
		for g := range groupSet {
			detector.LookupGroup(ctx, g)
		}
	}
	// 行循环分批（2000/批·防大环境长事务）——§59.599 附·键集分页
	// （id > lastID 游标）：OFFSET 分页跑在会收缩的 status='' 集合上——
	// 已回填行离开集合后固定 OFFSET 越过幸存行头部·offset 超过剩余量时
	// 查询返空提前 break（29 实测：110483 趟内只消 56000·多靴几何收敛
	// 非设计单趟）。游标与集合变更解耦：每行按 id 序恰访一次·skip 行
	// （瞬态错误）让过游标自然防死循环·下次启动重试。
	const batch = 2000
	var processed int
	var lastID uint
	for {
		var rows []model.TorrentSnapshot
		if err := h.db.WithContext(ctx).Where("status = '' AND id > ?", lastID).
			Order("id").Limit(batch).Find(&rows).Error; err != nil {
			logger.Warn("classify backfill batch fetch failed, will resume on next boot",
				zap.Uint("last_id", lastID), zap.Error(err))
			break
		}
		if len(rows) == 0 {
			break
		}
		lastID = rows[len(rows)-1].ID
		if err := h.reclassifyRows(ctx, rows); err != nil {
			logger.Warn("classify backfill batch failed", zap.Uint("last_id", lastID), zap.Error(err))
		}
		processed += len(rows)
		if len(rows) < batch {
			break
		}
	}
	logger.Info("classify backfill done", zap.Int64("pending_was", pending), zap.Int("processed", processed))
}

// SweepMaterialization §59.603 刀1: 物化一致性周期兜底——全量重算（陈旧值
// 纠偏）。与 BackfillClassifyStatus 分工：backfill 管「未物化空值」（count
// 驱动·空则跳过）·sweep 管「陈旧值」（全行键集分页→reclassifyRows——
// 「仅变更时写」零写放大幂等·无变更零 UPDATE）。
//
// 触发链缺口背景（22 审计 2413 行陈旧）：组映射 seed/migration 变化、meta
// 行删除、syncer hidden 化、资产分阶段补齐——这些判定输入变化无钩子触发
// （§59.598 八钩覆盖面外）·物化停留陈旧值。本 sweep 盖一切漏网·最大滞后
// =一个周期（默认 24h）。启动延迟 10min（错峰 backfill/避开启动期锁竞争）。
//
// detector 缓存预热同 backfill（O4）。
func (h *PublishTorrentsHandler) SweepMaterialization(ctx context.Context, detector *publish.SourceSiteDetector, logger *zap.Logger) {
	if h.db == nil {
		return
	}
	// 预热（O4：先 Pluck 组名→LookupGroup·避开 N×LOWER 全表扫）
	var names []string
	if err := h.db.WithContext(ctx).Model(&model.TorrentSnapshot{}).
		Where("status != ''").Limit(100000).Pluck("name", &names).Error; err != nil {
		logger.Warn("materialize sweep warmup (names) failed", zap.Error(err))
	}
	var titles []string
	if err := h.db.WithContext(ctx).Model(&model.TorrentMetadata{}).
		Pluck("title", &titles).Error; err != nil {
		logger.Warn("materialize sweep warmup (titles) failed", zap.Error(err))
	}
	groupSet := make(map[string]struct{})
	for _, n := range names {
		if g := util.ExtractGroupName(n); g != "" {
			groupSet[g] = struct{}{}
		}
	}
	for _, t := range titles {
		if g := util.ExtractGroupName(t); g != "" {
			groupSet[g] = struct{}{}
		}
	}
	if detector != nil {
		for g := range groupSet {
			detector.LookupGroup(ctx, g)
		}
	}
	// 全行键集分页（id 游标·§59.599 先例——不收缩集合）
	const batch = 2000
	var swept int
	var lastID uint
	for {
		var rows []model.TorrentSnapshot
		if err := h.db.WithContext(ctx).Where("id > ?", lastID).
			Order("id").Limit(batch).Find(&rows).Error; err != nil {
			logger.Warn("materialize sweep batch fetch failed, will resume next cycle",
				zap.Uint("last_id", lastID), zap.Error(err))
			return
		}
		if len(rows) == 0 {
			break
		}
		lastID = rows[len(rows)-1].ID
		if err := h.reclassifyRows(ctx, rows); err != nil {
			logger.Warn("materialize sweep batch failed",
				zap.Uint("last_id", lastID), zap.Error(err))
			return
		}
		swept += len(rows)
		if len(rows) < batch {
			break
		}
	}
	logger.Info("materialize sweep done", zap.Int("swept", swept))
}

// ReclassifyByHashes §59.603 刀3: 公共重算入口（hash 集→扩簇重算）——
// main 装配闭包注入 syncer（hidden 化钩）用；跨包依赖桥。
func (h *PublishTorrentsHandler) ReclassifyByHashes(ctx context.Context, hashes []string) error {
	if len(hashes) == 0 {
		return nil
	}
	return h.reclassifySnapshots(ctx, "hash IN ?", hashes)
}

// reclassifyByMetaIDs §59.598 钩②辅助: meta 批量 ID→hash→重算对应快照行。
func (h *PublishTorrentsHandler) reclassifyByMetaIDs(ctx context.Context, ids []uint) {
	if h.db == nil || len(ids) == 0 {
		return
	}
	var hashes []string
	h.db.WithContext(ctx).Model(&model.TorrentMetadata{}).
		Where("id IN ?", ids).Pluck("info_hash", &hashes)
	if len(hashes) == 0 {
		return
	}
	if err := h.reclassifySnapshots(ctx, "hash IN ?", hashes); err != nil && h.logger != nil {
		h.logger.Warn("reclassify by meta ids failed", zap.Error(err))
	}
}

// handleBatchDelete §56.40: 批量删除元数据（硬删除，仅删快照不删种子）。
func (h *PublishTorrentsHandler) handleBatchDelete(w http.ResponseWriter, r *http.Request) {
	var req struct {
		IDs []uint `json:"ids"`
	}
	if !decodeJSONBody(w, r, &req) {
		return
	}
	if len(req.IDs) == 0 {
		Error(w, http.StatusBadRequest, 40001, "ids required")
		return
	}
	result := h.db.WithContext(r.Context()).
		Where("id IN ?", req.IDs).
		Delete(&model.TorrentMetadata{})
	if result.Error != nil {
		h.logger.Warn("batch delete failed", zap.Error(result.Error))
		Error(w, http.StatusInternalServerError, 50000, "db error")
		return
	}
	h.logger.Info("batch delete metadata", zap.Int("count", int(result.RowsAffected)))
	// §59.598 钩③: meta 删除→重算（回 unfetched）
	h.reclassifyByMetaIDs(r.Context(), req.IDs)
	Success(w, map[string]interface{}{"deleted": result.RowsAffected})
	// §59.661 审计69 V-04: 批量删除审计（物化输入清空面——与 68 篇
	// seed_clear 同语义）
	auditLog(r, "seeds", "batch_delete", "torrent", "",
		fmt.Sprintf(`{"deleted":%d}`, result.RowsAffected), "success")
}

func (h *PublishTorrentsHandler) handleStats(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	now := time.Now()
	todayStart := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())

	var stats struct {
		TodayPublish     int64 `json:"todayPublish"`
		TodaySuccess     int64 `json:"todaySuccess"`
		TodayFailed      int64 `json:"todayFailed"`
		PendingCount     int64 `json:"pendingCount"`
		ReviewedCount    int64 `json:"reviewedCount"`
		TotalMetadata    int64 `json:"totalMetadata"`
		YesterdayPublish int64 `json:"yesterdayPublish"`
		YesterdaySuccess int64 `json:"yesterdaySuccess"`
		UnreviewedCount  int64 `json:"unreviewedCount"`
	}

	yesterdayStart := todayStart.AddDate(0, 0, -1)

	// 今日发布数
	h.db.WithContext(ctx).Model(&model.PublishResultRecord{}).
		Where("created_at >= ?", todayStart).Count(&stats.TodayPublish)
	h.db.WithContext(ctx).Model(&model.PublishResultRecord{}).
		Where("created_at >= ? AND status = ?", todayStart, "completed").Count(&stats.TodaySuccess)
	h.db.WithContext(ctx).Model(&model.PublishResultRecord{}).
		Where("created_at >= ? AND status = ?", todayStart, "failed").Count(&stats.TodayFailed)

	// 昨日数据（环比）
	h.db.WithContext(ctx).Model(&model.PublishResultRecord{}).
		Where("created_at >= ? AND created_at < ?", yesterdayStart, todayStart).Count(&stats.YesterdayPublish)
	h.db.WithContext(ctx).Model(&model.PublishResultRecord{}).
		Where("created_at >= ? AND created_at < ? AND status = ?", yesterdayStart, todayStart, "completed").Count(&stats.YesterdaySuccess)

	// 未审核元数据
	h.db.WithContext(ctx).Model(&model.TorrentMetadata{}).
		Where("reviewed = ? AND torrent_id != '' AND torrent_id != '0'", false).
		Count(&stats.UnreviewedCount)

	// 队列深度
	h.db.WithContext(ctx).Model(&model.PublishCandidate{}).
		Where("publish_status IN ?", []string{"active", "pending"}).Count(&stats.PendingCount)

	// 已审核数据
	h.db.WithContext(ctx).Model(&model.TorrentMetadata{}).
		Where("reviewed = ? AND torrent_id != '' AND torrent_id != '0'", true).
		Count(&stats.ReviewedCount)

	// 总元数据数
	h.db.WithContext(ctx).Model(&model.TorrentMetadata{}).
		Where("torrent_id != '' AND torrent_id != '0'").
		Count(&stats.TotalMetadata)

	// 最近 10 条发布记录
	var recent []model.PublishResultRecord
	h.db.WithContext(ctx).Order("created_at DESC").Limit(10).Find(&recent)

	// 趋势图（可切换 7/30 天）
	days := 7
	if d := r.URL.Query().Get("days"); d == "30" {
		days = 30
	}
	weekAgo := todayStart.AddDate(0, 0, -(days - 1))
	type dayStat struct {
		Day     string `json:"day"`
		Success int64  `json:"success"`
		Failed  int64  `json:"failed"`
	}
	var trend []dayStat
	dayMap := make(map[string]*dayStat)
	for i := 0; i < days; i++ {
		d := weekAgo.AddDate(0, 0, i).Format("2006-01-02")
		dayMap[d] = &dayStat{Day: d}
	}
	// 审计 47 刀1：Rows 错误不再丢弃——失败时日志告警+安全降级（dayMap 零值趋势）
	rows, err := h.db.WithContext(ctx).
		Model(&model.PublishResultRecord{}).
		Select("DATE(created_at) as day, status, COUNT(*) as count").
		Where("created_at >= ?", weekAgo).
		Group("DATE(created_at), status").
		Order("day").
		Rows()
	if err != nil {
		h.logger.Warn("publish stats trend query failed", zap.Error(err))
	} else {
		defer func() { _ = rows.Close() }()
		for rows.Next() {
			var day, status string
			var count int64
			if err := rows.Scan(&day, &status, &count); err != nil {
				continue
			}
			if ds, ok := dayMap[day]; ok {
				if status == "completed" || status == "edited" {
					ds.Success += count
				} else if status == "failed" {
					ds.Failed += count
				}
			}
		}
		// 审计 47 刀1：迭代中断不静默——已聚合部分保留+日志告警（不得吞没）
		if err := rows.Err(); err != nil {
			h.logger.Warn("publish stats trend rows iteration failed", zap.Error(err))
		}
	}
	for i := 0; i < days; i++ {
		d := weekAgo.AddDate(0, 0, i).Format("2006-01-02")
		trend = append(trend, *dayMap[d])
	}

	// 目标站分布 Top 10
	type siteCount struct {
		Site  string `json:"site"`
		Count int64  `json:"count"`
	}
	var targetSiteTop []siteCount
	h.db.WithContext(ctx).
		Model(&model.PublishResultRecord{}).
		Select("target_site as site, COUNT(*) as count").
		Where("target_site != ''").
		Group("target_site").
		Order("count DESC").
		Limit(10).
		Find(&targetSiteTop)

	// 状态分布
	type statusCount struct {
		Status string `json:"status"`
		Count  int64  `json:"count"`
	}
	var statusDist []statusCount
	h.db.WithContext(ctx).
		Model(&model.PublishResultRecord{}).
		Select("status, COUNT(*) as count").
		Where("status != ''").
		Group("status").
		Order("count DESC").
		Find(&statusDist)

	Success(w, map[string]interface{}{
		"stats":               stats,
		"recent":              recent,
		"trend":               trend,
		"target_site_top":     targetSiteTop,
		"status_distribution": statusDist,
	})
}

// handleCoverageCache §56.37 遗漏 C: 轻量级覆盖缓存查询（只读 DB，不触发 L0/L1/L2/L3 查询）。
// 用于 CrossSeedPanel Step 2 目标站三色排除。
func (h *PublishTorrentsHandler) handleCoverageCache(w http.ResponseWriter, r *http.Request) {
	infoHash := r.URL.Query().Get("info_hash")
	if infoHash == "" {
		Error(w, http.StatusBadRequest, 40001, "info_hash 必填")
		return
	}

	if h.coverage == nil {
		Success(w, map[string]interface{}{"info_hash": infoHash, "sites": []interface{}{}})
		return
	}

	cached, _ := h.coverage.GetCachedCoverage(r.Context(), infoHash)

	type siteStatus struct {
		SiteName string `json:"siteName"`
		Status   string `json:"status"`
		Source   string `json:"source"`
	}
	sites := make([]siteStatus, 0, len(cached))
	for _, c := range cached {
		if c.Status == model.CoverageConfirmedHas || c.Status == model.CoverageProbablyHas {
			sites = append(sites, siteStatus{
				SiteName: c.SiteName,
				Status:   c.Status,
				Source:   c.Source,
			})
		}
	}

	Success(w, map[string]interface{}{
		"info_hash": infoHash,
		"sites":     sites,
	})
}

// dedupTorrentItems §56.40: 按 name+size 去重，同组优先保留官方小组源站的行。
func (h *PublishTorrentsHandler) dedupTorrentItems(ctx context.Context, items []map[string]interface{}) []map[string]interface{} {
	seen := make(map[string]int)
	var result []map[string]interface{}

	for _, item := range items {
		name, _ := item["name"].(string)
		size, _ := item["size"].(int64)
		key := name + "|" + strconv.FormatInt(size, 10)

		if idx, ok := seen[key]; ok {
			if h.sourceDetector != nil {
				groupName := util.ExtractGroupName(name)
				if groupName != "" {
					if officialSite := h.sourceDetector.LookupGroup(ctx, groupName); officialSite != "" {
						if itemHasSite(item, officialSite) && !itemHasSite(result[idx], officialSite) {
							result[idx] = item
						}
					}
				}
			}
			continue
		}
		seen[key] = len(result)
		result = append(result, item)
	}
	return result
}

func itemHasSite(item map[string]interface{}, site string) bool {
	sites, ok := item["source_sites"].([]string)
	if !ok {
		return false
	}
	for _, s := range sites {
		if s == site {
			return true
		}
	}
	return false
}

// handleGetSourcePriority §56.40: 读取源站点优先级配置。
func (h *PublishTorrentsHandler) handleGetSourcePriority(w http.ResponseWriter, r *http.Request) {
	priority := h.getSourcePriority(r.Context())
	if len(priority) == 0 {
		priority = h.defaultSourcePriority(r.Context())
	}
	Success(w, map[string]interface{}{"priority": priority})
}

// handleSetSourcePriority §56.40: 保存源站点优先级配置。
func (h *PublishTorrentsHandler) handleSetSourcePriority(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Priority []string `json:"priority"`
	}
	if !decodeJSONBody(w, r, &req) {
		return
	}
	data, _ := json.Marshal(req.Priority)
	h.db.WithContext(r.Context()).Exec(
		"INSERT INTO system_settings (key, value) VALUES (?, ?) ON CONFLICT(key) DO UPDATE SET value = excluded.value",
		"source_priority", string(data))
	Success(w, map[string]interface{}{"priority": req.Priority})
}

func (h *PublishTorrentsHandler) getSourcePriority(ctx context.Context) []string {
	var val string
	if err := h.db.WithContext(ctx).Raw("SELECT value FROM system_settings WHERE key = 'source_priority' LIMIT 1").Row().Scan(&val); err != nil {
		return nil
	}
	var priority []string
	if err := json.Unmarshal([]byte(val), &priority); err != nil {
		return nil
	}
	return priority
}

// defaultSourcePriority 生成默认优先级：官组映射站在前，其余 is_source 站按名称排序。
func (h *PublishTorrentsHandler) defaultSourcePriority(ctx context.Context) []string {
	// 只返回 is_source=true 且有 cookie 的站点（对齐 PTNexus）
	var builtinSites []string
	h.db.WithContext(ctx).Model(&model.ReleaseGroupMapping{}).
		Distinct("site_name").
		Where("is_builtin = ?", true).
		Pluck("site_name", &builtinSites)

	var sourceSites []string
	h.db.WithContext(ctx).Model(&model.Site{}).
		Where("enabled = ? AND is_source = ? AND cookie != ''", true, true).
		Order("name").
		Pluck("name", &sourceSites)

	builtinSet := make(map[string]bool, len(builtinSites))
	for _, s := range builtinSites {
		builtinSet[s] = true
	}

	var result []string
	// builtin 官组站排前面（且必须在 sourceSites 列表里，即有 cookie）
	sourceSet := make(map[string]bool, len(sourceSites))
	for _, s := range sourceSites {
		sourceSet[s] = true
	}
	for _, s := range builtinSites {
		if s != "" && sourceSet[s] {
			result = append(result, s)
		}
	}
	for _, s := range sourceSites {
		if !builtinSet[s] {
			result = append(result, s)
		}
	}
	return result
}

// handleGetFetchPriority §59.20: 读取"获取数据"站点优先级。
func (h *PublishTorrentsHandler) handleGetFetchPriority(w http.ResponseWriter, r *http.Request) {
	priority := h.getFetchPrioritySetting(r.Context())
	if len(priority) == 0 {
		priority = h.defaultSourcePriority(r.Context())
	}
	Success(w, map[string]interface{}{"priority": priority})
}

// handleSetFetchPriority §59.20: 保存"获取数据"站点优先级。
func (h *PublishTorrentsHandler) handleSetFetchPriority(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Priority []string `json:"priority"`
	}
	if !decodeJSONBody(w, r, &req) {
		return
	}
	data, _ := json.Marshal(req.Priority)
	h.db.WithContext(r.Context()).Exec(
		"INSERT INTO system_settings (key, value) VALUES (?, ?) ON CONFLICT(key) DO UPDATE SET value = excluded.value",
		"fetch_priority", string(data))
	Success(w, map[string]interface{}{"priority": req.Priority})
}

func (h *PublishTorrentsHandler) getFetchPrioritySetting(ctx context.Context) []string {
	var val string
	if err := h.db.WithContext(ctx).Raw("SELECT value FROM system_settings WHERE key = 'fetch_priority' LIMIT 1").Row().Scan(&val); err != nil {
		return nil
	}
	var priority []string
	if err := json.Unmarshal([]byte(val), &priority); err != nil {
		return nil
	}
	return priority
}

// ==================== 种子配置页 API（§59.20） ====================

// handleListSeedData §56.37: /publish/seed-data 列表（torrent_metadata 已 review 的记录）。
// 用于 /publish/data 页面（一站多种）。P1 优先级，P0 先实现基本列表。
func (h *PublishTorrentsHandler) handleListSeedData(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	// §59.552 统一分页契约（顺修负数/超大 page_size 直通：旧版仅 ==0 回落，
	// ?page_size=-5 会以 Limit(-5) 直通 GORM=SQLite 无限制全表拉取）
	page, pageSize := parsePagination(r)
	search := q.Get("search")
	sourceSite := q.Get("source_site")
	reviewStatus := q.Get("review_status") // all（默认）/ reviewed / unreviewed

	fetchSource := q.Get("fetch_source")
	if fetchSource == "" {
		fetchSource = "batch_fetch"
	}

	query := h.db.WithContext(r.Context()).Model(&model.TorrentMetadata{}).
		Where("torrent_id != '' AND torrent_id != '0'")
	if fetchSource != "all" {
		query = query.Where("fetch_source = ?", fetchSource)
	}

	if search != "" {
		// 13 刀1（v0.0.1656）: LIKE 转义收编（V-01）。
		like := util.LikeContains(search)
		query = query.Where("title LIKE ?"+util.LikeEscapeSuffix+" OR subtitle LIKE ?"+util.LikeEscapeSuffix+" OR info_hash LIKE ?"+util.LikeEscapeSuffix, like, like, like)
	}
	if sourceSite != "" {
		query = query.Where("site_name = ?", sourceSite)
	}
	switch reviewStatus {
	case "reviewed":
		query = query.Where("reviewed = ?", true)
	case "unreviewed":
		query = query.Where("reviewed = ?", false)
	}

	var total int64
	query.Count(&total)

	var metas []model.TorrentMetadata
	query.Order("updated_at DESC").
		Offset((page - 1) * pageSize).
		Limit(pageSize).
		Find(&metas)

	Success(w, map[string]interface{}{
		"items":     metas,
		"total":     total,
		"page":      page,
		"page_size": pageSize,
	})
}
