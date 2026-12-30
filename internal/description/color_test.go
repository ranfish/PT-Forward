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
