package description

// §59.841 附六: BBCode 十六进制颜色 → 命名色统一转换（系统级·用户定案
// 2026-12-30：获取种子信息与发布投递一律不用 hex 色——`[color=#0000ff]`
// 原样显示〔可乐 tid=63010 实证〕，命名色 `[color=blue]` 是 BBCode 通用
// 形态；不做站点特化）。
//
// 映射策略：CSS 16 基本命名色精确匹配 + 未知 hex 按 RGB 距离就近落
// 16 色（保证任何 hex 都有转换目标——无残留）。3 位简写（#abc）先展开。

import (
	"fmt"
	"regexp"
	"strings"
)

var reHexColorTag = regexp.MustCompile(`\[color=#([0-9a-fA-F]{3,8})\]`)

// cssBasicColors CSS 16 基本命名色（BBCode 通用支持集）。
var cssBasicColors = map[string][3]int{
	"black":   {0x00, 0x00, 0x00},
	"silver":  {0xC0, 0xC0, 0xC0},
	"gray":    {0x80, 0x80, 0x80},
	"white":   {0xFF, 0xFF, 0xFF},
	"maroon":  {0x80, 0x00, 0x00},
	"red":     {0xFF, 0x00, 0x00},
	"purple":  {0x80, 0x00, 0x80},
	"fuchsia": {0xFF, 0x00, 0xFF},
	"green":   {0x00, 0x80, 0x00},
	"lime":    {0x00, 0xFF, 0x00},
	"olive":   {0x80, 0x80, 0x00},
	"yellow":  {0xFF, 0xFF, 0x00},
	"navy":    {0x00, 0x00, 0x80},
	"blue":    {0x00, 0x00, 0xFF},
	"teal":    {0x00, 0x80, 0x80},
	"aqua":    {0x00, 0xFF, 0xFF},
}

// cssBasicColorNames 固定字母序（就近匹配平手 tie-break 稳定——
// map 迭代序随机会导致同输入结果漂移）。
var cssBasicColorNames = []string{"aqua", "black", "blue", "fuchsia", "gray",
	"green", "lime", "maroon", "navy", "olive", "purple", "red", "silver",
	"teal", "white", "yellow"}

// NormalizeHexColor 把 BBCode hex 色标签转换为命名色（`[color=#0000ff]`
// → `[color=blue]`）。3 位简写展开；未知 hex 就近落 16 色；无 hex 标签
// 原样返回（幂等）。
func NormalizeHexColor(s string) string {
	if !strings.Contains(s, "[color=#") {
		return s
	}
	return reHexColorTag.ReplaceAllStringFunc(s, func(m string) string {
		sub := reHexColorTag.FindStringSubmatch(m)
		name, ok := hexToNamedColor(sub[1])
		if !ok {
			return m // 解析异常原样（防御）
		}
		return fmt.Sprintf("[color=%s]", name)
	})
}

// HasHexColorTag hex 色标签在场判定（清洗筛选用）。
func HasHexColorTag(s string) bool {
	return strings.Contains(s, "[color=#") && reHexColorTag.MatchString(s)
}

// hexToNamedColor hex 值（3/6 位·8 位截前 6）→ 命名色。精确匹配 16 色
// 优先；未知值 RGB 欧氏距离就近。
func hexToNamedColor(hex string) (string, bool) {
	hex = strings.ToLower(strings.TrimSpace(hex))
	switch len(hex) {
	case 3:
		hex = string([]byte{hex[0], hex[0], hex[1], hex[1], hex[2], hex[2]})
	case 8:
		hex = hex[:6] // RGBA → 取 RGB
	case 6:
	default:
		return "", false
	}
	var r, g, b int
	if _, err := fmt.Sscanf(hex, "%02x%02x%02x", &r, &g, &b); err != nil {
		return "", false
	}
	// 精确匹配
	for name, rgb := range cssBasicColors {
		if rgb[0] == r && rgb[1] == g && rgb[2] == b {
			return name, true
		}
	}
	// 就近匹配（RGB 欧氏距离·固定色序 tie-break 稳定）
	best, bestDist := "", -1
	for _, name := range cssBasicColorNames {
		rgb := cssBasicColors[name]
		dr, dg, db := r-rgb[0], g-rgb[1], b-rgb[2]
		dist := dr*dr + dg*dg + db*db
		if bestDist < 0 || dist < bestDist {
			best, bestDist = name, dist
		}
	}
	return best, true
}
