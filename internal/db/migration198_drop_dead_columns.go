package db

import (
	"fmt"

	"gorm.io/gorm"
)

// §59.655 刀4 migration198：双轨退役——四死列删除。
//
// 删列（零消费终验全过）：
//   · delete_rule_ids    —— 规则绑定迁 rule_tasks（migration196 收编·
//     刀2/刀3 两域引擎已切·restoreFitTimer 已切任务表）
//   · auto_delete_cron   —— 下载域节奏迁任务·刷流域零消费（③甲实证）
//   · super_seeding_default —— 两域引擎零消费（双死字段）
//   · fit_time_check_ms  —— 两域引擎零消费（双死字段）
//
// 幂等：列不存在时 ALTER 报错吞掉（SQLite 形态·重跑零副作用）。
func init() {
	RegisterMigration(198, "drop_dead_columns", func(gormDB *gorm.DB) error {
		for _, col := range []string{
			"delete_rule_ids",
			"auto_delete_cron",
			"super_seeding_default",
			"fit_time_check_ms",
		} {
			// 存在性检查（幂等：列已删/新装未建都跳过）
			var cnt int
			gormDB.Raw("SELECT COUNT(*) FROM pragma_table_info('seeding_client_configs') WHERE name = ?", col).Scan(&cnt)
			if cnt == 0 {
				continue
			}
			if err := gormDB.Exec(fmt.Sprintf(
				"ALTER TABLE seeding_client_configs DROP COLUMN %s", col)).Error; err != nil {
				return fmt.Errorf("drop column %s: %w", col, err)
			}
			fmt.Printf("[migration198] seeding_client_configs 删列 %s\n", col)
		}
		return nil
	})
}
