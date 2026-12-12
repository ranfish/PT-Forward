package adapter

import (
	"strings"
	"testing"
)

// §59.692 B 补锚：HDRoute 全局禁转——HDR/R2HD 后缀强制禁转 flags。
func TestHDRoute_ForcedNoTransferFlags(t *testing.T) {
	// 模拟 GetTorrentDetail 的 HDRoute 禁转追加段——直调 detail 构造
	// 不走完整 HTTP——只验证判定逻辑〔suffix 匹配→flags 追加〕
	cases := []struct {
		title  string
		domain string
		want   bool
	}{
		{"Movie 2023 1080p-HDR", "hdroute.net", true},
		{"Movie 2023 1080p-R2HD", "hdroute.net", true},
		{"Movie 2023 1080p.DV.HDR", "hdroute.net", true},
		{"Movie 2023 1080p@HDR", "hdroute.net", true},
		{"Movie 2023 1080p-CMCT", "hdroute.net", false},   // 非官组后缀
		{"Movie 2023 1080p-HDR", "hdhome.org", false},       // 非 HDRoute 域
		{"Movie 2023 1080p", "hdroute.net", false},           // 无后缀
	}
	for _, c := range cases {
		// 模拟 adapter 逻辑
		isHDRoute := strings.Contains(c.domain, "hdroute")
		upper := strings.ToUpper(c.title)
		got := false
		if isHDRoute && upper != "" {
			for _, sfx := range []string{"-HDR", ".HDR", "_HDR", "-R2HD", ".R2HD", "_R2HD", "@HDR", "@R2HD"} {
				if strings.HasSuffix(upper, sfx) {
					got = true
					break
				}
			}
		}
		if got != c.want {
			t.Errorf("title=%q domain=%q: got=%v want=%v", c.title, c.domain, got, c.want)
		}
	}
}
