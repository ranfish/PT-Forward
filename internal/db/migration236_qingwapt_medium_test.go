package db

// §59.828 锚：migration236 青蛙 WEB-DL(7) 槽摘 medium.webrip 键（外科式·幂等·空态）。

import (
	"encoding/json"
	"testing"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func qingwaptMediumDB(t *testing.T, cfg string) *gorm.DB {
	t.Helper()
	gdb, err := gorm.Open(sqlite.Open(t.TempDir()+"/qingwapt_medium.db"), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := gdb.Exec(`CREATE TABLE sites (id INTEGER PRIMARY KEY, name TEXT, domain TEXT, publish_form_config TEXT, updated_at DATETIME)`).Error; err != nil {
		t.Fatalf("create: %v", err)
	}
	if cfg != "" {
		if err := gdb.Exec(`INSERT INTO sites (name, domain, publish_form_config, updated_at) VALUES ('青蛙', 'www.qingwapt.com', ?, datetime('now'))`, cfg).Error; err != nil {
			t.Fatalf("seed: %v", err)
		}
	}
	return gdb
}

func TestQingwaptMediumMigration236(t *testing.T) {
	rawCfg := `{"anonymous":false,"enabled":true,"form_fields":{"medium":"source_sel[4]","codec":"codec_sel[4]"},"value_mappings":{"medium":[` +
		`{"label":"UHD Blu-ray","value":"1","standard_keys":["medium.uhd_bluray"]},` +
		`{"label":"Encode","value":"10","standard_keys":["medium.encode"]},` +
		`{"label":"WEB-DL","value":"7","standard_keys":["medium.webdl","medium.webrip"]}],` +
		`"codec":[{"label":"H.264/AVC","value":"1","standard_keys":["video.h264"]}]}}`
	gdb := qingwaptMediumDB(t, rawCfg)
	if err := runM(gdb, 236); err != nil {
		t.Fatalf("migration236: %v", err)
	}

	read := func() map[string]any {
		var raw string
		if err := gdb.Raw(`SELECT publish_form_config FROM sites WHERE domain = 'www.qingwapt.com'`).Scan(&raw).Error; err != nil {
			t.Fatalf("read: %v", err)
		}
		cfg := map[string]any{}
		if err := json.Unmarshal([]byte(raw), &cfg); err != nil {
			t.Fatalf("parse: %v", err)
		}
		return cfg
	}

	// ① WEB-DL(7) 摘 webrip 键、保留 webdl 键；Encode(10) 与其余域不动
	cfg := read()
	var webdlKeys []any
	for _, m := range optionList(cfg, "medium") {
		v, _ := m["value"].(string)
		switch v {
		case "7":
			webdlKeys, _ = m["standard_keys"].([]any)
		case "10":
			keys, _ := m["standard_keys"].([]any)
			if len(keys) != 1 || keys[0] != "medium.encode" {
				t.Errorf("① Encode(10) 键应保持 medium.encode，实 %v", keys)
			}
		}
	}
	if len(webdlKeys) != 1 || webdlKeys[0] != "medium.webdl" {
		t.Errorf("① WEB-DL(7) 应只剩 medium.webdl，实 %v", webdlKeys)
	}
	ff, _ := cfg["form_fields"].(map[string]any)
	if ff["medium"] != "source_sel[4]" || ff["codec"] != "codec_sel[4]" {
		t.Errorf("① form_fields 应保留，实 %v", ff)
	}
	if len(optionList(cfg, "codec")) != 1 {
		t.Errorf("① codec 域应保留，实 %v", optionList(cfg, "codec"))
	}

	// ② 幂等：重跑零变化
	if err := runM(gdb, 236); err != nil {
		t.Fatalf("②重跑: %v", err)
	}
	cfg2 := read()
	for _, m := range optionList(cfg2, "medium") {
		if v, _ := m["value"].(string); v == "7" {
			keys, _ := m["standard_keys"].([]any)
			if len(keys) != 1 || keys[0] != "medium.webdl" {
				t.Errorf("② 幂等失败 WEB-DL(7) 键: %v", keys)
			}
		}
	}
}

// 空态：站点不存在 skip；无 value_mappings 不制造结构；坏 JSON 显式报错。
func TestQingwaptMediumMigration236_EmptyState(t *testing.T) {
	// 站点不存在
	if err := runM(qingwaptMediumDB(t, ""), 236); err != nil {
		t.Fatalf("空站点应 skip: %v", err)
	}
	// 无 value_mappings
	gdb := qingwaptMediumDB(t, `{"form_fields":{"medium":"source_sel[4]"}}`)
	if err := runM(gdb, 236); err != nil {
		t.Fatalf("无 value_mappings 不应报错: %v", err)
	}
	var raw string
	gdb.Raw(`SELECT publish_form_config FROM sites WHERE domain = 'www.qingwapt.com'`).Scan(&raw)
	cfg := map[string]any{}
	if err := json.Unmarshal([]byte(raw), &cfg); err != nil {
		t.Fatalf("无 value_mappings 结果应仍是合法 JSON: %v", err)
	}
	if _, ok := cfg["value_mappings"]; ok {
		t.Errorf("无 value_mappings 不应制造结构: %v", cfg["value_mappings"])
	}
	// 坏 JSON 显式报错
	if err := runM(qingwaptMediumDB(t, `{bad json`), 236); err == nil {
		t.Error("坏 JSON 应显式报错而非静默跳过")
	}
}
