package publish

// §59.844 锚：不可说（SpringSunday）目标站开闸三件套。
//   - ssdTitleAdapt: 空格→点 / 连续点归一 / 连字符保持 / 非SSD 零影响。
//   - ssdCategoryValue: animation 路由 Movies/TV / 非 animation 穿透 / 非 SSD 穿透。
//   - ssdTagInject: 11 直映射 / cc 双键 / mandarin 守卫 / animation 双通道 / 永不投 5 项。
//   - 接线锚（mteam_title_adapt_test.go 同款源码扫描）。
import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/ranfish/pt-forward/internal/model"
	"github.com/ranfish/pt-forward/internal/titleparser"
)

// ── ssdTitleAdapt ──

func TestSsdTitleAdapt(t *testing.T) {
	e := &PublishExecutor{}
	cases := []struct {
		name       string
		targetSite string
		in         string
		want       string
	}{
		{"标准空格→点", "不可说",
			"The Movie 2024 1080p Blu-ray x264 DTS-HD MA-CMCT",
			"The.Movie.2024.1080p.Blu-ray.x264.DTS-HD.MA-CMCT"},
		{"连字符保持（Blu-ray/DTS-HD）", "不可说",
			"Movie Name 2024 Blu-ray Remux DTS-HD MA 5.1-GRP",
			"Movie.Name.2024.Blu-ray.Remux.DTS-HD.MA.5.1-GRP"},
		{"组名连接符保持", "不可说",
			"Movie 2024 1080p x264-CMCT", "Movie.2024.1080p.x264-CMCT"},
		{"无空格零变化", "不可说", "Movie.2024.1080p.x264-CMCT", "Movie.2024.1080p.x264-CMCT"},
		{"连续点归一（防御）", "不可说", "Movie  Name 2024", "Movie.Name.2024"},
		{"非SSD 零影响", "馒头", "The Movie 2024 1080p", "The Movie 2024 1080p"},
		{"非SSD 零影响 2", "幸运", "Movie 2024 Blu-ray", "Movie 2024 Blu-ray"},
		{"空标题", "不可说", "", ""},
	}
	for _, c := range cases {
		got := e.ssdTitleAdapt(c.targetSite, c.in)
		if got != c.want {
			t.Errorf("%s: got %q want %q", c.name, got, c.want)
		}
	}
}

// ── ssdCategoryValue ──

func ssdTestFormConfig() *model.PublishFormConfig {
	return &model.PublishFormConfig{
		FormFields: map[string]string{"type": "type"},
		ValueMappings: map[string][]model.FormValueMapping{
			"type": {
				{Label: "Movies(电影)", Value: "501", StandardKeys: []string{"category.movie"}},
				{Label: "TV Series(剧集)", Value: "502", StandardKeys: []string{"category.tv_series", "category.short_drama"}},
			},
		},
	}
}

func TestSsdCategoryValue(t *testing.T) {
	e := &PublishExecutor{}
	cfg := ssdTestFormConfig()

	cases := []struct {
		name    string
		site    string
		category string
		form    string
		seasonEp string
		wantVal  string // ""=期望 nil
	}{
		{"animation+TV 形态（SeasonEpisode）", "不可说", "category.animation", "", "S01", "502"},
		{"animation+TV 形态（Form=season_pack）", "不可说", "category.animation", "season_pack", "", "502"},
		{"animation+TV 形态（Form=single_episode）", "不可说", "category.animation", "single_episode", "", "502"},
		{"animation+电影形态（默认）", "不可说", "category.animation", "unknown", "", "501"},
		{"animation+电影形态（Form 空）", "不可说", "category.animation", "", "", "501"},
		{"非 animation 穿透", "不可说", "category.movie", "", "", ""},
		{"非 SSD 穿透", "馒头", "category.animation", "season_pack", "", ""},
	}
	for _, c := range cases {
		meta := &model.TorrentMetadata{Category: c.category, Form: c.form}
		tp := titleparser.TechProfile{SeasonEpisode: c.seasonEp}
		got := e.ssdCategoryValue(cfg, c.site, meta, tp)
		if c.wantVal == "" {
			if got != nil {
				t.Errorf("%s: 期望 nil，got %+v", c.name, got)
			}
			continue
		}
		if got == nil {
			t.Errorf("%s: 期望 value=%s，got nil", c.name, c.wantVal)
			continue
		}
		if got.Value != c.wantVal {
			t.Errorf("%s: got value=%s want %s", c.name, got.Value, c.wantVal)
		}
	}
}

// ── ssdTagInject ──

func TestSsdTagInject(t *testing.T) {
	tagJSON := func(tags ...string) string {
		b, _ := json.Marshal(tags)
		return string(b)
	}
	ptgenJSON := func(lang, genre []string) string {
		b, _ := json.Marshal(map[string]interface{}{"language": lang, "genre": genre})
		return string(b)
	}

	cases := []struct {
		name     string
		tags     string
		category string
		ptgen    string
		want     map[string]string
	}{
		{
			name:     "11 直映射全勾",
			tags:     tagJSON("tag.chinese_subtitle", "tag.special_effects_subs", "tag.dolby_vision", "tag.hdr10", "tag.hdr10_plus", "tag.hdr_vivid", "tag.hlg", "tag.3d", "tag.collection", "tag.original_disc"),
			category: "category.movie",
			want: map[string]string{
				"subtitlezh": "1", "subtitlesp": "1", "dovi": "1", "hdr10": "1",
				"hdr10plus": "1", "hdrvivid": "1", "hlg": "1", "3d": "1",
				"pack": "1", "untouched": "1",
			},
		},
		{
			name:     "cc 双键（tag.criterion）",
			tags:     tagJSON("tag.criterion"),
			category: "category.movie",
			want:     map[string]string{"cc": "1"},
		},
		{
			name:     "cc 双键（tag.the_criterion_collection）",
			tags:     tagJSON("tag.the_criterion_collection"),
			category: "category.movie",
			want:     map[string]string{"cc": "1"},
		},
		{
			name:     "mandarin 勾（外语片+chinese_audio，PTGen 空）",
			tags:     tagJSON("tag.chinese_audio"),
			category: "category.movie",
			ptgen:    ptgenJSON([]string{"英语"}, []string{"动作"}),
			want:     map[string]string{"mandarin": "1"},
		},
		{
			name:     "mandarin 不勾（原始语言普通话）",
			tags:     tagJSON("tag.chinese_audio"),
			category: "category.movie",
			ptgen:    ptgenJSON([]string{"普通话"}, []string{"剧情"}),
			want:     map[string]string{},
		},
		{
			name:     "mandarin 不勾（普通话+粤语——粤语片不拦）",
			tags:     tagJSON("tag.chinese_audio"),
			category: "category.movie",
			ptgen:    ptgenJSON([]string{"普通话, 粤语"}, []string{}),
			want:     map[string]string{"mandarin": "1"},
		},
		{
			name:     "animation 从 Category 推导",
			tags:     tagJSON(),
			category: "category.animation",
			want:     map[string]string{"animation": "1"},
		},
		{
			name:     "animation 从 PTGen genre 推导（Category=movie）",
			tags:     tagJSON(),
			category: "category.movie",
			ptgen:    ptgenJSON([]string{"日语"}, []string{"动画", "奇幻"}),
			want:     map[string]string{"animation": "1"},
		},
		{
			name:     "animation 双通道同时命中（幂等）",
			tags:     tagJSON(),
			category: "category.animation",
			ptgen:    ptgenJSON([]string{"日语"}, []string{"动画"}),
			want:     map[string]string{"animation": "1"},
		},
		{
			name:     "永不投五项（tags 有禁转也不投）",
			tags:     tagJSON("tag.restricted"),
			category: "category.movie",
			want:     map[string]string{},
		},
		{
			name:     "空 tags 零产出",
			tags:     "",
			category: "category.movie",
			want:     map[string]string{},
		},
	}
	for _, c := range cases {
		form := map[string]string{}
		meta := &model.TorrentMetadata{
			Tags:           c.tags,
			Category:       c.category,
			PTGenSourceJSON: c.ptgen,
		}
		ssdTagInject(form, meta, titleparser.TechProfile{})
		// 逐键比对
		for k, wantV := range c.want {
			if gotV := form[k]; gotV != wantV {
				t.Errorf("%s: form[%q]=%q want %q", c.name, k, gotV, wantV)
			}
		}
		for k, gotV := range form {
			if _, want := c.want[k]; !want {
				t.Errorf("%s: 意外产出 form[%q]=%q", c.name, k, gotV)
			}
		}
	}
}

// ── 接线锚 ──

// TestSsdTitleAdaptWired 接线锚——变换必须挂在 buildExecuteForm 读列后
// （mteamTitleAdapt 相邻·mteam_title_adapt_test.go 同款）。
func TestSsdTitleAdaptWired(t *testing.T) {
	data, err := os.ReadFile("executor_stages.go")
	if err != nil {
		t.Fatalf("read executor_stages.go: %v", err)
	}
	body := string(data)
	if !strings.Contains(body, "ssdTitleAdapt(") {
		t.Error("接线锚: executor_stages.go 缺 ssdTitleAdapt 调用（§59.844 SSD 标题特化被删/移位？）")
	}
}

// TestSsdTagInjectWired 接线锚——标签注入必须挂在站点特化注入区。
func TestSsdTagInjectWired(t *testing.T) {
	data, err := os.ReadFile("executor_stages.go")
	if err != nil {
		t.Fatalf("read executor_stages.go: %v", err)
	}
	body := string(data)
	if !strings.Contains(body, "ssdTagInject(") {
		t.Error("接线锚: executor_stages.go 缺 ssdTagInject 调用（§59.844 SSD 标签注入被删/移位？）")
	}
}

// TestSsdCategoryValueWired 接线锚——动画路由必须挂在 typeMappingOf 链尾。
func TestSsdCategoryValueWired(t *testing.T) {
	data, err := os.ReadFile("executor_mapping.go")
	if err != nil {
		t.Fatalf("read executor_mapping.go: %v", err)
	}
	body := string(data)
	if !strings.Contains(body, "ssdCategoryValue(") {
		t.Error("接线锚: executor_mapping.go 缺 ssdCategoryValue 调用（§59.844 SSD 动画路由被删/移位？）")
	}
}

// ── ssdScreenshotGate §59.845 ──

func TestSsdScreenshotGate(t *testing.T) {
	cases := []struct {
		name   string
		shots  []string
		blocked bool
		msgContains string
	}{
		{"空列表拦", []string{}, true, "至少 3 张"},
		{"仅 2 张拦", []string{
			"https://img1.pixhost.to/shot1.png",
			"https://img2.pixhost.to/shot2.png",
		}, true, "至少 3 张"},
		{"3 张 PNG pixhost.to 全过", []string{
			"https://img1.pixhost.to/shot1.png",
			"https://img2.pixhost.to/shot2.png",
			"https://img3.pixhost.to/shot3.png",
		}, false, ""},
		{"3 张 PNG pixhost.cc 过", []string{
			"https://img1.pixhost.cc/shot1.png",
			"https://img2.pixhost.cc/shot2.png",
			"https://img3.pixhost.cc/shot3.png",
		}, false, ""},
		{"JPEG 后缀拦", []string{
			"https://img1.pixhost.to/shot1.png",
			"https://img2.pixhost.to/shot2.png",
			"https://img3.pixhost.to/shot3.jpg",
		}, true, "PNG 截图"},
		{"非白名单域拦", []string{
			"https://img1.pixhost.to/shot1.png",
			"https://img2.pixhost.to/shot2.png",
			"https://example.com/shot3.png",
		}, true, "白名单"},
		{"pixho.st 不在白名单（在线页 JS 实证）", []string{
			"https://img1.pixhost.to/shot1.png",
			"https://img2.pixhost.to/shot2.png",
			"https://img3.pixho.st/shot3.png",
		}, true, "白名单"},
		{"ptpimg.me 白名单过", []string{
			"https://ptpimg.me/1.png",
			"https://ptpimg.me/2.png",
			"https://ptpimg.me/3.png",
		}, false, ""},
		{"URL 带 query 后缀剥判", []string{
			"https://img1.pixhost.to/shot1.png?x=1",
			"https://img2.pixhost.to/shot2.png#frag",
			"https://img3.pixhost.to/shot3.png",
		}, false, ""},
		{"URL 无法解析拦", []string{
			"https://img1.pixhost.to/shot1.png",
			"https://img2.pixhost.to/shot2.png",
			"://invalid",
		}, true, "无法解析"},
	}
	for _, c := range cases {
		blocked, msg := ssdScreenshotGate(c.shots)
		if blocked != c.blocked {
			t.Errorf("%s: got blocked=%v want %v (msg=%q)", c.name, blocked, c.blocked, msg)
			continue
		}
		if blocked && !strings.Contains(msg, c.msgContains) {
			t.Errorf("%s: msg %q not contains %q", c.name, msg, c.msgContains)
		}
	}
}

// TestSsdScreenshotGateWired 接线锚——截图门必须挂在不可说分支内。
func TestSsdScreenshotGateWired(t *testing.T) {
	data, err := os.ReadFile("executor_stages.go")
	if err != nil {
		t.Fatalf("read executor_stages.go: %v", err)
	}
	body := string(data)
	if !strings.Contains(body, "ssdScreenshotGate(") {
		t.Error("接线锚: executor_stages.go 缺 ssdScreenshotGate 调用（§59.845 SSD 截图门被删/移位？）")
	}
}
