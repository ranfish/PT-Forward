package db

// §59.831 锚：migration238 红豆饭 WEB-DL(5) 槽摘 medium.webrip 键（外科式·幂等·空态）。

import (
	"testing"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func hdfansMediumDB(t *testing.T, cfg string) *gorm.DB {
	t.Helper()
	gdb, err := gorm.Open(sqlite.Open(t.TempDir()+"/hdfans_medium.db"), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := gdb.Exec(`CREATE TABLE sites (id INTEGER PRIMARY KEY, name TEXT, domain TEXT, publish_form_config TEXT, updated_at DATETIME)`).Error; err != nil {
		t.Fatalf("create: %v", err)
	}
	if cfg != "" {
		if err := gdb.Exec(`INSERT INTO sites (name, domain, publish_form_config, updated_at) VALUES ('红豆饭', 'hdfans.org', ?, datetime('now'))`, cfg).Error; err != nil {
			t.Fatalf("seed: %v", err)
		}
	}
	return gdb
}

func TestHdfansMediumMigration238(t *testing.T) {
	rawCfg := `{"anonymous":false,"enabled":true,"form_fields":{"medium":"medium_sel[4]","codec":"codec_sel[4]"},"value_mappings":{"medium":[` +
		`{"label":"UHD压制","value":"20"},` +
		`{"label":"1080P/i压制","value":"24"},` +
		`{"label":"720P压制","value":"25"},` +
		`{"label":"MiniSD","value":"26"},` +
		`{"label":"WEB-DL","value":"5","standard_keys":["medium.webdl","medium.webrip"]},` +
		`{"label":"HDTV","value":"6","standard_keys":["medium.hdtv"]}],` +
		`"codec":[{"label":"H.264/AVC","value":"1","standard_keys":["video.h264"]}]}}`
	gdb := hdfansMediumDB(t, rawCfg)
	if err := runM(gdb, 238); err != nil {
		t.Fatalf("migration238: %v", err)
	}

	// ① WEB-DL(5) 摘 webrip 键、保留 webdl 键；压制四项与 HDTV/codec/form_fields 不动
	cfg := readSiteConfig(t, gdb, "hdfans.org")
	keys := mediumKeysByValue(cfg, "5")
	if len(keys) != 1 || keys[0] != "medium.webdl" {
		t.Errorf("① WEB-DL(5) 应只剩 medium.webdl，实 %v", keys)
	}
	if keys := mediumKeysByValue(cfg, "6"); len(keys) != 1 || keys[0] != "medium.hdtv" {
		t.Errorf("① HDTV(6) 键应保持 medium.hdtv，实 %v", keys)
	}
	for _, v := range []string{"20", "24", "25", "26"} {
		if keys := mediumKeysByValue(cfg, v); len(keys) != 0 {
			t.Errorf("① 压制槽(%s) 应保持无键，实 %v", v, keys)
		}
	}
	ff, _ := cfg["form_fields"].(map[string]any)
	if ff["medium"] != "medium_sel[4]" || ff["codec"] != "codec_sel[4]" {
		t.Errorf("① form_fields 应保留，实 %v", ff)
	}
	if len(optionList(cfg, "codec")) != 1 {
		t.Errorf("① codec 域应保留，实 %v", optionList(cfg, "codec"))
	}
	if len(optionList(cfg, "medium")) != 6 {
		t.Errorf("① medium 项数应保持 6，实 %d", len(optionList(cfg, "medium")))
	}

	// ② 幂等：重跑零变化
	if err := runM(gdb, 238); err != nil {
		t.Fatalf("②重跑: %v", err)
	}
	cfg2 := readSiteConfig(t, gdb, "hdfans.org")
	if keys := mediumKeysByValue(cfg2, "5"); len(keys) != 1 || keys[0] != "medium.webdl" {
		t.Errorf("② 幂等失败 WEB-DL(5) 键: %v", keys)
	}
}

// 空态：站点不存在 skip；无 value_mappings 不制造结构；坏 JSON 显式报错。
func TestHdfansMediumMigration238_EmptyState(t *testing.T) {
	// 站点不存在
	if err := runM(hdfansMediumDB(t, ""), 238); err != nil {
		t.Fatalf("空站点应 skip: %v", err)
	}

	// 无 value_mappings：不应制造结构
	gdb := hdfansMediumDB(t, `{"form_fields":{"medium":"medium_sel[4]"}}`)
	if err := runM(gdb, 238); err != nil {
		t.Fatalf("无 value_mappings 不应报错: %v", err)
	}
	cfg := readSiteConfig(t, gdb, "hdfans.org")
	if _, ok := cfg["value_mappings"]; ok {
		t.Errorf("无 value_mappings 不应制造结构: %v", cfg["value_mappings"])
	}

	// 无 medium 域：不应制造该域
	gdbNoMedium := hdfansMediumDB(t, `{"value_mappings":{"codec":[{"label":"x264","value":"2"}]}}`)
	if err := runM(gdbNoMedium, 238); err != nil {
		t.Fatalf("无 medium 域不应报错: %v", err)
	}
	cfgNoMedium := readSiteConfig(t, gdbNoMedium, "hdfans.org")
	if _, ok := cfgNoMedium["value_mappings"].(map[string]any)["medium"]; ok {
		t.Errorf("无 medium 域不应制造结构: %v", cfgNoMedium["value_mappings"])
	}

	// 坏 JSON 显式报错
	if err := runM(hdfansMediumDB(t, `{bad json`), 238); err == nil {
		t.Error("坏 JSON 应显式报错而非静默跳过")
	}
}
