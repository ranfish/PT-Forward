package description

import (
	"fmt"
	"strings"

	"github.com/ranfish/pt-forward/internal/model"
	"github.com/ranfish/pt-forward/internal/util"
)

type Renderer struct {
	format string
}

func NewRenderer(format string) *Renderer {
	return &Renderer{format: format}
}

func (r *Renderer) Render(data *model.DescriptionData, config model.SiteDescConfig) (string, error) {
	if data == nil {
		return "", nil
	}

	format := config.Format
	if format == "" {
		format = r.format
	}
	if format == "" {
		format = "bbcode"
	}

	var sections []string

	if data.Statement != "" {
		sections = append(sections, r.renderSection("声明", data.Statement, format))
	}

	if data.PosterURL != "" {
		sections = append(sections, r.renderPoster(data.PosterURL, format))
	}

	// §56.16: 优先用结构化 PTGen（FormatPTGen），fallback PTGenBody（向后兼容）
	ptgenBody := data.PTGenBody
	if data.PTGen != nil {
		ptgenBody = FormatPTGen(data.PTGen, PTGenTemplateDouban)
	}
	// §59.88: 海报查重（统一在正文确定后）——doubaninfo PTGen format 头部自带
	// 海报图（与 poster 列同源同 URL），正文已含则移除注入段，否则 rendered 内
	// 海报双份（兵人实锤）。覆盖 PTGenBody 与 FormatPTGen 两个正文源。
	if data.PosterURL != "" && strings.Contains(ptgenBody, data.PosterURL) {
		if i := indexOfSection(sections, data.PosterURL); i >= 0 {
			sections = append(sections[:i], sections[i+1:]...)
		}
	}
	if ptgenBody != "" {
		body := ptgenBody
		if format == "markdown" {
			body = BBCodeToMarkdown(body)
		}
		sections = append(sections, body)
	}

	if data.MediaInfoText != "" {
		mediaInfo := r.FormatMediaInfo(data.MediaInfoText, model.MediaInfoFormat(format))
		if mediaInfo != "" {
			sections = append(sections, r.renderSection("MediaInfo", mediaInfo, format))
		}
	}

	if data.BDInfoText != "" {
		sections = append(sections, r.renderSection("BDInfo", r.wrapCode(data.BDInfoText, format), format))
	}

	if len(data.Screenshots) > 0 {
		screenshots := r.FormatScreenshots(data.Screenshots, format)
		if screenshots != "" {
			sections = append(sections, r.renderSection("截图", screenshots, format))
		}
	}

	// §59.87: 删除"来源/致谢"段渲染——致谢由声明列承载（§59.68 声明列末尾追加
	// 官组致谢+禁转PTT），rendered 内再渲染即预览双份（用户实锤 a/d 项）。
	// 发布描述的声明段（updated.Statement）已含致谢——单一来源。

	if config.TemplateOverride != "" {
		result := r.applyTemplate(config.TemplateOverride, data, format)
		if format == "html" {
			result = BBCodeToHTML(result)
		}
		return result, nil
	}

	result := strings.Join(sections, "\n\n")
	// §59.841 附六: hex 色→命名色统一转换（获取链渲染出口——用户定案
	// 系统级：种子信息一律不用十六进制色，`[color=blue]` 通用形态）
	result = NormalizeHexColor(result)
	// §56.20: html 格式整体转换
	if format == "html" {
		result = BBCodeToHTML(result)
	}
	return result, nil
}

// indexOfSection §59.88: 找 sections 中含指定 URL 的海报段索引（无则 -1）。
func indexOfSection(sections []string, posterURL string) int {
	for i, s := range sections {
		if strings.Contains(s, posterURL) && strings.Contains(s, "[img]") {
			return i
		}
	}
	return -1
}

func (r *Renderer) FormatMediaInfo(rawText string, format model.MediaInfoFormat) string {
	if rawText == "" {
		return ""
	}
	return r.wrapCode(strings.TrimSpace(rawText), string(format))
}

func (r *Renderer) FormatScreenshots(urls []string, format ...string) string {
	if len(urls) == 0 {
		return ""
	}

	f := "bbcode"
	if len(format) > 0 && format[0] != "" {
		f = format[0]
	}

	var parts []string
	for _, u := range urls {
		if u == "" {
			continue
		}
		switch f {
		case "markdown":
			parts = append(parts, fmt.Sprintf("![](%s)", u))
		case "html":
			parts = append(parts, fmt.Sprintf(`<img src="%s" />`, u))
		default:
			parts = append(parts, fmt.Sprintf("[img]%s[/img]", u))
		}
	}
	return strings.Join(parts, "\n")
}

func (r *Renderer) Format() string {
	return r.format
}

func (r *Renderer) renderSection(title, content, format string) string {
	switch format {
	case "bbcode":
		return fmt.Sprintf("[b]%s[/b]\n%s", title, content)
	case "markdown":
		return fmt.Sprintf("## %s\n\n%s", title, content)
	case "html":
		return fmt.Sprintf("<h3>%s</h3>\n%s", title, content)
	default:
		return fmt.Sprintf("%s\n%s", title, content)
	}
}

func (r *Renderer) renderPoster(url, format string) string {
	switch format {
	case "bbcode":
		return fmt.Sprintf("[img]%s[/img]", url)
	case "markdown":
		return fmt.Sprintf("![poster](%s)", url)
	case "html":
		return fmt.Sprintf(`<img src="%s" alt="poster" />`, url)
	default:
		return url
	}
}

func (r *Renderer) wrapCode(text, format string) string {
	switch format {
	case "bbcode":
		return fmt.Sprintf("[code]%s[/code]", text)
	case "markdown":
		return fmt.Sprintf("```\n%s\n```", text)
	case "html":
		return fmt.Sprintf("<pre><code>%s</code></pre>", text)
	default:
		return text
	}
}

func (r *Renderer) applyTemplate(template string, data *model.DescriptionData, format string) string {
	result := template
	result = strings.ReplaceAll(result, "{{poster}}", r.renderPoster(data.PosterURL, format))
	result = strings.ReplaceAll(result, "{{statement}}", data.Statement)
	// §56.16: 优先用结构化 PTGen（FormatPTGen），fallback PTGenBody
	ptgenBody := data.PTGenBody
	if data.PTGen != nil {
		ptgenBody = FormatPTGen(data.PTGen, PTGenTemplateDouban)
	}
	result = strings.ReplaceAll(result, "{{ptgen}}", ptgenBody)
	result = strings.ReplaceAll(result, "{{mediainfo}}", r.FormatMediaInfo(data.MediaInfoText, model.MediaInfoFormat(format)))
	result = strings.ReplaceAll(result, "{{bdinfo}}", r.FormatMediaInfo(data.BDInfoText, model.MediaInfoFormat(format)))
	result = strings.ReplaceAll(result, "{{screenshots}}", r.FormatScreenshots(data.Screenshots, format))
	result = strings.ReplaceAll(result, "{{source_site}}", data.SourceSite)

	// §56.20 Q1: 扩展 PTGen 子变量 + thanks_quote
	if data.PTGen != nil {
		result = strings.ReplaceAll(result, "{{ptgen.title}}", data.PTGen.ForeignTitle)
		result = strings.ReplaceAll(result, "{{ptgen.chinese_title}}", data.PTGen.ChineseTitle)
		result = strings.ReplaceAll(result, "{{ptgen.rating}}", FormatRating(data.PTGen.IMDBRating, data.PTGen.IMDBVotes))
		result = strings.ReplaceAll(result, "{{ptgen.cast}}", FormatPeople(data.PTGen.Cast, 5))
		result = strings.ReplaceAll(result, "{{ptgen.director}}", strings.Join(data.PTGen.Director, " / "))
		result = strings.ReplaceAll(result, "{{ptgen.awards}}", strings.Join(data.PTGen.Awards, " / "))
	} else {
		for _, v := range []string{"{{ptgen.title}}", "{{ptgen.chinese_title}}", "{{ptgen.rating}}", "{{ptgen.cast}}", "{{ptgen.director}}", "{{ptgen.awards}}"} {
			result = strings.ReplaceAll(result, v, "")
		}
	}
	// §56.20 决策 2: thanks_quote（默认中文站配置）
	result = strings.ReplaceAll(result, "{{thanks_quote}}", GenerateThanksQuote(data.SourceSite, util.ExtractGroupName(data.Title), false, nil))

	return result
}
