package db

import (
	"fmt"

	"gorm.io/gorm"
)

// §59.656 刀3 migration199：rule_executions 节流——repeat_count 列+复合索引。
//
// 节流设计（层1 定案）：同 hash+rule_id+action+result+task_id+同日
// 的重复执行不再逐行 INSERT——改为当日首行 repeat_count+1（upsert）。
// 33k/天 → ~3k/天（10 倍减量）。
//
// 复合索引：支持当日同键的快速查找。
func init() {
	RegisterMigration(199, "rule_executions_throttle", func(gormDB *gorm.DB) error {
		// repeat_count 列（幂等：已存在跳过）
		var colCnt int
		gormDB.Raw("SELECT COUNT(*) FROM pragma_table_info('rule_executions') WHERE name = 'repeat_count'").Scan(&colCnt)
		if colCnt == 0 {
			if err := gormDB.Exec("ALTER TABLE rule_executions ADD COLUMN repeat_count integer DEFAULT 1").Error; err != nil {
				return fmt.Errorf("add repeat_count: %w", err)
			}
			fmt.Println("[migration199] rule_executions + repeat_count 列")
		}

		// 复合索引：info_hash + rule_id + created_at（当日查找——action/result/
		// task_id 在 WHERE 补充·前缀索引覆盖高频查找）
		var idxCnt int
		gormDB.Raw("SELECT COUNT(*) FROM sqlite_master WHERE type='index' AND name='idx_rule_exec_throttle'").Scan(&idxCnt)
		if idxCnt == 0 {
			if err := gormDB.Exec("CREATE INDEX idx_rule_exec_throttle ON rule_executions(info_hash, rule_id, created_at)").Error; err != nil {
				return fmt.Errorf("create index: %w", err)
			}
			fmt.Println("[migration199] rule_executions + idx_rule_exec_throttle")
		}
		return nil
	})
}
