package db

import (
	"fmt"

	"gorm.io/gorm"
)

// migration187 §59.601（§59.598 物化簇聚合语义回归修复·刀2）: 全量重物化
// ——清空物化三列，启动 backfill（§59.599 count 驱动+键集分页+重试全加固
// 链）自动全量重算。
//
// 案：v0.0.1686 物化判定源 meta 行级直查（info_hash = snap.Hash）——同簇
// 行各自物化出不同值（辅种形态：主种行 reviewed·幸存辅种行 unfetched），
// 显示读幸存行物化列=行级值 ≠ 旧行为簇聚合值（loadSeedMetas 三元组反查
// 簇内全部 hash 的 metas→selectSourceMeta→classify）。243 scoped reviewed
// total=0（5502 行被折叠）实锤·九状态桶全错位。
//
// 清空范围：status/group_name/no_transfer_until 三列全表（行级错值全量
// 重算——v0.0.1686-1690 间落库值均为行级口径）。过渡期（清空后到 backfill
// 完成）空值行走列表兜底（classifySeedStatusLite 现场计算=簇聚合 meta）——
// 恰好是旧行为正确值·零错误窗口。自愈 B2 双通道兜底。
//
// 幂等：migration 单次执行（schema_migrations 记录）·重算由 count 驱动
// （零标记——§59.599 先例）。新装环境：表空/行少·backfill 秒级收敛。
func init() {
	RegisterMigration(187, "snapshot_status_materialize_recluster", func(gormDB *gorm.DB) error {
		if err := gormDB.Exec(`UPDATE torrent_snapshots
			SET status = '', group_name = '', no_transfer_until = NULL`).Error; err != nil {
			return fmt.Errorf("clear materialized columns: %w", err)
		}
		return nil
	})
}
