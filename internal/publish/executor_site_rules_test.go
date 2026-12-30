package publish

import (
	"context"
	"testing"

	"github.com/ranfish/pt-forward/internal/model"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)


// TestCsptCategoryBlocked §财神通知锚: 管理组不拦/普通等级动漫放行/
// 儿童放行/非动漫非儿童拦/非财神站不拦。
func TestCsptCategoryBlocked(t *testing.T) {
	staffSite := &model.Site{Domain: "cspt.top", Name: "财神", UserClass: "Uploader"}
	normalSite := &model.Site{Domain: "cspt.top", Name: "财神", UserClass: "Power User"}
	otherSite := &model.Site{Domain: "other.com", Name: "其他", UserClass: "User"}

	animationMeta := &model.TorrentMetadata{Category: "category.animation"}
	movieMeta := &model.TorrentMetadata{Category: "category.movie"}
	childMeta := &model.TorrentMetadata{Category: "category.movie",
		Description: "◎类　　别　　儿童 / 喜剧 / 动画"}

	cases := []struct {
		name   string
		site   *model.Site
		meta   *model.TorrentMetadata
		wantB  bool
	}{
		{"管理组(Uploader)不拦", staffSite, movieMeta, false},
		{"管理组(Retiree)不拦", &model.Site{Domain: "cspt.top", UserClass: "Retiree"}, movieMeta, false},
		{"管理组(Staff Leader)不拦", &model.Site{Domain: "cspt.top", UserClass: "Staff Leader"}, movieMeta, false},
		{"普通等级+动漫放行", normalSite, animationMeta, false},
		{"普通等级+儿童放行", normalSite, childMeta, false},
		{"普通等级+非动漫非儿童拦", normalSite, movieMeta, true},
		{"普通等级(Peasant)+电影拦", &model.Site{Domain: "cspt.top", UserClass: "Peasant"}, movieMeta, true},
		{"普通等级空等级拦（保守）", &model.Site{Domain: "cspt.top", UserClass: ""}, movieMeta, true},
		{"非财神站不拦", otherSite, movieMeta, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			blocked, reason := csptCategoryBlocked(c.site, c.meta)
			if blocked != c.wantB {
				t.Errorf("blocked=%v want %v (reason=%q)", blocked, c.wantB, reason)
			}
			if blocked && reason == "" {
				t.Error("拦截时 reason 不应为空")
			}
		})
	}
}

// TestSSDGroupBlocked §59.843 锚: 不可说小组禁发门——特化 13 组/源站
// 单向 4 站族变体/放行族/空态/大小写/整词防误伤（九态）。
// 语义模型：组名级/互斥级本质拦源站（组名→站点→出生地·不管来源站）。
func TestSSDGroupBlocked(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&model.TorrentMetadata{}, &model.ReleaseGroupMapping{}); err != nil {
		t.Fatal(err)
	}
	// 映射资产：HDHWEB→家园（族变体·不在特化清单——源站单向通道验证）；
// YingWEB→影（族变体——影不在源站单向名单〔特化清单有 Ying 但无 YingWEB〕
	// → 族变体经源站单向不拦·走特化 Ying 整词——防误伤验证）；HDCTV→瓷器
	// （非名单站映射——放行通道）；CMCTV→不可说（自家官组·放行——回流
	// 由规则⑥管·本函数不管）
	for _, m := range []model.ReleaseGroupMapping{
		{GroupName: "HDHWEB", Domain: "hdhome.org", SiteName: "家园", IsOfficial: true},
		{GroupName: "YingWEB", Domain: "star-space.net", SiteName: "影", IsOfficial: true},
		{GroupName: "HDCTV", Domain: "hdwing.org", SiteName: "瓷器", IsOfficial: true},
		{GroupName: "CMCTV", Domain: "springsunday.net", SiteName: "不可说", IsOfficial: true},
	} {
		if err := db.Create(&m).Error; err != nil {
			t.Fatal(err)
		}
	}
	e := &PublishExecutor{db: db}
	ctx := context.Background()

	cases := []struct {
		name  string
		title string
		wantB bool
	}{
		{"特化·无站组(Eleph·禁发格式升级)", "Movie 2024 1080p WEB-DL x264-Eleph", true},
		{"特化·无站组(BMDru)", "Movie 2024 1080p WEB-DL H264-BMDru", true},
		{"特化·官组组名(13city·全局无)", "Movie 2024 1080p BluRay x264-13city", true},
		{"特化·官组组名(FRDS)", "Lost S02 1080p BluRay x264-FRDS", true},
		{"特化·不受信站(UBits)", "Movie 2024 1080p WEB-DL AAC-UBits", true},
		{"特化·特例token(YTS.MX)", "Movie 2024 1080p WEB-DL x264-YTS.MX", true},
		{"特化·特例token(VCB-Studio)", "Anime 2024 1080p BDRip x264-VCB-Studio", true},
		{"源站单向·族变体(HDHWEB→家园)", "Show S01 1080p WEB-DL H264-HDHWEB", true},
		{"放行·自家官组(CMCTV→不可说)", "Film 2024 2160p WEB-DL DV HDR H265-CMCTV", false},
		{"放行·非名单站映射(HDCTV→瓷器)", "Film 2024 1080p BluRay DTS-HD-HDCTV", false},
		{"放行·非名单站族变体(YingWEB→影)", "Drama 2024 1080p WEB-DL AAC-YingWEB", false},
		{"放行·整词防误伤(DreamRu≠Dream)", "Anime 2024 1080p BDRip x264-DreamRu", false},
		{"空态·无组名", "No Group Movie 2024", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			blocked, reason := e.ssdGroupBlocked(ctx, &model.TorrentMetadata{Title: c.title})
			if blocked != c.wantB {
				t.Errorf("blocked=%v want %v (reason=%q)", blocked, c.wantB, reason)
			}
			if blocked && reason == "" {
				t.Error("拦截时 reason 不应为空")
			}
		})
	}
	// 大小写不敏感（EqualFold·站方种审脚本第二批语义）
	if blocked, _ := e.ssdGroupBlocked(ctx, &model.TorrentMetadata{Title: "Movie 2024 x264-eleph"}); !blocked {
		t.Error("小写 eleph 应拦（EqualFold）")
	}
	// 空态·nil meta 不 panic
	if blocked, _ := e.ssdGroupBlocked(ctx, nil); blocked {
		t.Error("nil meta 不拦")
	}
}
