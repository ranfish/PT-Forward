package db

// §59.823 锚：熊猫 region 欧美桶死键修正 migration217。
// 三态：死键替换+泛词键写入 / 幂等（跑两次 keys 不重复）/ 空态（region
// 域缺失 skip 零写——错序环境不制造 region）。
// 前置链：216 先跑（锚①的 fixture 直接预置 216 后形态——region 域含
// 死键 ru_eu 的欧美桶）。

import (
	"encoding/json"
	"testing"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// pandaptRuFixDB 预置「216 已跑」形态：region 域 8 桶 + 欧美桶含死键
// region.ru_eu（migration216 原始产物）。
func pandaptRuFixDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(t.TempDir()+"/pandapt_ru.db"), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := db.Exec(`CREATE TABLE sites (id INTEGER PRIMARY KEY, domain TEXT, publish_form_config TEXT, updated_at DATETIME)`).Error; err != nil {
		t.Fatalf("create sites: %v", err)
	}
	// 216 后形态（欧美桶 = migration216 原始 keys 含死键 ru_eu）
	cfg216 := `{"form_fields":{"region":"source_sel[4]"},"value_mappings":{"region":[
		{"label":"CHN(中国大陆)","value":"7","standard_keys":["region.cn"]},
		{"label":"EU/US(欧美)","value":"1","standard_keys":["region.us","region.gb","region.ca","region.au","region.fr","region.de","region.it","region.es","region.ru_eu","region.nz","region.se","region.nl"]},
		{"label":"HK/MAC/TW(港澳台)","value":"2","standard_keys":["region.hk","region.tw","region.mo"]},
		{"label":"JPN(日本)","value":"3","standard_keys":["region.jp"]},
		{"label":"KOR(韩国)","value":"4","standard_keys":["region.kr"]},
		{"label":"IND(印度)","value":"9","standard_keys":["region.in"]},
		{"label":"SEA(东南亚)","value":"8","standard_keys":["region.th","region.vn","region.ph","region.my","region.sg","region.id"]},
		{"label":"Other(其他)","value":"6"}
	]},"framework":"np"}`
	if err := db.Exec(`INSERT INTO sites (domain, publish_form_config, updated_at) VALUES ('pandapt.net', ?, datetime('now'))`, cfg216).Error; err != nil {
		t.Fatalf("seed: %v", err)
	}
	return db
}

func runMigration217(gdb *gorm.DB) error {
	for _, m := range registeredMigrations {
		if m.Version == 217 {
			return m.Up(gdb)
		}
	}
	return nil
}

func pandaptRegionKeys(t *testing.T, gdb *gorm.DB) map[string][]string {
	t.Helper()
	var config string
	gdb.Raw("SELECT publish_form_config FROM sites WHERE domain = 'pandapt.net'").Scan(&config)
	var cfg struct {
		ValueMappings struct {
			Region []struct {
				Value        string   `json:"value"`
				StandardKeys []string `json:"standard_keys"`
			} `json:"region"`
		} `json:"value_mappings"`
	}
	if err := json.Unmarshal([]byte(config), &cfg); err != nil {
		t.Fatalf("parse: %v", err)
	}
	out := map[string][]string{}
	for _, r := range cfg.ValueMappings.Region {
		out[r.Value] = r.StandardKeys
	}
	return out
}

// 锚①：死键替换 + 扩容写入——欧美桶含 region.ru/region.eu/region.be（A 组）、
// 不含死键 ru_eu；SEA 桶含 region.mm/region.kh（D 组）
func TestPandaptRuFix_Migration(t *testing.T) {
	gdb := pandaptRuFixDB(t)
	if err := runMigration217(gdb); err != nil {
		t.Fatalf("migration: %v", err)
	}
	keys := pandaptRegionKeys(t, gdb)
	eu := keys["1"]
	sea := keys["8"]
	has := func(list []string, want string) bool {
		for _, k := range list {
			if k == want {
				return true
			}
		}
		return false
	}
	if !has(eu, "region.ru") {
		t.Errorf("欧美桶缺 region.ru（俄罗斯 miss→Other 冲突未修）: %v", eu)
	}
	if !has(eu, "region.eu") {
		t.Errorf("欧美桶缺 region.eu（欧洲泛词键未挂）: %v", eu)
	}
	if !has(eu, "region.be") {
		t.Errorf("欧美桶缺 region.be（A 组欧洲系未挂）: %v", eu)
	}
	if !has(eu, "region.no") {
		t.Errorf("欧美桶缺 region.no（A 组北欧未挂）: %v", eu)
	}
	if has(eu, "region.ru_eu") {
		t.Errorf("欧美桶仍含死键 region.ru_eu: %v", eu)
	}
	// B/C 组不挂（Other 兜底——审核实践一致·待定案）
	if has(eu, "region.mx") || has(eu, "region.ir") {
		t.Errorf("欧美桶不应含 B/C 组键（miss 兜 Other）: %v", eu)
	}
	if !has(sea, "region.mm") || !has(sea, "region.kh") {
		t.Errorf("SEA 桶缺 D 组键 mm/kh: %v", sea)
	}
	// 其它桶零触碰（spot check：CHN 不变）
	if len(keys["7"]) != 1 || keys["7"][0] != "region.cn" {
		t.Errorf("CHN 桶被误改: %v", keys["7"])
	}
}

// 锚②：幂等——跑两次 keys 不重复
func TestPandaptRuFix_Idempotent(t *testing.T) {
	gdb := pandaptRuFixDB(t)
	if err := runMigration217(gdb); err != nil {
		t.Fatalf("first: %v", err)
	}
	if err := runMigration217(gdb); err != nil {
		t.Fatalf("second: %v", err)
	}
	keys := pandaptRegionKeys(t, gdb)
	seen := map[string]int{}
	for _, k := range keys["1"] {
		seen[k]++
		if seen[k] > 1 {
			t.Errorf("key %s 重复（幂等失效）: %v", k, keys["1"])
		}
	}
}

// 锚③：空态——region 域缺失（216 未跑的错序环境）skip 零写零报错
func TestPandaptRuFix_NoRegionSkip(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(t.TempDir()+"/pandapt_noregion.db"), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := db.Exec(`CREATE TABLE sites (id INTEGER PRIMARY KEY, domain TEXT, publish_form_config TEXT, updated_at DATETIME)`).Error; err != nil {
		t.Fatalf("create: %v", err)
	}
	noRegion := `{"form_fields":{"type":"type"},"value_mappings":{"type":[{"label":"电影","value":"401","standard_keys":["category.movie"]}]}}`
	if err := db.Exec(`INSERT INTO sites (domain, publish_form_config, updated_at) VALUES ('pandapt.net', ?, datetime('now'))`, noRegion).Error; err != nil {
		t.Fatalf("seed: %v", err)
	}
	if err := runMigration217(db); err != nil {
		t.Fatalf("空态应 skip 零报错: %v", err)
	}
	var config string
	db.Raw("SELECT publish_form_config FROM sites WHERE domain = 'pandapt.net'").Scan(&config)
	if config != noRegion {
		t.Errorf("空态配置被改写（应零写）: %q", config)
	}
}
