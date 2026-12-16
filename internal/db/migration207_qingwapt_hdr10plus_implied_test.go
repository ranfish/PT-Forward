package db

import (
	"encoding/json"
	"testing"

	"github.com/ranfish/pt-forward/internal/model"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"
)

// TestMigration207QingwaptHDR10PlusImplied §59.711 锚：
// ①双键摘除+implied 注入 ②二跑幂等零变化 ③无青蛙配置环境零影响。
func TestMigration207QingwaptHDR10PlusImplied(t *testing.T) {
	gdb, err := gorm.Open(sqlite.Open("file:migration207_test?mode=memory&cache=shared"), &gorm.Config{
		Logger: gormlogger.Discard,
	})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := gdb.AutoMigrate(&model.Site{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	// 249/29 现状形态（migration191 双键遗留·map 覆盖病根）
	cfg := `{"anonymous":true,"enabled":true,"framework":"np",` +
		`"form_fields":{"tags":"tags[4][]"},` +
		`"value_mappings":{"tags":[` +
		`{"label":"Remux","value":"15","standard_keys":["tag.remux"]},` +
		`{"label":"杜比视界","value":"12","standard_keys":["tag.dolby_vision"]},` +
		`{"label":"HDR10+","value":"13","standard_keys":["tag.hdr10_plus"]},` +
		`{"label":"HDR","value":"7","standard_keys":["tag.hdr10","tag.hdr10_plus"]}]}}`
	if err := gdb.Create(&model.Site{Domain: "www.qingwapt.com", Name: "青蛙", BaseURL: "https://www.qingwapt.com", Framework: "np", PublishFormConfig: cfg}).Error; err != nil {
		t.Fatalf("seed site: %v", err)
	}

	var m207 *Migration
	for i := range registeredMigrations {
		if registeredMigrations[i].Version == 207 {
			m207 = &registeredMigrations[i]
			break
		}
	}
	if m207 == nil {
		t.Fatal("migration207 未注册")
	}
	if err := m207.Up(gdb); err != nil {
		t.Fatalf("migration207 Up: %v", err)
	}

	loadTags := func() map[string]map[string]interface{} {
		t.Helper()
		var cfgStr string
		if err := gdb.Raw(`SELECT publish_form_config FROM sites WHERE domain='www.qingwapt.com'`).Scan(&cfgStr).Error; err != nil {
			t.Fatalf("load: %v", err)
		}
		var m map[string]interface{}
		if err := json.Unmarshal([]byte(cfgStr), &m); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		tags := m["value_mappings"].(map[string]interface{})["tags"].([]interface{})
		out := map[string]map[string]interface{}{}
		for _, item := range tags {
			e := item.(map[string]interface{})
			out[e["value"].(string)] = e
		}
		return out
	}

	// ① 修正断言
	tags := loadTags()
	hdr7 := tags["7"]
	if keys := hdr7["standard_keys"].([]interface{}); len(keys) != 1 || keys[0] != "tag.hdr10" {
		t.Errorf("value 7 摘键失败: %v（want [tag.hdr10]）", keys)
	}
	hdr13 := tags["13"]
	impl, ok := hdr13["implied_values"].([]interface{})
	if !ok || len(impl) != 1 || impl[0] != "7" {
		t.Errorf("value 13 implied 注入失败: %v（want [7]）", hdr13["implied_values"])
	}

	// ② 二跑幂等——配置零变化
	before2, _ := json.Marshal(loadTags())
	if err := m207.Up(gdb); err != nil {
		t.Fatalf("rerun: %v", err)
	}
	after2, _ := json.Marshal(loadTags())
	if string(before2) != string(after2) {
		t.Errorf("二跑非幂等: before=%s after=%s", before2, after2)
	}
}

// TestMigration207NoQingwaptNoop §59.711 锚：无青蛙配置环境零影响
// 〔它站双键形态不受青蛙定点修正波及〕。
func TestMigration207NoQingwaptNoop(t *testing.T) {
	gdb, err := gorm.Open(sqlite.Open("file:migration207_noop_test?mode=memory&cache=shared"), &gorm.Config{
		Logger: gormlogger.Discard,
	})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := gdb.AutoMigrate(&model.Site{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	other := `{"value_mappings":{"tags":[{"label":"HDR","value":"7","standard_keys":["tag.hdr10","tag.hdr10_plus"]}]}}`
	if err := gdb.Create(&model.Site{Domain: "pt.other.org", Name: "它站", BaseURL: "https://pt.other.org", Framework: "np", PublishFormConfig: other}).Error; err != nil {
		t.Fatalf("seed: %v", err)
	}
	var m207 *Migration
	for i := range registeredMigrations {
		if registeredMigrations[i].Version == 207 {
			m207 = &registeredMigrations[i]
			break
		}
	}
	if m207 == nil {
		t.Fatal("migration207 未注册")
	}
	if err := m207.Up(gdb); err != nil {
		t.Fatalf("Up: %v", err)
	}
	var out string
	if err := gdb.Raw(`SELECT publish_form_config FROM sites WHERE domain='pt.other.org'`).Scan(&out).Error; err != nil {
		t.Fatalf("load: %v", err)
	}
	var m map[string]interface{}
	if err := json.Unmarshal([]byte(out), &m); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	tags := m["value_mappings"].(map[string]interface{})["tags"].([]interface{})
	hdr := tags[0].(map[string]interface{})
	if keys := hdr["standard_keys"].([]interface{}); len(keys) != 2 {
		t.Errorf("它站应零变化（双键保留）: %v", keys)
	}
}
