package titleparser

// §59.856: BI 报告音轨/字幕行级解析——在脚下副标题 v2 的 ⑦音频语言/⑧字幕段
// 数据源。BI 路径为新增（mainAudioFields 只存首条无语言概念）；MI 路径复用
// ParseMISections+selectBestAudioStream 零新代码（fields["language"] 直通）。
//
// BI 双形态（§59.653 追记三）：
//   - 完整版（本地 go-bdinfo 扫描·2760 行）：尾部 QUICK SUMMARY 行式
//     "Audio: English / DTS-HD Master Audio / 5.1 / 48 kHz / ..." /
//     "Subtitle: English / 32.571 kbps"
//   - 精简版（源站详情转述·115 行）：无 QUICK 汇总，数据在 "AUDIO:" 表段
//     （列式 Codec/Language/Bitrate/Description）与 "SUBTITLES:" 表段
import (
	"strings"
)

// BDAudioTrack BI 音轨结构化（§59.856 ⑦ 段数据）。
type BDAudioTrack struct {
	Language string // English/French/Chinese...
	Format   string // DTS-HD Master Audio/Dolby Digital Audio/TrueHD Audio...
	Channels string // 5.1/7.1/2.0
}

// ParseBDAudioTracks BI 报告全音轨解析（行式+表段 fallback）。
func ParseBDAudioTracks(bdText string) []BDAudioTrack {
	if strings.TrimSpace(bdText) == "" {
		return nil
	}
	var tracks []BDAudioTrack
	for _, line := range strings.Split(bdText, "\n") {
		trimmed := strings.TrimSpace(line)
		// 隐藏流前缀（* 音轨=DoVi EL 等非主轨——§59.653 追记三语义）
		hidden := strings.HasPrefix(trimmed, "* ")
		if hidden {
			trimmed = strings.TrimSpace(strings.TrimPrefix(trimmed, "*"))
		}
		if !strings.HasPrefix(trimmed, "Audio: ") {
			continue
		}
		fields := strings.Split(strings.TrimPrefix(trimmed, "Audio: "), " / ")
		if len(fields) < 2 {
			continue
		}
		t := BDAudioTrack{
			Language: strings.TrimSpace(fields[0]),
			Format:   strings.TrimSpace(fields[1]),
		}
		if len(fields) >= 3 {
			t.Channels = strings.TrimSpace(fields[2])
		}
		tracks = append(tracks, t)
	}
	if len(tracks) > 0 {
		return tracks
	}
	// 表段 fallback（精简版 BDI：AUDIO: 表列式）
	return parseBDAudioTable(bdText)
}

// parseBDAudioTable 精简版 BDI 的 AUDIO: 表段（列式·语言列直收）。
func parseBDAudioTable(bdText string) []BDAudioTrack {
	var tracks []BDAudioTrack
	inAudio := false
	for _, line := range strings.Split(bdText, "\n") {
		trimmed := strings.TrimSpace(line)
		upper := strings.ToUpper(trimmed)
		if upper == "AUDIO:" {
			inAudio = true
			continue
		}
		if inAudio && strings.HasSuffix(upper, ":") && upper != "AUDIO:" {
			inAudio = false // 下一表段开始
			continue
		}
		if !inAudio {
			continue
		}
		// 表行形如 "DTS-HD Master Audio   English   3059 kbps   ..."
		// 语言列=已知语言词匹配（列位置不稳定——词锚定）
		lang := matchKnownLanguageToken(trimmed)
		if lang == "" {
			continue
		}
		tracks = append(tracks, BDAudioTrack{Language: lang})
	}
	return tracks
}

// knownBILanguages BI 报告常见语言词（英文原词·词锚定）。
var knownBILanguages = map[string]string{
	"English": "English", "French": "French", "German": "German",
	"Spanish": "Spanish", "Italian": "Italian", "Japanese": "Japanese",
	"Chinese": "Chinese", "Korean": "Korean", "Russian": "Russian",
	"Portuguese": "Portuguese", "Cantonese": "Cantonese",
	"Mandarin": "Mandarin", "Thai": "Thai", "Vietnamese": "Vietnamese",
	"Polish": "Polish", "Dutch": "Dutch", "Swedish": "Swedish",
	"Norwegian": "Norwegian", "Danish": "Danish", "Finnish": "Finnish",
	"Arabic": "Arabic", "Hindi": "Hindi", "Turkish": "Turkish",
	"Greek": "Greek", "Hebrew": "Hebrew", "Hungarian": "Hungarian",
	"Czech": "Czech", "Ukrainian": "Ukrainian", "Indonesian": "Indonesian",
	"Malay": "Malay", "Tagalog": "Tagalog", "Bulgarian": "Bulgarian",
}

// matchKnownLanguageToken 行内语言词锚定（词级匹配防子串伪命中）。
func matchKnownLanguageToken(line string) string {
	for _, tok := range strings.Fields(line) {
		if lang, ok := knownBILanguages[tok]; ok {
			return lang
		}
	}
	return ""
}

// ParseBDSubtitleLangs BI 报告字幕轨语言序列（QUICK SUMMARY Subtitle 行式；
// SUBTITLES: 表段 fallback）。顺序=报告序（第一条=⑧ 段「无中文取第一条」依据）。
func ParseBDSubtitleLangs(bdText string) []string {
	if strings.TrimSpace(bdText) == "" {
		return nil
	}
	var langs []string
	for _, line := range strings.Split(bdText, "\n") {
		trimmed := strings.TrimSpace(line)
		hidden := strings.HasPrefix(trimmed, "* ")
		if hidden {
			trimmed = strings.TrimSpace(strings.TrimPrefix(trimmed, "*"))
		}
		if !strings.HasPrefix(trimmed, "Subtitle: ") {
			continue
		}
		lang := strings.TrimSpace(strings.TrimPrefix(trimmed, "Subtitle: "))
		if i := strings.Index(lang, " / "); i > 0 {
			lang = strings.TrimSpace(lang[:i])
		}
		if lang != "" {
			langs = append(langs, lang)
		}
	}
	if len(langs) > 0 {
		return langs
	}
	// SUBTITLES: 表段 fallback
	return parseBDSubtitleTable(bdText)
}

// parseBDSubtitleTable 精简版 BDI 的 SUBTITLES: 表段。
func parseBDSubtitleTable(bdText string) []string {
	var langs []string
	inSubs := false
	for _, line := range strings.Split(bdText, "\n") {
		trimmed := strings.TrimSpace(line)
		upper := strings.ToUpper(trimmed)
		if upper == "SUBTITLES:" {
			inSubs = true
			continue
		}
		if inSubs && strings.HasSuffix(upper, ":") && upper != "SUBTITLES:" {
			inSubs = false
			continue
		}
		if !inSubs {
			continue
		}
		if lang := matchKnownLanguageToken(trimmed); lang != "" {
			langs = append(langs, lang)
		}
	}
	return langs
}

// BestAudioLanguageMI §59.856 ⑦ 段 MI 路径：MI 文本→最高规格轨语言（中文）。
// 复用 selectBestAudioStream（评论轨排除+首现 tie）。空串=无可解析。
func BestAudioLanguageMI(miText string) string {
	streams := miStreamsFromAudios(ParseMISections(miText).Audios)
	if len(streams) == 0 {
		return ""
	}
	best := selectBestAudioStream(streams)
	return LanguageToCN(best.fields["language"])
}

// miStreamsFromAudios ParseMISections 的 Audios（map 列表）→ miStream 列表
// （selectBestAudioStream 消费形态）。
func miStreamsFromAudios(audios []map[string]string) []miStream {
	streams := make([]miStream, 0, len(audios))
	for _, a := range audios {
		streams = append(streams, miStream{name: "audio", fields: a})
	}
	return streams
}

// FirstSubtitleLangMI §59.856 ⑧ 段 MI 路径：Text 段语言扫描——
// Chinese 命中返回 "中字"；无中文返回第一条语言（X字）；空串=无可解析。
func FirstSubtitleLangMI(miText string) string {
	texts := ParseMISections(miText).Texts
	if len(texts) == 0 {
		return ""
	}
	for _, t := range texts {
		if strings.EqualFold(t["language"], "Chinese") {
			return "中字"
		}
	}
	first := texts[0]["language"]
	if first == "" {
		return ""
	}
	return LanguageToShortCN(first) + "字"
}

// SelectBestBDAudio 按 Tab1 基建规格链（audioSpecRank>首现 tie）选最高规格轨。
// Format→codec 映射复用 audioFromMI（MI Format 行与 BI Format 值域同源——
// "DTS-HD Master Audio"/"Dolby Digital Audio"/"TrueHD Audio" 等）。
func SelectBestBDAudio(tracks []BDAudioTrack) BDAudioTrack {
	if len(tracks) == 0 {
		return BDAudioTrack{}
	}
	bestIdx, bestRank := 0, -1
	for i, t := range tracks {
		codec, _ := audioFromMI(t.Format, "")
		rank := audioSpecRank[codec]
		if rank > bestRank {
			bestIdx, bestRank = i, rank
		}
	}
	return tracks[bestIdx]
}

// languageCN 语言→中文映射（§59.856 ⑦ 段输出形态·miss 原样）。
// ⑧ 字幕段消费简称形态（英字/法字）——全称输出给 ⑦（英语/法语）。
var languageCN = map[string]string{
	"English": "英语", "French": "法语", "German": "德语",
	"Spanish": "西班牙语", "Italian": "意大利语", "Japanese": "日语",
	"Chinese": "中文", "Korean": "韩语", "Russian": "俄语",
	"Portuguese": "葡萄牙语", "Cantonese": "粤语", "Mandarin": "国语",
	"Thai": "泰语", "Vietnamese": "越南语", "Polish": "波兰语",
	"Dutch": "荷兰语", "Swedish": "瑞典语", "Norwegian": "挪威语",
	"Danish": "丹麦语", "Finnish": "芬兰语", "Arabic": "阿拉伯语",
	"Hindi": "印地语", "Turkish": "土耳其语", "Greek": "希腊语",
	"Hebrew": "希伯来语", "Hungarian": "匈牙利语", "Czech": "捷克语",
	"Ukrainian": "乌克兰语", "Indonesian": "印尼语", "Malay": "马来语",
	"Tagalog": "他加禄语", "Bulgarian": "保加利亚语",
}

// languageShortCN 语言→中文单字简称（⑧ 字幕段「X字」形态——PT 惯例英字/法字）。
var languageShortCN = map[string]string{
	"English": "英", "French": "法", "German": "德",
	"Spanish": "西", "Italian": "意", "Japanese": "日",
	"Chinese": "中", "Korean": "韩", "Russian": "俄",
	"Portuguese": "葡", "Cantonese": "粤", "Mandarin": "国",
	"Thai": "泰", "Vietnamese": "越", "Polish": "波",
	"Dutch": "荷", "Swedish": "瑞", "Norwegian": "挪",
	"Danish": "丹", "Finnish": "芬", "Arabic": "阿",
	"Hindi": "印", "Turkish": "土", "Greek": "希",
	"Hebrew": "希", "Hungarian": "匈", "Czech": "捷",
	"Ukrainian": "乌", "Indonesian": "尼", "Malay": "马",
	"Tagalog": "菲", "Bulgarian": "保",
}

// LanguageToCN 语言→中文（miss 原样返回）。
func LanguageToCN(lang string) string {
	if cn, ok := languageCN[lang]; ok {
		return cn
	}
	return lang
}

// BestAudioLanguageBD ⑦ 段高层：BI 文本→最高规格轨语言（中文）。
// 空串=无可解析（调用方按四分支守门处理）。
func BestAudioLanguageBD(bdText string) string {
	tracks := ParseBDAudioTracks(bdText)
	if len(tracks) == 0 {
		return ""
	}
	return LanguageToCN(SelectBestBDAudio(tracks).Language)
}

// FirstSubtitleLangBD ⑧ 段高层：BI 字幕→中文命中返回 "中字"；
// 无中文返回第一条语言（X字简称——PT 惯例英字/法字）；空串=无可解析。
func FirstSubtitleLangBD(bdText string) string {
	langs := ParseBDSubtitleLangs(bdText)
	if len(langs) == 0 {
		return ""
	}
	for _, l := range langs {
		if strings.EqualFold(l, "Chinese") {
			return "中字"
		}
	}
	return LanguageToShortCN(langs[0]) + "字"
}

// LanguageToShortCN 语言→中文单字简称（⑧ 字幕段消费·miss 取全称首字）。
func LanguageToShortCN(lang string) string {
	if short, ok := languageShortCN[lang]; ok {
		return short
	}
	cn := LanguageToCN(lang)
	if cn == "" || cn == lang {
		return lang
	}
	r := []rune(cn)
	return string(r[0])
}
