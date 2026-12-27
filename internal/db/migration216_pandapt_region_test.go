package db

// §59.821 锚：熊猫地区字段补配 migration216。
// 幂等：已有 region 键跳过 / 值集正确写入 / form_fields 含 source_sel[4]。

import (
	"encoding/json"
	"testing"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func pandaptRegionTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(t.TempDir()+"/pandapt_region.db"), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := db.Exec(`CREATE TABLE sites (id INTEGER PRIMARY KEY, domain TEXT, publish_form_config TEXT, updated_at DATETIME)`).Error; err != nil {
		t.Fatalf("create sites: %v", err)
	}
	// 预置最小形态配置（含 form_fields/value_mappings 但无 region）
	minimal := `{"form_fields":{"type":"type","medium":"medium_sel[4]"},"value_mappings":{"type":[{"label":"电影","value":"401","standard_keys":["category.movie"]}]},"framework":"np"}`
	if err := db.Exec(`INSERT INTO sites (domain, publish_form_config, updated_at) VALUES ('pandapt.net', ?, datetime('now'))`, minimal).Error; err != nil {
		t.Fatalf("seed: %v", err)
	}
	return db
}

// 锚①：跑 migration → region 键写入
func TestPandaptRegion_Migration(t *testing.T) {
	gdb := pandaptRegionTestDB(t)
	if err := runMigration216(gdb); err != nil {
		t.Fatalf("migration: %v", err)
	}
	var config string
	gdb.Raw("SELECT publish_form_config FROM sites WHERE domain = 'pandapt.net'").Scan(&config)
	var cfg map[string]interface{}
	json.Unmarshal([]byte(config), &cfg)
	ff := cfg["form_fields"].(map[string]interface{})
	if ff["region"] != "source_sel[4]" {
		t.Errorf("form_fields.region = %v, want source_sel[4]", ff["region"])
	}
	vm := cfg["value_mappings"].(map[string]interface{})
	regions, ok := vm["region"].([]interface{})
	if !ok || len(regions) != 8 {
		t.Fatalf("value_mappings.region entries = %v, want 8", len(regions))
	}
}

// 锚②：幂等——跑两次不重复
func TestPandaptRegion_Idempotent(t *testing.T) {
	gdb := pandaptRegionTestDB(t)
	if err := runMigration216(gdb); err != nil {
		t.Fatalf("first run: %v", err)
	}
	if err := runMigration216(gdb); err != nil {
		t.Fatalf("second run: %v", err)
	}
	var config string
	gdb.Raw("SELECT publish_form_config FROM sites WHERE domain = 'pandapt.net'").Scan(&config)
	var cfg map[string]interface{}
	json.Unmarshal([]byte(config), &cfg)
	vm := cfg["value_mappings"].(map[string]interface{})
	regions := vm["region"].([]interface{})
	if len(regions) != 8 {
		t.Errorf("after 2 runs, region entries = %d, want 8", len(regions))
	}
}

// 锚③：值集 spot check（中国大陆=7、欧美=1、日本=3）
func TestPandaptRegion_Values(t *testing.T) {
	gdb := pandaptRegionTestDB(t)
	if err := runMigration216(gdb); err != nil {
		t.Fatalf("migration: %v", err)
	}
	var config string
	gdb.Raw("SELECT publish_form_config FROM sites WHERE domain = 'pandapt.net'").Scan(&config)
	var cfg struct {
		ValueMappings struct {
			Region []struct {
				Label        string   `json:"label"`
				Value        string   `json:"value"`
				StandardKeys []string `json:"standard_keys"`
			} `json:"region"`
		} `json:"value_mappings"`
	}
	if err := json.Unmarshal([]byte(config), &cfg); err != nil {
		t.Fatalf("parse: %v", err)
	}
	byValue := map[string]string{}
	for _, r := range cfg.ValueMappings.Region {
		byValue[r.Value] = r.Label
	}
	if byValue["7"] != "CHN(中国大陆)" {
		t.Errorf("value 7 = %q, want CHN(中国大陆)", byValue["7"])
	}
	if byValue["1"] != "EU/US(欧美)" {
		t.Errorf("value 1 = %q, want EU/US(欧美)", byValue["1"])
	}
	if byValue["3"] != "JPN(日本)" {
		t.Errorf("value 3 = %q, want JPN(日本)", byValue["3"])
	}
}

// 从 registeredMigrations 中找 216 执行（对齐 migration_test.go 模式）
func runMigration216(gdb *gorm.DB) error {
	for _, m := range registeredMigrations {
		if m.Version == 216 {
			return m.Up(gdb)
		}
	}
	return nil
}
