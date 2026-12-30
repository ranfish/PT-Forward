package publish

import (
	"testing"

	"github.com/ranfish/pt-forward/internal/model"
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
