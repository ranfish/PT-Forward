package publish

// §59.824 回归锚：regionMappingOf 端到端×17 站桶（发布链消费层——
// migration 层锚验证 JSON 注入正确，本锚验证「LookupDictKey 命中→桶
// 值返回→miss 兜底 fallbackByOtherLabel label 匹配」的完整消费语义。
// 桶 fixture 精简自 29 DB migration217~232 终态（代表桶——分国站用
// 分国语义用例）。
import (
	"fmt"
	"testing"

	"github.com/ranfish/pt-forward/internal/model"
)

// bucketJSON 精简桶 fixture 生成（欧美桶 43 键全量——复用 db 包同构
// 键集无法跨包，此处内嵌等价集）。
func e2eEuroKeys() []string {
	return []string{
		"region.us", "region.gb", "region.ca", "region.au", "region.fr",
		"region.de", "region.it", "region.es", "region.nz", "region.se",
		"region.nl", "region.eu", "region.ru",
		"region.be", "region.ie", "region.ch", "region.hu", "region.no",
		"region.lu", "region.at", "region.cz", "region.tr", "region.pl",
		"region.mt", "region.fi", "region.bg", "region.is", "region.gr",
		"region.pt", "region.ro", "region.hr", "region.rs", "region.lt",
		"region.mc", "region.li", "region.mk", "region.lv", "region.cy",
		"region.sk", "region.ee", "region.ua", "region.si",
	}
}

func e2eCfg(buckets []model.FormValueMapping) *model.PublishFormConfig {
	return &model.PublishFormConfig{
		FormFields:     map[string]string{"region": "x"},
		ValueMappings: map[string][]model.FormValueMapping{model.FieldDomainRegion: buckets},
	}
}

func e2eBuckets(specs [][2]interface{}) []model.FormValueMapping {
	// specs: {value, keys 或 nil(bare)}——label 全带「其他/其它」字样
	// （fallbackByOtherLabel label 匹配依赖——锚住此形态）
	out := make([]model.FormValueMapping, 0, len(specs))
	for _, s := range specs {
		m := model.FormValueMapping{Value: s[0].(string), Label: "其他兜底"}
		if ks, ok := s[1].([]string); ok && len(ks) > 0 {
			m.StandardKeys = ks
			m.Label = fmt.Sprintf("桶%s", s[0])
		}
		out = append(out, m)
	}
	return out
}

func TestRegionMappingOf_E2E(t *testing.T) {
	euro := e2eEuroKeys()
	hkTW := []string{"region.hk", "region.tw", "region.mo"}
	sea := []string{"region.th", "region.vn", "region.ph", "region.my", "region.sg", "region.id", "region.mm", "region.kh"}

	type tc struct{ region, want string }
	cases := []struct {
		name    string
		buckets []model.FormValueMapping
		tests   []tc
	}{
		// 熊猫（粗桶 8：欧美 43+SEA 8）
		{"熊猫", e2eBuckets([][2]interface{}{
			{"7", []string{"region.cn"}}, {"1", euro}, {"2", hkTW},
			{"3", []string{"region.jp"}}, {"4", []string{"region.kr"}},
			{"9", []string{"region.in"}}, {"8", sea}, {"6", nil},
		}), []tc{
			{"中国大陆", "7"}, {"挪威", "1"}, {"苏联", "1"}, {"中国香港 / 美国", "2"},
			{"缅甸", "8"}, {"墨西哥", "6"}, {"伊朗", "6"},
			{"英国 / 法国 / 美国", "1"}, {"澳大利亚", "1"},
			// §59.827 首国优先严格化（脚本 expectOf 同源）：首个 dict 命中词
			// 无本站桶键→该词即 Other，不继续后搜；未知词仍跳过
			{"墨西哥 / 美国", "6"}, {"未知国 / 美国", "1"},
		}},
		// 麒麟（分国 18：EU=欧洲组+分国独立桶）
		{"麒麟", e2eBuckets([][2]interface{}{
			{"15", []string{"region.cn"}}, {"16", []string{"region.hk", "region.mo"}},
			{"17", []string{"region.tw"}}, {"18", []string{"region.us"}},
			{"19", []string{"region.jp"}}, {"20", []string{"region.kr"}},
			{"30", []string{"region.ru"}}, {"33", []string{"region.se"}},
			{"34", []string{"region.dk"}}, {"35", []string{"region.th"}},
			{"28", append([]string{"region.eu", "region.nz"}, euro[13:]...)}, // EU 桶=欧洲组（无 us/gb 等独立桶国）
			{"14", nil},
		}), []tc{
			{"中国", "15"}, {"美国", "18"}, {"俄罗斯", "30"}, {"瑞典", "33"},
			{"挪威", "28"}, // A 组词→EU 泛桶
			{"加拿大", "14"}, {"澳大利亚", "14"}, {"意大利", "14"}, // 分国精确：无桶国→Other
			{"加拿大 / 美国", "14"}, {"美国 / 加拿大", "18"}, // §59.827 首国优先严格化
		}},
		// 红豆饭（分国 12：US=us/UK=gb/EU=欧洲组）
		{"红豆饭", e2eBuckets([][2]interface{}{
			{"1", []string{"region.cn"}}, {"2", []string{"region.us"}},
			{"3", []string{"region.gb"}}, {"4", []string{"region.hk", "region.mo"}},
			{"5", []string{"region.tw"}}, {"6", []string{"region.jp"}},
			{"8", append([]string{"region.eu", "region.se", "region.nz", "region.nl"}, euro[13:]...)},
			{"9", nil}, {"11", []string{"region.sg"}}, {"12", []string{"region.my"}},
		}), []tc{
			{"美国", "2"}, {"英国", "3"}, {"荷兰", "8"}, {"新西兰", "8"}, // 233 补键后命中 EU
			{"俄罗斯", "9"}, // 分国：俄无桶→Other
			{"新加坡", "11"}, {"香港", "4"}, {"法国", "9"},            // 法无桶→Other
			{"法国 / 美国", "9"},                                   // §59.827 首国优先严格化（首个已知词无桶→Other）
		}},
		// 猫（team_semantics 8 桶粗桶型——苏联=ru variant 命中欧美）
		{"猫", e2eBuckets([][2]interface{}{
			{"1", []string{"region.cn"}}, {"4", euro}, {"2", []string{"region.hk", "region.mo"}},
			{"3", []string{"region.tw"}}, {"5", []string{"region.kr"}},
			{"6", []string{"region.jp"}}, {"8", nil},
		}), []tc{
			{"苏联", "4"}, {"比利时", "4"}, {"柬埔寨", "8"}, // D 组词→其它兜底（B/C/D 不挂键站）
			{"埃及", "8"},
		}},
	}

	e := &PublishExecutor{}
	for _, c := range cases {
		cfg := e2eCfg(c.buckets)
		for _, test := range c.tests {
			meta := &model.TorrentMetadata{PTGenSourceJSON: fmt.Sprintf(`{"region":[%q]}`, test.region)}
			m := e.regionMappingOf(cfg, "test", meta)
			if m == nil {
				t.Errorf("[%s] %q: nil（兜底链断裂——label 不含 其他/其它？）", c.name, test.region)
				continue
			}
			if m.Value != test.want {
				t.Errorf("[%s] %q: got %s want %s", c.name, test.region, m.Value, test.want)
			}
		}
	}
}
