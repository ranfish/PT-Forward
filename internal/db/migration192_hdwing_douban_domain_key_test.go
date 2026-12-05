package db

import (
	"testing"

	"github.com/ranfish/pt-forward/internal/model"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"
)

// TestMigration192HdwingDomainKey §59.642 件①锚：瓷器域键修正——
// "douban_url" 死键→"dburl" 权威域键+幂等+跨站隔离。
func TestMigration192HdwingDomainKey(t *testing.T) {
	gdb, err := gorm.Open(sqlite.Open("file:migration192_test?mode=memory&cache=shared"), &gorm.Config{
		Logger: gormlogger.Discard,
	})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := gdb.AutoMigrate(&model.Site{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	// 错位形态（migration157 原文·12/249 DB 实证同款）
	misaligned := `{"anonymous":false,"enabled":true,"framework":"np",` +
		`"form_fields":{"type":"type","description":"descr","imdb_url":"url","douban_url":"dburl","uplver":"uplver"},` +
		`"value_mappings":{"type":[{"label":"电影Movie(1080p)","value":"17"}]}}`
	if err := gdb.Create(&model.Site{Domain: "hdwing.org", Name: "瓷器", BaseURL: "https://hdwing.org", Framework: "np", PublishFormConfig: misaligned}).Error; err != nil {
		t.Fatalf("seed: %v", err)
	}

	var m192 *Migration
	for i := range registeredMigrations {
		if registeredMigrations[i].Version == 192 {
			m192 = &registeredMigrations[i]
			break
		}
	}
	if m192 == nil {
		t.Fatal("migration192 未注册")
	}
	if err := m192.Up(gdb); err != nil {
		t.Fatalf("Up: %v", err)
	}

	formFieldsOf := func(domain string) map[string]string {
		t.Helper()
		var s model.Site
		if err := gdb.Where("domain = ?", domain).First(&s).Error; err != nil {
			t.Fatalf("query %s: %v", domain, err)
		}
		cfg := model.ParseFormConfig(s.PublishFormConfig)
		if cfg == nil {
			t.Fatalf("%s: 配置解析失败", domain)
		}
		return cfg.FormFields
	}

	// A1：域键修正——"dburl" 在场（值=站方字段名）·"douban_url" 死键消失·其余域保全
	ff := formFieldsOf("hdwing.org")
	if ff["dburl"] != "dburl" {
		t.Errorf("A1: dburl 域键=%q·want \"dburl\"", ff["dburl"])
	}
	if _, has := ff["douban_url"]; has {
		t.Errorf("A1: 死键 douban_url 应被移除")
	}
	for _, keep := range []string{"type", "description", "imdb_url", "uplver"} {
		if ff[keep] == "" {
			t.Errorf("A1: 域 %s 意外丢失", keep)
		}
	}

	// A2：幂等——重跑无漂移
	if err := m192.Up(gdb); err != nil {
		t.Fatalf("A2 重跑: %v", err)
	}
	ff2 := formFieldsOf("hdwing.org")
	if ff2["dburl"] != "dburl" || len(ff2) != len(ff) {
		t.Errorf("A2: 重跑后漂移: %v", ff2)
	}

	// A3：跨站隔离——非瓷器站零触碰
	if err := gdb.Create(&model.Site{Domain: "hdsky.me", Name: "天空", BaseURL: "https://hdsky.me", Framework: "np", PublishFormConfig: misaligned}).Error; err != nil {
		t.Fatalf("A3 seed: %v", err)
	}
	if err := m192.Up(gdb); err != nil {
		t.Fatalf("A3 Up: %v", err)
	}
	ff3 := formFieldsOf("hdsky.me")
	if ff3["dburl"] != "" || ff3["douban_url"] != "dburl" {
		t.Errorf("A3: 非瓷器站被触碰: %v", ff3)
	}
}
