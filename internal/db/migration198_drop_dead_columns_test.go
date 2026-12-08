package db

import (
	"testing"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// §59.655 刀4 锚：migration198 四死列退役。
// 覆盖：①旧库列删 ②幂等重跑（列已删零副作用）③新装形态（列不在跳过）。
func TestMigration198_DropDeadColumns(t *testing.T) {
	gormDB, err := gorm.Open(sqlite.Open("file:mig198_test?mode=memory&cache=shared"), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer gormDB.Exec("DROP TABLE IF EXISTS seeding_client_configs")
	defer gormDB.Exec("DELETE FROM schema_migrations WHERE id = 198")

	// 旧库形态：全列建
	if err := gormDB.Exec(`CREATE TABLE seeding_client_configs (
		id integer PRIMARY KEY AUTOINCREMENT, client_uid integer, role text,
		delete_rule_ids text, auto_delete_cron text,
		super_seeding_default numeric, fit_time_check_ms integer,
		maindata_cron text, scope text)`).Error; err != nil {
		t.Fatalf("create: %v", err)
	}
	gormDB.Exec(`INSERT INTO seeding_client_configs (client_uid, role, delete_rule_ids, auto_delete_cron) VALUES (7, 'download', '1,2', '*/5 * * * *')`)

	if err := runMigration(gormDB, 198); err != nil {
		t.Fatalf("migration198: %v", err)
	}
	// ① 四列删
	for _, col := range []string{"delete_rule_ids", "auto_delete_cron", "super_seeding_default", "fit_time_check_ms"} {
		var cnt int
		gormDB.Raw("SELECT COUNT(*) FROM pragma_table_info('seeding_client_configs') WHERE name = ?", col).Scan(&cnt)
		if cnt != 0 {
			t.Errorf("①列 %s 应已删", col)
		}
	}
	// ② 幂等重跑
	if err := runMigration(gormDB, 198); err != nil {
		t.Fatalf("rerun: %v", err)
	}
	// ③ 新装形态（重建无死列表→跳过不炸）
	gormDB.Exec("DROP TABLE seeding_client_configs")
	gormDB.Exec(`CREATE TABLE seeding_client_configs (id integer PRIMARY KEY AUTOINCREMENT, client_uid integer)`)
	if err := runMigration(gormDB, 198); err != nil {
		t.Errorf("③新装形态应跳过不炸: %v", err)
	}
}
