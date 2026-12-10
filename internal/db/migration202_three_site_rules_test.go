package db

import (
	"encoding/json"
	"testing"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"
)

// §59.664 锚：migration202 三站规则 patch（外科式·幂等）。
func TestMigration202_ThreeSiteRules(t *testing.T) {
	gormDB, err := gorm.Open(sqlite.Open("file:mig202b?mode=memory&cache=shared"), &gorm.Config{Logger: gormlogger.Discard})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := gormDB.Exec(`CREATE TABLE sites (name TEXT PRIMARY KEY, publish_form_config TEXT, updated_at DATETIME)`).Error; err != nil {
		t.Fatalf("create: %v", err)
	}
	defer gormDB.Exec("DROP TABLE IF EXISTS sites")
	defer gormDB.Exec("DELETE FROM schema_migrations WHERE id = 202")

	agsvCfg := `{"form_fields":{"medium":"medium_sel[4]"},"value_mappings":{"medium":[{"label":"Encode","value":"7","standard_keys":["medium.encode"]},{"label":"WEB-DL","value":"10","standard_keys":["medium.webdl","medium.webrip"]}]}}`
	homeCfg := `{"form_fields":{"medium":"medium_sel"},"value_mappings":{"medium":[{"label":"UHD Blu-ray","value":"10","standard_keys":["medium.uhd_bluray"]}]}}`
	ubitsCfg := `{"form_fields":{"tags":"tags[4][]"},"value_mappings":{"tags":[{"label":"高分国剧","value":"21","standard_keys":["tag.high_rating"]},{"label":"国语","value":"5","standard_keys":["tag.chinese_audio"]}]}}`
	for _, s := range [][2]string{{"末日", agsvCfg}, {"家园", homeCfg}, {"优堡", ubitsCfg}} {
		if err := gormDB.Exec("INSERT INTO sites (name, publish_form_config) VALUES (?, ?)", s[0], s[1]).Error; err != nil {
			t.Fatalf("seed %s: %v", s[0], err)
		}
	}

	if err := runMigration(gormDB, 202); err != nil {
		t.Fatalf("migration202: %v", err)
	}

	read := func(site string) map[string]any {
		var raw string
		gormDB.Raw("SELECT publish_form_config FROM sites WHERE name = ?", site).Scan(&raw)
		cfg := map[string]any{}
		json.Unmarshal([]byte(raw), &cfg)
		return cfg
	}

	// ① 末日：WEB-DL(10) 摘 webrip 键·Encode 键不动·其余字段保留
	{
		cfg := read("末日")
		for _, m := range optionList(cfg, "medium") {
			if v, _ := m["value"].(string); v == "10" {
				for _, k := range m["standard_keys"].([]any) {
					if k == "medium.webrip" {
						t.Error("①末日 WEB-DL 槽应已摘 medium.webrip 键")
					}
				}
			}
		}
		if _, ok := read("末日")["form_fields"].(map[string]any)["medium"]; !ok {
			t.Error("①末日其余配置字段应保留（外科式）")
		}
	}

	// ② 家园：source 域六槽就位·幂等（已配不重加）
	{
		cfg := read("家园")
		ff := cfg["form_fields"].(map[string]any)
		if ff["source"] != "source_sel" {
			t.Errorf("②家园 form_fields.source 应 source_sel，实 %v", ff["source"])
		}
		src := optionList(cfg, "source")
		if len(src) != 6 {
			t.Errorf("②家园 source 应六槽，实 %d", len(src))
		}
		if src[0]["value"] != "9" || src[0]["label"] != "UHD Blu-ray" {
			t.Errorf("②家园首槽应 UHD Blu-ray=9，实 %v", src[0])
		}
	}

	// ③ 优堡：高分国剧(21) 摘 tag.high_rating 键·国语键保留
	{
		cfg := read("优堡")
		for _, m := range optionList(cfg, "tags") {
			if v, _ := m["value"].(string); v == "21" {
				for _, k := range m["standard_keys"].([]any) {
					if k == "tag.high_rating" {
						t.Error("③优堡 高分国剧 槽应已摘 tag.high_rating 键")
					}
				}
			}
			if v, _ := m["value"].(string); v == "5" {
				keys := m["standard_keys"].([]any)
				if len(keys) != 1 || keys[0] != "tag.chinese_audio" {
					t.Errorf("③优堡 国语键应保留，实 %v", keys)
				}
			}
		}
	}

	// ④ 幂等重跑
	if err := runMigration(gormDB, 202); err != nil {
		t.Fatalf("④重跑: %v", err)
	}
}
