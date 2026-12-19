package adapter

import (
	"encoding/json"
	"testing"

	"github.com/ranfish/pt-forward/internal/model"
	"github.com/stretchr/testify/require"
)

// §59.749 锚：阳光 adapter 纯函数——组名 @ 段提取/促销映射/信封解析/tags 映射。

// TestSunnyptGroupOfName @ 尾段组名提取（-Nimbus@Sunny→Nimbus）。
func TestSunnyptGroupOfName(t *testing.T) {
	cases := []struct {
		name  string
		want  string
	}{
		{"Spider-Man Brand New Day 2026 2160p iT WEB-DL H.265 DV HDR DDP5.1 Atmos-Nimbus@Sunny", "Nimbus"},
		{"The End of Oak Street 2026 2160p MA WEB-DL DDP5.1 Atmos DV HDR H.265-Nimbus@Sunny", "Nimbus"},
		{"Some Movie 2026 1080p BluRay x264-GROUP", "GROUP"}, // 无 @ 取 - 尾段
		{"无组名标题 2026", ""},
		{"title-@Sunny", ""}, // @ 前空组名
	}
	for _, c := range cases {
		got := sunnyptGroupOfName(c.name)
		require.Equal(t, c.want, got, "input: %s", c.name)
	}
}

// TestSunnyptDiscountOf promotion 字段→DiscountLevel（§59.752/V-1955-02:
// down/up 双维度完整映射——2XFREE/2X50/PERCENT_50 组合）。
func TestSunnyptDiscountOf(t *testing.T) {
	require.Equal(t, model.Discount2xFree, sunnyptDiscountOf(&sunnyptItem{
		Promotion: sunnyptPromotion{IsActive: true, DownMultiplier: 0, UpMultiplier: 2}}))
	require.Equal(t, model.DiscountFree, sunnyptDiscountOf(&sunnyptItem{
		Promotion: sunnyptPromotion{IsActive: true, DownMultiplier: 0, UpMultiplier: 1}}))
	require.Equal(t, model.Discount2x50, sunnyptDiscountOf(&sunnyptItem{
		Promotion: sunnyptPromotion{IsActive: true, DownMultiplier: 0.5, UpMultiplier: 2}}))
	require.Equal(t, model.DiscountPercent50, sunnyptDiscountOf(&sunnyptItem{
		Promotion: sunnyptPromotion{IsActive: true, DownMultiplier: 0.5, UpMultiplier: 1}}))
	require.Equal(t, model.Discount2xUp, sunnyptDiscountOf(&sunnyptItem{
		Promotion: sunnyptPromotion{IsActive: true, DownMultiplier: 1, UpMultiplier: 2}}))
	require.Equal(t, model.DiscountNone, sunnyptDiscountOf(&sunnyptItem{
		Promotion: sunnyptPromotion{IsActive: false, DownMultiplier: 1, UpMultiplier: 1}}))
}

// TestSunnyptEnvelopeParse 信封 {code,data,msg} 解析〔实测形态〕。
func TestSunnyptEnvelopeParse(t *testing.T) {
	raw := `{"code":0,"data":{"items":[{"id":453,"title":"Test@Sunny","subtitle":"测试","media_type":"movie","category":{"id":401,"name":"Movies"},"size":100,"created_at":"2026-10-07T09:42:42+08:00","seeders":1,"leechers":0,"completed":2,"imdb_id":"tt123","tags":["官方","中字","Dolby Vision","HDR","完结","特效","国语","动画"],"hit_and_run":true,"promotion":{"is_active":true,"up_multiplier":2,"down_multiplier":0},"details_url":"https://sunnypt.top/torrent/453"}],"total":1},"msg":"ok"}`
	var env sunnyptEnvelope
	require.NoError(t, json.Unmarshal([]byte(raw), &env))
	require.Equal(t, 0, env.Code)
	var resp sunnyptTorrentsResp
	require.NoError(t, json.Unmarshal(env.Data, &resp))
	require.Len(t, resp.Items, 1)
	it := resp.Items[0]
	require.Equal(t, int64(453), it.ID)
	require.Equal(t, "Test@Sunny", it.Title)
	require.True(t, it.HitAndRun)
	require.True(t, it.Promotion.IsActive)
	require.Equal(t, 401, it.Category.ID)
	require.Len(t, it.Tags, 8)
}

// TestSunnyptTagCanonicalMap tags 中文值域映射。
func TestSunnyptTagCanonicalMap(t *testing.T) {
	require.Equal(t, "chinese_subtitle", sunnyptTagCanonical["中字"])
	require.Equal(t, "chinese_audio", sunnyptTagCanonical["国语"])
	require.Equal(t, "dolby_vision", sunnyptTagCanonical["Dolby Vision"])
	require.Equal(t, "hdr10", sunnyptTagCanonical["HDR"])
	require.Equal(t, "complete", sunnyptTagCanonical["完结"])
	require.Equal(t, "animation", sunnyptTagCanonical["动画"])
	_, ok := sunnyptTagCanonical["官方"]
	require.False(t, ok, "官方应保留中文原值（无 canonical）")
	_, ok = sunnyptTagCanonical["特效"]
	require.False(t, ok, "特效应保留中文原值")
}

// TestSunnyptCategoryNames 分类 id 映射完整性〔/categories 实测 9 项〕。
func TestSunnyptCategoryNames(t *testing.T) {
	for _, id := range []int{401, 402, 403, 404, 405, 406, 407, 409, 410} {
		_, ok := sunnyptCategoryNames[id]
		require.True(t, ok, "分类 %d 缺映射", id)
	}
}
