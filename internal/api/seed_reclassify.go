package api

import (
	"context"
	"fmt"
	"time"

	"github.com/ranfish/pt-forward/internal/model"
	"github.com/ranfish/pt-forward/internal/util"
	"go.uber.org/zap"
)

// §59.598（classify 七态物化·§59.692 增 group_banned）: 重算公共单点——八钩子全经此（B1）。
//
// 物化=classifySeedStatusLite（唯一判定源）的缓存结果。本函数对选中的
// 快照行重算 status/group_name/no_transfer_until 三列并写回。所有失效
// 触发钩子（meta 写点/审核/清除/烙印/外部表 CRUD）统一调这里——禁止
// 各处手写 UPDATE（§59.26 漂移预防）。
//
// syncer（跨包）不走这里：新行 status 留空 → 直筛自愈通道补算（B2）。
//
// 批量语义：WHERE 形态选择（hash 精确 / 组名反查索引）——大环境（22 24606
// 行/路径）下 reclassifyAll 慎用（仅 migration backfill/自愈用）。
func (h *PublishTorrentsHandler) reclassifySnapshots(ctx context.Context, where string, args ...interface{}) error {
	var snaps []model.TorrentSnapshot
	if err := h.db.WithContext(ctx).Where(where, args...).Find(&snaps).Error; err != nil {
		return fmt.Errorf("reclassify: load snapshots: %w", err)
	}
	return h.reclassifyRows(ctx, snaps)
}

// reclassifyRows §59.601（簇聚合判定）: 物化=列表簇状态缓存——行集按
// 三元组扩簇，每簇取显示口径幸存行（is_hidden=0 ∧ progress>=1.0 的
// MAX(id)——seedDedupSubquery 同款）+ 簇内 is_hidden=0 行全部 hash 的
// metas（loadSeedMetas 三元组反查同源）→ selectSourceMeta best →
// classifySeedStatusLite(幸存行.name, best, isMusic, 幸存行.FetchFailedAt)
// → 一簇一值 → 簇内全行写三列（含 hidden 行——unhide 后值正确）。
//
// §59.598 回归修复（243 案）：原实现 meta 行级直查（info_hash = snap.Hash）
// ——同簇行各自物化（主种 reviewed·辅种 unfetched），显示读幸存行物化列
// =行级值 ≠ 旧行为簇聚合值。本刀判定层扩簇统一吸收钩子扩簇：hash/组名
// 触发的钩子无需改 WHERE——判定层自动扩展到整簇。
//
// 错误分类（§59.599 刀1 语义保留·批量化形态）：扩簇/metas 查询瞬态错误
// =整批 skip 返错（调用方 Warn·下次触发幂等重试）；metas NotFound=合法
// 空集（无获取——unfetched 正确路径）；music 预查失败=降级 isMusic=false
// （loadSeedMetas 同款 Warn 降级）；UPDATE 失败=逐行 Warn 不中断。
// 幸存行缺失的簇（全 hidden/未完成——显示不可见）跳过：物化值语义=显示
// 值缓存·不可见行无需缓存（unhide/完成后经钩子或自愈补算）。
func (h *PublishTorrentsHandler) reclassifyRows(ctx context.Context, snaps []model.TorrentSnapshot) error {
	if len(snaps) == 0 {
		return nil
	}
	// ① 种子行 hash 去重 → 扩簇（三元组 row-value 子查询拼写进 WHERE
	// 字符串——builder 子查询实参会被 sqlcheck 合成占位符破坏行值元数
	// ·loadSeedMetas/buildSeedClusterIndexPage 同款已证形态·SQLite 3.15+）
	hashSet := make(map[string]struct{}, len(snaps))
	for i := range snaps {
		hashSet[snaps[i].Hash] = struct{}{}
	}
	hashes := make([]string, 0, len(hashSet))
	for hs := range hashSet {
		hashes = append(hashes, hs)
	}
	// ② 扩簇加载：三元组反查全部行（含 hidden/幸存行——不限条件：物化
	// 覆盖行全集·显示口径在 ③⑤ 内收窄）
	var clusterRows []model.TorrentSnapshot
	if err := h.db.WithContext(ctx).Model(&model.TorrentSnapshot{}).
		Where("(client_uid, save_path, name) IN (SELECT client_uid, save_path, name FROM torrent_snapshots WHERE hash IN ?)", hashes).
		Find(&clusterRows).Error; err != nil {
		return fmt.Errorf("reclassify: cluster expand: %w", err)
	}
	if len(clusterRows) == 0 {
		return nil
	}
	// ③ 按三元组分桶 + 显示口径幸存行 + metas hash 集合（is_hidden=0 行
	// ——loadSeedMetas 反查同款·无 progress 条件）
	type ckey struct {
		uid  uint
		path string
		name string
	}
	type bucket struct {
		rows     []model.TorrentSnapshot
		survivor *model.TorrentSnapshot
		hashes   map[string]struct{}
	}
	buckets := make(map[ckey]*bucket)
	for i := range clusterRows {
		row := &clusterRows[i]
		k := ckey{uid: row.ClientUID, path: row.SavePath, name: row.Name}
		b := buckets[k]
		if b == nil {
			b = &bucket{hashes: make(map[string]struct{})}
			buckets[k] = b
		}
		b.rows = append(b.rows, *row)
		if row.IsHidden {
			continue
		}
		// metas 反查口径：is_hidden=0 行的 hash（loadSeedMetas 同款·无
		// progress 条件——簇元数据不因下载未完成而缺席）
		b.hashes[row.Hash] = struct{}{}
		// 显示口径幸存行：is_hidden=0 ∧ progress>=1.0 的 MAX(id)
		// （seedDedupSubquery 同款）
		if row.Progress >= 1.0 && (b.survivor == nil || row.ID > b.survivor.ID) {
			b.survivor = row
		}
	}
	// ④ 全批簇 hash → metas 一次查询（瞬态错误=整批返错·NotFound=空集）。
	// §59.603 附（§59.1662 同型第三犯·29 生产实锤）：批 2000 种子行经扩簇
	// 后 allHashes 可远超 SQLite 变量上限 32766（辅种巨簇·29 sweep 首扫
	// last_id=65951810 批实锤 too many SQL variables）——分块查询根治
	// （任何入口（sweep/backfill/钩子）统一安全）。
	var allHashes []string
	for _, b := range buckets {
		for hs := range b.hashes {
			allHashes = append(allHashes, hs)
		}
	}
	var metas []model.TorrentMetadata
	const hashChunk = 30000 // < 32766 变量上限（含语句其它参数余量）
	for i := 0; i < len(allHashes); i += hashChunk {
		end := i + hashChunk
		if end > len(allHashes) {
			end = len(allHashes)
		}
		var part []model.TorrentMetadata
		if err := h.db.WithContext(ctx).
			Where("info_hash IN ?", allHashes[i:end]).
			Order("updated_at DESC").
			Find(&part).Error; err != nil {
			return fmt.Errorf("reclassify: load metas: %w", err)
		}
		metas = append(metas, part...)
	}
	// music 批量预查（loadSeedMetas 同款·失败降级 isMusic=false）——同
	// §59.603 附变量上限分块（info_hash IN 大集同型）
	musicMeta := make(map[string]bool)
	if len(metas) > 0 {
		type musicRow struct {
			InfoHash string
		}
		var musicRows []musicRow
		for i := 0; i < len(allHashes); i += hashChunk {
			end := i + hashChunk
			if end > len(allHashes) {
				end = len(allHashes)
			}
			var part []musicRow
			if err := h.db.WithContext(ctx).Model(&model.TorrentMetadata{}).
				Select("info_hash").
				Where("info_hash IN ? AND detail_source_json LIKE ?", allHashes[i:end], `%"music":{%`).
				Scan(&part).Error; err != nil && h.logger != nil {
				h.logger.Warn("reclassify: music hash precheck failed, fallback to non-music",
					zap.Error(err))
				break // 降级（loadSeedMetas 同款语义——不中断主判定）
			} else {
				musicRows = append(musicRows, part...)
			}
		}
		for _, mr := range musicRows {
			musicMeta[mr.InfoHash] = true
		}
	}
	// meta 按簇分桶（hash→簇经 ③ 的 hashes 归属——一 hash 只属一簇）
	metaByCluster := make(map[ckey][]model.TorrentMetadata)
	{
		hashToKey := make(map[string]ckey, len(allHashes))
		for k, b := range buckets {
			for hs := range b.hashes {
				hashToKey[hs] = k
			}
		}
		for i := range metas {
			k, ok := hashToKey[metas[i].InfoHash]
			if ok {
				metaByCluster[k] = append(metaByCluster[k], metas[i])
			}
		}
	}
	// ⑤ 每簇判定（幸存行缺失=跳过——显示不可见无需物化）+ 簇内全行写
	for k, b := range buckets {
		if b.survivor == nil {
			continue
		}
		survivor := b.survivor
		var meta *model.TorrentMetadata
		if metas := metaByCluster[k]; len(metas) > 0 {
			meta = h.selectSourceMeta(metas)
		}
		isMusic := meta != nil && musicMeta[meta.InfoHash]
		status := h.classifySeedStatusLite(ctx, survivor.Name, meta, isMusic, survivor.FetchFailedAt != nil)
		groupName := util.ExtractGroupName(survivor.Name)
		if groupName == "" && meta != nil {
			groupName = util.ExtractGroupName(meta.Title)
			if groupName == "" {
				groupName = groupFromReleaseGroupSlot(meta.ReleaseGroup)
			}
		}
		var until *time.Time
		if meta != nil {
			until = meta.NoTransferUntil
		}
		// 簇内全行写同值（仅变更时——避免无谓 UPDATE 放大 IO；WHERE
		// hash+client_uid=syncer upsert 键精确单行）
		for i := range b.rows {
			row := &b.rows[i]
			if row.Status == status && row.GroupName == groupName && timePtrEqual(row.NoTransferUntil, until) {
				continue
			}
			if err := h.db.WithContext(ctx).Model(&model.TorrentSnapshot{}).
				Where("hash = ? AND client_uid = ?", row.Hash, row.ClientUID).
				Updates(map[string]interface{}{
					"status":            status,
					"group_name":        groupName,
					"no_transfer_until": until,
				}).Error; err != nil {
				h.logger.Warn("reclassify: update snapshot failed",
					zap.String("hash", row.Hash), zap.Uint("client_uid", row.ClientUID), zap.Error(err))
			}
		}
	}
	return nil
}

// reclassifyByGroup O5: 外部表（组映射/外站注册表）CRUD 钩子——按物化
// group_name 列索引反查受影响行（免全表 LIKE 扫）。
func (h *PublishTorrentsHandler) reclassifyByGroup(ctx context.Context, groupName string) {
	if groupName == "" {
		return
	}
	if err := h.reclassifySnapshots(ctx, "group_name = ?", groupName); err != nil {
		h.logger.Warn("reclassify by group failed", zap.String("group", groupName), zap.Error(err))
	}
}

func timePtrEqual(a, b *time.Time) bool {
	if a == nil && b == nil {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return a.Equal(*b)
}
