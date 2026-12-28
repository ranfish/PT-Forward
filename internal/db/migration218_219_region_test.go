package db

// §59.823 锚：migration218（HDVideo 北欧+mo）+ migration219（优堡欧美桶
// 扩容+死键清理）。三态：写入/幂等/空态 skip。
import (
	"encoding/json"
	"testing"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func regionKeysOf(t *testing.T, gdb *gorm.DB, domain string) map[string][]string {
	t.Helper()
	var config string
	gdb.Raw("SELECT publish_form_config FROM sites WHERE domain = ?", domain).Scan(&config)
	var cfg struct {
		ValueMappings struct {
			Region []struct {
				Value        string   `json:"value"`
				StandardKeys []string `json:"standard_keys"`
			} `json:"region"`
		} `json:"value_mappings"`
	}
	if err := json.Unmarshal([]byte(config), &cfg); err != nil {
		t.Fatalf("parse %s: %v", domain, err)
	}
	out := map[string][]string{}
	for _, r := range cfg.ValueMappings.Region {
		out[r.Value] = r.StandardKeys
	}
	return out
}

func runM(gdb *gorm.DB, version int) error {
	for _, m := range registeredMigrations {
		if m.Version == version {
			return m.Up(gdb)
		}
	}
	return nil
}

// HDVideo fixture：17 桶原始形态（北欧桶零键/港台桶缺 mo）。
func hdvideoNordicDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(t.TempDir()+"/hdvideo.db"), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := db.Exec(`CREATE TABLE sites (id INTEGER PRIMARY KEY, domain TEXT, publish_form_config TEXT, updated_at DATETIME)`).Error; err != nil {
		t.Fatalf("create: %v", err)
	}
	cfg := `{"form_fields":{"region":"region_sel[4]"},"value_mappings":{"region":[
		{"label":"中国大陆","value":"1","standard_keys":["region.cn"]},
		{"label":"中国港台","value":"6","standard_keys":["region.hk","region.tw"]},
		{"label":"美国","value":"2","standard_keys":["region.us"]},
		{"label":"俄罗斯","value":"26","standard_keys":["region.ru"]},
		{"label":"北欧","value":"27"},
		{"label":"其他地区","value":"28"}
	]},"framework":"np"}`
	if err := db.Exec(`INSERT INTO sites (domain, publish_form_config, updated_at) VALUES ('hdvideo.top', ?, datetime('now'))`, cfg).Error; err != nil {
		t.Fatalf("seed: %v", err)
	}
	return db
}

func TestHdvideoNordic_Migration(t *testing.T) {
	gdb := hdvideoNordicDB(t)
	if err := runM(gdb, 218); err != nil {
		t.Fatalf("migration: %v", err)
	}
	keys := regionKeysOf(t, gdb, "hdvideo.top")
	nordic := keys["27"]
	for _, want := range []string{"region.no", "region.se", "region.dk", "region.is", "region.fi"} {
		found := false
		for _, k := range nordic {
			if k == want {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("北欧桶缺 %s: %v", want, nordic)
		}
	}
	hk := keys["6"]
	hasMo := false
	for _, k := range hk {
		if k == "region.mo" {
			hasMo = true
		}
	}
	if !hasMo {
		t.Errorf("港台桶缺 region.mo: %v", hk)
	}
	// 分国桶零触碰
	if len(keys["26"]) != 1 || keys["26"][0] != "region.ru" {
		t.Errorf("俄罗斯桶被误改: %v", keys["26"])
	}
}

func TestHdvideoNordic_Idempotent(t *testing.T) {
	gdb := hdvideoNordicDB(t)
	if err := runM(gdb, 218); err != nil {
		t.Fatalf("first: %v", err)
	}
	if err := runM(gdb, 218); err != nil {
		t.Fatalf("second: %v", err)
	}
	seen := map[string]int{}
	for _, k := range regionKeysOf(t, gdb, "hdvideo.top")["27"] {
		seen[k]++
		if seen[k] > 1 {
			t.Errorf("key %s 重复（幂等失效）", k)
		}
	}
}

// 优堡 fixture：10 桶原始形态（欧美桶含死键 ru_eu+俄罗斯独立桶）。
func ubitsRegionDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(t.TempDir()+"/ubits.db"), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := db.Exec(`CREATE TABLE sites (id INTEGER PRIMARY KEY, domain TEXT, publish_form_config TEXT, updated_at DATETIME)`).Error; err != nil {
		t.Fatalf("create: %v", err)
	}
	cfg := `{"form_fields":{"region":"source_sel[4]"},"value_mappings":{"region":[
		{"label":"中国大陆","value":"1","standard_keys":["region.cn"]},
		{"label":"欧美","value":"4","standard_keys":["region.us","region.gb","region.ca","region.au","region.fr","region.de","region.it","region.es","region.ru_eu","region.nz","region.se","region.nl"]},
		{"label":"俄罗斯","value":"9","standard_keys":["region.ru"]},
		{"label":"其它","value":"11"}
	]},"framework":"np"}`
	if err := db.Exec(`INSERT INTO sites (domain, publish_form_config, updated_at) VALUES ('ubits.club', ?, datetime('now'))`, cfg).Error; err != nil {
		t.Fatalf("seed: %v", err)
	}
	return db
}

func TestUbitsRegion_Migration(t *testing.T) {
	gdb := ubitsRegionDB(t)
	if err := runM(gdb, 219); err != nil {
		t.Fatalf("migration: %v", err)
	}
	keys := regionKeysOf(t, gdb, "ubits.club")
	eu := keys["4"]
	has := func(want string) bool {
		for _, k := range eu {
			if k == want {
				return true
			}
		}
		return false
	}
	if has("region.ru_eu") {
		t.Errorf("欧美桶仍含死键 region.ru_eu: %v", eu)
	}
	if has("region.ru") {
		t.Errorf("欧美桶不应含 region.ru（俄罗斯独立桶 value=9 专属）: %v", eu)
	}
	for _, want := range []string{"region.be", "region.no", "region.eu", "region.se"} {
		if !has(want) {
			t.Errorf("欧美桶缺 %s: %v", want, eu)
		}
	}
	// B/C 组不挂 + 俄罗斯独立桶零触碰
	if has("region.mx") || has("region.ir") {
		t.Errorf("欧美桶不应含 B/C 组键: %v", eu)
	}
	if len(keys["9"]) != 1 || keys["9"][0] != "region.ru" {
		t.Errorf("俄罗斯独立桶被误改: %v", keys["9"])
	}
}

func TestUbitsRegion_Idempotent(t *testing.T) {
	gdb := ubitsRegionDB(t)
	if err := runM(gdb, 219); err != nil {
		t.Fatalf("first: %v", err)
	}
	if err := runM(gdb, 219); err != nil {
		t.Fatalf("second: %v", err)
	}
	seen := map[string]int{}
	for _, k := range regionKeysOf(t, gdb, "ubits.club")["4"] {
		seen[k]++
		if seen[k] > 1 {
			t.Errorf("key %s 重复（幂等失效）", k)
		}
	}
}

// 空态：region 域缺失（migration 未跑的错序环境）skip 零写零报错。
func TestRegionMigrations_NoRegionSkip(t *testing.T) {
	for _, c := range []struct {
		version int
		domain  string
	}{
		{217, "pandapt.net"}, {218, "hdvideo.top"}, {219, "ubits.club"},
	} {
		db, err := gorm.Open(sqlite.Open(t.TempDir()+"/noregion.db"), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
		if err != nil {
			t.Fatalf("open: %v", err)
		}
		if err := db.Exec(`CREATE TABLE sites (id INTEGER PRIMARY KEY, domain TEXT, publish_form_config TEXT, updated_at DATETIME)`).Error; err != nil {
			t.Fatalf("create: %v", err)
		}
		noRegion := `{"form_fields":{"type":"type"},"value_mappings":{"type":[{"label":"电影","value":"401","standard_keys":["category.movie"]}]}}`
		if err := db.Exec(`INSERT INTO sites (domain, publish_form_config, updated_at) VALUES (?, ?, datetime('now'))`, c.domain, noRegion).Error; err != nil {
			t.Fatalf("seed: %v", err)
		}
		if err := runM(db, c.version); err != nil {
			t.Fatalf("migration %d 空态应 skip 零报错: %v", c.version, err)
		}
		var config string
		db.Raw("SELECT publish_form_config FROM sites WHERE domain = ?", c.domain).Scan(&config)
		if config != noRegion {
			t.Errorf("migration %d 空态配置被改写（应零写）", c.version)
		}
	}
}
