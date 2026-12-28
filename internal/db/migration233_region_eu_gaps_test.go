package db

// §59.824 回归修正锚：migration233 分国站 EU 桶补 nz/nl。
import (
	"encoding/json"
	"testing"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func euGapsDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(t.TempDir()+"/eugaps.db"), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := db.Exec(`CREATE TABLE sites (id INTEGER PRIMARY KEY, domain TEXT, publish_form_config TEXT, updated_at DATETIME)`).Error; err != nil {
		t.Fatalf("create: %v", err)
	}
	// 三站 fixture：分国站 EU 桶（224/228/232 原始缺口形态）
	for domain, cfg := range map[string]string{
		"www.hdkyl.in":   `{"form_fields":{"region":"source_sel[4]"},"value_mappings":{"region":[{"label":"EU/欧洲","value":"28","standard_keys":["region.eu","region.nz","region.be","region.no"]},{"label":"Other","value":"14"}]}}`,
		"hdfans.org":     `{"form_fields":{"region":"processing_sel[4]"},"value_mappings":{"region":[{"label":"EU/欧洲","value":"8","standard_keys":["region.se","region.eu","region.be"]},{"label":"Other/其他","value":"9"}]}}`,
		"www.yemapt.org": `{"form_fields":{"region":"region"},"value_mappings":{"region":[{"label":"欧洲","value":"EU(欧洲)","standard_keys":["region.eu","region.nz","region.hu"]},{"label":"其他","value":"Other"}]}}`,
	} {
		if err := db.Exec(`INSERT INTO sites (domain, publish_form_config, updated_at) VALUES (?, ?, datetime('now'))`, domain, cfg).Error; err != nil {
			t.Fatalf("seed %s: %v", domain, err)
		}
	}
	return db
}

func euKeysOf(t *testing.T, gdb *gorm.DB, domain, euValue string) []string {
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
		t.Fatalf("parse: %v", err)
	}
	for _, r := range cfg.ValueMappings.Region {
		if r.Value == euValue {
			return r.StandardKeys
		}
	}
	return nil
}

// 锚①：三站 EU 桶补齐 nz/nl（缺哪个补哪个——麒麟/野马已有 nz 只补 nl）。
func TestRegionEUGaps_Fix(t *testing.T) {
	gdb := euGapsDB(t)
	if err := runM(gdb, 233); err != nil {
		t.Fatalf("migration: %v", err)
	}
	for _, c := range []struct{ domain, euValue string }{
		{"www.hdkyl.in", "28"}, {"hdfans.org", "8"}, {"www.yemapt.org", "EU(欧洲)"},
	} {
		keys := euKeysOf(t, gdb, c.domain, c.euValue)
		for _, want := range []string{"region.nz", "region.nl"} {
			found := false
			for _, k := range keys {
				if k == want {
					found = true
					break
				}
			}
			if !found {
				t.Errorf("[%s] EU 桶缺 %s: %v", c.domain, want, keys)
			}
		}
	}
}

// 锚②：幂等。
func TestRegionEUGaps_Idempotent(t *testing.T) {
	gdb := euGapsDB(t)
	if err := runM(gdb, 233); err != nil {
		t.Fatalf("first: %v", err)
	}
	if err := runM(gdb, 233); err != nil {
		t.Fatalf("second: %v", err)
	}
	seen := map[string]int{}
	for _, k := range euKeysOf(t, gdb, "www.hdkyl.in", "28") {
		seen[k]++
		if seen[k] > 1 {
			t.Errorf("key %s 重复", k)
		}
	}
}

// 锚③：空态 skip。
func TestRegionEUGaps_NoRegionSkip(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(t.TempDir()+"/eugaps_none.db"), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := db.Exec(`CREATE TABLE sites (id INTEGER PRIMARY KEY, domain TEXT, publish_form_config TEXT, updated_at DATETIME)`).Error; err != nil {
		t.Fatalf("create: %v", err)
	}
	cfg := `{"form_fields":{"type":"type"}}`
	if err := db.Exec(`INSERT INTO sites (domain, publish_form_config, updated_at) VALUES ('hdfans.org', ?, datetime('now'))`, cfg).Error; err != nil {
		t.Fatalf("seed: %v", err)
	}
	if err := runM(db, 233); err != nil {
		t.Fatalf("空态应 skip: %v", err)
	}
	var config string
	db.Raw("SELECT publish_form_config FROM sites WHERE domain = 'hdfans.org'").Scan(&config)
	if config != cfg {
		t.Errorf("空态被改写")
	}
}
