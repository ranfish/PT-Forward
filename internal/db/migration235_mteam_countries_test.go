package db

// §59.826 锚：migration235 馒头 countries 域配置（93 键国家 ID）。
import (
	"encoding/json"
	"testing"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func mteamCountriesDB(t *testing.T, cfg string) *gorm.DB {
	t.Helper()
	gdb, err := gorm.Open(sqlite.Open(t.TempDir()+"/mteam_countries.db"), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := gdb.Exec(`CREATE TABLE sites (id INTEGER PRIMARY KEY, domain TEXT, publish_form_config TEXT, updated_at DATETIME)`).Error; err != nil {
		t.Fatalf("create: %v", err)
	}
	if cfg != "" {
		if err := gdb.Exec(`INSERT INTO sites (domain, publish_form_config, updated_at) VALUES ('api.m-team.cc', ?, datetime('now'))`, cfg).Error; err != nil {
			t.Fatalf("seed: %v", err)
		}
	}
	return gdb
}

func TestMteamCountriesMigration235(t *testing.T) {
	gdb := mteamCountriesDB(t, `{"form_fields":{"type":"category"},"value_mappings":{"type":[{"label":"动画","value":"405"}]}}`)
	if err := runM(gdb, 235); err != nil {
		t.Fatalf("migration235: %v", err)
	}
	var raw string
	if err := gdb.Raw(`SELECT publish_form_config FROM sites WHERE domain = 'api.m-team.cc'`).Scan(&raw).Error; err != nil {
		t.Fatalf("read: %v", err)
	}
	var cfg struct {
		FormFields    map[string]string `json:"form_fields"`
		ValueMappings map[string][]struct {
			Label        string   `json:"label"`
			Value        string   `json:"value"`
			StandardKeys []string `json:"standard_keys"`
		} `json:"value_mappings"`
	}
	if err := json.Unmarshal([]byte(raw), &cfg); err != nil {
		t.Fatalf("parse: %v", err)
	}
	if cfg.FormFields["countries"] != "countries" {
		t.Errorf("form_fields.countries = %q, want countries", cfg.FormFields["countries"])
	}
	countries := cfg.ValueMappings["countries"]
	if len(countries) != len(mteamCountryEntries) || len(countries) < 90 {
		t.Fatalf("countries entries = %d, want %d", len(countries), len(mteamCountryEntries))
	}
	byKey := map[string]string{}
	for _, c := range countries {
		if c.Value == "" || len(c.StandardKeys) == 0 {
			t.Errorf("条目缺 value/standard_keys: %+v", c)
		}
		for _, k := range c.StandardKeys {
			byKey[k] = c.Value
		}
	}
	// 关键 ID 锚（站方 countryList 实测 + 三颗被拒种子整改）
	for k, want := range map[string]string{
		"region.cn": "8", "region.hk": "109", "region.tw": "108",
		"region.us": "2", "region.jp": "17", "region.kr": "30",
	} {
		if byKey[k] != want {
			t.Errorf("%s = %q, want %q", k, byKey[k], want)
		}
	}
	// 已有域保留（不覆盖 type/动画映射）
	if len(cfg.ValueMappings["type"]) != 1 || cfg.ValueMappings["type"][0].Value != "405" {
		t.Errorf("type 域被破坏: %+v", cfg.ValueMappings["type"])
	}

	// 幂等：再跑一次不重复追加
	if err := runM(gdb, 235); err != nil {
		t.Fatalf("migration235 second: %v", err)
	}
	if err := gdb.Raw(`SELECT publish_form_config FROM sites WHERE domain = 'api.m-team.cc'`).Scan(&raw).Error; err != nil {
		t.Fatalf("read2: %v", err)
	}
	cfg.ValueMappings = nil
	if err := json.Unmarshal([]byte(raw), &cfg); err != nil {
		t.Fatalf("parse2: %v", err)
	}
	if len(cfg.ValueMappings["countries"]) != len(mteamCountryEntries) {
		t.Errorf("幂等失败: %d", len(cfg.ValueMappings["countries"]))
	}
}

// 空态：站点无配置时不制造结构（空态三问）。
func TestMteamCountriesMigration235_EmptyState(t *testing.T) {
	gdb := mteamCountriesDB(t, "")
	if err := runM(gdb, 235); err != nil {
		t.Fatalf("migration235 empty: %v", err)
	}
	// 无 value_mappings 键的配置：skip 不报错
	gdb2 := mteamCountriesDB(t, `{"form_fields":{"type":"category"}}`)
	if err := runM(gdb2, 235); err != nil {
		t.Fatalf("migration235 no value_mappings: %v", err)
	}
}
