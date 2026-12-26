package adapter

import (
	"testing"

	"github.com/ranfish/pt-forward/internal/model"
)

// §59.811: 憨憨详情页实录形态——无 h1、促销徽章为多 class
// (class="promotion-tag promotion-tag-free")，页面还带 <style> tailwindcss
// 类声明与 spstate 筛选下拉（含"2x免费"选项文案）。

const hhanclubTailwindStyle = `<style type="text/tailwindcss">
.promotion-tag { @apply !text-[#FFFFFF] text-[12px] px-[5px] !rounded-md py-[2px]; }
.promotion-tag-free { @apply bg-[#1FABB4]; }
.promotion-tag-50 { @apply bg-[#87B05D]; }
.promotion-tag-30 { @apply bg-[#2C86DA]; }
.promotion-tag-2xfree { @apply bg-[#109e61]; }
</style>`

const hhanclubFilterSelect = `<select name="spstate">
<option value="0">全部</option><option value="1">普通</option><option value="2">免费</option>
<option value="3">2X</option><option value="4">2x免费</option><option value="5">50%</option>
<option value="6">2X 50%</option>
</select>`

func hhanClubConfig() *model.SiteConfig {
	return &model.SiteConfig{Domain: "hhanclub.net"}
}

// 非免费种（真实 230482 形态）：style 类声明 + 筛选下拉 "2x免费" + 购买免费按钮
// 均不是本种促销状态——必须判 NONE。
func TestDetectDiscountHHanClub_NonFreeWithChromeNoise(t *testing.T) {
	html := `<html><head>` + hhanclubTailwindStyle + `</head><body>` +
		hhanclubFilterSelect +
		`<div class='leading-6'><a class='btn-basic' href='details.php?action=free'>帖子免费1天 (将扣除 7,000 憨豆)</a></div>` +
		`<div class='font-bold leading-6'>标题</div><div class='font-bold leading-6'>Mission Cross 2 2026 1080p NF WEB-DL H.264-HHWEB</div>` +
		`</body></html>`

	if r := DetectDiscountFromDetailsPageForSite(html, hhanClubConfig()); r.Level != model.DiscountNone {
		t.Fatalf("非免费憨憨种应判 NONE（防 style/option 误命中），got %q", r.Level)
	}
	if r := DetectDiscountFromDetailsPage(html, nil); r.Level != model.DiscountNone {
		t.Fatalf("无站点上下文也应判 NONE，got %q", r.Level)
	}
	if r := DetectDiscountFromHTML(html, nil); r.Level != model.DiscountNone {
		t.Fatalf("DetectDiscountFromHTML 应剥离 style/option 噪声，got %q", r.Level)
	}
}

// 免费种（真实 230556 形态）：多 class 促销徽章 + 剩余时间。
func TestDetectDiscountHHanClub_ActiveFree(t *testing.T) {
	html := `<html><head>` + hhanclubTailwindStyle + `</head><body>` +
		hhanclubFilterSelect +
		`<div class='whitespace-nowrap'><span class="promotion-tag promotion-tag-free" >免费</span></div>` +
		`<span class='flex text-[12px]'>[&nbsp;剩余时间：<span title="2026-12-26 17:55:13">6时58分钟</span>&nbsp;]</span>` +
		`</body></html>`

	r := DetectDiscountFromDetailsPageForSite(html, hhanClubConfig())
	if r.Level != model.DiscountFree {
		t.Fatalf("憨憨免费促销徽章应判 FREE，got %q", r.Level)
	}
	if r.FreeEndAt == nil {
		t.Fatal("免费种应解析到剩余时间 FreeEndAt")
	}
	if got := r.FreeEndAt.Format("2006-01-02 15:04:05"); got != "2026-12-26 17:55:13" {
		t.Fatalf("FreeEndAt=%s want 2026-12-26 17:55:13", got)
	}
}

func TestDetectDiscountHHanClub_ActivePromotionClasses(t *testing.T) {
	tests := []struct {
		name  string
		class string
		text  string
		want  model.DiscountLevel
	}{
		{"2xfree", "promotion-tag promotion-tag-2xfree", "2X免费", model.Discount2xFree},
		{"free", "promotion-tag promotion-tag-free", "免费", model.DiscountFree},
		{"50", "promotion-tag promotion-tag-50", "50%", model.DiscountPercent50},
		{"30", "promotion-tag promotion-tag-30", "30%", model.DiscountPercent30},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			html := `<html><head>` + hhanclubTailwindStyle + `</head><body>` +
				hhanclubFilterSelect +
				`<span class="` + tt.class + `" >` + tt.text + `</span></body></html>`
			r := DetectDiscountFromDetailsPageForSite(html, hhanClubConfig())
			if r.Level != tt.want {
				t.Fatalf("class=%q 应判 %s，got %q", tt.class, tt.want, r.Level)
			}
		})
	}
}

// 无 h1 时详情页不再做关键词全文扫描（B 层收紧）：页面其他区域的
// freeleech 文案不得判本种免费；标题区（h1）关键词仍生效。
func TestDetectDiscountFromDetailsPage_NoH1KeywordNotScannedFullPage(t *testing.T) {
	noH1 := `<html><body><div class="notice">限时 freeleech 活动</div></body></html>`
	if r := DetectDiscountFromDetailsPage(noH1, nil); r.Level != model.DiscountNone {
		t.Fatalf("无 h1 页面 chrome 关键词不应误判，got %q", r.Level)
	}
	withH1 := `<html><body><h1>Some Title 限时 freeleech</h1><div>other</div></body></html>`
	if r := DetectDiscountFromDetailsPage(withH1, nil); r.Level != model.DiscountFree {
		t.Fatalf("h1 标题区关键词仍应判 FREE（回归），got %q", r.Level)
	}
}

// 站点映射不覆盖用户显式配置。
func TestDetectDiscountFromDetailsPageForSite_UserMappingWins(t *testing.T) {
	cfg := hhanClubConfig()
	cfg.DiscountDetection.DiscountClassMapping = map[string]string{
		"promotion-tag-free": "PERCENT_50",
	}
	html := `<html><body><span class="promotion-tag promotion-tag-free" >免费</span></body></html>`
	if r := DetectDiscountFromDetailsPageForSite(html, cfg); r.Level != model.DiscountPercent50 {
		t.Fatalf("用户映射应优先于内置站点映射，got %q", r.Level)
	}
}
