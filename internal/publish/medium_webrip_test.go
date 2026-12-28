package publish

import (
	"testing"

	"github.com/ranfish/pt-forward/internal/model"
	"github.com/ranfish/pt-forward/internal/titleparser"
)

// §59.549 锚: WEB 源压制媒介源保真——站方有 WEBRip/TVRip 独立槽（劳改所
// WEBRiP(7)=[webrip]/TVRip(2)=[tvrip] 精确分立式）时优先精确键；无该槽的
// 站回退 §59.166 通用 Encode 翻译（零行为变化）。
//
// 起案：Quacks S01 AMZN WEBRip 发布劳改所——站方标题检测 WEBRiP·媒介槽
// 投了 BDRip（TYPE_MISMATCH）：翻译层 webrip→medium.encode（§59.166 通用
// 翻译·语境=站方无 WEBRip 槽）+ 劳改所 encode 键绑 BDRip(5)。
func TestMediumMappingWebRipSourceFidelity(t *testing.T) {
	e := &PublishExecutor{}
	tp := titleparser.TechProfile{Specification: "WEBRip", RawTitle: "Quacks S01 2017 1080p AMZN WEBRip HEVC"}

	// ① 劳改所式值集（有 WEBRiP 独立槽）→ 命中 webrip 键（value=7）
	// 值集 StandardKeys=全键形态（medium.xxx·243 劳改所实态——锚首跑
	// 抓出裸键误解：lookupByStdKey 是 k==stdKey 精确等值）
	ptlgs := &model.PublishFormConfig{ValueMappings: map[string][]model.FormValueMapping{
		model.FieldDomainMedium: {
			{Label: "BDRip", Value: "5", StandardKeys: []string{"medium.bdrip", "medium.encode"}},
			{Label: "WEBRiP", Value: "7", StandardKeys: []string{"medium.webrip"}},
			{Label: "TVRip", Value: "2", StandardKeys: []string{"medium.tvrip"}},
		},
	}}
	m := e.mediumMappingOf(ptlgs, "劳改所", nil, tp)
	if m == nil || m.Value != "7" {
		t.Fatalf("① 劳改所式应命中 WEBRiP(7)·got %v", m)
	}

	// ② 无 WEBRip 槽的站（普通 Encode 项）→ 回退 §59.166 encode 翻译
	plain := &model.PublishFormConfig{ValueMappings: map[string][]model.FormValueMapping{
		model.FieldDomainMedium: {
			{Label: "Encode", Value: "3", StandardKeys: []string{"medium.encode"}},
		},
	}}
	m = e.mediumMappingOf(plain, "普通站", nil, tp)
	if m == nil || m.Value != "3" {
		t.Fatalf("② 无槽站应回退 Encode(3)·got %v", m)
	}

	// ③ TVRip 同理：有槽命中·无槽回退 Encode
	tpTV := titleparser.TechProfile{Specification: "TVRip", RawTitle: "Show S01 HDTV TVRip x264"}
	m = e.mediumMappingOf(ptlgs, "劳改所", nil, tpTV)
	if m == nil || m.Value != "2" {
		t.Fatalf("③ TVRip 有槽应命中 TVRip(2)·got %v", m)
	}
	m = e.mediumMappingOf(plain, "普通站", nil, tpTV)
	if m == nil || m.Value != "3" {
		t.Fatalf("③ TVRip 无槽应回退 Encode(3)·got %v", m)
	}

	// ④ BDRip 素材（BD 源压制）在劳改所式值集仍 BDRip——源保真不误伤
	tpBD := titleparser.TechProfile{Specification: "BDRip", RawTitle: "Film 2016 1080p BDRip x264"}
	m = e.mediumMappingOf(ptlgs, "劳改所", nil, tpBD)
	if m == nil || m.Value != "5" {
		t.Fatalf("④ BDRip 素材应保持 BDRip(5)·got %v", m)
	}

	// ⑤ 血统隐式通道：spec=encode+SourceType=WEB（标题无 webrip 词但血统
	// WEB——AMZN x265 式标注）→ 源保真 WEBRiP；无槽站回退 Encode
	tpImplicit := titleparser.TechProfile{Specification: "encode", SourceType: "WEB",
		RawTitle: "Show S01 2019 1080p AMZN x264-GRP"}
	m = e.mediumMappingOf(ptlgs, "劳改所", nil, tpImplicit)
	if m == nil || m.Value != "7" {
		t.Fatalf("⑤ 血统隐式 WEB+encode 应源保真 WEBRiP(7)·got %v", m)
	}
	m = e.mediumMappingOf(plain, "普通站", nil, tpImplicit)
	if m == nil || m.Value != "3" {
		t.Fatalf("⑤ 血统隐式无槽站应回退 Encode(3)·got %v", m)
	}

	// ⑥ BD 血统 encode 不改写——「蓝光压制要求 BDRip」适配期定案保持
	tpBDBlood := titleparser.TechProfile{Specification: "", SourceType: "Blu-ray",
		RawTitle: "Movie 2020 1080p Blu-ray x265", VideoCodec: "x265"}
	m = e.mediumMappingOf(ptlgs, "劳改所", nil, tpBDBlood)
	if m == nil || m.Value != "5" {
		t.Fatalf("⑥ BD 血统 encode 应保持 BDRip(5)〔适配期定案〕·got %v", m)
	}

	// ⑦ §59.828 青蛙式值集（WEB-DL 槽摘掉 medium.webrip 键后）：源 WEBRip
	// 无独立槽 → 回退 medium.encode 命中 Encode(10)，不得投 WEB-DL(7)。
	frogAfter := &model.PublishFormConfig{ValueMappings: map[string][]model.FormValueMapping{
		model.FieldDomainMedium: {
			{Label: "Encode", Value: "10", StandardKeys: []string{"medium.encode"}},
			{Label: "WEB-DL", Value: "7", StandardKeys: []string{"medium.webdl"}},
		},
	}}
	frogTP := titleparser.TechProfile{Specification: "WEBRip", RawTitle: "The Godfather Part III 1990 1080p NF WEBRip x264 DDP 5.1-PTerWEB"}
	m = e.mediumMappingOf(frogAfter, "青蛙", nil, frogTP)
	if m == nil || m.Value != "10" {
		t.Fatalf("⑦ 青蛙摘 key 后 WEBRip 应投 Encode(10)·got %v", m)
	}

	// ⑧ §59.829 猫式值集（source_sel：WEB-DL(5) 摘 webrip 键 / Encode(6)）
	catAfter := &model.PublishFormConfig{ValueMappings: map[string][]model.FormValueMapping{
		model.FieldDomainMedium: {
			{Label: "WEB-DL", Value: "5", StandardKeys: []string{"medium.webdl"}},
			{Label: "Encode", Value: "6", StandardKeys: []string{"medium.encode"}},
		},
	}}
	m = e.mediumMappingOf(catAfter, "猫", nil, frogTP)
	if m == nil || m.Value != "6" {
		t.Fatalf("⑧ 猫摘 key 后 WEBRip 应投 Encode(6)·got %v", m)
	}

	// ⑨ §59.829 麒麟式值集（medium_sel[4]：Encode(29) / WEB-DL(31) 摘 webrip 键）
	hdkylAfter := &model.PublishFormConfig{ValueMappings: map[string][]model.FormValueMapping{
		model.FieldDomainMedium: {
			{Label: "Encode", Value: "29", StandardKeys: []string{"medium.encode"}},
			{Label: "WEB-DL", Value: "31", StandardKeys: []string{"medium.webdl"}},
		},
	}}
	m = e.mediumMappingOf(hdkylAfter, "麒麟", nil, frogTP)
	if m == nil || m.Value != "29" {
		t.Fatalf("⑨ 麒麟摘 key 后 WEBRip 应投 Encode(29)·got %v", m)
	}

	// ⑩ §59.831 红豆饭式值集（WEB-DL(5) 摘 webrip 键 / 无通用 Encode 项，
	// 压制按分辨率四分）：摘键后 WEBRip 回退 medium.encode →
	// resolutionEncodeOption 按分辨率投 20/24/25/26。
	hdfansAfter := &model.PublishFormConfig{ValueMappings: map[string][]model.FormValueMapping{
		model.FieldDomainMedium: {
			{Label: "UHD压制", Value: "20"},
			{Label: "1080P/i压制", Value: "24"},
			{Label: "720P压制", Value: "25"},
			{Label: "MiniSD", Value: "26"},
			{Label: "WEB-DL", Value: "5", StandardKeys: []string{"medium.webdl"}},
		},
	}}
	for _, tc := range []struct {
		resolution string
		want       string
	}{
		{"1080p", "24"}, {"1080i", "24"}, {"2160p", "20"}, {"720p", "25"}, {"480p", "26"},
	} {
		tp := titleparser.TechProfile{Specification: "WEBRip", Resolution: tc.resolution,
			RawTitle: "Film 2025 " + tc.resolution + " WEBRip x265"}
		m = e.mediumMappingOf(hdfansAfter, "红豆饭", nil, tp)
		if m == nil || m.Value != tc.want {
			t.Fatalf("⑩ 红豆饭摘 key 后 WEBRip(%s) 应投压制(%s)·got %v", tc.resolution, tc.want, m)
		}
	}
	// WEB-DL spec 仍应投 WEB-DL(5)（摘键不误伤真 WEB-DL）
	tpWebDL := titleparser.TechProfile{Specification: "WEB-DL", Resolution: "1080p",
		RawTitle: "Film 2025 1080p WEB-DL x265"}
	m = e.mediumMappingOf(hdfansAfter, "红豆饭", nil, tpWebDL)
	if m == nil || m.Value != "5" {
		t.Fatalf("⑩ 红豆饭 WEB-DL spec 应仍投 WEB-DL(5)·got %v", m)
	}
}
