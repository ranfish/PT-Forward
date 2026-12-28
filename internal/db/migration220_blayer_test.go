package db

// §59.824 锚：B 层第一批 5 站 region 域注入（migration220~224）。
// 表驱动：注入正确（字段名+桶数+代表性键）/幂等（跑两次桶数不变）/
// 空态（无 value_mappings skip 零写）。
import (
	"encoding/json"
	"testing"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

type bLayerCase struct {
	name    string
	version int
	domain  string
	field   string
	buckets int // 桶数
	checks  map[string][]string
}

var bLayerCases = []bLayerCase{
	{name: "垃圾堆 8 桶港台分立", version: 220, domain: "pt.lajidui.top", field: "source_sel[4]", buckets: 8,
		checks: map[string][]string{
			"7":  {"region.cn"},        // 大陆
			"2":  {"region.tw"},        // 台湾独立
			"8":  {"region.hk", "region.mo"}, // 香港桶含 mo（港澳语义组）
			"1":  {"region.us", "region.be", "region.ru", "region.eu", "region.nl"}, // 欧美桶含 A 组
			"3":  {"region.in"},
			"6":  nil,                  // Other bare
		}},
	{name: "我堡 6 桶港台合并", version: 221, domain: "ourbits.club", field: "processing_sel", buckets: 6,
		checks: map[string][]string{
			"2": {"region.us", "region.no", "region.ru"}, // 欧美
			"3": {"region.hk", "region.tw", "region.mo"}, // 港台合并
			"6": nil,
		}},
	{name: "咖啡 7 桶", version: 222, domain: "ptcafe.club", field: "source_sel[4]", buckets: 7,
		checks: map[string][]string{
			"2": {"region.hk", "region.mo"},
			"3": {"region.us", "region.hu"},
		}},
	{name: "好多油 8 桶同熊猫", version: 223, domain: "pt.hdupt.com", field: "processing_sel", buckets: 8,
		checks: map[string][]string{
			"8": {"region.th", "region.mm", "region.kh"}, // SEA 含 D 组
			"3": {"region.hk", "region.tw"},
		}},
	{name: "红豆饭 12 桶分国", version: 224, domain: "hdfans.org", field: "processing_sel[4]", buckets: 12,
		checks: map[string][]string{
			"2": {"region.us"},              // US 桶仅美国
			"3": {"region.gb"},              // UK 桶仅英国
			"8": {"region.se", "region.be", "region.eu"}, // EU=欧洲组
			"11": {"region.sg"},             // SG 独立
			"9":  nil,                       // Other bare
		}},
	{name: "13城 7 桶中国含港澳台", version: 225, domain: "13city.org", field: "processing_sel[4]", buckets: 7,
		checks: map[string][]string{
			"1": {"region.cn", "region.hk", "region.tw", "region.mo"}, // 中国（含港澳台）合并桶
			"3": {"region.th"},           // 泰国独立（无东南亚桶）
			"6": {"region.us", "region.no"}, // 欧美
			"7":  nil,
		}},
	{name: "农场 9 桶港台分立", version: 226, domain: "pt.0ff.cc", field: "source_sel[4]", buckets: 9,
		checks: map[string][]string{
			"1": {"region.cn"},
			"2": {"region.hk", "region.mo"}, // 香港桶港澳组
			"3": {"region.tw"},              // 台湾独立
			"8": {"region.th"},              // 泰国独立
			"5": {"region.us", "region.ie"}, // 欧美
		}},
	{name: "OKPT 8 桶同熊猫", version: 227, domain: "www.okpt.net", field: "processing_sel[4]", buckets: 8,
		checks: map[string][]string{
			"2": {"region.hk", "region.tw", "region.mo"}, // 港澳台合并
			"7": {"region.th", "region.mm", "region.kh"}, // SEA 含 D 组
			"3": {"region.us", "region.at"},
			"8":  nil,
		}},
	{name: "麒麟 18 桶分国最细", version: 228, domain: "www.hdkyl.in", field: "source_sel[4]", buckets: 18,
		checks: map[string][]string{
			"15": {"region.cn"},   // CN
			"16": {"region.hk", "region.mo"}, // HK 港澳组
			"18": {"region.us"},   // US 独立
			"30": {"region.ru"},   // RU 独立
			"33": {"region.se"},   // SE 独立
			"28": {"region.eu", "region.no", "region.nz"}, // EU=欧洲组+泛词+新西兰
			"14":  nil,            // Other bare
		}},
	{name: "猫 team_sel 实义地区 8 桶", version: 229, domain: "pterclub.net", field: "team_sel", buckets: 8,
		checks: map[string][]string{
			"1": {"region.cn"},
			"2": {"region.hk", "region.mo"},
			"4": {"region.us", "region.si"}, // 欧美
			"8":  nil,
		}},
	{name: "蟹黄堡 7 桶", version: 230, domain: "crabpt.vip", field: "processing_sel[4]", buckets: 7,
		checks: map[string][]string{
			"3": {"region.hk", "region.tw", "region.mo"}, // 港台合并
			"4": {"region.us", "region.bg"},
			"1":  nil, // 其他 bare
		}},
	{name: "阿玲 11 桶分国细", version: 231, domain: "pt.aling.de", field: "source_sel[4]", buckets: 11,
		checks: map[string][]string{
			"7":  {"region.id"},          // 印尼独立
			"8":  {"region.th"},          // 泰国独立
			"9":  {"region.ru"},          // 苏联（ru variant 归挂）
			"10": {"region.us", "region.is"}, // 欧米
			"11":  nil,
		}},
	{name: "野马 region 字符串 value 8 桶", version: 232, domain: "www.yemapt.org", field: "region", buckets: 8,
		checks: map[string][]string{
			"CN(中国)":    {"region.cn"},
			"HK/CN(香港)": {"region.hk", "region.mo"},
			"US(美国)":    {"region.us"},
			"EU(欧洲)":    {"region.eu", "region.no"},
			"Other":      nil,
		}},
}

func bLayerDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(t.TempDir()+"/blayer.db"), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := db.Exec(`CREATE TABLE sites (id INTEGER PRIMARY KEY, domain TEXT, publish_form_config TEXT, updated_at DATETIME)`).Error; err != nil {
		t.Fatalf("create: %v", err)
	}
	// 5 站 fixture：最小表单配置（有 form_fields/value_mappings 无 region）
	for _, c := range bLayerCases {
		cfg := `{"form_fields":{"type":"type","medium":"medium_sel[4]"},"value_mappings":{"type":[{"label":"电影","value":"401","standard_keys":["category.movie"]}]}}`
		if err := db.Exec(`INSERT INTO sites (domain, publish_form_config, updated_at) VALUES (?, ?, datetime('now'))`, c.domain, cfg).Error; err != nil {
			t.Fatalf("seed %s: %v", c.domain, err)
		}
	}
	return db
}

func bLayerKeys(t *testing.T, gdb *gorm.DB, domain string) (field string, buckets map[string][]string) {
	t.Helper()
	var config string
	gdb.Raw("SELECT publish_form_config FROM sites WHERE domain = ?", domain).Scan(&config)
	var cfg struct {
		FormFields struct {
			Region string `json:"region"`
		} `json:"form_fields"`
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
	buckets = map[string][]string{}
	for _, r := range cfg.ValueMappings.Region {
		buckets[r.Value] = r.StandardKeys
	}
	return cfg.FormFields.Region, buckets
}

func hasAll(list, wants []string) bool {
	for _, w := range wants {
		found := false
		for _, k := range list {
			if k == w {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	return true
}

// 锚①：注入正确（字段名+桶数+代表性键+B/C 组不挂）。
func TestBLayerRegion_Inject(t *testing.T) {
	gdb := bLayerDB(t)
	for _, c := range bLayerCases {
		if err := runM(gdb, c.version); err != nil {
			t.Fatalf("[%s] migration %d: %v", c.name, c.version, err)
		}
		field, buckets := bLayerKeys(t, gdb, c.domain)
		if field != c.field {
			t.Errorf("[%s] form_fields.region = %q want %q", c.name, field, c.field)
		}
		if len(buckets) != c.buckets {
			t.Errorf("[%s] 桶数 = %d want %d", c.name, len(buckets), c.buckets)
		}
		for value, wants := range c.checks {
			got := buckets[value]
			if got == nil && wants != nil {
				t.Errorf("[%s] 桶 %s 无键 want %v", c.name, value, wants)
				continue
			}
			if wants != nil && !hasAll(got, wants) {
				t.Errorf("[%s] 桶 %s keys=%v 缺 %v", c.name, value, got, wants)
			}
		}
		// B/C 组不挂（美洲/中东词不入任何桶——红豆饭分国站 us 桶例外仅 region.us）
		for _, bc := range []string{"region.mx", "region.ir", "region.eg"} {
			for value, keys := range buckets {
				if hasAll(keys, []string{bc}) {
					t.Errorf("[%s] 桶 %s 含 B/C 组键 %s（应 miss 兜 Other）", c.name, value, bc)
				}
			}
		}
	}
}

// 锚②：幂等——整域注入跑两次桶数不变。
func TestBLayerRegion_Idempotent(t *testing.T) {
	gdb := bLayerDB(t)
	for _, c := range bLayerCases {
		if err := runM(gdb, c.version); err != nil {
			t.Fatalf("[%s] first: %v", c.name, err)
		}
		if err := runM(gdb, c.version); err != nil {
			t.Fatalf("[%s] second: %v", c.name, err)
		}
		_, buckets := bLayerKeys(t, gdb, c.domain)
		if len(buckets) != c.buckets {
			t.Errorf("[%s] 幂等后桶数 = %d want %d", c.name, len(buckets), c.buckets)
		}
	}
}

// 锚③：空态——value_mappings 结构缺失的站 skip 零写零报错。
func TestBLayerRegion_NoVMskip(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(t.TempDir()+"/blayer_novm.db"), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := db.Exec(`CREATE TABLE sites (id INTEGER PRIMARY KEY, domain TEXT, publish_form_config TEXT, updated_at DATETIME)`).Error; err != nil {
		t.Fatalf("create: %v", err)
	}
	cfg := `{"form_fields":{"type":"type"}}` // 无 value_mappings
	if err := db.Exec(`INSERT INTO sites (domain, publish_form_config, updated_at) VALUES ('pt.lajidui.top', ?, datetime('now'))`, cfg).Error; err != nil {
		t.Fatalf("seed: %v", err)
	}
	if err := runM(db, 220); err != nil {
		t.Fatalf("空态应 skip 零报错: %v", err)
	}
	var config string
	db.Raw("SELECT publish_form_config FROM sites WHERE domain = 'pt.lajidui.top'").Scan(&config)
	if config != cfg {
		t.Errorf("空态配置被改写（应零写）")
	}
}
