package db

import (
	"encoding/json"
	"testing"

	"github.com/ranfish/pt-forward/internal/model"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// §59.686 锚：青蛙值集回正（migration203）——三值 label/keys 回正+13
// 不动+幂等。起始态=migration191 终态（错位）·模拟存量环境链。
func TestMigration203_QingwaptTagsRevert(t *testing.T) {
	gormDB, err := gorm.Open(sqlite.Open("file:test_m203?mode=memory&cache=shared"), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := gormDB.AutoMigrate(&model.Site{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	// 起始=migration191 终态（错位：7=Remux·12=HDR·15=杜比视界）
	cfg := map[string]interface{}{
		"enabled": true,
		"form_fields": map[string]string{
			"tags": "tags[4][]",
			"type": "type",
		},
		"value_mappings": map[string]interface{}{
			"tags": []interface{}{
				map[string]interface{}{"label": "中字", "value": "6", "standard_keys": []interface{}{"tag.chinese_subtitle"}},
				map[string]interface{}{"label": "Remux", "value": "7", "standard_keys": []interface{}{"tag.remux"}},
				map[string]interface{}{"label": "杜比视界", "value": "15", "standard_keys": []interface{}{"tag.dolby_vision"}},
				map[string]interface{}{"label": "HDR", "value": "12", "standard_keys": []interface{}{"tag.hdr10", "tag.hdr10_plus"}},
				map[string]interface{}{"label": "HDR10+", "value": "13", "standard_keys": []interface{}{"tag.hdr10_plus"}},
				map[string]interface{}{"label": "国语", "value": "5", "standard_keys": []interface{}{"tag.chinese_audio"}},
			},
		},
	}
	cfgJSON, _ := json.Marshal(cfg)
	if err := gormDB.Create(&model.Site{Domain: "www.qingwapt.com", Name: "青蛙",
		BaseURL: "https://www.qingwapt.com", Framework: "np", PublishFormConfig: string(cfgJSON)}).Error; err != nil {
		t.Fatalf("seed: %v", err)
	}

	// ① 跑 203：错位态 → 回正
	// 注册表直调（191 测试同模式）
	m203 := lookupMigration203(t)
	if err := m203.Up(gormDB); err != nil {
		t.Fatalf("run 203: %v", err)
	}

	var cfgStr string
	gormDB.Raw(`SELECT publish_form_config FROM sites WHERE domain = 'www.qingwapt.com'`).Scan(&cfgStr)
	var out map[string]interface{}
	if err := json.Unmarshal([]byte(cfgStr), &out); err != nil {
		t.Fatalf("parse: %v", err)
	}
	tags := out["value_mappings"].(map[string]interface{})["tags"].([]interface{})
	byValue := map[string]map[string]interface{}{}
	for _, item := range tags {
		m := item.(map[string]interface{})
		byValue[m["value"].(string)] = m
	}

	// 终态断言（表单 HTML 权威：7=HDR·15=Remux·12=杜比视界·13 不动）
	assert := func(val, wantLabel string, wantKeys []string) {
		t.Helper()
		m := byValue[val]
		if m == nil {
			t.Fatalf("value %s missing", val)
		}
		if got := m["label"].(string); got != wantLabel {
			t.Errorf("value %s: label=%q, want %q", val, got, wantLabel)
		}
		gotKeys := m["standard_keys"].([]interface{})
		if len(gotKeys) != len(wantKeys) {
			t.Fatalf("value %s: keys=%v, want %v", val, gotKeys, wantKeys)
		}
		for i, k := range wantKeys {
			if gotKeys[i] != k {
				t.Errorf("value %s: keys[%d]=%v, want %v", val, i, gotKeys[i], k)
			}
		}
	}
	assert("7", "HDR", []string{"tag.hdr10", "tag.hdr10_plus"})
	assert("15", "Remux", []string{"tag.remux"})
	assert("12", "杜比视界", []string{"tag.dolby_vision"})
	// 13 不动
	if m := byValue["13"]; m != nil {
		if m["label"] != "HDR10+" {
			t.Errorf("value 13 must be untouched, got label=%v", m["label"])
		}
	}
	// 非目标值不受影响
	if m := byValue["6"]; m["label"] != "中字" {
		t.Errorf("value 6 must be untouched, got %v", m["label"])
	}
	// form_fields 全字段保留（§59.318 稀疏覆盖防线）
	ff := out["form_fields"].(map[string]interface{})
	if ff["tags"] != "tags[4][]" || ff["type"] != "type" {
		t.Errorf("form_fields must be preserved, got %v", ff)
	}

	// ② 幂等重跑：终态零变化
	before := cfgStr
	if err := lookupMigration203(t).Up(gormDB); err != nil {
		t.Fatalf("rerun 203: %v", err)
	}
	var after string
	gormDB.Raw(`SELECT publish_form_config FROM sites WHERE domain = 'www.qingwapt.com'`).Scan(&after)
	if before != after {
		t.Errorf("migration 203 must be idempotent")
	}

	// ③ 跨站隔离：其它站不受影响
	if err := gormDB.Create(&model.Site{Domain: "pt.example.com", Name: "他站",
		BaseURL: "https://pt.example.com", Framework: "np", PublishFormConfig: string(cfgJSON)}).Error; err != nil {
		t.Fatalf("seed other: %v", err)
	}
	if err := lookupMigration203(t).Up(gormDB); err != nil {
		t.Fatalf("rerun with other site: %v", err)
	}
	var other string
	gormDB.Raw(`SELECT publish_form_config FROM sites WHERE domain = 'pt.example.com'`).Scan(&other)
	if other != string(cfgJSON) {
		t.Errorf("other site config must be untouched")
	}
}

// lookupMigration203 注册表取 203（内部包直调）。
func lookupMigration203(t *testing.T) *Migration {
	t.Helper()
	for i := range registeredMigrations {
		if registeredMigrations[i].Version == 203 {
			return &registeredMigrations[i]
		}
	}
	t.Fatal("migration203 未注册")
	return nil
}
