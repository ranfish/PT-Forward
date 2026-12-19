package db

import (
	"fmt"

	"gorm.io/gorm"
)

// §59.656 刀4 联合回归：四个键值归一〔DB 假默认→定案矩阵〕。
//
// DB 里的 90/1 是前端 fallback 兜底数字写入的——不是用户显式调整
// ——不是主权表达——归一回定案矩阵。
//
// 幂等：值已是矩阵值则跳过。
func init() {
	RegisterMigration(201, "key_value_normalize", func(gormDB *gorm.DB) error {
		fixes := map[string]string{
			"data_cleanup_audit_log_days":       "90→30", // L2 审计
			"data_cleanup_ptgen_cache_days":     "90→30", // L6 ptgen 例外
			"data_cleanup_seeding_archive_days": "90→30", // 状态自愈
			"torrent_traffic_retention_days":    "1→7",   // L5 raw
		}
		for key, change := range fixes {
			var current string
			gormDB.Raw("SELECT value FROM system_settings WHERE key = ?", key).Scan(&current)
			// 只改 DB 假默认值〔90 或 1〕——用户已改过的值不动
			var newVal string
			switch key {
			case "data_cleanup_audit_log_days", "data_cleanup_ptgen_cache_days", "data_cleanup_seeding_archive_days":
				if current == "90" {
					newVal = "30"
				}
			case "torrent_traffic_retention_days":
				if current == "1" {
					newVal = "7"
				}
			}
			if newVal != "" {
				if err := gormDB.Exec("UPDATE system_settings SET value = ? WHERE key = ?", newVal, key).Error; err != nil {
					return fmt.Errorf("normalize %s: %w", key, err)
				}
				fmt.Printf("[migration201] %s: %s\n", key, change)
			}
		}
		return nil
	})
}
