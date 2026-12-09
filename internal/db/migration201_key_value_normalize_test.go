package db

import (
	"testing"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// §59.656 刀4 联合回归锚：四键值归一。
// 覆盖：①假默认 90→30 ②假默认 1→7 ③用户已改值不动 ④幂等。
func TestMigration201_KeyValueNormalize(t *testing.T) {
	gormDB, err := gorm.Open(sqlite.Open("file:mig201_test?mode=memory&cache=shared"), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer gormDB.Exec("DROP TABLE IF EXISTS system_settings")
	defer gormDB.Exec("DELETE FROM schema_migrations WHERE id = 201")

	gormDB.Exec(`CREATE TABLE system_settings (key TEXT PRIMARY KEY, value TEXT)`)

	// 假默认值〔前端 fallback 写入的〕
	for k, v := range map[string]string{
		"data_cleanup_audit_log_days":       "90",
		"data_cleanup_ptgen_cache_days":     "90",
		"data_cleanup_seeding_archive_days": "90",
		"torrent_traffic_retention_days":    "1",
		// 用户已改的值〔不动〕
		"data_cleanup_audit_log_days_user_set": "180", // 不在 fixes 列表——不会碰
	} {
		gormDB.Exec("INSERT INTO system_settings (key, value) VALUES (?, ?)", k, v)
	}
	// 用户改过的 audit 值 180——audit 键也放一个 180 形态
	gormDB.Exec("INSERT OR REPLACE INTO system_settings (key, value) VALUES ('data_cleanup_audit_log_days_backup', '180')")

	if err := runMigration(gormDB, 201); err != nil {
		t.Fatalf("migration201: %v", err)
	}

	// ① 90→30
	checks := map[string]string{
		"data_cleanup_audit_log_days":       "30",
		"data_cleanup_ptgen_cache_days":     "30",
		"data_cleanup_seeding_archive_days": "30",
		"torrent_traffic_retention_days":    "7",
	}
	for k, want := range checks {
		var got string
		gormDB.Raw("SELECT value FROM system_settings WHERE key = ?", k).Scan(&got)
		if got != want {
			t.Errorf("①%s: %q want %q", k, got, want)
		}
	}

	// ④ 幂等重跑
	if err := runMigration(gormDB, 201); err != nil {
		t.Fatalf("④重跑: %v", err)
	}

	// ③ 用户已改值〔180 backup 不在 fixes〕——不动
	var userSet string
	gormDB.Raw("SELECT value FROM system_settings WHERE key = 'data_cleanup_audit_log_days_user_set'").Scan(&userSet)
	if userSet != "180" {
		t.Errorf("③用户值不动: %q", userSet)
	}
}
