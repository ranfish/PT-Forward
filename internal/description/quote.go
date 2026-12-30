package description

// §59.841 附七: BBCode quote 标签紧贴化（系统级·用户定案 2026-12-30：
// tab2 引用内容统一渲染后不转行——可乐渲染对标签换行敏感实证
// `[quote]⏎内容⏎[/quote]` 每个标签换行渲染多一个转行、`[quote]内容[/quote]`
// 紧贴干净；§59.178 剥壳 Trim 只处理外层壳边界——嵌套层标签换行未动
// =「引用内容多转行优化无效」的根因）。存量走简介引用清洗功能。

import (
	"regexp"
	"strings"
)

var reBBCodeOpenNL = regexp.MustCompile(`\[[a-zA-Z][^\]\n]*\]\n+`)
var reBBCodeCloseNL = regexp.MustCompile(`\n+\[/[a-zA-Z]+\]`)

// TightenQuoteTags BBCode 标签边界紧贴化（§59.841 附七→附九扩展：**全标签**
// 开标签后/闭标签前的边界换行剥离——用户终态实证〔人工修正 tid=63014〕
// `[quote][b][color=red]原盘来自...` 全链紧贴；附七的仅 quote 版残留
// `[color=red]⏎`〔离线模拟实证〕）；内容中间换行保留；已紧贴幂等。
// [img] 等单值标签无多行语义——边界剥无损。
func TightenQuoteTags(s string) string {
	if !strings.Contains(s, "[") {
		return s
	}
	s = reBBCodeOpenNL.ReplaceAllStringFunc(s, func(m string) string {
		return strings.TrimRight(m, "\n")
	})
	s = reBBCodeCloseNL.ReplaceAllStringFunc(s, func(m string) string {
		return strings.TrimLeft(m, "\n")
	})
	return s
}
