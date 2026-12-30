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

var reQuoteOpenNL = regexp.MustCompile(`\[quote\]\n+`)
var reQuoteCloseNL = regexp.MustCompile(`\n+\[/quote\]`)

// TightenQuoteTags quote 标签紧贴化（[quote]内容[/quote]——开标签后/
// 闭标签前的换行剥离·多行内容中间换行保留；嵌套层同转；已紧贴幂等）。
func TightenQuoteTags(s string) string {
	if !strings.Contains(s, "[quote]") {
		return s
	}
	s = reQuoteOpenNL.ReplaceAllString(s, "[quote]")
	s = reQuoteCloseNL.ReplaceAllString(s, "[/quote]")
	return s
}
