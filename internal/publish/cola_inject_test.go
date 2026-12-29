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

	raw, blockStatus, blockMsg := colaBuildPublish(colaTestFormConfig(), form, meta, tp,
		&colaMediaLookup{Done: true, Found: true, MediaID: "rc151722", Category: "movie"})
	if blockStatus != "" {
		t.Fatalf("block: %s %s", blockStatus, blockMsg)
	}
	var p colaPublishPayload
	if err := json.Unmarshal([]byte(raw), &p); err != nil {
		t.Fatalf("parse bridge: %v", err)
	}
	// §59.841 附: 预查命中 → media_id=rc（站内 ID·非外部引用直投）
	if p.MediaID != "rc151722" {
		t.Errorf("media_id=%q（预查命中应投 rc）", p.MediaID)
	}
	if p.NewMedia != nil {
		t.Errorf("预查命中不应带 new_media: %v", p.NewMedia)
	}
	if form["cola_category_site"] != "" {
		t.Errorf("category 一致（movie=movie）不应预警: %q", form["cola_category_site"])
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
	if form["cola_category"] != "movie" || form["cola_media_ref"] != "rc151722" {
		t.Errorf("展示键: %q %q", form["cola_category"], form["cola_media_ref"])
	}
	if form["cola_screenshots_n"] != "3" {
		t.Errorf("cola_screenshots_n=%q", form["cola_screenshots_n"])
	}
}

// TestColaBuildPublish_ScreenshotGate 截图门（§59.841 附二·Web 04 步反转：
// ≥1 张可嵌简介即"内容简介已包含图片"——零张拦；2 张过截图门）。
func TestColaBuildPublish_ScreenshotGate(t *testing.T) {
	cfg, form, tp := colaTestFormConfig(), colaTestForm(), titleparser.TechProfile{}
	found := &colaMediaLookup{Found: true, MediaID: "rc1", Category: "movie"}

	meta0 := colaTestMeta()
	meta0.Screenshots = `[]`
	if _, s, m := colaBuildPublish(cfg, form, meta0, tp, found); s != "ineligible" || !strings.Contains(m, "截图") {
		t.Errorf("零张应拦: %s %s", s, m)
	}

	metaLocal := colaTestMeta()
	metaLocal.Screenshots = `["/local/1.png","/local/2.png"]`
	if _, s, m := colaBuildPublish(cfg, form, metaLocal, tp, found); s != "ineligible" {
		t.Errorf("非 http 直链应拦: %s %s", s, m)
	}

	meta1 := colaTestMeta()
	meta1.Screenshots = `["https://a.example/1.jpg"]`
	if _, s, _ := colaBuildPublish(cfg, form, meta1, tp, found); s != "" {
		t.Errorf("1 张应过门（内容含图即免 3 张地址）: %s", s)
	}

	metaDup := colaTestMeta()
	metaDup.Screenshots = `["https://a.example/1.jpg","https://a.example/1.jpg","https://a.example/2.jpg","https://a.example/3.jpg"]`
	// 预查命中（防 identifiers→new_media 剧组拦截——本测试聚焦截图门）
	if _, s, _ := colaBuildPublish(cfg, form, metaDup, tp,
		&colaMediaLookup{Found: true, MediaID: "rc1", Category: "movie"}); s != "" {
		t.Errorf("4 张（1 重复）去重后 3 张应过门: %s", s)
	}
}

// TestColaBuildPublish_VarietyBlocked 综艺五键无数据源 → ineligible（用户定案）。
func TestColaBuildPublish_VarietyBlocked(t *testing.T) {
	form := colaTestForm()
	form["category"] = "variety"
	if _, s, m := colaBuildPublish(colaTestFormConfig(), form, colaTestMeta(), titleparser.TechProfile{}, nil); s != "ineligible" || !strings.Contains(m, "variety") {
		t.Errorf("variety 应拦: %s %s", s, m)
	}
}

// TestColaBuildPublish_CategoryEmpty type 域空 → failed（空态三问显式报错）。
func TestColaBuildPublish_CategoryEmpty(t *testing.T) {
	form := colaTestForm()
	delete(form, "category")
	if _, s, m := colaBuildPublish(colaTestFormConfig(), form, colaTestMeta(), titleparser.TechProfile{}, nil); s != "failed" || !strings.Contains(m, "分类") {
		t.Errorf("空 category 应显式报错: %s %s", s, m)
	}
}

// TestColaBuildPublish_TVScope tv 四键 scope（season 归一提取）。
func TestColaBuildPublish_TVScope(t *testing.T) {
	form := colaTestForm()
	form["category"] = "tv"
	tp := titleparser.TechProfile{SeasonEpisode: "S02E01"}
	_, s, m := colaBuildPublish(colaTestFormConfig(), form, colaTestMeta(), tp,
		&colaMediaLookup{Done: true, Found: true, MediaID: "rc100", Category: "tv"})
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
	_, s, _ := colaBuildPublish(colaTestFormConfig(), form, meta, tp,
		&colaMediaLookup{Found: true, MediaID: "rc9", Category: "anime"})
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
	raw, s, _ := colaBuildPublish(colaTestFormConfig(), colaTestForm(), meta, titleparser.TechProfile{MainTitle: "Some.Obscure"}, nil)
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
	if _, s, m := colaBuildPublish(colaTestFormConfig(), colaTestForm(), meta, titleparser.TechProfile{}, nil); s != "failed" || !strings.Contains(m, "new_media") {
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

// TestColaSeasonRangeOf 季范围（§59.841 附·Web 表单范围语法——
// 单季/多季合集/miss）。
func TestColaSeasonRangeOf(t *testing.T) {
	cases := []struct{ in, want string }{
		{"S01E03", "1"}, {"S02", "2"}, {"S2E5", "2"}, {"S00", ""}, {"E03", ""}, {"", ""},
		{"S01-S02", "1-2"},  // 多季合集（§59.424 全系列形态→范围）
		{"S01-S03", "1-3"},
		{"S02-S01", "1-2"},  // 逆序归一
		{"S01E03-E05", "1"}, // E 无 S 前缀不计
	}
	for _, c := range cases {
		if got := colaSeasonRangeOf(c.in); got != c.want {
			t.Errorf("colaSeasonRangeOf(%q)=%q want %q", c.in, got, c.want)
		}
	}
}

// TestColaBuildPublish_LookupMissFullBuild §59.841 附: 预查未命中+标识在场
// → new_media 完整建档（非 other 分支必填全在场：标识/directors/actors/
// synopsis/poster/metadata_source 成对）。
func TestColaBuildPublish_LookupMissFullBuild(t *testing.T) {
	meta := &model.TorrentMetadata{
		Title:      "Some.Show.S02.2024.1080p.WEB-DL.x264-GROUP",
		Category:   "category.tv_series",
		ChineseTitle: "某剧集",
		Screenshots: `["https://img.example/1.jpg","https://img.example/2.jpg","https://img.example/3.jpg"]`,
		DoubanURL:  "https://movie.douban.com/subject/36749573/",
		Poster:     "https://img9.doubanio.com/p.jpg",
		PTGenSourceJSON: `{"chinese_title":"某剧集","introduction":"剧集简介","director":["导演甲","导演乙"],` +
			`"cast":[{"name":"演员A","character":"角色A"},{"name":"演员B","character":""}],"year":"2024"}`,
	}
	form := map[string]string{"category": "tv"}
	tp := titleparser.TechProfile{Year: "2024", SeasonEpisode: "S02"}

	raw, s, m := colaBuildPublish(colaTestFormConfig(), form, meta, tp,
		&colaMediaLookup{Done: true, Found: false})
	if s != "" {
		t.Fatalf("block: %s %s", s, m)
	}
	var p colaPublishPayload
	if err := json.Unmarshal([]byte(raw), &p); err != nil {
		t.Fatalf("parse: %v", err)
	}
	if p.MediaID != "" {
		t.Errorf("预查未命中不应投 media_id: %q", p.MediaID)
	}
	nm := p.NewMedia
	if nm == nil {
		t.Fatal("new_media 应在场")
	}
	if nm["category"] != "tv" {
		t.Errorf("category=%v（本地判定）", nm["category"])
	}
	if nm["douban_id"] != "36749573" {
		t.Errorf("douban_id=%v", nm["douban_id"])
	}
	if nm["metadata_source"] != "douban" || nm["metadata_source_id"] != "36749573" {
		t.Errorf("metadata_source 成对: %v/%v", nm["metadata_source"], nm["metadata_source_id"])
	}
	dirs, _ := nm["directors"].([]interface{})
	if len(dirs) != 2 || dirs[0] != "导演甲" {
		t.Errorf("directors=%v", nm["directors"])
	}
	actors, _ := nm["actors"].([]interface{})
	if len(actors) != 2 {
		t.Fatalf("actors=%v（键在·可空数组）", nm["actors"])
	}
	a0 := actors[0].(map[string]interface{})
	if a0["name"] != "演员A" || a0["character"] != "角色A" {
		t.Errorf("actor[0]=%v", a0)
	}
	a1 := actors[1].(map[string]interface{})
	if a1["character"] != nil {
		t.Errorf("空 character 应 null: %v", a1)
	}
	if nm["synopsis"] != "剧集简介" || nm["poster_url"] != "https://img9.doubanio.com/p.jpg" {
		t.Errorf("synopsis/poster: %v/%v", nm["synopsis"], nm["poster_url"])
	}
	if nm["year"].(float64) != 2024 {
		t.Errorf("year=%v", nm["year"])
	}
	if form["cola_media_ref"] != "new_media:tv" {
		t.Errorf("展示键: %q", form["cola_media_ref"])
	}
}

// TestColaBuildPublish_LookupMissNoDirectors §59.841 附: 预查未命中+剧组
// 缺失 → ineligible 拦（修正原「回退 other」定案：scope 一致性——
// scope.category 与 new_media.category 不一致触发站方 mismatch 拒收）。
func TestColaBuildPublish_LookupMissNoDirectors(t *testing.T) {
	meta := colaTestMeta() // 有豆瓣 URL·无 PTGenSourceJSON（剧组缺）
	raw, s, m := colaBuildPublish(colaTestFormConfig(), colaTestForm(), meta, titleparser.TechProfile{}, &colaMediaLookup{Done: true})
	_ = raw
	if s != "ineligible" || !strings.Contains(m, "导演") {
		t.Errorf("剧组缺失应拦: %s %s", s, m)
	}
}

// TestColaBuildPublish_CategoryMismatch §59.841 附: 预查命中但站内
// category 与本地判定不一致 → cola_category_site 预警键（DryRun 可见·
// 站方 scope_category_mismatch 前置）。
func TestColaBuildPublish_CategoryMismatch(t *testing.T) {
	form := colaTestForm()
	form["category"] = "tv"
	raw, s, _ := colaBuildPublish(colaTestFormConfig(), form, colaTestMeta(),
		titleparser.TechProfile{}, &colaMediaLookup{Found: true, MediaID: "rc7", Category: "movie"})
	if s != "" {
		t.Fatalf("预警非拦截: %s", s)
	}
	_ = raw
	if form["cola_category_site"] != "movie" {
		t.Errorf("预警键: %q", form["cola_category_site"])
	}
}

// TestColaIntroQuote §59.841 附二: 内容四段结构（声明[quote]→简介海报
// [img] 原位保留→正文[quote]→截图[img] 尾块——"简介本身就是
// [img]海报[/img]\n简介正文，将简介正文 quote 就行"）。
func TestColaIntroQuote(t *testing.T) {
	// ① 完整形态：声明+海报行+正文+尾部截图
	descr := "[quote]声明内容[/quote]\n\n[img]https://poster.example/p.jpg[/img]\n简介正文第一行\n简介第二行\n\n[img]https://shot.example/1.jpg[/img]\n[img]https://shot.example/2.jpg[/img]"
	got := colaIntroQuote(descr)
	want := "[quote]声明内容[/quote]\n\n[img]https://poster.example/p.jpg[/img]\n\n[quote]简介正文第一行\n简介第二行[/quote]\n\n[img]https://shot.example/1.jpg[/img]\n[img]https://shot.example/2.jpg[/img]"
	if got != want {
		t.Errorf("① 完整形态:\ngot:\n%q\nwant:\n%q", got, want)
	}
	// ② 无声明形态
	got2 := colaIntroQuote("[img]https://p.example/p.jpg[/img]\n简介正文\n\n[img]https://shot.example/1.jpg[/img]")
	want2 := "[img]https://p.example/p.jpg[/img]\n\n[quote]简介正文[/quote]\n\n[img]https://shot.example/1.jpg[/img]"
	if got2 != want2 {
		t.Errorf("② 无声明: got %q want %q", got2, want2)
	}
	// ③ 无截图形态
	got3 := colaIntroQuote("[quote]声明[/quote]\n\n[img]https://p.example/p.jpg[/img]\n简介")
	want3 := "[quote]声明[/quote]\n\n[img]https://p.example/p.jpg[/img]\n\n[quote]简介[/quote]"
	if got3 != want3 {
		t.Errorf("③ 无截图: got %q want %q", got3, want3)
	}
	// ④ 纯简介无海报（异常态——正文直接包 quote）
	if got4 := colaIntroQuote("简介正文"); got4 != "[quote]简介正文[/quote]" {
		t.Errorf("④ 纯简介: got %q", got4)
	}
	// ⑤ 尾部截图块前的空行分隔不误吞（回扫跨空行）
	got5 := colaIntroQuote("[quote]声明[/quote]\n\n[img]https://p.example/p.jpg[/img]\n正文\n\n\n[img]https://s.example/1.jpg[/img]")
	want5 := "[quote]声明[/quote]\n\n[img]https://p.example/p.jpg[/img]\n\n[quote]正文[/quote]\n\n[img]https://s.example/1.jpg[/img]"
	if got5 != want5 {
		t.Errorf("⑤ 空行分隔: got %q want %q", got5, want5)
	}
}
