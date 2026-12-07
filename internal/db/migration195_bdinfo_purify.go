package db

import (
	"fmt"

	"gorm.io/gorm"
)

// §59.653 追记四（案 B'）migration195：bd_info 列语义收紧的存量清空。
// bd_info 列从「混装（本地扫描完整版+源站转述精简版）」收紧为「本地铁证
// 唯一存储」——源站转述的精简版（无 QUICK SUMMARY 锚）清空·数据回源
// DetailSourceJSON.bdinfo（fetch 时已持久化·零丢失——107 行重合实证）。
// 幂等：精简版行清空后重跑零命中+schema_migrations applied 防重跑。
func init() {
	RegisterMigration(195, "bdinfo_purify", func(gormDB *gorm.DB) error {
		res := gormDB.Exec(
			"UPDATE torrent_metadata SET bd_info = '' WHERE bd_info != '' AND bd_info NOT LIKE '%QUICK SUMMARY%'")
		if res.Error != nil {
			return fmt.Errorf("bdinfo purify: %w", res.Error)
		}
		// 可观测：清空行数入 name（log 侧由 RunMigrations 统一输出）
		if res.RowsAffected > 0 {
			_ = gormDB.Exec(fmt.Sprintf(
				"UPDATE schema_migrations SET name = name || ' (purged %d rows)' WHERE version = 195 AND name = 'bdinfo_purify'",
				res.RowsAffected))
		}
		return nil
	})
}
