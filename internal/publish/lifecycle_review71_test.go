package publish

import (
	"testing"

	"go.uber.org/zap"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"
)

// §59.668 锚：71 复审三残余——①PauseOnPressure 回显真配置
// ②③「0=不启用」引擎语义落地（显式 0 覆盖默认·非法值 Warn）。
func TestBackpressureStatusPauseOnPressureEcho_Review71(t *testing.T) {
	db, _ := gorm.Open(sqlite.Open(t.TempDir()+"/bp71r.db"), &gorm.Config{Logger: gormlogger.Discard})
	cfg := DefaultBackpressureConfig()
	cfg.PauseOnPressure = false
	ctrl := NewBackpressureController(db, cfg, zap.NewNop())
	if ctrl.Status().PauseOnPressure {
		t.Error("残余①: Status 应回显真配置 false（原 QueueThreshold>0 恒 true）")
	}
	cfg2 := DefaultBackpressureConfig()
	cfg2.PauseOnPressure = true
	ctrl2 := NewBackpressureController(db, cfg2, zap.NewNop())
	if !ctrl2.Status().PauseOnPressure {
		t.Error("残余①: 真配置 true 应回显 true")
	}
}

func TestLifecycleZeroDisables_Review71(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(t.TempDir()+"/lc71r.db"), &gorm.Config{Logger: gormlogger.Discard})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := db.Exec(`CREATE TABLE system_settings (key TEXT PRIMARY KEY, value TEXT)`).Error; err != nil {
		t.Fatalf("create: %v", err)
	}
	m := NewLifecycleManager(db, zap.NewNop())
	// 默认 50/100/168
	if m.globalPauseSeeders != 50 || m.globalDeleteSeeders != 100 || m.globalDeleteSeedHours != 168 {
		t.Fatalf("默认值应为 50/100/168，实 %d/%d/%d", m.globalPauseSeeders, m.globalDeleteSeeders, m.globalDeleteSeedHours)
	}
	// 显式 0 → 停用（覆盖默认）
	db.Exec("INSERT INTO system_settings (key, value) VALUES ('lifecycle.pause_seeders', '0')")
	db.Exec("INSERT INTO system_settings (key, value) VALUES ('lifecycle.delete_seeders', '0')")
	db.Exec("INSERT INTO system_settings (key, value) VALUES ('lifecycle.delete_seed_hours', '0')")
	m.reloadSettingsFromDB(t.Context())
	if m.globalPauseSeeders != 0 {
		t.Errorf("残余③: 显式 0 应停用 pause（原保留默认 50），实 %d", m.globalPauseSeeders)
	}
	if m.globalDeleteSeeders != 0 {
		t.Errorf("残余③: 显式 0 应停用 delete，实 %d", m.globalDeleteSeeders)
	}
	if m.globalDeleteSeedHours != 0 {
		t.Errorf("残余③: 显式 0 应停用 hours，实 %d", m.globalDeleteSeedHours)
	}
}
