package publish

import (
	"testing"

	"github.com/ranfish/pt-forward/internal/model"
)

// §59.642 件②锚：发布侧 PTGen 缓存兜底——列空读 ptgen_source_json
// 结构化字段（内存态）·非空不覆盖（主源拓扑三要素：列胜）。

// ptgenCacheOf 构造 ptgen_source_json（PTGenSourceJSON 内嵌 PTGenResult）。
func ptgenCacheOf(douban, imdb string) string {
	if douban == "" && imdb == "" {
		return ""
	}
	return `{"chinese_title":"测试","douban_url":"` + douban + `","imdb_url":"` + imdb + `","raw_bbcode":"简介"}`
}

// F1：列双空+缓存双在场 → 双兜底命中（844102 形态）。
func TestApplyPTGenLinkFallback_BothEmpty(t *testing.T) {
	meta := &model.TorrentMetadata{
		PTGenSourceJSON: ptgenCacheOf("https://movie.douban.com/subject/37245631", "https://www.imdb.com/title/tt4214862"),
	}
	applyPTGenLinkFallback(meta)
	if meta.DoubanURL != "https://movie.douban.com/subject/37245631" {
		t.Errorf("F1: 豆瓣兜底未命中: %q", meta.DoubanURL)
	}
	if meta.IMDbURL != "https://www.imdb.com/title/tt4214862" {
		t.Errorf("F1: IMDb 兜底未命中: %q", meta.IMDbURL)
	}
}

// F2：列非空 → 不覆盖（置信度/可编辑性——列=终态层/用户层）。
func TestApplyPTGenLinkFallback_NonEmptyNoOverride(t *testing.T) {
	meta := &model.TorrentMetadata{
		DoubanURL:       "https://movie.douban.com/subject/1111111", // 列值（词条区人工确认）
		IMDbURL:         "https://www.imdb.com/title/tt2222222",
		PTGenSourceJSON: ptgenCacheOf("https://movie.douban.com/subject/9999999", "https://www.imdb.com/title/tt9999999"),
	}
	applyPTGenLinkFallback(meta)
	if meta.DoubanURL != "https://movie.douban.com/subject/1111111" {
		t.Errorf("F2: 豆瓣列被缓存覆盖: %q", meta.DoubanURL)
	}
	if meta.IMDbURL != "https://www.imdb.com/title/tt2222222" {
		t.Errorf("F2: IMDb 列被缓存覆盖: %q", meta.IMDbURL)
	}
}

// F3：单侧空单侧有 → 只兜空侧（部分命中形态）。
func TestApplyPTGenLinkFallback_Partial(t *testing.T) {
	meta := &model.TorrentMetadata{
		DoubanURL:       "https://movie.douban.com/subject/1111111",
		PTGenSourceJSON: ptgenCacheOf("https://movie.douban.com/subject/9999999", "https://www.imdb.com/title/tt4214862"),
	}
	applyPTGenLinkFallback(meta)
	if meta.DoubanURL != "https://movie.douban.com/subject/1111111" {
		t.Errorf("F3: 豆瓣非空被覆盖: %q", meta.DoubanURL)
	}
	if meta.IMDbURL != "https://www.imdb.com/title/tt4214862" {
		t.Errorf("F3: IMDb 空侧未兜底: %q", meta.IMDbURL)
	}
}

// F4：无缓存/nil meta → 零动作（维持现状）。
func TestApplyPTGenLinkFallback_NoCache(t *testing.T) {
	applyPTGenLinkFallback(nil) // nil 安全
	meta := &model.TorrentMetadata{DoubanURL: "", IMDbURL: ""}
	applyPTGenLinkFallback(meta)
	if meta.DoubanURL != "" || meta.IMDbURL != "" {
		t.Errorf("F4: 无缓存不应产生值: %q/%q", meta.DoubanURL, meta.IMDbURL)
	}
	badJSON := &model.TorrentMetadata{PTGenSourceJSON: "{not-json"}
	applyPTGenLinkFallback(badJSON)
	if badJSON.DoubanURL != "" || badJSON.IMDbURL != "" {
		t.Errorf("F4: 坏形态 JSON 不应产生值: %q/%q", badJSON.DoubanURL, badJSON.IMDbURL)
	}
}
