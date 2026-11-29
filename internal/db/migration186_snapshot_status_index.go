package db

import (
	"fmt"

	"gorm.io/gorm"
)

// migration186 §59.599 刀3（P0-C）: 修复 idx_snapshots_status 废件索引。
//
// 案：v0.0.1686 的 TorrentSnapshot model 把三个 index:idx_snapshots_status
// 声明全写在 Status 一个字段上（GORM 同名声明按字段聚合→实际建出
// (status,status,status)——22/29 双库 PRAGMA 实锤；composite 值在索引名
// 显式给定时被忽略·GORM 源码 schema/index.go:121 COMPOSITE 分支定案。
// 正确写法=参与字段各自声明一次——同文件 idx_snapshot_hash_client 先例，
// model 侧已同批纠正）。
//
// 本 migration 幂等重建（两态收敛）：DROP IF EXISTS（存量废件/新装由
// AutoMigrate 建出的正确件通吃）+ CREATE 正确复合 (client_uid, save_path,
// status)。装配序：AutoMigrate(main.go:127) 先跑（新装建正确件·存量因
// 同名存在而跳过）→ RunMigrations(main.go:287) 后跑统一收敛。
// 废索引首列碰巧=status·纯 status 查找仍走它（功能没坏测试没红——设计
// 实现脱节潜伏）；真复合索引是 heal 闸门 count 零成本与 C2 SQL 直筛
// 下推的前置。形态由 migration186 锚（幂等双跑+PRAGMA 断言）锁定。
func init() {
	RegisterMigration(186, "snapshot_status_composite_index_fix", func(gormDB *gorm.DB) error {
		if err := gormDB.Exec("DROP INDEX IF EXISTS idx_snapshots_status").Error; err != nil {
			return fmt.Errorf("drop idx_snapshots_status: %w", err)
		}
		if err := gormDB.Exec(`CREATE INDEX IF NOT EXISTS idx_snapshots_status
			ON torrent_snapshots(client_uid, save_path, status)`).Error; err != nil {
			return fmt.Errorf("create idx_snapshots_status: %w", err)
		}
		return nil
	})
}
