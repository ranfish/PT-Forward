package db

import (
	"testing"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// §59.655 刀2 回归锚：migration197 role 空值归正。
// 覆盖：①配置行 role='' 按客户端归正 ②seeding 客户端上的 download
// 任务归正（migration196 兜底错误修正）③download 客户端任务不动
// ④悬空 client 行保守归 download ⑤幂等重跑。
func TestMigration197_RoleNormalize(t *testing.T) {
	gormDB, err := gorm.Open(sqlite.Open("file:mig197_test?mode=memory&cache=shared"), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	for _, tbl := range []string{"clients", "seeding_client_configs", "rule_tasks", "schema_migrations"} {
		defer gormDB.Exec("DROP TABLE IF EXISTS " + tbl)
	}
	for _, ddl := range []string{
		`CREATE TABLE clients (id integer PRIMARY KEY, name text, role text)`,
		`CREATE TABLE seeding_client_configs (id integer PRIMARY KEY AUTOINCREMENT, client_uid integer, role text)`,
		`CREATE TABLE rule_tasks (id integer PRIMARY KEY AUTOINCREMENT, client_uid integer, role text)`,
	} {
		if err := gormDB.Exec(ddl).Error; err != nil {
			t.Fatalf("ddl: %v", err)
		}
	}
	// 造数：seeding 客户端 13 / download 客户端 7 / 无 client 99
	gormDB.Exec(`INSERT INTO clients (id, name, role) VALUES (13, 'Seeding', 'seeding'), (7, 'DTU', 'download')`)
	gormDB.Exec(`INSERT INTO seeding_client_configs (client_uid, role) VALUES (13, ''), (7, 'download')`)
	// 造数：migration196 兜底错误形态（seeding 客户端上的 download 任务）
	// / 正确形态×2 / 悬空 client·保守 download
	gormDB.Exec(`INSERT INTO rule_tasks (client_uid, role) VALUES
		(13, 'download'), (7, 'download'), (99, 'download'), (13, 'seeding')`)

	if err := runMigration(gormDB, 197); err != nil {
		t.Fatalf("migration197: %v", err)
	}

	var cfg13, cfg7 string
	gormDB.Raw("SELECT role FROM seeding_client_configs WHERE client_uid = 13").Scan(&cfg13)
	gormDB.Raw("SELECT role FROM seeding_client_configs WHERE client_uid = 7").Scan(&cfg7)
	if cfg13 != "seeding" {
		t.Errorf("①seeding 客户端的空 role 配置行应归 seeding: %q", cfg13)
	}
	if cfg7 != "download" {
		t.Errorf("download 客户端配置行不动: %q", cfg7)
	}

	type row struct {
		ClientUID int
		Role      string
	}
	var tasks []row
	gormDB.Raw("SELECT client_uid, role FROM rule_tasks ORDER BY client_uid").Scan(&tasks)
	// client 7 两行（download/download）·client 13 两行（seeding/seeding）·99 download
	for _, r := range tasks {
		if r.ClientUID == 13 && r.Role != "seeding" {
			t.Errorf("②seeding 客户端任务应归 seeding: client=%d role=%q", r.ClientUID, r.Role)
		}
		if r.ClientUID == 7 && r.Role != "download" {
			t.Errorf("③download 客户端任务不动: %q", r.Role)
		}
		if r.ClientUID == 99 && r.Role != "download" {
			t.Errorf("④悬空行保守 download: %q", r.Role)
		}
	}

	// ⑤ 幂等
	if err := runMigration(gormDB, 197); err != nil {
		t.Fatalf("rerun: %v", err)
	}
}

func runMigration(gormDB *gorm.DB, version int) error {
	for _, m := range registeredMigrations {
		if m.Version == version {
			return m.Up(gormDB)
		}
	}
	return nil
}
