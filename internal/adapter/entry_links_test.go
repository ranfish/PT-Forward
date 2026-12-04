package adapter

import (
	"testing"

	"github.com/ranfish/pt-forward/internal/model"
)

// §59.638 锚：词条信息区定向提取（◎锚定——faqlink 全页扫实现不了词条优先
// 的设计回归锚：faqlink 文档序在前）。
func TestFillLinksFromEntryInfo(t *testing.T) {
	// 词条区实页形态（499080 实抓片段）
	entryDouban := `<p class="peer"><span class="text-title">◎豆瓣链接</span><span class="text-content">　<a target="_blank" href="https://movie.douban.com/subject/35242942/">https://movie.douban.com/subject/35242942/</a></span></p>`
	entryIMDb := `<p class="peer"><span class="text-title">◎IMDb链接</span><span class="text-content">　<a target="_blank" href="https://www.imdb.com/title/tt14033502/">https://www.imdb.com/title/tt14033502/</a></span></p>`
	// faqlink 字段区（文档序在前——全页扫先命中它）
	faqlink := `<td class="rowhead">链接</td><td class="rowfollow"><a class="faqlink" href="https://movie.douban.com/subject/9999999/">豆瓣</a>`

	cases := []struct {
		name    string
		html    string
		douban  string // 期望
		imdb    string
	}{
		{"词条区命中（无 faqlink）", entryDouban + entryIMDb, "https://movie.douban.com/subject/35242942", "https://www.imdb.com/title/tt14033502"},
		{"词条区+faqlink 同现（detail 已有 faqlink 值不被覆盖）", faqlink + entryDouban, "https://movie.douban.com/subject/9999999", ""},
		{"无豆瓣无 IMDb（空页）", `<div>nothing</div>`, "", ""},
	}
	for _, tc := range cases {
		detail := &model.TorrentDetail{}
		if tc.name == "词条区+faqlink 同现（detail 已有 faqlink 值不被覆盖）" {
			detail.DoubanURL = "https://movie.douban.com/subject/9999999" // Engine 已提 faqlink
		}
		adapter := &NexusPHPAdapter{}
		adapter.fillLinksFromEntryInfo(tc.html, detail)
		if detail.DoubanURL != tc.douban {
			t.Errorf("%s: douban=%q·want %q", tc.name, detail.DoubanURL, tc.douban)
		}
		if detail.IMDbURL != tc.imdb {
			t.Errorf("%s: imdb=%q·want %q", tc.name, detail.IMDbURL, tc.imdb)
		}
	}
}
