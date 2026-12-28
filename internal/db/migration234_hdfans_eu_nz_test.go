package db

// §59.824 附五锚：migration234 红豆饭 EU 桶补 nz（233 无效修正）。
import (
	"testing"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func hdfansNZDB(t *testing.T, cfg string) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(t.TempDir()+"/hdfans_nz.db"), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := db.Exec(`CREATE TABLE sites (id INTEGER PRIMARY KEY, domain TEXT, publish_form_config TEXT, updated_at DATETIME)`).Error; err != nil {
		t.Fatalf("create: %v", err)
	}
	if err := db.Exec(`INSERT INTO sites (domain, publish_form_config, updated_at) VALUES ('hdfans.org', ?, datetime('now'))`, cfg).Error; err != nil {
		t.Fatalf("seed: %v", err)
	}
	return db
}

// 真实 224 形态：EU 桶=[se,eu]+A30（A30 含 nl 不含 nz——233 幂等标记 nl
// 命中 break 的现场复现）。
const hdfans224EU = `{"form_fields":{"region":"processing_sel[4]"},"value_mappings":{"region":[
	{"label":"CN/中国大陆","value":"1","standard_keys":["region.cn"]},
	{"label":"EU/欧洲","value":"8","standard_keys":["region.se","region.eu","region.be","region.nl","region.ie","region.ch","region.hu","region.no"]},
	{"label":"Other/其他","value":"9"}
]}}`

func TestHdfansNZ_Fix(t *testing.T) {
	gdb := hdfansNZDB(t, hdfans224EU)
	if err := runM(gdb, 234); err != nil {
		t.Fatalf("migration: %v", err)
	}
	keys := euKeysOf(t, gdb, "hdfans.org", "8")
	found := false
	for _, k := range keys {
		if k == "region.nz" {
			found = true
		}
	}
	if !found {
		t.Errorf("EU 桶缺 region.nz（234 未生效）: %v", keys)
	}
}

// 233 现场复现：nl 在 A30 → 233 幂等 break 零效果（防再犯锚）。
func TestHdfansNZ_233WasNoop(t *testing.T) {
	gdb := hdfansNZDB(t, hdfans224EU)
	if err := runM(gdb, 233); err != nil {
		t.Fatalf("233: %v", err)
	}
	keys := euKeysOf(t, gdb, "hdfans.org", "8")
	for _, k := range keys {
		if k == "region.nz" {
			t.Errorf("233 不应补 nz（幂等标记 nl 在 A30 命中 break——现场复现）")
		}
	}
}

func TestHdfansNZ_Idempotent(t *testing.T) {
	gdb := hdfansNZDB(t, hdfans224EU)
	if err := runM(gdb, 234); err != nil {
		t.Fatalf("first: %v", err)
	}
	if err := runM(gdb, 234); err != nil {
		t.Fatalf("second: %v", err)
	}
	seen := map[string]int{}
	for _, k := range euKeysOf(t, gdb, "hdfans.org", "8") {
		seen[k]++
		if seen[k] > 1 {
			t.Errorf("key %s 重复", k)
		}
	}
}
