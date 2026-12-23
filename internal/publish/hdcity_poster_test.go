package publish

import (
	"testing"

	"github.com/ranfish/pt-forward/internal/model"
	"github.com/ranfish/pt-forward/internal/titleparser"
)

// TestHdcityPosterValue §59.783 锚：城市封面投递值链——
// meta.Poster（PT-Gen 豆瓣封面）优先 · descr 首 [img] 兜底 · 双空不投。
func TestHdcityPosterValue(t *testing.T) {
	// ① Poster 优先
	m := &model.TorrentMetadata{Poster: "https://img.douban.com/p1.jpg"}
	if v := hdcityPosterValue(m); v != "https://img.douban.com/p1.jpg" {
		t.Errorf("Poster 优先提取=%q", v)
	}
	// ② Poster 空→descr 首 [img] 兜底
	m2 := &model.TorrentMetadata{Description: "[img]https://host/poster.jpg[/img]\n[b]标题[/b]\n[img]https://host/screenshot1.jpg[/img]"}
	if v := hdcityPosterValue(m2); v != "https://host/poster.jpg" {
		t.Errorf("descr 兜底应取首图，实际=%q", v)
	}
	// ③ 双空
	m3 := &model.TorrentMetadata{Description: "无图简介"}
	if v := hdcityPosterValue(m3); v != "" {
		t.Errorf("双空应返回空（宁缺勿错），实际=%q", v)
	}
	// ④ nil 安全
	if v := hdcityPosterValue(nil); v != "" {
		t.Errorf("nil 应返回空，实际=%q", v)
	}
}

// TestHdcityPrefill_PosterImg §59.783 锚：hdcityPrefill 注入 form["posterimg"]。
func TestHdcityPrefill_PosterImg(t *testing.T) {
	form := map[string]string{}
	cfg := &model.PublishFormConfig{}
	meta := &model.TorrentMetadata{
		Subtitle: "测试副标题",
		Poster:   "https://img.douban.com/p2.jpg",
	}
	hdcityPrefill(form, cfg, meta, titleparser.TechProfile{})
	if form["posterimg"] != "https://img.douban.com/p2.jpg" {
		t.Errorf("prefill 应注入 posterimg，实际=%q", form["posterimg"])
	}
}
