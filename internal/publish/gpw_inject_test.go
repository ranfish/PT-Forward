package publish

import (
	"strings"
	"testing"

	"github.com/ranfish/pt-forward/internal/model"
	"github.com/ranfish/pt-forward/internal/titleparser"
)

// §59.462 附七: 建组字段三层兜底测试锚——DryRun 实证 meta 派生列
// 填充率低（314 颗 movie 仅 2 颗 english_title 非空）而 PTGen JSON 全在。
// 真实形态锚：Death Ship 1980（13城）——列全空+PTGen 全在的典型瘦行。
func TestGpwPublishInject_PTGenFallback(t *testing.T) {
	ptgenJSON := `{"chinese_title":"死亡船","foreign_title":"","translated_titles":"Death Ship","year":"1980",` +
		`"genre":["悬疑","惊悚","恐怖","冒险"],"introduction":"简介","imdb_url":"https://www.imdb.com/title/tt0080603/","imdb_id":"tt0080603",` +
		`"director":["艾尔文·拉考夫 Alvin Rakoff"],"cast":[{"name":"乔治·肯尼迪 George Kennedy"}]}`
	meta := &model.TorrentMetadata{
		// 派生列全空（DryRun 实证形态）——PTGen JSON 全在
		Category:        "category.movie",
		PTGenSourceJSON: ptgenJSON,
	}
	tp := titleparser.ParseTitleTech("Death Ship 1980 2160p UHD Blu-ray HEVC DTS-HD MA 5.1-B0MBARDiERS")

	extra := map[string]string{}
	var artists []model.PublishArtist
	var subs []string
	cfg := &model.PublishFormConfig{FormFields: map[string]string{
		"processing": "processing", "processing_other": "processing_other",
	}}
	form := map[string]string{}
	gpwPublishInject(cfg, form, meta, tp, 72528179936, extra, &artists, &subs)

	if extra["gpw_name"] != "Death Ship" {
		t.Errorf("gpw_name: %q（tp.MainTitle 兜底）", extra["gpw_name"])
	}
	if extra["gpw_subname"] != "死亡船" {
		t.Errorf("gpw_subname: %q（PTGen chinese_title 兜底）", extra["gpw_subname"])
	}
	if extra["gpw_year"] != "1980" {
		t.Errorf("gpw_year: %q", extra["gpw_year"])
	}
	if extra["gpw_tags"] != "mystery,thriller,horror,adventure" {
		t.Errorf("gpw_tags: %q（PTGen genre 中文→英文映射）", extra["gpw_tags"])
	}
	if extra["gpw_imdb"] == "" {
		t.Errorf("gpw_imdb 空（PTGen imdb_url 兜底）")
	}
	if extra["gpw_desc"] != "简介" {
		t.Errorf("gpw_desc: %q（PTGen introduction 兜底）", extra["gpw_desc"])
	}
	if extra["gpw_releasetype"] != "1" {
		t.Errorf("gpw_releasetype: %q", extra["gpw_releasetype"])
	}
	// 剧组四件套（SplitPersonName 拆分）
	if len(artists) == 0 || artists[0].Name != "Alvin Rakoff" || artists[0].SubName != "艾尔文·拉考夫" || artists[0].Role != "1" {
		t.Errorf("artists[0]: %+v（director Role=1）", artists[0])
	}
	if len(artists) < 2 || artists[1].Role != "6" {
		t.Errorf("artists cast Role=6 缺: n=%d", len(artists))
	}
	// 碟规格（67.5G → BD100——MediumCanonicalOf 标题启发式判原盘族）
	if form["processing"] != "Untouched" {
		t.Errorf("processing: %q（应 Untouched）", form["processing"])
	}
	if form["processing_other"] != "BD100" {
		t.Errorf("processing_other: %q（67.5G→BD100）", form["processing_other"])
	}
}

// §59.462 附八: 内容拦截分支锚——纯电影站放行族/拦截族/animation S/E 特判。
func TestGpwOnlyMovies(t *testing.T) {
	cases := []struct {
		cat     string
		title   string
		blocked bool
		desc    string
	}{
		{"category.movie", "Test 2020", false, "电影放行"},
		{"category.concert", "Live 2019", false, "现场演出放行"},
		{"category.short_film", "Short 2018", false, "短片放行"},
		{"category.animation", "千与千寻 2001", false, "动画电影放行（无 S/E）"},
		{"category.animation", "某动画 S01 2020", true, "动画剧拦截（S/E 信号）"},
		{"category.tv_series", "Show S01", true, "剧集拦截"},
		{"category.variety", "综艺 2023", true, "综艺拦截"},
		{"", "Unknown 2020", true, "空类目拦截（宁拦勿错）"},
	}
	for _, c := range cases {
		t.Run(c.desc, func(t *testing.T) {
			blocked, _ := gpwOnlyMovies(&model.TorrentMetadata{Category: c.cat, Title: c.title})
			if blocked != c.blocked {
				t.Errorf("cat=%q title=%q blocked=%v want %v", c.cat, c.title, blocked, c.blocked)
			}
		})
	}
}

// §59.462 附八: 碟规格边界值锚——size 门（<20GB 不投）+四档边界。
func TestGpwDiscSpec(t *testing.T) {
	gb := func(g float64) int64 { return int64(g * (1 << 30)) }
	cases := []struct {
		size int64
		want string
		desc string
	}{
		{0, "", "size=0（快照 miss）不投"},
		{gb(1), "", "1GB（误判原盘防御）不投"},
		{gb(19.9), "", "19.9GB 门内不投"},
		{gb(20), "BD25", "20GB 门上（最小合法原盘）BD25"},
		{gb(23), "BD25", "23GB（BD25 实体）BD25"},
		{gb(25.5), "BD25", "25.5 边界 BD25"},
		{gb(26), "BD50", "26GB BD50"},
		{gb(50), "BD50", "50GB BD50"},
		{gb(51), "BD50", "51 边界 BD50"},
		{gb(52), "BD66", "52GB BD66"},
		{gb(66), "BD66", "66GB BD66"},
		{gb(67), "BD66", "67 边界 BD66"},
		{gb(68), "BD100", "68GB BD100"},
		{gb(100), "BD100", "100GB BD100"},
		{gb(120), "BD100", "超规格取最近档 BD100"},
	}
	for _, c := range cases {
		t.Run(c.desc, func(t *testing.T) {
			if got := gpwDiscSpec(c.size); got != c.want {
				t.Errorf("size=%dGB got=%q want=%q", c.size/(1<<30), got, c.want)
			}
		})
	}
}

// §59.462 附九 → §59.707 修订: 截图质量门锚——数量/格式〔图床域检查已
// 摘除——站方部署版不校验 desc 图域（tid=123137 实证）·用户定案 A〕。
func TestGpwScreenshotGate(t *testing.T) {
	png3 := []string{
		"https://img104.pixhost.to/abc/shot1.png",
		"https://ptpimg.me/shot2.png",
		"https://img.pterclub.net/shot3.png?x=1", // query 剥除后判
	}
	if b, r := gpwScreenshotGate(png3); b {
		t.Errorf("数量+格式全过应放行: %s", r)
	}
	// 数量门
	if b, _ := gpwScreenshotGate(png3[:2]); !b {
		t.Error("2 张应拦（<3）")
	}
	if b, _ := gpwScreenshotGate(nil); !b {
		t.Error("0 张应拦")
	}
	// 格式门（jpeg → 拦+重截指引）
	jpg := []string{"https://ptpimg.me/a.png", "https://ptpimg.me/b.png", "https://ptpimg.me/c.jpg"}
	if b, r := gpwScreenshotGate(jpg); !b || !strings.Contains(r, "PNG") {
		t.Errorf("jpeg 应拦+含指引: b=%v r=%q", b, r)
	}
	// §59.707 修正〔用户指令〕: pixhost 全系域放行〔to/cc/st〕
	ccShots := []string{"https://img3.pixhost.cc/a.png", "https://img3.pixhost.cc/b.png", "https://img3.pixhost.cc/c.png"}
	if b, r := gpwScreenshotGate(ccShots); b {
		t.Errorf("pixhost.cc 域应放行〔§59.707 全系〕: b=%v r=%q", b, r)
	}
	stShots := []string{"https://img3.pixho.st/a.png", "https://img3.pixho.st/b.png", "https://img3.pixho.st/c.png"}
	if b, r := gpwScreenshotGate(stShots); b {
		t.Errorf("pixho.st 域应放行〔§59.707 全系〕: b=%v r=%q", b, r)
	}
	// 非白名单域仍拦〔非完全跳过〕
	bad := []string{"https://img.example.com/a.png", "https://ptpimg.me/b.png", "https://ptpimg.me/c.png"}
	if b, r := gpwScreenshotGate(bad); !b || !strings.Contains(r, "白名单") {
		t.Errorf("非白名单域应拦: b=%v r=%q", b, r)
	}
	// URL 不可解析
	ugly := []string{"not-a-url", "https://ptpimg.me/b.png", "https://ptpimg.me/c.png"}
	if b, _ := gpwScreenshotGate(ugly); !b {
		t.Error("URL 不可解析应拦")
	}
}

// §59.704 刀A: tags 空→"movie" 兜底锚——建组 tags ≥1 站方硬校验
// （Upload.php :150 count<1 拒）·genre 双源全空的无流派影片场景。
func TestGpwPublishInject_TagsFallback(t *testing.T) {
	meta := &model.TorrentMetadata{Category: "category.movie"} // genre 列+PTGen 均空
	tp := titleparser.ParseTitleTech("Some Obscure Film 2020 1080p Blu-ray H264-GRP")
	extra := map[string]string{}
	var artists []model.PublishArtist
	var subs []string
	gpwPublishInject(&model.PublishFormConfig{}, map[string]string{}, meta, tp, 0, extra, &artists, &subs)
	if extra["gpw_tags"] != "movie" {
		t.Errorf("gpw_tags 空应兜底 movie: %q", extra["gpw_tags"])
	}
}

// §59.704 刀A: gpw_image 三层兜底锚——Poster 列空时 PTGen poster_url
// 兜底（建组 image 必填——原单层来源缺口）。
func TestGpwPublishInject_PosterFallback(t *testing.T) {
	// 真实形态锚：列空+PTGen poster_url 在场
	ptgenJSON := `{"chinese_title":"某片","poster_url":"https://img1.doubanio.com/view/photo/l/public/p1234.jpg","imdb_url":"https://www.imdb.com/title/tt1234567/"}`
	meta := &model.TorrentMetadata{
		Category:        "category.movie",
		PTGenSourceJSON: ptgenJSON,
	}
	tp := titleparser.ParseTitleTech("Some Film 2020 1080p Blu-ray H264-GRP")
	extra := map[string]string{}
	var artists []model.PublishArtist
	var subs []string
	gpwPublishInject(&model.PublishFormConfig{}, map[string]string{}, meta, tp, 0, extra, &artists, &subs)
	if extra["gpw_image"] != "https://img1.doubanio.com/view/photo/l/public/p1234.jpg" {
		t.Errorf("gpw_image 应 PTGen poster_url 兜底: %q", extra["gpw_image"])
	}
}

// TestGpwFRDSRemuxGate §59.709 锚：站方规则「FRDS (Remux 允许)」——
// FRDS 组仅 Remux 放行〔Encode/原盘/未标注拦截·非 FRDS 全放行〕。
func TestGpwFRDSRemuxGate(t *testing.T) {
	// FRDS + Encode → 拦〔123138 删除实证形态〕
	m := &model.TorrentMetadata{Title: "刀不留人 1971 1080p x265 MNHD-FRDS", ReleaseGroup: "team.frds"}
	tp := titleparser.ParseTitleTech("刀不留人 1971 1080p x265 MNHD-FRDS")
	if blocked, reason := gpwFRDSRemuxGate(m, tp); !blocked || !strings.Contains(reason, "Remux 允许") {
		t.Errorf("FRDS+Encode 应拦: blocked=%v reason=%q", blocked, reason)
	}
	// FRDS + Remux → 放行
	m2 := &model.TorrentMetadata{Title: "Some Movie 2020 1080p Remux MNHD-FRDS", ReleaseGroup: "team.frds"}
	tp2 := titleparser.ParseTitleTech("Some Movie 2020 1080p BluRay Remux MNHD-FRDS")
	if blocked, _ := gpwFRDSRemuxGate(m2, tp2); blocked {
		t.Error("FRDS+Remux 应放行")
	}
	// FRDS + 原盘〔spec 空〕→ 拦〔123099 Untouched 实证〕
	m3 := &model.TorrentMetadata{Title: "Duplicity 2009 UHD BluRay x265 mUHD-FRDS", ReleaseGroup: ""}
	tp3 := titleparser.ParseTitleTech("Duplicity 2009 2160p UHD BluRay x265 mUHD-FRDS")
	if blocked, reason := gpwFRDSRemuxGate(m3, tp3); !blocked || !strings.Contains(reason, "原盘") {
		t.Errorf("FRDS+原盘 应拦含原盘: blocked=%v reason=%q", blocked, reason)
	}
	// 非 FRDS + Encode → 放行
	m4 := &model.TorrentMetadata{Title: "Some Movie 2020 1080p x265-GRP", ReleaseGroup: "team.other"}
	tp4 := titleparser.ParseTitleTech("Some Movie 2020 1080p BluRay x265-GRP")
	if blocked, _ := gpwFRDSRemuxGate(m4, tp4); blocked {
		t.Error("非 FRDS 应放行")
	}
}
