package description

import (
	"strings"
	"testing"
)

// §59.841 附六锚: hex 色→命名色（获取链统一转换——用户定案系统级·
// 存量走简介引用清洗功能）。
func TestNormalizeHexColor(t *testing.T) {
	cases := []struct{ in, want string }{
		// 精确 16 色
		{"[color=#0000ff]蓝[/color]", "[color=blue]蓝[/color]"},
		{"[color=#FF0000]红[/color]", "[color=red]红[/color]"},
		{"[color=#008000]绿[/color]", "[color=green]绿[/color]"},
		{"[color=#c0c0c0]银[/color]", "[color=silver]银[/color]"},
		// 3 位简写展开
		{"[color=#00f]蓝[/color]", "[color=blue]蓝[/color]"},
		{"[color=#f00]红[/color]", "[color=red]红[/color]"},
		// 8 位 RGBA 截前 6
		{"[color=#0000ffff]蓝[/color]", "[color=blue]蓝[/color]"},
		// 未知 hex 就近落色（#303030 距 black 6912 < 距 gray 19200）
		{"[color=#303030]深灰[/color]", "[color=black]深灰[/color]"},
		{"[color=#00ff88]青绿[/color]", "[color=aqua]青绿[/color]"}, // 就近 aqua(0,255,255)
		// 多标签同串
		{"[color=#ff0000]A[/color] mid [color=#0000ff]B[/color]", "[color=red]A[/color] mid [color=blue]B[/color]"},
		// 无 hex 标签幂等（命名色不动）
		{"[color=blue]命名[/color] 纯文本", "[color=blue]命名[/color] 纯文本"},
		{"plain text", "plain text"},
	}
	for _, c := range cases {
		if got := NormalizeHexColor(c.in); got != c.want {
			t.Errorf("NormalizeHexColor(%q)=%q want %q", c.in, got, c.want)
		}
	}
	if !HasHexColorTag("[color=#abc]x") || HasHexColorTag("[color=blue]x") {
		t.Error("HasHexColorTag 判定")
	}
}

// ComposeStatement 出口转换集成（§59.841 附六·声明合成单点）。
func TestComposeStatementHexColor(t *testing.T) {
	got := ComposeStatement("[color=#ff0000]声明[/color]", "朋友", "Title.GROUP")
	if got == "" || HasHexColorTag(got) {
		t.Errorf("声明出口应转换 hex: %q", got)
	}
	if want := "[color=red]声明[/color]"; !strings.Contains(got, want) {
		t.Errorf("hex→red 转换缺失: %q", got)
	}
}

// TestTightenQuoteTags §59.841 附七锚: quote 标签紧贴化（系统级·tab2
// 引用内容统一渲染不转行；嵌套同转；内容中间换行保留；幂等）。
func TestTightenQuoteTags(t *testing.T) {
	cases := []struct{ in, want string }{
		{"[quote]\n内容\n[/quote]", "[quote]内容[/quote]"},
		{"[quote]\n行1\n行2\n[/quote]", "[quote]行1\n行2[/quote]"},
		{"[quote]内容[/quote]", "[quote]内容[/quote]"},
		{"[quote]\n[b]粗[/b]\n[/quote]", "[quote][b]粗[/b][/quote]"},
		{"[quote]\nA\n[/quote]\n\n[quote]B[/quote]", "[quote]A[/quote]\n\n[quote]B[/quote]"},
		{"[quote]\n\n内容\n\n[/quote]", "[quote]内容[/quote]"},
		{"无引用文本", "无引用文本"},
	}
	for _, c := range cases {
		if got := TightenQuoteTags(c.in); got != c.want {
			t.Errorf("TightenQuoteTags(%q)=%q want %q", c.in, got, c.want)
		}
	}
	// ComposeStatement 集成：声明换行形态→紧贴（§59.861 排版：致谢前置·
	// 源站引用下移——期望串自引用拼 thanks+quote 新顺序；本组名形态不触发
	// 合成时退化为仅锚紧贴+hex〔宽松语义沿旧设计〕）
	got := ComposeStatement("[quote]\n[color=#0000ff]声明[/color]\n[/quote]", "朋友", "Title@FRDS")
	if got == "" || got != func() string {
		quote := "[quote][color=blue]声明[/color][/quote]"
		thanks := ""
		for _, l := range strings.Split(got, "\n\n") {
			if strings.Contains(l, "[quote][b][color=blue][size=5]") {
				thanks = l
			}
		}
		if thanks == "" {
			return quote
		}
		return thanks + "\n\n" + quote
	}() {
		t.Errorf("声明紧贴+hex 转换: %q", got)
	}
}

// TestTightenAllTags §59.841 附九: 全 BBCode 标签边界紧贴（用户终态
// 实证——color/b 标签换行同剥；多行内容中间换行保留）。
func TestTightenAllTags(t *testing.T) {
	// 用户人工修正的终态对照（tid=63014 源形态→产物）
	in := "[quote]\n[b][color=#ff0000]\n原盘来自 Aces\n\n素材说明\n[/color][/b][/quote]"
	out := TightenQuoteTags(NormalizeHexColor(in))
	want := "[quote][b][color=red]原盘来自 Aces\n\n素材说明[/color][/b][/quote]"
	if out != want {
		t.Errorf("全标签紧贴:\ngot:  %q\nwant: %q", out, want)
	}
	// [img]/[url] 等单值标签边界
	if got := TightenQuoteTags("[img]\nhttps://x/1.jpg\n[/img]"); got != "[img]https://x/1.jpg[/img]" {
		t.Errorf("img 边界: %q", got)
	}
	// 内容中间换行保留
	if got := TightenQuoteTags("[quote]\n行1\n行2\n[/quote]"); got != "[quote]行1\n行2[/quote]" {
		t.Errorf("内容中间保留: %q", got)
	}
}
