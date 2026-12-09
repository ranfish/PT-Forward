package db

import (
	"fmt"

	"gorm.io/gorm"
)

// §59.656 刀4 migration200：死表 3 张 drop。
//
// 死表判定（四轮回归确认）：
//   ·publish_group_status_histories：§59.331 设计未实施——零写入零消费
//   ·reseed_iyuu_logs/rss_fetch_logs：刀4 回归修正——有活跃写入代码——不 drop
//   ·download_client_configs：§59.167 已定性废弃（migration4 源表）
//   ·freeze_events：httpclient 冻结事件——已改内存事件不落库
//
// 242 实测：freeze_events 有 3087 行历史数据〔用户知情确认 drop〕。
// 其余四张全零行。
//
// 幂等：表不存在跳过。
func init() {
	RegisterMigration(200, "drop_dead_tables", func(gormDB *gorm.DB) error {
		for _, table := range []string{
			"publish_group_status_histories",
			"download_client_configs",
			"freeze_events",
		} {
			var cnt int
			gormDB.Raw("SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name = ?", table).Scan(&cnt)
			if cnt == 0 {
				continue
			}
			if err := gormDB.Exec("DROP TABLE IF EXISTS " + table).Error; err != nil {
				return fmt.Errorf("drop %s: %w", table, err)
			}
			fmt.Printf("[migration200] 死表 drop: %s\n", table)
		}
		return nil
	})
}
