package db

import (
	"encoding/json"
	"testing"

	"github.com/ranfish/pt-forward/internal/model"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"
)

// TestMigration241ColaPublishConfig §59.841 锚：可乐开闸——form_config
// 八域+值集（40.38 枚举/dict 真实键交集）+is_target=1+幂等条件写（用户
// 手改过不覆盖）。
func TestMigration241ColaPublishConfig(t *testing.T) {
	gdb, err := gorm.Open(sqlite.Open("file:migration241_test?mode=memory&cache=shared"), &gorm.Config{
		Logger: gormlogger.Discard,
	})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := gdb.AutoMigrate(&model.Site{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	if err := gdb.Create(&model.Site{Domain: "www.colapt.com", Name: "可乐", BaseURL: "https://api.colapt.com", Framework: "cola"}).Error; err != nil {
		t.Fatalf("seed site: %v", err)
	}

	var m241 *Migration
	for i := range registeredMigrations {
		if registeredMigrations[i].Version == 241 {
			m241 = &registeredMigrations[i]
			break
		}
	}
	if m241 == nil {
		t.Fatal("migration241 未注册")
	}
	if err := m241.Up(gdb); err != nil {
		t.Fatalf("migration241 Up: %v", err)
	}

	var site model.Site
	if err := gdb.Where("domain = ?", "www.colapt.com").First(&site).Error; err != nil {
		t.Fatalf("query: %v", err)
	}
	if !site.IsTarget {
		t.Error("is_target 应为 1（开闸）")
	}
	cfg := model.ParseFormConfig(site.PublishFormConfig)
	if cfg == nil {
		t.Fatalf("form_config 解析失败: %q", site.PublishFormConfig)
	}
	if !cfg.Enabled || cfg.Framework != "cola" || cfg.Anonymous {
		t.Errorf("开关: enabled=%v framework=%s anonymous=%v（want true/cola/false）", cfg.Enabled, cfg.Framework, cfg.Anonymous)
	}
	// 八域齐备（§59.841——契约必填域断链防线〔fresh_install 174 同族〕）
	for _, domain := range []string{"type", "medium", "standard", "codec", "small_descr", "description", "technical_info", "screenshots"} {
		if v, ok := cfg.FormFields[domain]; !ok || v == "" {
			t.Errorf("form_fields 缺 %s 域——八域断链", domain)
		}
	}
	// type 六类（documentary 单复数双键铁律）
	if m := cfg.MappingByLabel("type", "纪录片"); m == nil || m.Value != "documentary" ||
		len(m.StandardKeys) != 2 {
		t.Errorf("documentary 双键: %+v", m)
	}
	// medium 枚举（40.38 ReleaseSource 全 10 值）
	if len(cfg.ValueMappings["medium"]) != 10 {
		t.Errorf("medium 值集 %d 项（want 10——40.38 枚举全集）", len(cfg.ValueMappings["medium"]))
	}
	// music 不配键（§59.841 用户定案：影视外 fail-fast）
	for _, m := range cfg.ValueMappings["type"] {
		for _, k := range m.StandardKeys {
			if k == "category.music" || k == "category.sports" || k == "category.mv" {
				t.Errorf("影视外类别不应配键: %s（fail-fast 语义）", k)
			}
		}
	}

	// 幂等条件写（139 语义）：is_target=1 且 config 非空（用户开闸后手调
	// 配置）→ 二跑 WHERE 不命中不覆盖；is_target=0（闸未开）按语义重开
	if err := gdb.Model(&model.Site{}).Where("domain = ?", "www.colapt.com").
		Updates(map[string]interface{}{"publish_form_config": `{"enabled":true,"framework":"custom"}`}).Error; err != nil {
		t.Fatalf("手改: %v", err)
	}
	if err := m241.Up(gdb); err != nil {
		t.Fatalf("二跑: %v", err)
	}
	var cfgAfter string
	gdb.Model(&model.Site{}).Where("domain = ?", "www.colapt.com").Pluck("publish_form_config", &cfgAfter)
	var probe struct {
		Framework string `json:"framework"`
	}
	if err := json.Unmarshal([]byte(cfgAfter), &probe); err != nil || probe.Framework != "custom" {
		t.Errorf("用户手改（开闸态）被覆盖: %q", cfgAfter)
	}
}
