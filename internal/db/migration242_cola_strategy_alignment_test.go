package db

import (
	"testing"

	"github.com/ranfish/pt-forward/internal/model"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"
)

// TestMigration242ColaStrategyAlignment §59.841 附二锚：截图域摘除+匿名
// 开启+LIKE 幂等（含旧 screenshots 域才重写）。
func TestMigration242ColaStrategyAlignment(t *testing.T) {
	gdb, err := gorm.Open(sqlite.Open("file:migration242_test?mode=memory&cache=shared"), &gorm.Config{
		Logger: gormlogger.Discard,
	})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := gdb.AutoMigrate(&model.Site{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	// 241 终态形态（含 screenshots 域）
	if err := gdb.Create(&model.Site{Domain: "www.colapt.com", Name: "可乐", Framework: "cola",
		PublishFormConfig: `{"enabled": true, "anonymous": false, "framework": "cola", "form_fields": {"screenshots": "screenshots"}}`}).Error; err != nil {
		t.Fatalf("seed: %v", err)
	}
	var m242 *Migration
	for i := range registeredMigrations {
		if registeredMigrations[i].Version == 242 {
			m242 = &registeredMigrations[i]
			break
		}
	}
	if m242 == nil {
		t.Fatal("migration242 未注册")
	}
	if err := m242.Up(gdb); err != nil {
		t.Fatalf("Up: %v", err)
	}
	var site model.Site
	if err := gdb.Where("domain = ?", "www.colapt.com").First(&site).Error; err != nil {
		t.Fatalf("query: %v", err)
	}
	cfg := model.ParseFormConfig(site.PublishFormConfig)
	if cfg == nil {
		t.Fatalf("parse: %q", site.PublishFormConfig)
	}
	// ① screenshots 域摘除（04 步零地址——assembleDescription 内嵌 [img]）
	if _, has := cfg.FormFields["screenshots"]; has {
		t.Error("screenshots 域应摘除")
	}
	// ② 匿名开启（06 步发布选项）
	if !cfg.Anonymous {
		t.Error("anonymous 应 true（§59.841 附二）")
	}
	// ③ 值集保持（241 的六类 type 不丢）
	if len(cfg.ValueMappings["type"]) != 6 {
		t.Errorf("type 值集 %d 项（want 6）", len(cfg.ValueMappings["type"]))
	}
	// 幂等：二跑后无 screenshots 域（LIKE 不再命中）零副作用
	if err := m242.Up(gdb); err != nil {
		t.Fatalf("二跑: %v", err)
	}
	var after string
	gdb.Model(&model.Site{}).Where("domain = ?", "www.colapt.com").Pluck("publish_form_config", &after)
	if model.ParseFormConfig(after) == nil || len(model.ParseFormConfig(after).FormFields) == 0 {
		t.Errorf("二跑后配置异常: %q", after)
	}
	// 用户自定义行（无 screenshots 域）零触碰
	if err := gdb.Create(&model.Site{Domain: "custom.example", Name: "自定义", Framework: "cola",
		PublishFormConfig: `{"framework":"custom"}`}).Error; err != nil {
		t.Fatalf("seed2: %v", err)
	}
	if err := m242.Up(gdb); err != nil {
		t.Fatalf("三跑: %v", err)
	}
	var custom string
	gdb.Model(&model.Site{}).Where("domain = ?", "custom.example").Pluck("publish_form_config", &custom)
	if custom != `{"framework":"custom"}` {
		t.Errorf("自定义行被触碰: %q", custom)
	}
}
