package publish

import (
	"testing"

	"github.com/ranfish/pt-forward/internal/model"
	"github.com/ranfish/pt-forward/internal/titleparser"

	"go.uber.org/zap"
)

// §59.664 锚：三站规则——①来源域推导（家园案）②优堡高分国剧门
// ③agsv 摘键后 WEBRip→Encode 路径。

// ① sourceStdKeyOf：来源=原始载体（非处理形态）。
func TestSourceStdKeyOf_Origin_V_Home(t *testing.T) {
	cases := []struct {
		name string
		tp   titleparser.TechProfile
		want string
	}{
		{"UHD 压制 spec 空+源盘（243 案形态）", titleparser.TechProfile{Specification: "", SourceType: "UHD BluRay"}, "medium.uhd_bluray"},
		{"UHD remux→源盘", titleparser.TechProfile{Specification: "Remux", SourceType: "UHD BluRay"}, "medium.uhd_bluray"},
		{"BD 压制 spec 空", titleparser.TechProfile{Specification: "", SourceType: "BluRay"}, "medium.bluray"},
		{"web-dl", titleparser.TechProfile{Specification: "WEB-DL", SourceType: "WEB"}, "medium.webdl"},
		{"webrip 重编码→来源仍 WEB", titleparser.TechProfile{Specification: "WEBRip", SourceType: "WEB"}, "medium.webdl"},
		{"hdtv", titleparser.TechProfile{Specification: "HDTV", SourceType: "HDTV"}, "medium.hdtv"},
		{"dvdrip", titleparser.TechProfile{Specification: "DVDRip", SourceType: "DVD"}, "medium.dvd"},
		{"无源盘→piggo 兜底", titleparser.TechProfile{Specification: "Remux", SourceType: ""}, "medium.remux"},
	}
	for _, c := range cases {
		if got := sourceStdKeyOf(c.tp); got != c.want {
			t.Errorf("①%s: want %q got %q", c.name, c.want, got)
		}
	}
}

// ② sourceMappingOf：家园形值集——UHD 压制命中 9·web 命中 7。
func TestSourceMappingOf_HomeShape_V_Home(t *testing.T) {
	e := &PublishExecutor{logger: zap.NewNop()}
	cfg := &model.PublishFormConfig{
		FormFields: map[string]string{"source": "source_sel"},
		ValueMappings: map[string][]model.FormValueMapping{
			"source": {
				{Label: "UHD Blu-ray", Value: "9", StandardKeys: []string{"medium.uhd_bluray"}},
				{Label: "Blu-ray", Value: "1", StandardKeys: []string{"medium.bluray"}},
				{Label: "HDTV", Value: "4", StandardKeys: []string{"medium.hdtv"}},
				{Label: "WEB-DL", Value: "7", StandardKeys: []string{"medium.webdl", "medium.webrip"}},
			},
		},
	}
	m := e.sourceMappingOf(cfg, titleparser.TechProfile{Specification: "", SourceType: "UHD BluRay"})
	if m == nil || m.Value != "9" {
		t.Errorf("②UHD 压制来源应 9（UHD Blu-ray），实 %v", m)
	}
	m2 := e.sourceMappingOf(cfg, titleparser.TechProfile{Specification: "WEB-DL", SourceType: "WEB"})
	if m2 == nil || m2.Value != "7" {
		t.Errorf("②web 来源应 7，实 %v", m2)
	}
}

// ③ 优堡高分国剧门：推断 high_rating + 手动 override 双路均不落 21。
func TestHighRatingTagBlockedForUbits_V_Ubits(t *testing.T) {
	e := &PublishExecutor{logger: zap.NewNop()}
	cfg := &model.PublishFormConfig{
		FormFields: map[string]string{"tags": "tags[4][]"},
		ValueMappings: map[string][]model.FormValueMapping{
			"tags": {
				{Label: "高分国剧", Value: "21", StandardKeys: []string{"tag.high_rating"}},
				{Label: "国语", Value: "5", StandardKeys: []string{"tag.chinese_audio"}},
			},
		},
	}
	meta := &model.TorrentMetadata{
		Title: "X 国产剧 S01",
		Tags:  `["high_rating","chinese_audio"]`, // 推断链产出 high_rating
	}
	tags, tagArr, _ := e.AssembleTagArrayForSite(meta, cfg, "优堡", "", []string{"high_rating"})
	for _, kv := range tagArr {
		if kv.Value == "21" {
			t.Errorf("③高分国剧(21)不得投递（auto+override 双路），tagArr=%v", tagArr)
		}
	}
	for _, tg := range tags {
		if tg == "21" {
			t.Error("③tags 输出不得含 21")
		}
	}
	found := false
	for _, kv := range tagArr {
		if kv.Value == "5" {
			found = true
		}
	}
	if !found {
		t.Errorf("③国语(5)应正常投递（门只拦高分国剧），tagArr=%v", tagArr)
	}
}

// ④ agsv 摘键后路径：WEBRip spec→Encode（§59.549 源保真 miss 回退）。
func TestAgsvWebripToEncode_V_Agsv(t *testing.T) {
	e := &PublishExecutor{logger: zap.NewNop()}
	// migration202 后的 agsv 形态：WEB-DL(10) 仅 medium.webdl 键
	cfg := &model.PublishFormConfig{
		FormFields: map[string]string{"medium": "medium_sel[4]"},
		ValueMappings: map[string][]model.FormValueMapping{
			"medium": {
				{Label: "Encode", Value: "7", StandardKeys: []string{"medium.encode"}},
				{Label: "WEB-DL", Value: "10", StandardKeys: []string{"medium.webdl"}},
			},
		},
	}
	meta := &model.TorrentMetadata{
		Title:         "Shameless UK 1080p WEBrip x265 10bit",
		Specification: "WEBRip",
		SourceType:    "WEB",
		VideoCodec:    "x265",
	}
	tp := titleparser.TechProfile{Specification: "WEBRip", SourceType: "WEB", VideoCodec: "x265", RawTitle: meta.Title}
	m := e.mediumMappingOf(cfg, "末日", meta, tp)
	if m == nil || m.Value != "7" {
		t.Errorf("④WEBRip 摘键后应 Encode(7)，实 %v（原 webrip 键误投 WEB-DL）", m)
	}
	// 对照：WEB-DL spec 无 MI 压制铁证仍 WEB-DL（未误伤原生）
	meta.Specification = "WEB-DL"
	tp2 := titleparser.TechProfile{Specification: "WEB-DL", SourceType: "WEB", VideoCodec: "x265", RawTitle: meta.Title}
	m2 := e.mediumMappingOf(cfg, "末日", meta, tp2)
	if m2 == nil || m2.Value != "10" {
		t.Errorf("④WEB-DL 原生应仍 WEB-DL(10)，实 %v", m2)
	}
}
