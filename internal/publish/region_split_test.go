package publish

// §59.823 锚：PTGen region 复合串拆词（首国优先）+ 12 环境摸底词条
// 消费闭环（ptgenRegionGenreWords → LookupDictKey 首词精确命中）。
import (
	"testing"

	"github.com/ranfish/pt-forward/internal/model"
	"github.com/ranfish/pt-forward/internal/titleparser"
)

// TestSplitRegionComposite 拆词表驱动：保序首国/单词不变/空格清理/
// 多元素数组/空态。
func TestSplitRegionComposite(t *testing.T) {
	cases := []struct {
		name  string
		in    []string
		want  []string
	}{
		{"单词数组不变", []string{"美国"}, []string{"美国"}},
		{"复合串拆保序（首国优先）", []string{"英国 / 法国 / 美国"}, []string{"英国", "法国", "美国"}},
		{"多元素混合", []string{"中国大陆", "中国香港 / 美国"}, []string{"中国大陆", "中国香港", "美国"}},
		{"空格清理", []string{" 挪威 /冰岛"}, []string{"挪威", "冰岛"}},
		{"空元素跳过", []string{"日本//韩国"}, []string{"日本", "韩国"}},
		{"空数组 nil", nil, nil},
		{"空串数组 nil", []string{""}, nil},
	}
	for _, c := range cases {
		got := splitRegionComposite(c.in)
		if len(got) != len(c.want) {
			t.Errorf("%s: got %v want %v", c.name, got, c.want)
			continue
		}
		for i := range got {
			if got[i] != c.want[i] {
				t.Errorf("%s: got %v want %v", c.name, got, c.want)
				break
			}
		}
	}
}

// TestPtgenRegionWords_SplitAndLookup 闭环锚：复合串拆词后首词 dict
// 精确命中（首国语义——探针实证的错序修复）。
func TestPtgenRegionWords_SplitAndLookup(t *testing.T) {
	meta := &model.TorrentMetadata{
		PTGenSourceJSON: `{"region":["英国 / 法国 / 美国"],"genre":["剧情 / 喜剧"]}`,
	}
	words := ptgenRegionGenreWords(meta, model.FieldDomainRegion)
	if len(words) != 3 || words[0] != "英国" {
		t.Fatalf("region 拆词: got %v want [英国 法国 美国]", words)
	}
	// 首词精确命中（修复前整串 contains 级判 region.us——错序）
	if k := titleparser.LookupDictKey("region", words[0]); k != "region.gb" {
		t.Errorf("首词 canonical: got %q want region.gb", k)
	}
	// genre 不拆（干净枚举——字段形态学差异实证）
	genres := ptgenRegionGenreWords(meta, model.FieldDomainStyle)
	if len(genres) != 1 || genres[0] != "剧情 / 喜剧" {
		t.Errorf("genre 不应拆: got %v", genres)
	}
}

// TestRegionDictSurveyCoverage §59.823 摸底缺口词收录闭环：12 环境
// 实测产出的代表性原子词全部 canonical 化成功（收词=归一能力——
// B/C 组不挂熊猫桶键但词条在，细桶站可用）。
func TestRegionDictSurveyCoverage(t *testing.T) {
	// (词, 期望键) —— A 欧洲系/历史形态 variant/B 中东/C 美洲/D 东南亚/E 双语
	covered := []struct{ word, want string }{
		{"比利时", "region.be"}, {"挪威", "region.no"}, {"瑞士", "region.ch"},
		{"西德", "region.de"}, {"苏联", "region.ru"}, {"南斯拉夫", "region.rs"},
		{"捷克斯洛伐克", "region.cz"}, {"土耳其", "region.tr"}, {"冰岛", "region.is"},
		{"伊朗", "region.ir"}, {"阿联酋", "region.ae"}, {"埃及", "region.eg"},
		{"墨西哥", "region.mx"}, {"墨西哥 Mexico", "region.mx"}, {"阿根廷", "region.ar"},
		{"缅甸", "region.mm"}, {"柬埔寨", "region.kh"}, {"南非", "region.za"},
		{"哈萨克斯坦", "region.kz"}, {"以色列", "region.il"}, {"乌克兰", "region.ua"},
	}
	for _, c := range covered {
		if k := titleparser.LookupDictKey("region", c.word); k != c.want {
			t.Errorf("摸底词 %q: got %q want %q", c.word, k, c.want)
		}
	}
}
