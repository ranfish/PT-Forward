package publish

import (
	"os"
	"strings"
	"testing"

	"github.com/ranfish/pt-forward/internal/model"
	"github.com/ranfish/pt-forward/internal/titleparser"
)

// §59.69: 高码/高帧推导（用户五判据定案）
// 高码: ①文案 标题+副标题(高码率|高码|高比特率) ②MI ≥4K && Overall ≥15Mb/s ③MI <4K && Overall ≥9Mb/s
// 高帧: ④文案 标题+副标题(高帧率|高帧|60FPS|120FPS) ⑤MI Frame rate ≥60（59.940 不算，NTSC 不算）
func TestInferHighBitrate(t *testing.T) {
	mi4k := "General\nComplete name : a.mkv\nOverall bit rate : 15.2 Mb/s\nVideo\nWidth : 3 840 pixels\nFrame rate : 23.976 FPS\n"
	mi4kLow := "General\nOverall bit rate : 14.9 Mb/s\nVideo\nWidth : 3 840 pixels\n"
	mi1080 := "General\nOverall bit rate : 9.1 Mb/s\nVideo\nWidth : 1 920 pixels\nFrame rate : 23.976 FPS\n"
	mi1080Low := "General\nOverall bit rate : 8.9 Mb/s\nVideo\nWidth : 1 920 pixels\n"
	musicMI := "General\nOverall bit rate : 987 kb/s\nAudio\nFormat : FLAC\n"
	miNoWidth := "General\nOverall bit rate : 40 Mb/s\nVideo\nFormat : HEVC\n"

	cases := []struct {
		name  string
		in    TagInput
		hasHB bool // high_bitrate
		hasHF bool // high_frame_rate
	}{
		{"文案高码率", TagInput{Title: "电影.2024.2160p 高码率"}, true, false},
		{"文案高码", TagInput{Title: "电影.2024 高码"}, true, false},
		{"文案高比特率", TagInput{Subtitle: "高比特率版本"}, true, false},
		{"MI 4K 15.2Mb/s", TagInput{Title: "M.2024", MediaInfo: mi4k}, true, false},
		{"MI 4K 14.9Mb/s 不达标", TagInput{Title: "M.2024", MediaInfo: mi4kLow}, false, false},
		{"MI 1080p 9.1Mb/s", TagInput{Title: "M.2024", MediaInfo: mi1080}, true, false},
		{"MI 1080p 8.9Mb/s 不达标", TagInput{Title: "M.2024", MediaInfo: mi1080Low}, false, false},
		{"音乐 MI 不推导", TagInput{Title: "Album", MediaInfo: musicMI}, false, false},
		{"MI 无宽度不数值判定", TagInput{Title: "M.2024", MediaInfo: miNoWidth}, false, false},
		{"8K 宽 7680 ≥4K 阈值15", TagInput{Title: "M", MediaInfo: "General\nOverall bit rate : 20 Mb/s\nVideo\nWidth : 7 680 pixels\n"}, true, false},
		{"文案60FPS", TagInput{Title: "剧集 60FPS"}, false, true},
		{"文案高帧率", TagInput{Subtitle: "高帧率"}, false, true},
		{"MI 60FPS", TagInput{Title: "M", MediaInfo: "General\nOverall bit rate : 5 Mb/s\nVideo\nWidth : 1 920 pixels\nFrame rate : 60.000 FPS\n"}, false, true},
		{"MI 59.940 不算", TagInput{Title: "M", MediaInfo: "General\nOverall bit rate : 5 Mb/s\nVideo\nWidth : 1 920 pixels\nFrame rate : 59.940 FPS\n"}, false, false},
		{"kb/s 单位解析不误判", TagInput{Title: "M", MediaInfo: "General\nOverall bit rate : 8 500 kb/s\nVideo\nWidth : 1 920 pixels\nFrame rate : 24 FPS\n"}, false, false},
	}
	for _, c := range cases {
		got := NewMediaTagInferer().InferFull(c.in)
		has := func(k string) bool {
			for _, g := range got {
				if g == k {
					return true
				}
			}
			return false
		}
		if has("high_bitrate") != c.hasHB || has("high_frame_rate") != c.hasHF {
			t.Errorf("%s: high_bitrate=%v(want %v) high_frame_rate=%v(want %v) got=%v",
				c.name, has("high_bitrate"), c.hasHB, has("high_frame_rate"), c.hasHF, got)
		}
	}
}

// §59.70: 高分标签——豆瓣评分 ≥8.0（8.0 算 7.9 不算；无评分/暂无评分不命中）。
// 评分行来自 PTGen 简介落库后（"◎豆瓣评分　8.2/10 (N 人评价)"，全角空格），
// t0 推断时 PTGen 未落库 → applyPosterFallback t2 后重推补上（api 层锚）。
func TestInferHighRating(t *testing.T) {
	cases := []struct {
		name string
		desc string
		want bool
	}{
		{"8.2 命中", "◎豆瓣评分　8.2/10 (19214 人评价)", true},
		{"8.0 边界含", "◎豆瓣评分　8.0/10 (500 人评价)", true},
		{"7.9 不算", "◎豆瓣评分　7.9/10 (99999 人评价)", false},
		{"无评分行", "◎豆瓣评分　暂无评分", false},
		{"完全没有", "剧情简介正文", false},
		{"IMDb 行不消费", "◎IMDb评分  8.5/10 (61992 人评价)", false},
		{"全角空格+普通空格变体", "◎豆瓣评分 8.6/10", true},
	}
	for _, c := range cases {
		got := NewMediaTagInferer().InferFull(TagInput{Title: "M.2024", Description: c.desc})
		has := false
		for _, g := range got {
			if g == "high_rating" {
				has = true
			}
		}
		if has != c.want {
			t.Errorf("%s: high_rating=%v want %v (desc=%q)", c.name, has, c.want, c.desc)
		}
	}
}

// §59.71 B1: 分集/合集/完结 三标签（藏宝阁 7.6 判定优先级权威）。
func TestInferEpisodeSplitCollectionComplete(t *testing.T) {
	cases := []struct {
		name         string
		title, sub   string
		wantSplit    bool // episode_split
		wantColl     bool // collection
		wantComplete bool // complete
	}{
		{"S01E01 分集", "Show.S01E01.1080p", "", true, false, false},
		{"EP01 分集", "Show.EP01.1080p", "", true, false, false},
		{"第1集 分集", "剧.第1集", "", true, false, false},
		{"E13-E21 范围分集", "Show.E13-E21.1080p", "", true, false, false},
		{"S01-S02 通用=非合集可完结(§59.177 幸运语义)", "Show.S01-S02.1080p", "", false, false, true},
		{"副标题合集", "Show.S01", "第1-2季合集", false, true, false},
		{"副标题集全", "Show.S01", "全集", false, false, true},
		{"已完结", "Show.2024", "已完结", false, false, true},
		{"全34集 完结", "剧.全34集", "", false, false, true},
		{"电影无标识", "Movie.2024.1080p", "", false, false, false},
		{"分集在场压制完结(藏宝阁7.6第一句)", "Show.S01E01.全34集", "", true, false, false},
	}
	for _, c := range cases {
		got := NewMediaTagInferer().InferFull(TagInput{Title: c.title, Subtitle: c.sub})
		has := func(k string) bool {
			for _, g := range got {
				if g == k {
					return true
				}
			}
			return false
		}
		if has("episode_split") != c.wantSplit || has("collection") != c.wantColl || has("complete") != c.wantComplete {
			t.Errorf("%s: split=%v coll=%v complete=%v got=%v", c.name, has("episode_split"), has("collection"), has("complete"), got)
		}
	}
}

// §59.72 B2: 连载(episode_split && !complete && !collection 组合) + 大包(size>1TB, AGSV 硬规则)。
func TestInferOngoingAndBigPack(t *testing.T) {
	const tb = 1024 * 1024 * 1024 * 1024
	cases := []struct {
		name         string
		title        string
		size         int64
		wantOngoing  bool
		wantBigPack  bool
		wantComplete bool
	}{
		{"分集→连载", "Show.S01E05.1080p", 0, true, false, false},
		{"完结抑制连载", "Show.S01.1080p", 0, false, false, true},
		{"S01-S02 不触发合集(§59.177)非连载", "Show.S01-S02.1080p", 0, false, false, true},
		{"1TB+1B 大包", "Movie.2024.2160p", tb + 1, false, true, false},
		{"恰 1TB 不算(>1T 字面)", "Movie.2024.2160p", tb, false, false, false},
		{"999G 不算", "Movie.2024.2160p", tb - 5*1024*1024*1024, false, false, false},
		{"分集+大包 独立", "Show.S01E05.UHD", 2 * tb, true, true, false},
		{"电影无形态", "Movie.2024.1080p", 20 * 1024 * 1024 * 1024, false, false, false},
	}
	for _, c := range cases {
		got := NewMediaTagInferer().InferFull(TagInput{Title: c.title, Size: c.size})
		has := func(k string) bool {
			for _, g := range got {
				if g == k {
					return true
				}
			}
			return false
		}
		if has("ongoing") != c.wantOngoing || has("big_pack") != c.wantBigPack || has("complete") != c.wantComplete {
			t.Errorf("%s: ongoing=%v big_pack=%v complete=%v got=%v", c.name, has("ongoing"), has("big_pack"), has("complete"), got)
		}
	}
}

// §59.73 B1 补遗: 特效字幕(17 站消费, B1 清单漏做)——auto_feed 全站判据 特效字幕/特效中字,
// 副标题+标题(title_raw) + 简介第二源(desc_raw, HDRoute 行为)。
func TestInferSpecialEffectsSubs(t *testing.T) {
	cases := []struct {
		name, title, sub, desc, stmt string
		want                         bool
	}{
		{"副标题特效字幕", "Show.S01", "特效字幕", "", "", true},
		{"副标题特效中字", "Show.S01", "特效中字", "", "", true},
		{"标题特效字幕", "Movie.2024.特效字幕", "", "", "", true},
		{"引用声明特效字幕(第二源)", "Movie.2024", "", "", "[quote]内封特效字幕[/quote]", true},
		{"PTGen 剧情简介特效不命中", "Movie.2024", "", "影片以特效见长", "", false},
		{"裸特效不命中(防误判)", "Movie.2024.特效大片", "", "", "", false},
		{"无关", "Movie.2024", "简体中文", "", "", false},
	}
	for _, c := range cases {
		got := NewMediaTagInferer().InferFull(TagInput{Title: c.title, Subtitle: c.sub, Description: c.desc, Statement: c.stmt})
		has := false
		for _, g := range got {
			if g == "special_effects_subs" {
				has = true
			}
		}
		if has != c.want {
			t.Errorf("%s: special_effects_subs=%v want %v", c.name, has, c.want)
		}
	}
}

// §59.74: 直采+推断合并单点——跨源冲突在合并结果上仲裁(发布时不再出现互斥并存)。
func TestMergeTags(t *testing.T) {
	cases := []struct {
		name         string
		existing, in []string
		want         []string
	}{
		{"同语义去重(直采显示名归一)", []string{"特效", "国语"}, []string{"special_effects_subs", "chinese_audio"}, []string{"special_effects_subs", "chinese_audio"}},
		{"跨源互斥直采赢(完结vs分集)", []string{"complete"}, []string{"episode_split"}, []string{"complete"}},
		{"跨源互斥直采赢(分集vs完结)", []string{"episode_split"}, []string{"complete"}, []string{"episode_split"}},
		{"覆盖规则作用于合并结果", []string{"hdr10"}, []string{"hdr10_plus"}, []string{"hdr10_plus"}},
		{"miss 显示名保留", []string{"自定义标签"}, nil, []string{"自定义标签"}},
		{"空并集", nil, nil, nil},
	}
	for _, c := range cases {
		got := MergeTags(c.existing, c.in)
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

// §59.85: A类缺口 9 词条——文案判据 + 4K/8K 数值判据。
func TestInferGapTags(t *testing.T) {
	cases := []struct {
		name  string
		in    TagInput
		wants []string
	}{
		{"原盘文案", TagInput{Title: "Movie.2024.BD原盘"}, []string{"original_disc"}},
		{"3D token", TagInput{Title: "Movie.3D.BluRay.1080p"}, []string{"3d"}},
		{"4K 数值", TagInput{Title: "M", MediaInfo: "General\nVideo\nWidth : 3 840 pixels\n"}, []string{"resolution_4k"}},
		{"8K 数值", TagInput{Title: "M", MediaInfo: "General\nVideo\nWidth : 7 680 pixels\n"}, []string{"resolution_8k"}},
		{"1080p 非4K", TagInput{Title: "M", MediaInfo: "General\nVideo\nWidth : 1 920 pixels\n"}, nil},
		{"超分", TagInput{Subtitle: "AI放大"}, []string{"upscale"}},
		{"补帧", TagInput{Subtitle: "补帧"}, []string{"frame_interp"}},
		{"短剧副标题", TagInput{Title: "剧.2024", Subtitle: "短剧 全集"}, []string{"short_play"}},
	}
	for _, c := range cases {
		got := NewMediaTagInferer().InferFull(c.in)
		for _, w := range c.wants {
			found := false
			for _, g := range got {
				if g == w {
					found = true
				}
			}
			if !found {
				t.Errorf("%s: 缺 %q got=%v", c.name, w, got)
			}
		}
		if c.wants == nil {
			for _, g := range got {
				if g == "resolution_4k" || g == "resolution_8k" {
					t.Errorf("%s: 不应命中 %q", c.name, g)
				}
			}
		}
	}
}

// §59.105: 语言族补缺——english_audio/bilingual_audio。
func TestInferLanguageGapTags(t *testing.T) {
	cases := []struct {
		name string
		in   TagInput
		want string
	}{
		{"副标题英语不产 audio(§59.151 MI 单点)", TagInput{Subtitle: "英语 简繁字幕"}, ""},
		{"国英双语", TagInput{Subtitle: "国英双语 简繁字幕"}, "bilingual_audio"},
		{"中英双语", TagInput{Subtitle: "中英双语"}, "bilingual_audio"},
		{"英语字幕不算音轨", TagInput{Subtitle: "简英字幕"}, ""},
	}
	for _, c := range cases {
		got := NewMediaTagInferer().InferFull(c.in)
		found := false
		for _, g := range got {
			if g == c.want {
				found = true
			}
		}
		if found != (c.want != "") {
			t.Errorf("%s: %q found=%v", c.name, c.want, found)
		}
	}
}

// §59.109: 语言组判据补齐——日语/韩语/配音（原空 pattern）。
func TestInferLangAudioCompletion(t *testing.T) {
	cases := []struct {
		name string
		in   TagInput
		want string
	}{
		{"副标题日语", TagInput{Subtitle: "日语 中字"}, "japanese_audio"},
		{"MI Japanese", TagInput{MediaInfo: "Audio #1\nLanguage : Japanese"}, "japanese_audio"},
		{"副标题韩语", TagInput{Subtitle: "韩语"}, "korean_audio"},
		// §59.111: dubbed 已删（0 站消费+语言标签完全吸收: 国配/台配→国语、粤配→粤语）
		{"MI Title Mandarin 国配注释→国语", TagInput{MediaInfo: "Audio #2\nTitle : Mandarin (央视国配)"}, "chinese_audio"},
		{"英语字幕不算配音", TagInput{Subtitle: "英字"}, ""},
	}
	for _, c := range cases {
		got := NewMediaTagInferer().InferFull(c.in)
		found := false
		for _, g := range got {
			if g == c.want {
				found = true
			}
		}
		if found != (c.want != "") {
			t.Errorf("%s: want %q found=%v got=%v", c.name, c.want, found, got)
		}
	}
}

// §59.267: HDR Vivid 产出 dict canonical 键 hdr_vivid（vivid_hdr 无 dict 条目显示代码案）
func TestInferHDRTagsFromMI_VividCanonical(t *testing.T) {
	s := titleparser.MISections{Videos: []map[string]string{
		{"hdr format": "HDR Vivid, SMPTE ST 2086, HDR10 compatible"},
	}}
	got := inferHDRTagsFromMI(s, nil)
	found := false
	for _, tag := range got {
		if tag == "hdr_vivid" {
			found = true
		}
		if tag == "vivid_hdr" {
			t.Error("不应再产出旧键 vivid_hdr（dict 无条目——Tab1 显示代码根因）")
		}
	}
	if !found {
		t.Errorf("应产出 canonical 键 hdr_vivid，实际: %v", got)
	}
	// 旧形态输入（文本源残留 vivid_hdr）应被族过滤剔除，产出 canonical
	got2 := inferHDRTagsFromMI(s, []string{"vivid_hdr"})
	for _, tag := range got2 {
		if tag == "vivid_hdr" {
			t.Error("旧键输入应被 hdrFamily 过滤剔除")
		}
	}
}

// §59.319 附十七: BDInfo 数值判据（NFO 通道）
func TestInferNumericSpecTagsBDInfo(t *testing.T) {
	// Under Current 实测形态：1080p + 42.27 Mbps → <4K 且 ≥9Mb/s → 高码
	uc := "QUICK SUMMARY:\n\nVideo: MPEG-4 AVC Video / 28143 kbps / 1080p / 23.976 fps / 16:9 / High Profile 4.1\nTotal Bitrate: 42.27 Mbps\n"
	if hb, hf := inferNumericSpecTagsBDInfo(uc); !hb || hf {
		t.Errorf("Under Current 形态应高码不高帧, got hb=%v hf=%v", hb, hf)
	}
	// Alice UHD：2160p + 100.55 Mbps → ≥4K 且 ≥15Mb/s → 高码
	alice := "QUICK SUMMARY:\n\nVideo: MPEG-H HEVC Video / 81085 kbps / 2160p / 23.976 fps / 16:9 / Main 10 / 10 bits / HDR10 / BT.2020\nTotal Bitrate: 100.55 Mbps\n"
	if hb, _ := inferNumericSpecTagsBDInfo(alice); !hb {
		t.Error("Alice UHD 应高码")
	}
	// 低码不命中：1080p + 5 Mbps
	low := "Total Bitrate: 5.0 Mbps\nVideo: x / 1080p / 23.976 fps\n"
	if hb, _ := inferNumericSpecTagsBDInfo(low); hb {
		t.Error("5Mbps 不应高码")
	}
	// 4K 低码（8Mbps < 15）不命中
	low4k := "Total Bitrate: 8.0 Mbps\nVideo: x / 2160p / 24 fps\n"
	if hb, _ := inferNumericSpecTagsBDInfo(low4k); hb {
		t.Error("4K 8Mbps 不应高码")
	}
	// 高帧：60fps
	hfCase := "QUICK SUMMARY:\nTotal Bitrate: 12.0 Mbps\nVideo: x / 1080p / 60 fps\n"
	if _, hf := inferNumericSpecTagsBDInfo(hfCase); !hf {
		t.Error("60fps 应高帧")
	}
	// InferFull 端到端：MediaInfo 空 + NFO=BDInfo → high_bitrate 标签出现
	inferer := NewMediaTagInferer()
	tags := inferer.InferFull(TagInput{
		Title: "Under Current 2025 BluRay 1080p AVC LPCM5.1-MTeam",
		NFO:   "QUICK SUMMARY:\n\nVideo: MPEG-4 AVC Video / 28143 kbps / 1080p / 23.976 fps / 16:9 / High Profile 4.1\nTotal Bitrate: 42.27 Mbps\n",
	})
	found := false
	for _, tg := range tags {
		if tg == "high_bitrate" {
			found = true
		}
	}
	if !found {
		t.Errorf("InferFull NFO 通道应产出 high_bitrate, got %v", tags)
	}
}

// §59.319 附二十六: 副标题关键词 + PTGen 产地语言联合推断
func TestInferRegionLanguageTags(t *testing.T) {
	inf := NewMediaTagInferer()

	// 光之子场景：零字幕轨 + 产地中国 + 语言汉语普通话 → 中文+中字
	tags := inf.InferFull(TagInput{
		Title:       "Daughter Of The Light 2020 2160p WEB-DL H.265 AAC2.0-CSWEB",
		Subtitle:    "光之子 | 类型: 纪录片",
		Description: "◎产　地　中国大陆\n◎语　言　汉语普通话",
		Region:      "中国大陆",
	})
	assertHas := func(tags []string, want string) {
		for _, t := range tags {
			if t == want {
				return
			}
		}
		t.Errorf("缺少 %s, got %v", want, tags)
	}
	assertHas(tags, "chinese_audio")
	assertHas(tags, "chinese_subtitle")

	// 港片粤语：零字幕轨 + 产地香港 + 语言粤语 → 粤语+中字
	tags2 := inf.InferFull(TagInput{
		Title:       "Some HK Movie 2020 BluRay",
		Description: "◎产　地　中国香港\n◎语　言　粤语",
		Region:      "中国香港",
	})
	assertHas(tags2, "cantonese_audio")
	assertHas(tags2, "chinese_subtitle")

	// 副标题关键词（不依赖产地/零字幕轨）
	tags3 := inf.InferFull(TagInput{
		Title:    "Some.Movie.2020",
		Subtitle: "国语配音版",
	})
	assertHas(tags3, "chinese_audio")

	tags4 := inf.InferFull(TagInput{
		Title:    "Some.Movie.2020",
		Subtitle: "粤语版",
	})
	assertHas(tags4, "cantonese_audio")

	// 有字幕轨 → PTGen 不兜底（MI Text 是权威）
	tags5 := inf.InferFull(TagInput{
		Title:       "Some.Movie.2020",
		MediaInfo:   "Text #1\nLanguage : English\n\nText #2\nLanguage : Chinese",
		Description: "◎产　地　中国大陆\n◎语　言　汉语普通话",
		Region:      "中国大陆",
	})
	assertHas(tags5, "english_subtitle")
	assertHas(tags5, "chinese_subtitle") // 来自 MI Text，不是硬字幕推定
	// 不应有重复

	// 非中文区 → 不触发
	tags6 := inf.InferFull(TagInput{
		Title:       "Korean.Movie.2020",
		Description: "◎产　地　韩国\n◎语　言　韩语",
		Region:      "韩国",
	})
	for _, tg := range tags6 {
		if tg == "chinese_audio" || tg == "chinese_subtitle" {
			t.Errorf("韩国影片不应有中文标签, got %v", tags6)
		}
	}
}

// §59.319 附三十一: BDInfo 语言/HDR 通道——Mercy 美国电影含中字轨+DoVi 案
func TestInferBDInfoLanguageHDR(t *testing.T) {
	// Mercy 实际 BDInfo 报告形态（美国电影，亚洲发行版含中字轨）
	nfo := "QUICK SUMMARY:\n\n" +
		"Video: MPEG-H HEVC Video / 81085 kbps / 2160p / 23.976 fps / 16:9 / Main 10 @ Level 5.1 @ High / 10 bits / HDR10 / BT.2020\n" +
		"* Video: MPEG-H HEVC Video / 6216 kbps / 1080p / 23.976 fps / 16:9 / Main 10 @ Level 5.1 / High / 10 bits / Dolby Vision / BT.2020\n" +
		"Audio: English / Dolby TrueHD/Atmos Audio / 7.1 / 48 kHz / 3167 kbps / 24-bit\n" +
		"Audio: Chinese / Dolby Digital Audio / 5.1 / 48 kHz / 640 kbps\n" +
		"Subtitle: Chinese / 29.516 kbps\n" +
		"Subtitle: English / 38.857 kbps\n"

	inf := NewMediaTagInferer()
	tags := inf.InferFull(TagInput{
		Title:       "Mercy 2026 UHD BluRay 2160p HEVC Atmos TrueHD7.1-MTeam",
		Subtitle:    "【原盘首发】极限审判",
		Description: "◎产　地　美国\n◎语　言　英语",
		NFO:         nfo,
	})
	assertHas := func(tags []string, want string) {
		for _, tg := range tags {
			if tg == want {
				return
			}
		}
		t.Errorf("缺少 %s, got %v", want, tags)
	}
	// BDInfo Audio 行: English + Chinese
	assertHas(tags, "english_audio")
	assertHas(tags, "chinese_audio")
	// BDInfo Subtitle 行: Chinese + English
	assertHas(tags, "chinese_subtitle")
	assertHas(tags, "english_subtitle")
	// BDInfo Video 行: HDR10 + 隐藏 DV → DoVi HDR
	assertHas(tags, "dolby_vision")
	assertHas(tags, "hdr10")

	// 对照：MI 有证据时 BDInfo 不覆盖（miSec 已有 Text）
	mi := "Text #1\nLanguage : English"
	tags2 := inf.InferFull(TagInput{
		Title:     "Some 2020 Disc",
		MediaInfo: mi,
		NFO:       nfo, // BDInfo 也有，但 MI 优先
	})
	assertHas(tags2, "english_subtitle") // 来自 MI Text
	// chinese_subtitle 应该也产出（BDInfo 有但 MI 无中文 Text）
	assertHas(tags2, "chinese_subtitle")

	// 纯 HDR10（无 DV）
	hdr10Only := "QUICK SUMMARY:\nVideo: MPEG-H HEVC Video / 100 kbps / 2160p / 24 fps / 16:9 / Main 10 / 10 bits / HDR10 / BT.2020\n"
	tags3 := inf.InferFull(TagInput{NFO: hdr10Only})
	assertHas(tags3, "hdr10")
	for _, tg := range tags3 {
		if tg == "dolby_vision" {
			t.Error("纯 HDR10 不应产出 dolby_vision")
		}
	}

	// 单层 DoVi（主行 DV 无 HDR10）
	dvOnly := "QUICK SUMMARY:\nVideo: MPEG-H HEVC Video / 100 kbps / 2160p / 24 fps / 16:9 / Main 10 / 10 bits / Dolby Vision / BT.2020\n"
	tags4 := inf.InferFull(TagInput{NFO: dvOnly})
	assertHas(tags4, "dolby_vision")
	for _, tg := range tags4 {
		if tg == "hdr10" {
			t.Error("单层 DoVi 不应产出 hdr10")
		}
	}
}

// §59.326: 语言标签优先级修复双锚——鸡皮疙瘩（iTunes 系字幕轨词形）+
// 智齿（MI 音轨完备门压豆瓣元数据）。
func TestLanguageTagPriority(t *testing.T) {
	inf := NewMediaTagInferer()

	t.Run("Goosebumps_Mandarin字幕词形", func(t *testing.T) {
		data, err := os.ReadFile("testdata/goosebumps_mi.txt")
		if err != nil {
			t.Skip("testdata missing")
		}
		tags := inf.InferFull(TagInput{
			MediaInfo: string(data),
			Title:     "Goosebumps 2015 2160p iTunes WEB-DL H265",
			Subtitle:  "鸡皮疙瘩 | 导演: 罗伯·莱特曼 [英语/多语字幕] [4K版]",
		})
		joined := strings.Join(tags, ",")
		if !strings.Contains(joined, "chinese_subtitle") {
			t.Fatalf("Mandarin (Hans)/(Hant) 字幕轨应产出中字标签: %v", tags)
		}
		if !strings.Contains(joined, "english_audio") {
			t.Fatalf("单英语音轨应产出英语标签: %v", tags)
		}
		if strings.Contains(joined, "chinese_audio") || strings.Contains(joined, "cantonese_audio") {
			t.Fatalf("单英语音轨不应有国/粤语音频标签: %v", tags)
		}
	})

	t.Run("Limbo_MI完备门压豆瓣元数据", func(t *testing.T) {
		mi := "General\nComplete name : limbo.mkv\nFormat : Matroska\n\nVideo\nID : 1\nFormat : AVC\n\nAudio\nID : 2\nFormat : AC-3\nLanguage : English\nTitle : English\n"
		tags := inf.InferFull(TagInput{
			MediaInfo:   mi,
			Title:       "Limbo 2021 1080p LiTV WEB-DL H264 AAC-UBWEB",
			Subtitle:    "智齿 | 导演: 郑保瑞 [国语/中字]",
			Description: "◎语　　言　粤语\n◎产　　地　中国香港",
		})
		joined := strings.Join(tags, ",")
		if strings.Contains(joined, "cantonese_audio") {
			t.Fatalf("MI 单英语轨：豆瓣'粤语'元数据不应打粤语标签: %v", tags)
		}
		if !strings.Contains(joined, "english_audio") {
			t.Fatalf("MI 直证英语应保留: %v", tags)
		}
	})
}

// §59.326 附二: 造雨人案——副标题"[英语/繁中]"的裸"繁中"词形
// （] 前结束无"字"后缀）不在 chinese_subtitle pattern——补独立分支。
func TestFanchungSubtitleWordForm(t *testing.T) {
	inf := NewMediaTagInferer()
	mi := "General\nFormat : MPEG-4\n\nVideo\nFormat : AVC\n\nAudio\nFormat : AAC\nLanguage : English\n"
	tags := inf.InferFull(TagInput{
		MediaInfo: mi,
		Title:     "The.Rainmaker.1997.1080p.HamiVideo.WEB-DL.H264.AAC-UBWEB",
		Subtitle:  "造雨人/約翰葛里遜之造雨人(台) | 导演: 弗朗西斯·福特·科波拉 [英语/繁中]",
	})
	joined := strings.Join(tags, ",")
	if !strings.Contains(joined, "chinese_subtitle") {
		t.Fatalf("裸'繁中'词形应产出中字标签: %v", tags)
	}
	if !strings.Contains(joined, "english_audio") {
		t.Fatalf("MI 单英语轨应产出英语: %v", tags)
	}
}

// §59.326 附三: UnderCurrent 案——BDInfo Audio 行显式语言关键词
// （Chinese/LPCM×2）在场时，豆瓣"粤语"元数据+产地香港兜底不越权
// 打粤语（泛 Chinese→chinese_audio 保留，粤语细化由站方人工判）。
func TestBDInfoEvidenceGateBeatsDoubanFallback(t *testing.T) {
	inf := NewMediaTagInferer()
	nfo := "DISC INFO:\n\nQUICK SUMMARY:\n\n* Audio: Chinese / LPCM Audio / 5.1 / 48 kHz / 6912 kbps / 24-bit\n* Audio: Chinese / LPCM Audio / 2.0 / 48 kHz / 2304 kbps / 24-bit\n* Subtitle: English / 38.857 kbps\n* Subtitle: Chinese / 27.796 kbps\n"
	tags := inf.InferFull(TagInput{
		NFO:         nfo,
		Title:       "Under Current 2025 BluRay 1080p AVC LPCM5.1-MTeam",
		Subtitle:    "【原盘首发】内幕 / 廉政风云·内幕",
		Description: "◎语　　言　粤语 / 汉语普通话 / 日语\n◎产　　地　中国香港",
		Region:      "USA", // DB region_code 脏值实录——B 通道被 region 门跳过的真实形态
	})
	joined := strings.Join(tags, ",")
	if strings.Contains(joined, "cantonese_audio") {
		t.Fatalf("BDInfo Chinese 轨在场：豆瓣粤语兜底不应越权: %v", tags)
	}
	if !strings.Contains(joined, "chinese_audio") {
		t.Fatalf("BDInfo Chinese 轨应打中文音频: %v", tags)
	}
}

// §59.326 附三补2: luckptEnglishTagValue 证据读 stored 双源——assembleTags
// auto:false 滤掉 english_audio 后过滤后 tags 恒无英语（Alice 三案）。
func TestLuckptEnglishValue_StoredEvidence(t *testing.T) {
	cfg := &model.PublishFormConfig{ValueMappings: map[string][]model.FormValueMapping{
		model.FieldDomainTags: {
			{Label: "Dolby Vision", Value: "20", StandardKeys: []string{"tag.dolby_vision"}},
			{Label: "英语", Value: "22", Auto: boolPtr(false), StandardKeys: []string{"tag.english_audio"}},
		},
	}}
	meta := &model.TorrentMetadata{
		Tags:     `["dolby_vision","english_audio"]`,
		Subtitle: "【原盘首发】Alice in Wonderland",
	}
	if v := luckptEnglishTagValue(cfg, "幸运", meta, []string{"dolby_vision"}); v != "22" {
		t.Fatalf("stored english_audio 应注入 22, got %q", v)
	}
	// §59.350 站方规则收紧: 中字在场禁注入（推翻附七字幕正交——
	// 站方审核脚本原文："英语标签仅在既没有国语、粤语音轨，也没有
	// 中文字幕时才能勾选"）
	meta2 := &model.TorrentMetadata{Tags: `["chinese_subtitle","english_audio"]`}
	if v := luckptEnglishTagValue(cfg, "幸运", meta2, []string{}); v != "" {
		t.Fatalf("中字在场禁英语（§59.350）: %q", v)
	}
	// 国语音轨在场——版本互斥禁英语（规则 1 音轨硬排斥）
	meta4 := &model.TorrentMetadata{Tags: `["chinese_audio","english_audio"]`}
	if v := luckptEnglishTagValue(cfg, "幸运", meta4, []string{}); v != "" {
		t.Fatalf("国语轨在场禁英语（附七规则 1）: %q", v)
	}
	// 粤语音轨在场——同上
	meta5 := &model.TorrentMetadata{Tags: `["cantonese_audio","english_audio"]`}
	if v := luckptEnglishTagValue(cfg, "幸运", meta5, []string{}); v != "" {
		t.Fatalf("粤语轨在场禁英语（附七规则 1）: %q", v)
	}
	// 无英语证据——不注入
	meta3 := &model.TorrentMetadata{Tags: `["chinese_subtitle"]`, Subtitle: "【国语】"}
	if v := luckptEnglishTagValue(cfg, "幸运", meta3, []string{}); v != "" {
		t.Fatalf("无英语证据不应注入: %q", v)
	}
}

// §59.326 附六: 单音轨歧义收敛——产地香港+豆瓣国粤+单条无语言音轨
// → 只国语不打粤语（功夫三案）；双轨国粤双打保留。
func TestSingleAudioTrackCantoneseCollapse(t *testing.T) {
	inf := NewMediaTagInferer()
	// 功夫实录形态：MI 单 Audio 段无 Language 行
	mi := "General\nFormat : MPEG-4\n\nVideo\nFormat : HEVC\n\nAudio\nID : 2\nFormat : AAC\n"
	tags := inf.InferFull(TagInput{
		MediaInfo:   mi,
		Title:       "功夫.Kung.Fu.Hustle.2004.2160p.WEB-DL.H.265.AAC-CSWEB",
		Subtitle:    "功夫/功夫3D/Kung Fu Hustle | 类型：喜剧/动作",
		Description: "◎语　　言　汉语普通话 / 粤语\n◎产　　地　中国香港",
		Region:      "中国香港",
	})
	joined := strings.Join(tags, ",")
	if strings.Contains(joined, "cantonese_audio") {
		t.Fatalf("单轨歧义不应打粤语（附六定案）: %v", tags)
	}
	if !strings.Contains(joined, "chinese_audio") {
		t.Fatalf("国语应保留: %v", tags)
	}
	// 双轨形态：国粤双打保留
	mi2 := "General\nFormat : MPEG-4\n\nAudio\nID : 1\nFormat : AAC\n\nAudio\nID : 2\nFormat : AC-3\n"
	tags2 := inf.InferFull(TagInput{
		MediaInfo:   mi2,
		Title:       "Movie 2024 BluRay",
		Description: "◎语　　言　汉语普通话 / 粤语\n◎产　　地　中国香港",
		Region:      "中国香港",
	})
	if !strings.Contains(strings.Join(tags2, ","), "cantonese_audio") {
		t.Fatalf("双轨国粤双打应保留: %v", tags2)
	}
}

// §59.326 附六补: 统一收敛层——粤语来自 A 通道（副标题声明）单轨也收敛。
func TestSingleAudioCollapseAnyChannel(t *testing.T) {
	inf := NewMediaTagInferer()
	mi := "General\nFormat : MPEG-4\n\nVideo\nFormat : HEVC\n\nAudio\nID : 2\nFormat : AAC\n"
	// 副标题声明"国粤双语"（A 通道双打）+ 单轨 MI（声明不实形态）
	tags := inf.InferFull(TagInput{
		MediaInfo:   mi,
		Title:       "Movie 2024 WEB-DL",
		Subtitle:    "【国粤双语】Movie 2024",
		Description: "◎语　　言　汉语普通话 / 粤语",
	})
	joined := strings.Join(tags, ",")
	if strings.Contains(joined, "cantonese_audio") && strings.Contains(joined, "chinese_audio") {
		t.Fatalf("单轨不应双中文标签（统一收敛层）: %v", tags)
	}
}

// §59.496: 版本类型族 MI 铁证判定——MIEncoded 即重编码（用户定案：
// 推理产物模式）。Black Snow 案：副标题"*WCL原盘压制"文案命中
// original_disc 词条压过 MI Writing library x265——推理产出即脏。
// 锚四态：编码痕迹否决原盘/否决 remux/无 MI 文案兜底/真原盘 MI 不误杀。
func TestInferFullVersionTypeMIVeto(t *testing.T) {
	miEncoded := "General\nComplete name : x.mkv\nVideo\nFormat : HEVC\nWriting library : x265 - 3.4"
	// 副标题"原盘压制"（本案形态）+ 编码痕迹 → original_disc 不产出
	got := NewMediaTagInferer().InferFull(TagInput{
		Title:     "Black Snow 1990 1080p BluRay x265 FLAC 1.0 2Audios-FRDS",
		Subtitle:  "【本命年】10bit HEVC版本 国语 带评论 简繁英字幕 *WCL原盘压制",
		MediaInfo: miEncoded,
	})
	for _, tg := range got {
		if tg == "original_disc" {
			t.Fatalf("encode veto: original_disc should not be inferred, got %v", got)
		}
	}
	// 标题 Remux + 编码痕迹 → remux 不产出（物理互斥同款）
	got = NewMediaTagInferer().InferFull(TagInput{
		Title: "Movie 2020 1080p BluRay REMUX x265", MediaInfo: miEncoded,
	})
	for _, tg := range got {
		if tg == "remux" {
			t.Fatalf("encode veto: remux should not be inferred, got %v", got)
		}
	}
	// §59.788: 标题/副标题 DIY 字样〔Encode 来源描述〕+ 编码痕迹 →
	// diy 不产出〔DIY 只有原盘/Remux DIY——Encode 永不 DIY〕。
	// 243 River Wild 案：x265 encode 的「来源 DIY」文案投了「原盘DIY」。
	got = NewMediaTagInferer().InferFull(TagInput{
		Title:     "The River Wild 1994 2160p UHD BluRay DoVi HDR x265 DTS-HD MA 5.1-mUHD-FRDS",
		Subtitle:  "狂野之河 自DIY原盘压制 简繁英字幕",
		MediaInfo: miEncoded,
	})
	for _, tg := range got {
		if tg == "diy" {
			t.Fatalf("§59.788 encode veto: diy should not be inferred, got %v", got)
		}
	}
	// 无 MI（铁证缺失）→ 文案兜底照旧（"原盘压制"仍产出——弱证据场景不收紧）
	got = NewMediaTagInferer().InferFull(TagInput{
		Subtitle: "*WCL原盘压制",
	})
	found := false
	for _, tg := range got {
		if tg == "original_disc" {
			found = true
		}
	}
	if !found {
		t.Fatalf("no-MI fallback: original_disc should still infer from text, got %v", got)
	}
	// 无编码痕迹 MI（原生/BDAV）→ 文案判据不受影响（不误杀真原盘场景）
	got = NewMediaTagInferer().InferFull(TagInput{
		Subtitle: "官方原盘", MediaInfo: "General\nComplete name : x.bdobj\nVideo\nFormat : HEVC",
	})
	found = false
	for _, tg := range got {
		if tg == "original_disc" {
			found = true
		}
	}
	if !found {
		t.Fatalf("clean MI: original_disc text inference should stand, got %v", got)
	}
}

// §59.496 附二: existing 过铁证门锚——Black Snow 案（t2 文案兜底写 OD→
// t0 铁证在场被"直采优先"豁免保留的自我强化）根治回归。
func TestCleanExistingForMerge(t *testing.T) {
	miEncoded := "General\nVideo\nFormat : HEVC\nWriting library : x265 3.5"
	cases := []struct {
		name     string
		existing []string
		mi       string
		want     []string
	}{
		// MIEncoded：t2 兜底写入的 OD/remux 剔除（本案形态；
		// chinese_audio 同时被音频族剔除——§59.326 既有语义·inferred 补回）
		{"mi-veto", []string{"10_bit", "original_disc", "chinese_audio", "remux"}, miEncoded,
			[]string{"10_bit"}},
		// MI 空：文案兜底语义保留（无铁证不收紧）
		{"no-mi keep", []string{"original_disc", "remux"}, "", []string{"original_disc", "remux"}},
		// 无铁证 MI（原生）：保留
		{"clean mi keep", []string{"original_disc"}, "General\nFormat : BDAV", []string{"original_disc"}},
		// 音频族剔除（§59.326 语义回归）
		{"audio family", []string{"chinese_audio", "cantonese_audio", "10_bit"}, miEncoded,
			[]string{"10_bit"}},
		// 空输入
		{"empty", nil, miEncoded, []string{}},
	}
	for _, c := range cases {
		got := CleanExistingForMerge(c.existing, c.mi)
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

// §59.578 附（Death Ship 案）: BDInfo 结构铁证正向通道锚——四态。
// 案：站方规范 title「UHD Blu-ray」无中文「原盘」字样（v1.05 规范词与
// dict infer_pattern 不重叠）+原盘天然无 MI（BDAV 结构）→ 文案/MI 双
// miss → original_disc 永远推不出（243 实态 tags 无原盘键·青蛙「原生
// 原盘」不勾）。修：NFO=BDInfo（QUICK SUMMARY 锚·build_profile
// §59.319 附十六同源）→ 结构铁证产出。
func TestInferOriginalDiscBDInfo(t *testing.T) {
	inf := NewMediaTagInferer()
	bdinfo := "DISC INFO:\nDisc Title: Death Ship\nPLAYLIST REPORT:\nQUICK SUMMARY:\nMPEG-H HEVC Video 93917 kbps 2160p / 24 fps / 10 bits / BT.2020\nDTS-HD Master Audio English 5.1"

	// ① 结构铁证：BDInfo+无重编码 title → original_disc 产出（本修本体）
	tags := inf.InferFull(TagInput{
		NFO:   bdinfo,
		Title: "Death Ship 1980 2160p UHD Blu-ray HEVC DTS-HD MA 5.1-B0MBARDiERS",
	})
	hasOD := false
	for _, tg := range tags {
		if tg == "original_disc" {
			hasOD = true
		}
	}
	if !hasOD {
		t.Errorf("① BDInfo 结构铁证应产出 original_disc: %v", tags)
	}

	// ② MiniBD 排除（§59.319 附二十三同款）：title 重编码词 → 不产出
	tags = inf.InferFull(TagInput{
		NFO:   bdinfo,
		Title: "Movie 2020 1080p MiniBD x264-CMCT",
	})
	for _, tg := range tags {
		if tg == "original_disc" {
			t.Errorf("② MiniBD（title 重编码词）不应产出 original_disc: %v", tags)
		}
	}

	// ③ MI 编码铁证优先（Black Snow 案防线）：MI+BDInfo 同时在场且
	// MI 明确编码 → 门剔除·结构通道不回加（Writing library 在 Video 段
	// ——:116 判据位·General 段走 generalReencoderDetected 压制前端词表）
	tags = inf.InferFull(TagInput{
		NFO:       bdinfo,
		Title:     "Movie 2020 1080p BluRay",
		MediaInfo: "General\nUnique ID : x\nVideo\nFormat : AVC\nWriting library : x264 core 164",
		Subtitle:  "*WCL原盘压制",
	})
	for _, tg := range tags {
		if tg == "original_disc" {
			t.Errorf("③ MI 编码铁证应剔除 original_disc（结构通道不得回加）: %v", tags)
		}
	}

	// ④ 文案通道保留：title 中文「原盘」+无 BDInfo → 仍产出（双通道并集）
	tags = inf.InferFull(TagInput{
		Title: "Movie 2020 2160p 原盘 HEVC-GRP",
	})
	hasOD = false
	for _, tg := range tags {
		if tg == "original_disc" {
			hasOD = true
		}
	}
	if !hasOD {
		t.Errorf("④ 文案通道（title 原盘字样）应保留产出: %v", tags)
	}
}
