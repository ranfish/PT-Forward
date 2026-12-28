package publish

import (
	"testing"

	"github.com/ranfish/pt-forward/internal/model"
)

// §59.826 锚：馒头 countries 国家级地区注入。
// 覆盖：单国 / 复合串拆词多国≤3 / 去重 / miss 不杜撰 / 未配置域零影响。
func TestMteamCountriesInject(t *testing.T) {
	cfg := &model.PublishFormConfig{
		ValueMappings: map[string][]model.FormValueMapping{
			model.FieldDomainCountries: {
				{Label: "中国", Value: "8", StandardKeys: []string{"region.cn"}},
				{Label: "香港, 中國", Value: "109", StandardKeys: []string{"region.hk"}},
				{Label: "台灣, 中國", Value: "108", StandardKeys: []string{"region.tw"}},
				{Label: "United States of America", Value: "2", StandardKeys: []string{"region.us"}},
				{Label: "Japan", Value: "17", StandardKeys: []string{"region.jp"}},
				{Label: "South Korea", Value: "30", StandardKeys: []string{"region.kr"}},
			},
		},
	}
	cases := []struct {
		name string
		meta *model.TorrentMetadata
		want string
	}{
		{
			name: "单国：中国大陆→8",
			meta: &model.TorrentMetadata{PTGenSourceJSON: `{"region":["中国大陆"]}`},
			want: "8",
		},
		{
			name: "复合串拆词保序：中国大陆 / 中国香港→8,109",
			meta: &model.TorrentMetadata{PTGenSourceJSON: `{"region":["中国大陆 / 中国香港"]}`},
			want: "8,109",
		},
		{
			name: "去重：美国/美国→2",
			meta: &model.TorrentMetadata{PTGenSourceJSON: `{"region":["美国","美国"]}`},
			want: "2",
		},
		{
			name: "≤3 截断：美国/日本/韩国/中国香港→2,17,30",
			meta: &model.TorrentMetadata{PTGenSourceJSON: `{"region":["美国","日本","韩国","中国香港"]}`},
			want: "2,17,30",
		},
		{
			name: "未命中键跳过：欧洲/日本→17",
			meta: &model.TorrentMetadata{PTGenSourceJSON: `{"region":["欧洲","日本"]}`},
			want: "17",
		},
		{
			name: "全 miss 不投（不杜撰）",
			meta: &model.TorrentMetadata{PTGenSourceJSON: `{"region":["欧洲"]}`},
			want: "",
		},
		{
			name: "无 PTGen 不投",
			meta: &model.TorrentMetadata{},
			want: "",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			form := map[string]string{}
			mteamCountriesInject(form, cfg, c.meta)
			got := form["countries"]
			if got != c.want {
				t.Errorf("countries = %q, want %q", got, c.want)
			}
		})
	}

	// 未配置 countries 域：零影响
	form := map[string]string{}
	mteamCountriesInject(form, &model.PublishFormConfig{}, &model.TorrentMetadata{
		PTGenSourceJSON: `{"region":["中国大陆"]}`,
	})
	if _, ok := form["countries"]; ok {
		t.Errorf("未配置 countries 域不应写入: %v", form)
	}

	// nil 安全
	mteamCountriesInject(nil, cfg, &model.TorrentMetadata{PTGenSourceJSON: `{"region":["中国大陆"]}`})
	mteamCountriesInject(map[string]string{}, nil, &model.TorrentMetadata{PTGenSourceJSON: `{"region":["中国大陆"]}`})
	mteamCountriesInject(map[string]string{}, cfg, nil)
}
