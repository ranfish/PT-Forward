package titleparser

import (
	"strings"

	"github.com/ranfish/pt-forward/internal/util"
)

// filmGenreMarkers §59.757: 影视类型词表——genre 含任一词时「音乐」系
// 题材标签而非资源类型〔保镖案：豆瓣 genre=剧情/动作/爱情/惊悚/音乐——
// 音乐题材电影≠音乐资源，PT 音乐区只收音频〕
var filmGenreMarkers = []string{
	"剧情", "动作", "爱情", "喜剧", "科幻", "恐怖", "惊悚", "犯罪", "悬疑", "战争",
	"历史", "西部", "奇幻", "冒险", "传记", "家庭", "灾难", "古装", "武侠", "短片", "情色",
	"同性", "运动", "黑色", "体育",
	"drama", "action", "romance", "comedy", "sci-fi", "science", "horror",
	"thriller", "crime", "mystery", "war", "history", "western", "fantasy",
	"adventure", "biography", "family", "disaster", "short", "adult", "sport", "sports",
}

// genreIsMusicResource §59.757: genre 的「音乐」是否指资源类型——
// 仅当不含任何影视类型词时成立〔纯音乐条目：专辑/演唱会 genre 通常纯「音乐」〕；
// 与影视词并存〔如「惊悚/音乐」〕= 题材标签，不触发 category.music。
func genreIsMusicResource(genreLower string) bool {
	if !util.ContainsAny(genreLower, "音乐", "music", "演唱会", "concert") {
		return false
	}
	return !util.ContainsAny(genreLower, filmGenreMarkers...)
}

// InferCategory 从多源信号推断类型分类
// 层级: ① 源站分类 > 音频物理事实〔isMusicAudio〕> ② 标题季集 > ③ PTGen genre > 默认电影
// §59.757 附二: isMusicAudio〔文件树纯音频〕——层级语义〔复审核 V-1973-01
// 口径修正〕：① 非空 source 时分类语义优先（tv_series/animation 等不被音频
// 覆盖——「source 最可信」与光之子案同哲学）；仅 ① 内泛化 movie 让位链
// specific 音频短路（OST 救场）+ source 空/泛化时独立短路恒 music。
// 故「纯音频恒 music」成立域=source 空或泛化 movie，非全域。
func InferCategory(c TitleComponents, sourceCategory string, ptgenGenre string, ptgenEpisodes string, isMusicAudio bool) string {
	// ① 源站分类优先（最可信）——但泛化 movie 让位 PTGen 精确类型
	// §59.319 附二十六: 光之子案——源站(CSWEB)将纪录片归 movie，PTGen
	// genre=纪录片更具体；泛化分类不应覆盖精确分类
	if cat := NormalizeSourceCategory(sourceCategory); cat != "" {
		if cat == "category.movie" {
			// 泛化 movie：PTGen 有更具体类型时让位
			// §59.757 附二: 纯音频短路 specific=music（OST 泛化 movie+
			// 豆瓣拉错条目 genre 混合——文件树救场）
			specific := ptgenGenreToSpecificCategory(ptgenGenre)
			if isMusicAudio {
				specific = "category.music"
			}
			if specific != "" && specific != "category.movie" {
				return specific
			}
		}
		return cat
	}

	// §59.757 附二回归审核修正: 纯音频短路移至 ② 季集**之前**——文件树
	// 物理事实优先于标题解析（音频合集带 SXX 标记的 edge 也能正确归
	// music；① source 命中时仍优先〔分类语义〕——层级：① > 音频 > ② > ③）
	if isMusicAudio {
		return "category.music"
	}

	// ② 标题季集 → 剧集
	if c.SeasonEpisode != "" {
		return "category.tv_series"
	}

	// ③ PTGen genre 辅助
	genreLower := strings.ToLower(ptgenGenre)
	if genreLower != "" {
		if util.ContainsAny(genreLower, "动画", "anime", "animation") {
			return "category.animation"
		}
		if util.ContainsAny(genreLower, "纪录", "documentary") {
			return "category.documentary"
		}
		if util.ContainsAny(genreLower, "综艺", "variety", "show") {
			return "category.tv_shows"
		}
		// §59.757: 影视类型词门——「惊悚/音乐」并存=题材标签不触发
		// 〔isMusicAudio 已在外层短路——此处纯 genre 语义〕
		if genreIsMusicResource(genreLower) {
			return "category.music"
		}
		if util.ContainsAny(genreLower, "体育", "sport") {
			return "category.sports"
		}
	}

	// ④ PTGen episodes > 1 → 剧集
	if ptgenEpisodes != "" && ptgenEpisodes != "0" && ptgenEpisodes != "1" {
		return "category.tv_series"
	}

	// ⑤ 默认电影
	return "category.movie"
}

// NormalizeSourceCategory 将源站分类归一化为标准键（§59.317 全键族重写）。
// 覆盖 dict category.* 全部 canonical 键 + 站方中文词；特定键先于泛化键
// （lossless_music 先于 music——防前缀误吞）。旧映射表遗留值兼容：
// "category.cartoon" 仍归 animation（存量行 P1 刷正前的显示一致性）。
// 导出：api 层 normalizeCategorySimple 委托此单点（消灭平行实现 §59.26 教训）。
func NormalizeSourceCategory(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	lower := strings.ToLower(raw)

	switch {
	// §59.317 新键族（特定→泛化排序）
	case util.ContainsAny(lower, "lossless", "无损"):
		return "category.lossless_music"
	case util.ContainsAny(lower, "audiobook", "有声书", "有聲書"):
		return "category.audiobook"
	case util.ContainsAny(lower, "ebook", "电子书", "電子書"):
		return "category.ebook"
	case util.ContainsAny(lower, "concert", "演唱"):
		return "category.concert"
	case util.ContainsAny(lower, "education", "教育", "study"):
		return "category.education"
	case util.ContainsAny(lower, "game", "游戏", "遊戲"):
		return "category.game"
	case util.ContainsAny(lower, "software", "软件", "軟體"):
		return "category.software"
	case util.ContainsAny(lower, "short_drama", "短剧", "短劇", "playlet"):
		return "category.short_drama"
	case util.ContainsAny(lower, "comic", "漫画", "漫畫"):
		return "category.comic"
	case util.ContainsAny(lower, "adult", "成人"):
		return "category.adult"
	// 媒体主类（原有键族保持）
	case util.ContainsAny(lower, "电影", "movie"):
		return "category.movie"
	case util.ContainsAny(lower, "电视剧", "剧集", "tv series", "tv-series", "series"):
		return "category.tv_series"
	case util.ContainsAny(lower, "综艺", "variety", "tv show", "show"):
		return "category.tv_shows"
	case util.ContainsAny(lower, "动画", "动漫", "anime", "animation", "cartoon"):
		return "category.animation"
	case util.ContainsAny(lower, "纪录", "documentary", "document"):
		return "category.documentary"
	case util.ContainsAny(lower, "音乐", "music", "演唱会"):
		return "category.music"
	case util.ContainsAny(lower, "体育", "sport"):
		return "category.sports"
	default:
		return ""
	}
}

// FallbackChain 标准分类降级链
// 目标站不支持某分类时，按链降级
var FallbackChain = map[string][]string{
	"category.animation":   {"category.movie", "category.other"},
	"category.documentary": {"category.movie", "category.other"},
	"category.tv_shows":    {"category.tv_series", "category.other"},
	"category.music":       {"category.other"},
	"category.sports":      {"category.other"},
	"category.other":       {"category.movie"},
}

// ptgenGenreToSpecificCategory §59.319 附二十六: PTGen genre → 具体
// category（仅当比泛化 movie 更具体时有值）。documentary/music/sports/
// tv_shows/animation 均比 movie 更具体。
func ptgenGenreToSpecificCategory(ptgenGenre string) string {
	genreLower := strings.ToLower(ptgenGenre)
	if genreLower == "" {
		return ""
	}
	if util.ContainsAny(genreLower, "动画", "anime", "animation") {
		return "category.animation"
	}
	if util.ContainsAny(genreLower, "纪录", "documentary") {
		return "category.documentary"
	}
	if util.ContainsAny(genreLower, "综艺", "variety", "show") {
		return "category.tv_shows"
	}
	// §59.757: 影视类型词门——与 InferCategory ③ 同语义
	if genreIsMusicResource(genreLower) {
		return "category.music"
	}
	if util.ContainsAny(genreLower, "体育", "sport") {
		return "category.sports"
	}
	return ""
}
