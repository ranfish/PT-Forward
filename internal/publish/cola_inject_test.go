package publish

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/ranfish/pt-forward/internal/model"
	"github.com/ranfish/pt-forward/internal/titleparser"
)

// §59.841 锚：可乐发布注入——桥接组装/本地门/字段映射终表。

func colaTestFormConfig() *model.PublishFormConfig {
	return &model.PublishFormConfig{
		Framework: "cola",
		FormFields: map[string]string{
			"type":           "category",
			"medium":         "source",
			"standard":       "resolution",
			"codec":          "video_codec",
			"small_descr":    "subtitle",
			"description":    "description",
			"technical_info": "media_info",
			"screenshots":    "screenshots",
		},
	}
}

func colaTestMeta() *model.TorrentMetadata {
	return &model.TorrentMetadata{
		Title:      "Movie.2023.2160p.BluRay.REMUX.HDR.HEVC-GROUP",
		Category:   "category.movie",
		Screenshots: `["https://img.example/1.jpg","https://img.example/2.jpg","https://img.example/3.jpg"]`,
		DoubanURL:  "https://movie.douban.com/subject/1292052/",
		Tags:       `["tag.chinese_subtitle"]`,
		Poster:     "https://img9.doubanio.com/poster.jpg",
	}
}

func colaTestForm() map[string]string {
	return map[string]string{
		"category":   "movie",
		"source":     "Remux",
		"resolution": "2160p",
		"video_codec": "HEVC / H.265",
	}
}

// TestColaBuildPublish_Basic 完整组装：桥接字段/展示键/movie 显式
// release_scope:null/media_id 豆瓣归一。
func TestColaBuildPublish_Basic(t *testing.T) {
	meta := colaTestMeta()
	tp := titleparser.TechProfile{HDR: "DoVi", BitDepth: "10bit"}
	form := colaTestForm()

	raw, blockStatus, blockMsg := colaBuildPublish(colaTestFormConfig(), form, meta, tp, meta.Title)
	if blockStatus != "" {
		t.Fatalf("block: %s %s", blockStatus, blockMsg)
	}
	var p colaPublishPayload
	if err := json.Unmarshal([]byte(raw), &p); err != nil {
		t.Fatalf("parse bridge: %v", err)
	}
	if p.MediaID != "https://movie.douban.com/subject/1292052/" {
		t.Errorf("media_id=%q", p.MediaID)
	}
	if p.NewMedia != nil {
		t.Errorf("有标识不应带 new_media: %v", p.NewMedia)
	}
	if p.Metadata["source"] != "Remux" || p.Metadata["resolution"] != "2160p" {
		t.Errorf("jobs 产物: %v %v", p.Metadata["source"], p.Metadata["resolution"])
	}
	if p.Metadata["hdr"] != "Dolby Vision" {
		t.Errorf("hdr=%v（DoVi→Dolby Vision）", p.Metadata["hdr"])
	}
	if p.Metadata["subtitles"].([]interface{})[0] != "zh" {
		t.Errorf("subtitles=%v", p.Metadata["subtitles"])
	}
	// movie 显式 release_scope:null（契约要求）
	if v, ok := p.Metadata["release_scope"]; !ok || v != nil {
		t.Errorf("release_scope 应显式 null: %v ok=%v", v, ok)
	}
	// 展示键（DryRun 可见）
	if form["cola_category"] != "movie" || form["cola_media_ref"] != p.MediaID {
		t.Errorf("展示键: %q %q", form["cola_category"], form["cola_media_ref"])
	}
	if form["cola_screenshots_n"] != "3" {
		t.Errorf("cola_screenshots_n=%q", form["cola_screenshots_n"])
	}
}

// TestColaBuildPublish_ScreenshotGate 截图门（wiki ≥3 硬规则）：
// 2 张/非 http 直链 → ineligible。
func TestColaBuildPublish_ScreenshotGate(t *testing.T) {
	cfg, form, tp := colaTestFormConfig(), colaTestForm(), titleparser.TechProfile{}

	meta2 := colaTestMeta()
	meta2.Screenshots = `["https://a.example/1.jpg","https://a.example/2.jpg"]`
	if _, s, m := colaBuildPublish(cfg, form, meta2, tp, meta2.Title); s != "ineligible" || !strings.Contains(m, "3 张截图") {
		t.Errorf("2 张应拦: %s %s", s, m)
	}

	metaLocal := colaTestMeta()
	metaLocal.Screenshots = `["/local/1.png","/local/2.png","/local/3.png"]`
	if _, s, m := colaBuildPublish(cfg, form, metaLocal, tp, metaLocal.Title); s != "ineligible" {
		t.Errorf("非 http 直链应拦: %s %s", s, m)
	}

	metaDup := colaTestMeta()
	metaDup.Screenshots = `["https://a.example/1.jpg","https://a.example/1.jpg","https://a.example/2.jpg","https://a.example/3.jpg"]`
	if _, s, _ := colaBuildPublish(cfg, form, metaDup, tp, metaDup.Title); s != "" {
		t.Errorf("4 张（1 重复）去重后 3 张应过门: %s", s)
	}
}

// TestColaBuildPublish_VarietyBlocked 综艺五键无数据源 → ineligible（用户定案）。
func TestColaBuildPublish_VarietyBlocked(t *testing.T) {
	form := colaTestForm()
	form["category"] = "variety"
	if _, s, m := colaBuildPublish(colaTestFormConfig(), form, colaTestMeta(), titleparser.TechProfile{}, ""); s != "ineligible" || !strings.Contains(m, "variety") {
		t.Errorf("variety 应拦: %s %s", s, m)
	}
}

// TestColaBuildPublish_CategoryEmpty type 域空 → failed（空态三问显式报错）。
func TestColaBuildPublish_CategoryEmpty(t *testing.T) {
	form := colaTestForm()
	delete(form, "category")
	if _, s, m := colaBuildPublish(colaTestFormConfig(), form, colaTestMeta(), titleparser.TechProfile{}, ""); s != "failed" || !strings.Contains(m, "分类") {
		t.Errorf("空 category 应显式报错: %s %s", s, m)
	}
}

// TestColaBuildPublish_TVScope tv 四键 scope（season 归一提取）。
func TestColaBuildPublish_TVScope(t *testing.T) {
	form := colaTestForm()
	form["category"] = "tv"
	tp := titleparser.TechProfile{SeasonEpisode: "S02E01"}
	_, s, m := colaBuildPublish(colaTestFormConfig(), form, colaTestMeta(), tp, "")
	if s != "" {
		t.Fatalf("block: %s %s", s, m)
	}
	// 从展示键断言（scope JSON）
	var scope map[string]interface{}
	if err := json.Unmarshal([]byte(form["cola_release_scope"]), &scope); err != nil {
		t.Fatalf("parse scope: %v", err)
	}
	if scope["category"] != "tv" || scope["scope"] != "complete" || scope["season"] != "2" {
		t.Errorf("tv scope=%v", scope)
	}
	if scope["episodes"] != nil {
		t.Errorf("complete 形态 episodes 应 null: %v", scope["episodes"])
	}
}

// TestColaBuildPublish_AnimeScope 动画五键（剧场版→anime_type=movie 且
// season/episodes 恒 null）。
func TestColaBuildPublish_AnimeScope(t *testing.T) {
	form := colaTestForm()
	form["category"] = "anime"
	meta := colaTestMeta()
	meta.Title = "千与千寻 剧场版 2001"
	tp := titleparser.TechProfile{RawTitle: meta.Title, SeasonEpisode: "S01"}
	_, s, _ := colaBuildPublish(colaTestFormConfig(), form, meta, tp, "")
	if s != "" {
		t.Fatalf("block: %s", s)
	}
	var scope map[string]interface{}
	if err := json.Unmarshal([]byte(form["cola_release_scope"]), &scope); err != nil {
		t.Fatalf("parse scope: %v", err)
	}
	if scope["category"] != "anime" || scope["anime_type"] != "movie" {
		t.Errorf("anime scope=%v", scope)
	}
	if scope["season"] != nil || scope["episodes"] != nil {
		t.Errorf("剧场版 season/episodes 应恒 null: %v", scope)
	}
}

// TestColaBuildPublish_NewMedia 无标识 → new_media+other（逻辑死锁定案）。
func TestColaBuildPublish_NewMedia(t *testing.T) {
	meta := colaTestMeta()
	meta.DoubanURL = ""
	meta.ChineseTitle = "某冷门作品"
	meta.PTGenSourceJSON = `{"chinese_title":"某冷门作品","introduction":"简介内容"}`
	raw, s, _ := colaBuildPublish(colaTestFormConfig(), colaTestForm(), meta, titleparser.TechProfile{MainTitle: "Some.Obscure"}, "")
	if s != "" {
		t.Fatalf("block: %s", s)
	}
	var p colaPublishPayload
	if err := json.Unmarshal([]byte(raw), &p); err != nil {
		t.Fatalf("parse: %v", err)
	}
	if p.MediaID != "" {
		t.Errorf("无标识不应有 media_id: %q", p.MediaID)
	}
	if p.NewMedia["category"] != "other" {
		t.Errorf("new_media category=%v（无标识唯一合法形态 other）", p.NewMedia["category"])
	}
	if p.NewMedia["title"] != "某冷门作品" {
		t.Errorf("title=%v（中文列优先）", p.NewMedia["title"])
	}
	if p.NewMedia["synopsis"] != "简介内容" {
		t.Errorf("synopsis=%v", p.NewMedia["synopsis"])
	}
	if _, has := p.NewMedia["poster_url"]; !has { // https 豆瓣海报
		t.Errorf("poster_url 应在（https）: %v", p.NewMedia)
	}
}

// TestColaBuildPublish_NewMediaNoTitle 连 title 都缺 → failed 显式报错。
func TestColaBuildPublish_NewMediaNoTitle(t *testing.T) {
	meta := colaTestMeta()
	meta.DoubanURL = ""
	if _, s, m := colaBuildPublish(colaTestFormConfig(), colaTestForm(), meta, titleparser.TechProfile{}, ""); s != "failed" || !strings.Contains(m, "new_media") {
		t.Errorf("title 缺应报错: %s %s", s, m)
	}
}

// TestColaHDRValue hdr 终表（用户定案：裸 HDR→HDR10；10bit 兜底）。
func TestColaHDRValue(t *testing.T) {
	cases := []struct {
		hdr, bitDepth, want string
	}{
		{"DoVi", "10bit", "Dolby Vision"},
		{"DoVi HDR", "10bit", "Dolby Vision + HDR10"},
		{"DoVi HDR10+", "10bit", "Dolby Vision + HDR10+"},
		{"HDR10+", "10bit", "HDR10+"},
		{"HDR", "", "HDR10"},  // 裸 HDR 词形（用户定案）
		{"HDR10", "", "HDR10"},
		{"HDR Vivid", "", "HDR Vivid"},
		{"HLG", "", "HLG"},
		{"SDR", "8bit", "SDR"},
		{"", "10bit", "10bit"}, // 无 HDR+10bit
		{"", "8bit", ""},       // miss 省略
		{"", "", ""},
	}
	for _, c := range cases {
		if got := colaHDRValue(titleparser.TechProfile{HDR: c.hdr, BitDepth: c.bitDepth}); got != c.want {
			t.Errorf("hdr=%q bit=%q: got %q want %q", c.hdr, c.bitDepth, got, c.want)
		}
	}
}

// TestColaAudioTracks MI 音轨级解析（Format+Channel(s)→"DTS-HD MA 5.1"
// 形态）+MI 缺派生列单值兜底。
func TestColaAudioTracks(t *testing.T) {
	mi := "General\nComplete name : x.mkv\nVideo\nFormat : HEVC\nAudio #1\nFormat : DTS-HD MA\nChannel(s) : 6 channels\nAudio #2\nFormat : AAC\nChannel(s) : 2 channels"
	got := colaAudioTracks(mi, titleparser.TechProfile{})
	if len(got) != 2 || got[0] != "DTS-HD MA 5.1" || got[1] != "AAC 2.0" {
		t.Errorf("MI tracks=%v", got)
	}

	// 兜底：无 MI→派生列单值（codec+tech+channels）
	tp := titleparser.TechProfile{AudioCodec: "TrueHD", AudioTechnology: "Atmos", AudioChannels: "7.1"}
	got2 := colaAudioTracks("", tp)
	if len(got2) != 1 || got2[0] != "TrueHD Atmos 7.1" {
		t.Errorf("fallback=%v", got2)
	}
}

// TestColaSubtitleCodes zh/en tag 键+ja MI Text 语言。
func TestColaSubtitleCodes(t *testing.T) {
	meta := &model.TorrentMetadata{
		Tags:       `["tag.english_subtitle","tag.chinese_subtitle"]`,
		MediaInfo:  "Text\nLanguage : Japanese",
	}
	got := colaSubtitleCodes(meta)
	if len(got) != 3 || got[0] != "zh" || got[1] != "en" || got[2] != "ja" {
		t.Errorf("subs=%v", got)
	}
}

// TestColaReleaseGroupOf 列剥壳/NOGROUP 不投→tp 回落/超长截断。
func TestColaReleaseGroupOf(t *testing.T) {
	if v := colaReleaseGroupOf(&model.TorrentMetadata{ReleaseGroup: "team.FROGWeb"}, titleparser.TechProfile{}); v != "FROGWeb" {
		t.Errorf("剥壳: %q", v)
	}
	if v := colaReleaseGroupOf(&model.TorrentMetadata{ReleaseGroup: "NOGROUP"}, titleparser.TechProfile{ReleaseGroup: "FRDS"}); v != "FRDS" {
		t.Errorf("NOGROUP 回落 tp: %q", v)
	}
	if v := colaReleaseGroupOf(&model.TorrentMetadata{ReleaseGroup: "team.other"}, titleparser.TechProfile{}); v != "" {
		t.Errorf("other 不投: %q", v)
	}
	long := strings.Repeat("G", 70)
	if v := colaReleaseGroupOf(&model.TorrentMetadata{ReleaseGroup: long}, titleparser.TechProfile{}); len([]rune(v)) != 64 {
		t.Errorf("≤64 截断: %d", len([]rune(v)))
	}
}

// TestColaMediaReferenceOf 豆瓣（URL/裸 ID）/IMDb（tt 边界）/TMDb 归一。
func TestColaMediaReferenceOf(t *testing.T) {
	cases := []struct {
		name, douban, imdb, tmdb, want string
	}{
		{"豆瓣 URL", "https://movie.douban.com/subject/1292052/", "", "", "https://movie.douban.com/subject/1292052/"},
		{"豆瓣裸 ID", "1292052", "", "", "https://movie.douban.com/subject/1292052/"},
		{"IMDb URL（https 含 tt 不误匹配）", "", "https://www.imdb.com/title/tt0111161/", "", "tt0111161"},
		{"TMDb 归一", "", "", "https://www.themoviedb.org/movie/550-fight-club", "https://www.themoviedb.org/movie/550-fight-club"},
		{"全空", "", "", "", ""},
	}
	for _, c := range cases {
		meta := &model.TorrentMetadata{DoubanURL: c.douban, IMDbURL: c.imdb, TMDbURL: c.tmdb}
		if got := colaMediaReferenceOf(meta); got != c.want {
			t.Errorf("%s: got %q want %q", c.name, got, c.want)
		}
	}
}

// TestColaSeasonNumberOf 季归一（S01E03→1/S2→2/miss 空）。
func TestColaSeasonNumberOf(t *testing.T) {
	cases := []struct{ in, want string }{
		{"S01E03", "1"}, {"S02", "2"}, {"S2E5", "2"}, {"S00", ""}, {"E03", ""}, {"", ""},
	}
	for _, c := range cases {
		if got := colaSeasonNumberOf(c.in); got != c.want {
			t.Errorf("colaSeasonNumberOf(%q)=%q want %q", c.in, got, c.want)
		}
	}
}
