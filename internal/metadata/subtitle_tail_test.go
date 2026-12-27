package metadata

// §59.819 锚：副标题过滤后缀锚单关键词「作品」。
// 12 台 163,180 条全量摸底：唯一需剥 QHstudIo小组录制作品（91x）。

import (
	"testing"
)

func subtitleTestFilter() *SubtitleFilter {
	return NewSubtitleFilter(nil, nil) // nil repo → 内置词层正常
}

// 锚①：QHstudIo小组录制作品 → 剥（12 台唯一真实命中形态）
func TestSubtitleTail_QHstudIo(t *testing.T) {
	f := subtitleTestFilter()
	got := f.Filter("中国广电重温经典频道 国庆十点钟 QHstudIo小组录制作品", nil)
	if got == "中国广电重温经典频道 国庆十点钟 QHstudIo小组录制作品" {
		t.Errorf("QHstudIo小组录制作品 should be stripped, got %q", got)
	}
	if contains(got, "QHstudIo") {
		t.Errorf("group name should be stripped, got %q", got)
	}
}

// 锚②：WCL原盘压制 → 保（压制 ≠ 作品）
func TestSubtitleTail_WCLKept(t *testing.T) {
	f := subtitleTestFilter()
	input := "【本命年】简繁英字幕 *WCL原盘压制"
	got := f.Filter(input, nil)
	if got != input {
		t.Errorf("WCL原盘压制 should be preserved, got %q", got)
	}
}

// 锚③：OpenCD 族 → 保（出品/组 ≠ 作品）
func TestSubtitleTail_OpenCDKept(t *testing.T) {
	f := subtitleTestFilter()
	for _, input := range []string{
		"精选 OpenCD原抓组出品",
		"音乐 OpenCD官组",
		"音乐 OpenCD原抓组",
	} {
		got := f.Filter(input, nil)
		if got != input {
			t.Errorf("OpenCD pattern should be preserved: %q → %q", input, got)
		}
	}
}

// 锚④：XX作品 简单形态 → 剥
func TestSubtitleTail_SimpleWorks(t *testing.T) {
	f := subtitleTestFilter()
	got := f.Filter("某电影 FRDS作品", nil)
	if contains(got, "FRDS作品") {
		t.Errorf("FRDS作品 should be stripped, got %q", got)
	}
}

// 锚⑤：内容尾部不误伤（版本/合集/铁盒/音频等 74 种）
func TestSubtitleTail_ContentTailsKept(t *testing.T) {
	f := subtitleTestFilter()
	for _, input := range []string{
		"第四季 10bit HEVC 版本",
		"Audio Fidelity SACD合集",
		"狂暴巨兽 自购美版bb铁盒",
		"简繁英字幕 FLAC音频",
		"RCA living stereo SACD ISO 54张sacd大合集",
	} {
		got := f.Filter(input, nil)
		if got != input {
			t.Errorf("content tail should be preserved: %q → %q", input, got)
		}
	}
}

// 锚⑥：守卫——剥完不空
func TestSubtitleTail_GuardNotEmpty(t *testing.T) {
	f := subtitleTestFilter()
	got := f.Filter("QHstudIo作品", nil)
	if got == "" {
		t.Error("guard failed: stripping made subtitle empty")
	}
}

func contains(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}
