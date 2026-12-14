package db

import (
	"encoding/json"
	"testing"

	"github.com/ranfish/pt-forward/internal/metadata/extract"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// §59.704 刀A 锚：migration205 海豹 form_config 外科 patch——
// ①空壳补全（form_fields 8 键+value_mappings 4 域）②幂等（重跑零变化）
// ③用户自定义保留（外科式不覆写——已配置键跳过）④无海豹站环境零动作。
func TestMigration205_GazelleForm(t *testing.T) {
	gormDB, err := gorm.Open(sqlite.Open("file:m205_test?mode=memory&cache=shared"), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := gormDB.Exec(`CREATE TABLE sites (name TEXT PRIMARY KEY, publish_form_config TEXT, updated_at DATETIME)`).Error; err != nil {
		t.Fatalf("create: %v", err)
	}
	// 空壳形态（243 实证：enabled=true+form_fields 空）
	seed := `{"enabled":true,"form_fields":{},"anonymous":true}`
	if err := gormDB.Exec(`INSERT INTO sites (name, publish_form_config) VALUES ('海豹', ?)`, seed).Error; err != nil {
		t.Fatalf("seed: %v", err)
	}

	// 注册表直调（migration204 测试同款）
	var m205 *Migration
	for i := range registeredMigrations {
		if registeredMigrations[i].Version == 205 {
			m205 = &registeredMigrations[i]
			break
		}
	}
	if m205 == nil {
		t.Fatal("migration205 未注册")
	}
	if err := m205.Up(gormDB); err != nil {
		t.Fatalf("run 205: %v", err)
	}

	var raw string
	if err := gormDB.Raw("SELECT publish_form_config FROM sites WHERE name='海豹'").Scan(&raw).Error; err != nil || raw == "" {
		t.Fatalf("read: %v raw=%q", err, raw)
	}
	cfg := map[string]any{}
	if err := json.Unmarshal([]byte(raw), &cfg); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}

	// ① form_fields 8 键全在+用户自定义 anonymous 保留（外科式）
	ff, _ := cfg["form_fields"].(map[string]any)
	for _, k := range []string{"description", "techinfo", "source", "medium", "processing", "processing_other", "codec", "standard"} {
		if _, ok := ff[k]; !ok {
			t.Errorf("form_fields 缺 %q", k)
		}
	}
	if cfg["anonymous"] != true {
		t.Errorf("外科式应保留用户自定义 anonymous: %v", cfg["anonymous"])
	}

	// ② value_mappings 4 域+关键值集锚（GPW const.php 权威形态）
	vm, _ := cfg["value_mappings"].(map[string]any)
	if len(vm) != 4 {
		t.Errorf("value_mappings 应 4 域: %d", len(vm))
	}
	procList, _ := vm["medium"].([]any)
	foundDIY, foundUHDDIY, foundDash := false, false, false
	for _, it := range procList {
		m, _ := it.(map[string]any)
		if m["value"] == "DIY" && m["label"] == "DIY" {
			foundDIY = true
		}
		if m["label"] == "UHD DIY" && m["value"] == "DIY" {
			foundUHDDIY = true
		}
		if m["value"] == "---" {
			foundDash = true
		}
	}
	if !foundDIY || !foundUHDDIY || !foundDash {
		t.Errorf("medium 域 DIY 双项或 --- 项缺失（DIY=%v UHD=%v ---=%v）", foundDIY, foundUHDDIY, foundDash)
	}
	// codec 值大小写站方精确形态
	codecList, _ := vm["codec"].([]any)
	foundXviD := false
	for _, it := range codecList {
		m, _ := it.(map[string]any)
		if m["value"] == "XviD" {
			foundXviD = true
		}
	}
	if !foundXviD {
		t.Errorf("codec 域缺 XviD（站方精确大小写形态）")
	}

	// ③ 幂等：重跑后 JSON 稳定（已配置键跳过）
	before := raw
	if err := m205.Up(gormDB); err != nil {
		t.Fatalf("rerun 205: %v", err)
	}
	var after string
	if err := gormDB.Raw("SELECT publish_form_config FROM sites WHERE name='海豹'").Scan(&after).Error; err != nil {
		t.Fatalf("read rerun: %v", err)
	}
	if before != after {
		t.Errorf("幂等破坏：重跑后 JSON 变化")
	}

	// ④ 无海豹站环境零动作（预期 skip——非静默失效）
	gormDB2, err := gorm.Open(sqlite.Open("file:m205_test2?mode=memory&cache=shared"), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("open2: %v", err)
	}
	if err := gormDB2.Exec(`CREATE TABLE sites (name TEXT PRIMARY KEY, publish_form_config TEXT, updated_at DATETIME)`).Error; err != nil {
		t.Fatalf("create2: %v", err)
	}
	if err := m205.Up(gormDB2); err != nil {
		t.Errorf("无海豹站环境应零动作: %v", err)
	}
}

// TestMigration205_ValueSetCoverage §59.704 刀A 回归锚：典型词形 →
// canonical 键 → 值集槽位全链覆盖——防 executor 三域 fail-fast 误拦
// （词形查出的键必须落在某值集项的 standard_keys 内）。
func TestMigration205_ValueSetCoverage(t *testing.T) {
	// 全域值集合成（键→命中标记）
	covers := func(domain []any, key string) bool {
		for _, it := range domain {
			m, _ := it.(map[string]any)
			for _, k := range m["standard_keys"].([]any) {
				if k == key {
					return true
				}
			}
		}
		return false
	}
	srcOpts := gazelleSourceOptions()
	medOpts := gazelleProcessingOptions()
	codecOpts := gazelleCodecOptions()
	resOpts := gazelleResolutionOptions()

	// 典型种子形态词形（六轮回归实证集合）：source/medium 域用
	// SourceType/spec 实际产出词形；codec 用 MI/标题词形；resolution 用
	// tp.Resolution 形态。每词形经 LookupStandardKey 查出的键必须被
	// 对应值集覆盖（查不出=键空=miss 可接受——但查出必覆盖）。
	type form struct {
		category, raw string
		opts          []any
	}
	forms := []form{
		// source 域（sourceStdKeyOf 的 SourceType 通道）
		{"medium", "UHD BluRay", srcOpts},
		{"medium", "UHD Blu-ray", srcOpts},
		{"medium", "Blu-ray", srcOpts},
		{"medium", "BluRay", srcOpts},
		{"medium", "WEB-DL", srcOpts},
		{"medium", "HDTV", srcOpts},
		{"medium", "DVD", srcOpts},
		{"medium", "HD DVD", srcOpts},
		{"medium", "Blu-ray DIY", srcOpts}, // DIY 组合词形（parser 产出形态）
		// medium 域（mediumStdKeyOf 的 SourceType/spec 通道）
		{"medium", "UHD Blu-ray", medOpts},
		{"medium", "Blu-ray", medOpts},
		{"medium", "Blu-ray DIY", medOpts}, // 包含匹配最长→bluray→Untouched；DIY 分发走 diyMediumOption label
		{"codec", "x264", codecOpts},
		{"codec", "x265", codecOpts},
		{"codec", "H.264", codecOpts},
		{"codec", "H.265", codecOpts},
		{"codec", "AVC", codecOpts},
		{"codec", "HEVC", codecOpts},
		{"codec", "XviD", codecOpts},
		{"codec", "MPEG-2 Video", codecOpts}, // 原盘视频流
		{"resolution", "2160p", resOpts},
		{"resolution", "1080p", resOpts},
		{"resolution", "1080i", resOpts},
		{"resolution", "720p", resOpts},
		{"resolution", "480p", resOpts},
		{"resolution", "576p", resOpts},
	}
	for _, f := range forms {
		key := extract.LookupStandardKey(f.category, f.raw)
		if key == "" {
			t.Logf("词形 %q 无 canonical 键（miss 可接受——运行时 fail-fast 兜底）", f.raw)
			continue
		}
		if !covers(f.opts, key) {
			t.Errorf("词形 %q → 键 %q 未被值集覆盖（fail-fast 将误拦）", f.raw, key)
		}
	}
}
