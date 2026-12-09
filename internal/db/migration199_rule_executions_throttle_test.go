package db

import (
	"testing"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// §59.656 刀3 锚：migration199 repeat_count 列+索引。
func TestMigration199_ThrottleColumn(t *testing.T) {
	gormDB, err := gorm.Open(sqlite.Open("file:mig199_test?mode=memory&cache=shared"), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	for _, tbl := range []string{"rule_executions", "schema_migrations"} {
		defer gormDB.Exec("DROP TABLE IF EXISTS " + tbl)
	}
	// 建表（无 repeat_count 列——旧形态）
	if err := gormDB.Exec(`CREATE TABLE rule_executions (
		id integer PRIMARY KEY AUTOINCREMENT,
		created_at datetime, updated_at datetime,
		rule_id integer, info_hash text, action text, result text, task_id integer)`).Error; err != nil {
		t.Fatalf("create: %v", err)
	}

	if err := runMigration(gormDB, 199); err != nil {
		t.Fatalf("migration199: %v", err)
	}

	// ① repeat_count 列在
	var colCnt int
	gormDB.Raw("SELECT COUNT(*) FROM pragma_table_info('rule_executions') WHERE name = 'repeat_count'").Scan(&colCnt)
	if colCnt != 1 {
		t.Errorf("①repeat_count 列应存在: %d", colCnt)
	}

	// ② 复合索引在
	var idxCnt int
	gormDB.Raw("SELECT COUNT(*) FROM sqlite_master WHERE type='index' AND name='idx_rule_exec_throttle'").Scan(&idxCnt)
	if idxCnt != 1 {
		t.Errorf("②idx_rule_exec_throttle 应存在: %d", idxCnt)
	}

	// ③ 幂等重跑
	if err := runMigration(gormDB, 199); err != nil {
		t.Fatalf("③重跑: %v", err)
	}
}
