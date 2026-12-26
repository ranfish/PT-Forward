package publish

import (
	"context"
	"encoding/json"
	"regexp"
	"strings"

	"github.com/ranfish/pt-forward/internal/description"
	"github.com/ranfish/pt-forward/internal/setting"
	"go.uber.org/zap"
)

var defaultDeclarationPatterns = []string{
	// §59.816 收敛：原「ARDTU工具自动发布」+「CSAUTO工具自动发布」+
	// 「FWAUTO工具自动发布」三条合并——短锚覆盖全部「…自动发布」工具签名。
	"自动发布",
	"郑重声明：",
	"本站提供的",
	"本站不提供",
	"用户自行搜集",
	"禁止任何涉及商业盈利目的使用",
	"请在下载后24小时内尽快删除",
	"不可用于任何形式的商业盈利活动",
	"| A | By ATU",
	"| By ARDTU",
	"| ARDTU",
	"By ARDTU",
	"By CSAUTO",
	"By FWAUTO",
	".Release.Info",
	// §59.265: 站点固定资源声明整块剥除（quote 块短锚——按内容子串整块删）。
	// 包子 BaoziPT（头行"BaoziPT · 资源声明"精确锚）；农场头行存在空格变体
	// （"自由农场␣␣-␣资源声明"双空格实证）——用站名锚免疫排版漂移。
	"BaoziPT · 资源声明",
	"自由农场",

	// v0.0.1456（2026-11-12 用户定案·9 环境全库扫描）：
	// ① 防自身「禁转PTT」声明与站方「禁转PTTime」重复。
	"禁转PTTime",
	// §59.542 刀3（2026-11-19 用户定案·Pope 案）：我方声明模板回流剥除——
	// 从我们发布的站重获取时 descr 头部声明段被提取回流（243 实证 295 颗
	// #0000ff 站方规范化形态+13 颗双份累积）。两条均为转种致谢模板文本·
	// 语义上不属于「源站官组声明」；ThanksCoreText 系统独有措辞（用户确认
	// 未见于其它发布者）零误伤——单源引用 description.ThanksCoreText。
	// §59.555: 锚改 Legacy 形态（无句号=句号版子串）——存量无句号与
	// 新句号形态双兼容（ThanksCoreText 句号化后原锚漏剥存量）。
	description.ThanksCoreTextLegacy,
	// §59.816 收敛：原「官组作品，感谢原制作者发布」+「小组作品，感谢
	// 原制作者发布」两条合并——短锚覆盖全部「…感谢原制作者发布」变体。
	"感谢原制作者发布",
	// §59.577 附（1633·用户指正·猫 tid=802365 Send Help SPHD 案）:
	// 编码器日志签名——压制信息 quote（帧统计输出头）非转载声明·
	// 纳入清洗范围（用户定案「简介引用清洗」通道收编）。小写形态即可：
	// Filter 与预筛 LIKE 均大小写折叠（"x265 [INFO]" 大写构建同命中）。
	// 采集期第一道门在 extract 层（IsEncoderLogQuote 分类拦截·不入
	// Statement）——本词表承担存量清洗+历史遗漏兜底。
	"x265 [info]",
	"x264 [info]",
	// ② 音乐站「试听/免责」声明族（皇后/乌托邦/我堡/红豆饭模板变体群——
	//   短锚按内容子串整块删·299+226+203+93+53+40… 颗 4 环境实证）。
	"仅用于试听",
	"请于试听后",
	"试听后请购买",
	"仅做宽带测试使用",
	"宽带测试、学习交流",
	"仅供个人音像制作的学习",
	"所有资源仅供试听",
	"版权属于创造者及唱片公司",
	"若鉴赏高品质音乐请购买正版",
	"资源来自互联网，感谢国外网友分享",
	"原始档案来自互联网",
	"文件来源与网络",
	// ③ 壹吧 1PTBA（站点渲染层插入 kdescr 头部——库内干净·采集回流防御：
	//   声明+小提示两段 fieldset·2026-11-12 详情页实证）。
	"在网上搜集且由用户上传",
	"您的保种是",
}

var quoteBlockRe = regexp.MustCompile(`(?s)\[quote\](.*?)\[/quote\]`)
var byARDTURe = regexp.MustCompile(`(?i)\s*By ARDTU\s*`)

type DeclarationFilter struct {
	repo   *setting.Repository
	logger *zap.Logger
}

// BuiltinPatterns 内置默认清单（只读导出——handler 透出给前端锁定展示）。
func BuiltinPatterns() []string {
	out := make([]string, len(defaultDeclarationPatterns))
	copy(out, defaultDeclarationPatterns)
	return out
}

func NewDeclarationFilter(repo *setting.Repository, logger *zap.Logger) *DeclarationFilter {
	return &DeclarationFilter{repo: repo, logger: logger}
}

// GetPatterns 生效集 = 内置默认 ∪ 用户自定义（§59.516 v0.0.1457 用户定案：
// 随版发布+不可删除+不影响自加——DB 历史全量快照天然兼容：旧快照 ⊇ 老默认·
// 合并后行为不变；用户保存一次即自愈为新语义（纯 custom））。
func (f *DeclarationFilter) GetPatterns(ctx context.Context) []string {
	seen := make(map[string]bool, len(defaultDeclarationPatterns)+8)
	merged := make([]string, 0, len(defaultDeclarationPatterns)+8)
	for _, p := range defaultDeclarationPatterns {
		if !seen[p] {
			seen[p] = true
			merged = append(merged, p)
		}
	}
	for _, p := range f.GetCustomPatterns(ctx) {
		if !seen[p] {
			seen[p] = true
			merged = append(merged, p)
		}
	}
	return merged
}

// GetCustomPatterns 用户自定义集（DB 存储·可增删；读取时剔除内置词）。
// §59.516 v0.0.1460：读取即自愈——历史全量快照（旧客户端保存语义为
// 整集落 DB·后被版本收编为内置的旧拷贝）不再等待下次保存，显示层立即
// 纯 custom 化。243 实测 19 条旧快照残留与内置完全相同·用户删除后词条
// 仍显内置锁定组，造成「删不掉/自动回来」心智错位——根修=本函数兑现
// 「内置词剔除」的既有文档契约于读取路径。过滤行为零变化（GetPatterns
// 合并去重本就不受影响）。
func (f *DeclarationFilter) GetCustomPatterns(ctx context.Context) []string {
	val, err := f.repo.Get(ctx, "declaration_filter_patterns")
	if err != nil || val == "" {
		return nil
	}
	var patterns []string
	if err := json.Unmarshal([]byte(val), &patterns); err != nil {
		return nil
	}
	builtin := make(map[string]bool, len(defaultDeclarationPatterns))
	for _, p := range defaultDeclarationPatterns {
		builtin[p] = true
	}
	seen := make(map[string]bool, len(patterns))
	custom := make([]string, 0, len(patterns))
	for _, p := range patterns {
		if p == "" || builtin[p] || seen[p] {
			continue
		}
		seen[p] = true
		custom = append(custom, p)
	}
	return custom
}

// GetRawPatterns 兼容保留（原调用方）。
func (f *DeclarationFilter) GetRawPatterns(ctx context.Context) (string, error) {
	return f.repo.Get(ctx, "declaration_filter_patterns")
}

// SetPatterns 只存用户自定义（剔除内置词——内置不可通过保存删除；
// 旧客户端提交全量集时自动剥离内置·DB 自愈为纯 custom 语义）。
func (f *DeclarationFilter) SetPatterns(ctx context.Context, patterns []string) error {
	builtin := make(map[string]bool, len(defaultDeclarationPatterns))
	for _, p := range defaultDeclarationPatterns {
		builtin[p] = true
	}
	seen := make(map[string]bool, len(patterns))
	custom := make([]string, 0, len(patterns))
	for _, p := range patterns {
		p = strings.TrimSpace(p)
		if p == "" || builtin[p] || seen[p] {
			continue
		}
		seen[p] = true
		custom = append(custom, p)
	}
	data, _ := json.Marshal(custom)
	return f.repo.Set(ctx, "declaration_filter_patterns", string(data))
}

type FilterResult struct {
	CleanedText  string
	RemovedDecls []string
}

func (f *DeclarationFilter) Filter(text string, patterns []string) FilterResult {
	if text == "" {
		return FilterResult{}
	}
	if len(patterns) == 0 {
		patterns = defaultDeclarationPatterns
	}

	patternLower := make([]string, len(patterns))
	for i, p := range patterns {
		patternLower[i] = strings.ToLower(p)
	}

	var removed []string
	cleaned := text

	matches := quoteBlockRe.FindAllStringSubmatchIndex(text, -1)
	for i := len(matches) - 1; i >= 0; i-- {
		m := matches[i]
		fullStart, fullEnd := m[0], m[1]
		contentStart, contentEnd := m[2], m[3]
		content := text[contentStart:contentEnd]
		contentLower := strings.ToLower(content)

		matched := false
		for _, p := range patternLower {
			if strings.Contains(contentLower, p) {
				matched = true
				break
			}
		}

		if matched {
			removed = append([]string{content}, removed...)
			cleaned = cleaned[:fullStart] + cleaned[fullEnd:]
		} else if byARDTURe.MatchString(content) {
			cleaned = byARDTURe.ReplaceAllString(cleaned, "")
		}
	}

	cleaned = strings.TrimSpace(cleaned)
	if len(removed) > 0 {
		cleaned = strings.TrimRight(cleaned, "\n\r ")
	}

	return FilterResult{
		CleanedText:  cleaned,
		RemovedDecls: removed,
	}
}
