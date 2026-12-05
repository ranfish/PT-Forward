package db

import (
	"encoding/json"
	"testing"

	"github.com/ranfish/pt-forward/internal/model"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"
)

// TestMigration191QingwaptTagsAlignment §59.641 锚：青蛙标签值集错位
// 修正+HDR 复合联动——错位行→修正（三词条+13 不动）+幂等重跑 no-op。
// 权威表=docs/32/qingwapt.md :576-597（站方 Wiki 实采）。
func TestMigration191QingwaptTagsAlignment(t *testing.T) {
	gdb, err := gorm.Open(sqlite.Open("file:migration191_test?mode=memory&cache=shared"), &gorm.Config{
		Logger: gormlogger.Discard,
	})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := gdb.AutoMigrate(&model.Site{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	// 错位形态（migration78+163/167 终态·249/29 实证同款）
	misaligned := `{"anonymous":false,"enabled":true,"framework":"np",` +
		`"form_fields":{"type":"type","tags":"tags[4][]"},` +
		`"value_mappings":{"tags":[` +
		`{"label":"杜比视界","value":"12","standard_keys":["tag.dolby_vision"]},` +
		`{"label":"HDR10+","value":"13","standard_keys":["tag.hdr10_plus"]},` +
		`{"label":"Remux","value":"15","standard_keys":["tag.remux"]},` +
		`{"label":"HDR","value":"7","standard_keys":["tag.hdr10"]}]}}`
	if err := gdb.Create(&model.Site{Domain: "www.qingwapt.com", Name: "青蛙", BaseURL: "https://www.qingwapt.com", Framework: "np", PublishFormConfig: misaligned}).Error; err != nil {
		t.Fatalf("seed site: %v", err)
	}

	// 内部包直调注册表（version 191）
	var m191 *Migration
	for i := range registeredMigrations {
		if registeredMigrations[i].Version == 191 {
			m191 = &registeredMigrations[i]
			break
		}
	}
	if m191 == nil {
		t.Fatal("migration191 未注册")
	}
	if err := m191.Up(gdb); err != nil {
		t.Fatalf("migration191 Up: %v", err)
	}

	assertTags := func(stage string) map[string]struct {
		Label string
		Keys  []string
	} {
		t.Helper()
		var cfgStr string
		if err := gdb.Raw(
			`SELECT publish_form_config FROM sites WHERE domain = 'www.qingwapt.com'`).Scan(&cfgStr).Error; err != nil {
			t.Fatalf("%s: query: %v", stage, err)
		}
		var cfg struct {
			ValueMappings struct {
				Tags []struct {
					Label        string   `json:"label"`
					Value        string   `json:"value"`
					StandardKeys []string `json:"standard_keys"`
				} `json:"tags"`
			} `json:"value_mappings"`
		}
		if err := json.Unmarshal([]byte(cfgStr), &cfg); err != nil {
			t.Fatalf("%s: parse: %v", stage, err)
		}
		out := map[string]struct {
			Label string
			Keys  []string
		}{}
		for _, it := range cfg.ValueMappings.Tags {
			out[it.Value] = struct {
				Label string
				Keys  []string
			}{it.Label, it.StandardKeys}
		}
		return out
	}

	// A1：三词条修正对齐站方权威表 + 13 不动
	got := assertTags("修正后")
	want := map[string]struct {
		Label string
		Keys  []string
	}{
		"7":  {"Remux", []string{"tag.remux"}},
		"12": {"HDR", []string{"tag.hdr10", "tag.hdr10_plus"}}, // 复合联动：推理 hdr10_plus 时 12+13 双勾
		"15": {"杜比视界", []string{"tag.dolby_vision"}},
		"13": {"HDR10+", []string{"tag.hdr10_plus"}}, // 未触碰
	}
	for v, w := range want {
		g, ok := got[v]
		if !ok {
			t.Errorf("A1: value=%s 词条缺失", v)
			continue
		}
		if g.Label != w.Label {
			t.Errorf("A1: value=%s label=%q·want %q", v, g.Label, w.Label)
		}
		if len(g.Keys) != len(w.Keys) {
			t.Errorf("A1: value=%s keys=%v·want %v", v, g.Keys, w.Keys)
			continue
		}
		for i, k := range w.Keys {
			if g.Keys[i] != k {
				t.Errorf("A1: value=%s keys[%d]=%q·want %q", v, i, g.Keys[i], k)
			}
		}
	}

	// A2：幂等——重跑 no-op（值不变）
	if err := m191.Up(gdb); err != nil {
		t.Fatalf("A2 重跑: %v", err)
	}
	got2 := assertTags("幂等重跑后")
	if v12, ok := got2["12"]; !ok || v12.Label != "HDR" || len(v12.Keys) != 2 {
		t.Errorf("A2: 重跑后 value=12 漂移: %+v", v12)
	}

	// A3：无关站零触碰（错位只修青蛙——跨站隔离）
	if err := gdb.Create(&model.Site{Domain: "hdsky.me", Name: "天空", BaseURL: "https://hdsky.me", Framework: "np", PublishFormConfig: misaligned}).Error; err != nil {
		t.Fatalf("A3 seed: %v", err)
	}
	if err := m191.Up(gdb); err != nil {
		t.Fatalf("A3 Up: %v", err)
	}
	var sky string
	gdb.Raw(`SELECT publish_form_config FROM sites WHERE domain = 'hdsky.me'`).Scan(&sky)
	if sky != misaligned {
		t.Errorf("A3: 非青蛙站被触碰——值漂移")
	}
}
