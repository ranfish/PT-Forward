package db

// §59.829 锚：migration237 猫/麒麟 WEB-DL 槽摘 medium.webrip 键（外科式·幂等·空态）。

import (
	"encoding/json"
	"testing"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

type mediumSiteSeed struct {
	name   string
	domain string
	cfg    string
}

func pterclubHdkylMediumDB(t *testing.T, seeds ...mediumSiteSeed) *gorm.DB {
	t.Helper()
	gdb, err := gorm.Open(sqlite.Open(t.TempDir()+"/pterclub_hdkyl_medium.db"), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := gdb.Exec(`CREATE TABLE sites (id INTEGER PRIMARY KEY, name TEXT, domain TEXT, publish_form_config TEXT, updated_at DATETIME)`).Error; err != nil {
		t.Fatalf("create: %v", err)
	}
	for _, s := range seeds {
		if err := gdb.Exec(`INSERT INTO sites (name, domain, publish_form_config, updated_at) VALUES (?, ?, ?, datetime('now'))`, s.name, s.domain, s.cfg).Error; err != nil {
			t.Fatalf("seed %s: %v", s.domain, err)
		}
	}
	return gdb
}

func readSiteConfig(t *testing.T, gdb *gorm.DB, domain string) map[string]any {
	t.Helper()
	var raw string
	if err := gdb.Raw(`SELECT publish_form_config FROM sites WHERE domain = ?`, domain).Scan(&raw).Error; err != nil {
		t.Fatalf("read %s: %v", domain, err)
	}
	cfg := map[string]any{}
	if err := json.Unmarshal([]byte(raw), &cfg); err != nil {
		t.Fatalf("parse %s: %v", domain, err)
	}
	return cfg
}

func mediumKeysByValue(cfg map[string]any, value string) []any {
	for _, m := range optionList(cfg, "medium") {
		if v, _ := m["value"].(string); v == value {
			keys, _ := m["standard_keys"].([]any)
			return keys
		}
	}
	return nil
}

func TestPterclubHdkylMediumMigration237(t *testing.T) {
	catCfg := `{"anonymous":false,"enabled":true,"form_fields":{"medium":"source_sel","codec":"codec_sel"},"value_mappings":{"medium":[` +
		`{"label":"Remux","value":"3","standard_keys":["medium.remux"]},` +
		`{"label":"WEB-DL","value":"5","standard_keys":["medium.webdl","medium.webrip"]},` +
		`{"label":"Encode","value":"6","standard_keys":["medium.encode"]}],` +
		`"codec":[{"label":"x264","value":"2","standard_keys":["video.h264"]}]}}`
	hdkylCfg := `{"anonymous":false,"enabled":true,"form_fields":{"medium":"medium_sel[4]"},"value_mappings":{"medium":[` +
		`{"label":"Encode","value":"29","standard_keys":["medium.encode"]},` +
		`{"label":"REMUX","value":"30","standard_keys":["medium.remux"]},` +
		`{"label":"WEB-DL","value":"31","standard_keys":["medium.webdl","medium.webrip"]}]}}`
	gdb := pterclubHdkylMediumDB(t,
		mediumSiteSeed{name: "猫", domain: "pterclub.net", cfg: catCfg},
		mediumSiteSeed{name: "麒麟", domain: "www.hdkyl.in", cfg: hdkylCfg},
	)
	if err := runM(gdb, 237); err != nil {
		t.Fatalf("migration237: %v", err)
	}

	// ① 两站 WEB-DL 槽摘 webrip 键、保留 webdl 键；Encode/Remux 与其余域不动
	for _, tc := range []struct{ domain, webdlValue, encodeValue string }{
		{"pterclub.net", "5", "6"},
		{"www.hdkyl.in", "31", "29"},
	} {
		cfg := readSiteConfig(t, gdb, tc.domain)
		keys := mediumKeysByValue(cfg, tc.webdlValue)
		if len(keys) != 1 || keys[0] != "medium.webdl" {
			t.Errorf("① %s WEB-DL(%s) 应只剩 medium.webdl，实 %v", tc.domain, tc.webdlValue, keys)
		}
		encKeys := mediumKeysByValue(cfg, tc.encodeValue)
		if len(encKeys) != 1 || encKeys[0] != "medium.encode" {
			t.Errorf("① %s Encode(%s) 应保持 medium.encode，实 %v", tc.domain, tc.encodeValue, encKeys)
		}
		ff, _ := cfg["form_fields"].(map[string]any)
		if ff["medium"] == nil {
			t.Errorf("① %s form_fields 应保留，实 %v", tc.domain, ff)
		}
	}
	cat := readSiteConfig(t, gdb, "pterclub.net")
	if len(optionList(cat, "codec")) != 1 {
		t.Errorf("① 猫 codec 域应保留，实 %v", optionList(cat, "codec"))
	}
	if keys := mediumKeysByValue(cat, "3"); len(keys) != 1 || keys[0] != "medium.remux" {
		t.Errorf("① 猫 Remux(3) 键应保留，实 %v", keys)
	}

	// ② 幂等：重跑零变化
	if err := runM(gdb, 237); err != nil {
		t.Fatalf("②重跑: %v", err)
	}
	for _, tc := range []struct{ domain, webdlValue string }{
		{"pterclub.net", "5"},
		{"www.hdkyl.in", "31"},
	} {
		cfg := readSiteConfig(t, gdb, tc.domain)
		keys := mediumKeysByValue(cfg, tc.webdlValue)
		if len(keys) != 1 || keys[0] != "medium.webdl" {
			t.Errorf("② 幂等失败 %s WEB-DL(%s) 键: %v", tc.domain, tc.webdlValue, keys)
		}
	}
}

// 空态：站点不存在 skip；无 value_mappings 不制造结构；坏 JSON 显式报错；
// 单站存在另一站缺失时正常处理已存在站。
func TestPterclubHdkylMediumMigration237_EmptyState(t *testing.T) {
	// 站点不存在
	if err := runM(pterclubHdkylMediumDB(t), 237); err != nil {
		t.Fatalf("空站点应 skip: %v", err)
	}

	// 无 value_mappings：两站均不应制造结构
	gdb := pterclubHdkylMediumDB(t,
		mediumSiteSeed{name: "猫", domain: "pterclub.net", cfg: `{"form_fields":{"medium":"source_sel"}}`},
		mediumSiteSeed{name: "麒麟", domain: "www.hdkyl.in", cfg: `{"form_fields":{"medium":"medium_sel[4]"}}`},
	)
	if err := runM(gdb, 237); err != nil {
		t.Fatalf("无 value_mappings 不应报错: %v", err)
	}
	for _, domain := range []string{"pterclub.net", "www.hdkyl.in"} {
		cfg := readSiteConfig(t, gdb, domain)
		if _, ok := cfg["value_mappings"]; ok {
			t.Errorf("%s 无 value_mappings 不应制造结构: %v", domain, cfg["value_mappings"])
		}
	}

	// 单站存在（猫缺失、麒麟存在）→ 麒麟仍被修
	gdbPartial := pterclubHdkylMediumDB(t,
		mediumSiteSeed{name: "麒麟", domain: "www.hdkyl.in", cfg: `{"value_mappings":{"medium":[` +
			`{"label":"Encode","value":"29","standard_keys":["medium.encode"]},` +
			`{"label":"WEB-DL","value":"31","standard_keys":["medium.webdl","medium.webrip"]}]}}`},
	)
	if err := runM(gdbPartial, 237); err != nil {
		t.Fatalf("单站存在应正常处理: %v", err)
	}
	keys := mediumKeysByValue(readSiteConfig(t, gdbPartial, "www.hdkyl.in"), "31")
	if len(keys) != 1 || keys[0] != "medium.webdl" {
		t.Errorf("单站存在时麒麟 WEB-DL(31) 应只剩 medium.webdl，实 %v", keys)
	}

	// 坏 JSON 显式报错
	if err := runM(pterclubHdkylMediumDB(t,
		mediumSiteSeed{name: "猫", domain: "pterclub.net", cfg: `{bad json`},
	), 237); err == nil {
		t.Error("坏 JSON 应显式报错而非静默跳过")
	}
}
