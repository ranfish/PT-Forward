package metadata

import (
	"context"
	"encoding/json"
	"regexp"
	"strings"

	"github.com/ranfish/pt-forward/internal/setting"
	"go.uber.org/zap"
)

// §59.746: 副标题过滤双层架构（镜像 DeclarationFilter §59.516 四件套）。
//
// 案源：Godspeed 青蛙审核拒「主标题已有发布组信息，副标题发布组信息
// 请删除」——不可杜副标题尾部「QHstudIo小组作品」组名+中文标注词裸文本
// 形态，Sanitizer 五族均不匹配（族四需括号包裹·族五需 - 前缀锚）。
//
// 双层语义（用户定案）：
//   - 内置词：形态锚定尾剥 [A-Za-z][A-Za-z0-9@_.]{1,}(?:词表)$——组名+标注词
//     组合尾段（长词在前防短词先吞）。
//   - 自定义词：子串删任意位置·全权语义不保护——未来用户发现任何新形态
//     的词/词组自行添加即生效（ReplaceAll 无 regex escape 风险）。
//
// 守卫链（用户定案：不允许删空）：层内守卫×2（剥/删完空该层不执行——
// 原子性）+ 终态守卫（残迹清理后仍空返回原文）。零变化行原样返回
// （连 TrimSpace 都不做——原样转载铁律）。
//
// 包依赖定案：publish import metadata 单向——本类型必须放 metadata 包
// （镜像 DeclarationFilter 放 publish 会循环依赖）。

// defaultSubtitleTailWords §59.819: 后缀锚单关键词——「作品」。
// 12 台 163,180 条全量摸底：唯一需剥形态 QHstudIo小组录制作品（91x），
// 全部以「作品」结尾。正则后缀锚定：[\p{Han}]{0,4}(?:作品)$——
// 前面的中文（小组/录制等）是通配路过，决定剥不剥的只有末尾词。
// OpenCD 族（出品≠作品）和 WCL 压制（压制≠作品）天然不命中。
// 覆盖全族：XX作品 / XX小组作品 / XX小组录制作品 / XX小组压制作品。
var defaultSubtitleTailWords = []string{
	"作品",
}

// subtitleFilterWordsKey DB settings 键（snake_case §59.368）。
const subtitleFilterWordsKey = "subtitle_filter_words"

// subtitleGroupTailRe §59.746 第一层：组名+标注词尾段形态。
// 锚定：ASCII 组名（首字符字母——纯数字不锚）+ 中文标注词 + 尾段 $。
// 显式空白类 [\s\x{3000}\x{00a0}]*——Go \s 不匹配全角空格/NBSP（实测）。
var subtitleGroupTailRe = buildSubtitleGroupTailRe()

func buildSubtitleGroupTailRe() *regexp.Regexp {
	words := make([]string, len(defaultSubtitleTailWords))
	for i, w := range defaultSubtitleTailWords {
		words[i] = regexp.QuoteMeta(w)
	}
	// §59.819: 后缀锚——[\p{Han}]{0,4} 允许 ASCII 组名与后缀词之间
	// 最多 4 个中文字符前缀（小组/录制/原抓组等）。决定剥不剥的只有
	// 末尾的后缀词（作品），前面的中文是通配路过。
	return regexp.MustCompile(`[\s\x{3000}\x{00a0}]*[A-Za-z][A-Za-z0-9@_.]{1,}[\p{Han}]{0,4}(?:` +
		strings.Join(words, "|") + `)[\s\x{3000}\x{00a0}]*$`)
}

// subtitleEmptyShellRe 残迹：纯空壳括号族（内部仅空白或孤立分隔符 :：|）。
// 含实词语义残壳（「【主演: 】」）保守不清——用户清单是纯空壳。
var subtitleEmptyShellRe = regexp.MustCompile(
	`\[[\s\x{3000}\x{00a0}]*[\|:：]?[\s\x{3000}\x{00a0}]*\]` +
		`|\([\s\x{3000}\x{00a0}]*[\|:：]?[\s\x{3000}\x{00a0}]*\)` +
		`|【[\s\x{3000}\x{00a0}]*[\|:：]?[\s\x{3000}\x{00a0}]*】` +
		`|（[\s\x{3000}\x{00a0}]*[\|:：]?[\s\x{3000}\x{00a0}]*）`)

// subtitleOrphanPipeRe 残迹：双管道折叠（子串删后 a |  | b → a | b）。
var subtitleOrphanPipeRe = regexp.MustCompile(
	`[\s\x{3000}\x{00a0}]*\|[\s\x{3000}\x{00a0}]*\|[\s\x{3000}\x{00a0}]*`)

// subtitleTailDanglingRe 残迹：尾悬挂分隔符（删词后尾段残留 | : ：）。
var subtitleTailDanglingRe = regexp.MustCompile(`[\s\x{3000}\x{00a0}\|:：]+$`)

// SubtitleFilter 副标题过滤器（无状态——repo 只读每次读 DB·多实例安全）。
type SubtitleFilter struct {
	repo   *setting.Repository
	logger *zap.Logger
}

// NewSubtitleFilter 构造（repo 为 nil 时 Filter 跳过保持旧行为——
// isSourceScreenshotExcluded :83 nil settings 先例）。
func NewSubtitleFilter(repo *setting.Repository, logger *zap.Logger) *SubtitleFilter {
	return &SubtitleFilter{repo: repo, logger: logger}
}

// BuiltinSubtitleWords 内置词表（只读导出——handler 透出给前端锁定展示）。
func BuiltinSubtitleWords() []string {
	out := make([]string, len(defaultSubtitleTailWords))
	copy(out, defaultSubtitleTailWords)
	return out
}

// GetCustomWords 用户自定义集（DB 存储·可增删；读取时剔除内置词——
// 镜像 DeclarationFilter.GetCustomPatterns 的读取即自愈语义）。
func (f *SubtitleFilter) GetCustomWords(ctx context.Context) []string {
	if f == nil || f.repo == nil {
		return nil
	}
	val, err := f.repo.Get(ctx, subtitleFilterWordsKey)
	if err != nil || val == "" {
		return nil
	}
	var words []string
	if err := json.Unmarshal([]byte(val), &words); err != nil {
		return nil
	}
	builtin := make(map[string]bool, len(defaultSubtitleTailWords))
	for _, w := range defaultSubtitleTailWords {
		builtin[w] = true
	}
	seen := make(map[string]bool, len(words))
	custom := make([]string, 0, len(words))
	for _, w := range words {
		w = strings.TrimSpace(w)
		if w == "" || builtin[w] || seen[w] {
			continue
		}
		seen[w] = true
		custom = append(custom, w)
	}
	return custom
}

// SaveCustomWords 保存自定义集（整集覆盖——镜像声明过滤保存语义）。
func (f *SubtitleFilter) SaveCustomWords(ctx context.Context, words []string) error {
	seen := make(map[string]bool, len(words))
	clean := make([]string, 0, len(words))
	for _, w := range words {
		w = strings.TrimSpace(w)
		if w == "" || seen[w] {
			continue
		}
		seen[w] = true
		clean = append(clean, w)
	}
	data, err := json.Marshal(clean)
	if err != nil {
		return err
	}
	return f.repo.Set(ctx, subtitleFilterWordsKey, string(data))
}

// Filter 副标题双层过滤。
// builtin 用包级 defaultSubtitleTailWords（形态锚定尾剥）；custom 由调用方
// 传（GetCustomWords 取——批量场景一次取逐行传）。
// 零变化行原样返回（原样转载铁律）；残迹清理只在变更行上跑。
func (f *SubtitleFilter) Filter(subtitle string, custom []string) string {
	if f == nil {
		return subtitle
	}
	s := strings.TrimSpace(subtitle)
	if s == "" {
		return subtitle
	}
	// 第一层：内置词形态锚定尾剥（层内守卫内建）。
	layer1 := stripSubtitleGroupTail(s)
	// 第二层：自定义词子串删（全权语义·任意位置）。
	layer2 := layer1
	for _, w := range custom {
		w = strings.TrimSpace(w)
		if w == "" {
			continue
		}
		replaced := strings.ReplaceAll(layer2, w, "")
		if strings.TrimSpace(replaced) == "" {
			continue // 层内守卫：删完空该词不执行
		}
		layer2 = replaced
	}
	if layer2 == s {
		return subtitle // 零变化——原样返回（未命中清洗条件一个字符都不动）
	}
	// 有变化——残迹清理只在变更行上跑（迭代收敛）。
	layer2 = cleanSubtitleResidue(layer2)
	if strings.TrimSpace(layer2) == "" {
		return subtitle // 终态守卫：信息主体永不清零
	}
	return layer2
}

// filterSubtitle Fetcher 落库链辅助（nil filter 安全——测试构造 repo nil
// 时跳过保持旧行为）。
func (f *Fetcher) filterSubtitle(ctx context.Context, subtitle string) string {
	if f == nil || f.subtitleFilter == nil {
		return subtitle
	}
	return f.subtitleFilter.Filter(subtitle, f.subtitleFilter.GetCustomWords(ctx))
}

// stripSubtitleGroupTail 第一层：组名+标注词尾段剥（层内守卫：剥完空保留输入）。
func stripSubtitleGroupTail(s string) string {
	cleaned := strings.TrimSpace(subtitleGroupTailRe.ReplaceAllString(s, ""))
	if cleaned == "" {
		return s
	}
	return cleaned
}

// cleanSubtitleResidue 残迹清理（迭代收敛）：空壳括号族+双管道折叠+
// 尾悬挂分隔符剥。显式空白类含全角/NBSP（Go \s 不匹配 U+3000 实测）。
func cleanSubtitleResidue(s string) string {
	for {
		ns := subtitleEmptyShellRe.ReplaceAllString(s, "")
		ns = subtitleOrphanPipeRe.ReplaceAllString(ns, " | ")
		ns = strings.TrimSpace(ns)
		ns = subtitleTailDanglingRe.ReplaceAllString(ns, "")
		ns = strings.TrimSpace(ns)
		if ns == s {
			return ns
		}
		s = ns
	}
}
