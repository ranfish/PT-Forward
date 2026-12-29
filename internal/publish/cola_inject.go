package publish

// §59.841: 可乐（ColaPT）发布注入——automation 三步 REST 的 executor 侧数据组装。
//
// 桥接协议：colaPublishPayload JSON → form["cola_publish"]（DryRun 展示）→
// executeUploadAndDedup 搬运至 pubReq.ExtraFields["cola_publish"] →
// ColaAdapter.UploadTorrent 三步消费（adapter 只合并 expected_revision +
// pubReq 直取字段，不逐字段理解 metadata——契约合法性由本层组装保证）。
//
// 挂载：buildExecuteForm 特化段（cfg.Framework=="cola" 门控——piggo 先例防
// 站名漂移）。本地门（返回 blockStatus 非空=拦截）：
//   - 截图 ≥3 张 http(s) 直链（wiki 硬规则）
//   - variety 五键无数据源（§59.841 用户定案——不硬凑必填）
//   - category 空（空态三问：显式报错不静默）
//
// 影视外类别（music/sports/mv 等）不配 type 值映射键 → §59.289 fail-fast
// 自动拦（用户定案——可乐影视站，投 other 会建不可改的脏作品档）。

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/ranfish/pt-forward/internal/metadata"
	"github.com/ranfish/pt-forward/internal/model"
	"github.com/ranfish/pt-forward/internal/titleparser"
)

// colaPublishPayload 桥接结构（JSON 契约与 adapter.colaPublishBridge 对齐——
// 两边各自定义，JSON 是唯一契约面〔肉丝/野马同模式〕）。
type colaPublishPayload struct {
	// Metadata 站方言字段（source/resolution/video_codec/hdr/audio/subtitles/
	// release_group/release_scope/effect_subtitles——movie/other 显式
	// release_scope:null 亦在此）。description/subtitle/release_name/
	// media_info/screenshots/anonymous 由 adapter 从 pubReq 直取（⑥ 段后
	// 才是终态值）。
	Metadata map[string]interface{} `json:"metadata"`
	MediaID  string                 `json:"media_id,omitempty"`
	NewMedia map[string]interface{} `json:"new_media,omitempty"`
}

// colaBuildPublish 组装可乐发布桥接 + form 展示键（DryRun 可见——§59.453
// 挂载教训）。返回 (payloadJSON, blockStatus, blockMsg)：blockStatus 非空
// =本地拦截（ineligible/failed，调用方 return 拒发）。
func colaBuildPublish(cfg *model.PublishFormConfig, form map[string]string,
	meta *model.TorrentMetadata, tp titleparser.TechProfile, publishTitle string) (string, string, string) {

	if cfg == nil || meta == nil {
		return "", "failed", "可乐发布注入缺少配置/元数据"
	}
	// ① 截图门（wiki 硬规则 ≥3 张不同 http(s) 直链——/api-docs 口径差按
	// wiki 硬门做，§59.841）
	shots := colaScreenshotURLs(parseScreenshotsCol(meta.Screenshots))
	if len(shots) < 3 {
		return "", "ineligible", fmt.Sprintf(
			"可乐发布需要至少 3 张截图（当前有效 http(s) 直链 %d 张）——请先在种子配置页完善截图（图床直链）后再发布", len(shots))
	}
	// ② category（type 域映射产物；§59.289 fail-fast 已保证非空——此处
	// 显式空态门〔空态三问：目标不存在必须显式选择，不静默〕）
	category := form[cfg.FormFields[model.FieldDomainType]]
	if category == "" {
		return "", "failed", "可乐分类缺失（type 域映射产物为空——检查 form_config value_mappings.type 覆盖度）"
	}
	if category == "variety" {
		return "", "ineligible", "可乐综艺（variety）发布需要 show_year/issue/air_date/show_part（issue/air_date 至少一项）——当前无数据源，暂不支持自动发布（§59.841 定案）"
	}

	md := map[string]interface{}{}
	// jobs 段产物（站方枚举值直投；miss 省略——契约 optional 字段省略合法，
	// PTNexus 旧字典虚标值〔4320p→2160p 等〕不照搬）
	if v := form[cfg.FormFields[model.FieldDomainMedium]]; v != "" {
		md["source"] = v
	}
	if v := form[cfg.FormFields[model.FieldDomainStandard]]; v != "" {
		md["resolution"] = v
	}
	if v := form[cfg.FormFields[model.FieldDomainCodec]]; v != "" {
		md["video_codec"] = v
	}
	if v := colaHDRValue(tp); v != "" {
		md["hdr"] = v
	}
	if tracks := colaAudioTracks(TechTextOf(meta), tp); len(tracks) > 0 {
		md["audio"] = tracks
	}
	if subs := colaSubtitleCodes(meta); len(subs) > 0 {
		md["subtitles"] = subs
	}
	if v := colaReleaseGroupOf(meta, tp); v != "" {
		md["release_group"] = v
	}
	if scope, ok := colaReleaseScopeOf(category, tp); ok {
		md["release_scope"] = scope // movie/other → nil（显式 null——契约要求）
	}
	if colaHasEffectSubs(meta) {
		md["effect_subtitles"] = true
	}

	// media 分支（§59.841 逻辑死锁定案：有标识→media_id；无标识→
	// new_media+category=other——非 other 必填标识，无标识内容唯一合法形态）
	payload := &colaPublishPayload{Metadata: md}
	mediaRef := colaMediaReferenceOf(meta)
	if mediaRef != "" {
		payload.MediaID = mediaRef
	} else {
		nm := colaNewMediaOf(meta, tp)
		if nm != nil {
			payload.NewMedia = nm
		} else {
			return "", "failed", "可乐 new_media 组装失败（作品名缺失——无法满足 other 分支 title 必填）"
		}
	}
	b, err := json.Marshal(payload)
	if err != nil {
		return "", "failed", "序列化可乐发布桥接失败: " + err.Error()
	}

	// form 展示键（DryRun 可见）
	form["cola_category"] = category
	form["cola_media_ref"] = mediaRef
	if mediaRef == "" && payload.NewMedia != nil {
		form["cola_media_ref"] = "new_media:" + categoryOfNewMedia(payload.NewMedia)
	}
	form["cola_screenshots_n"] = strconv.Itoa(len(shots))
	if v, ok := md["source"].(string); ok {
		form["cola_source"] = v
	}
	if v, ok := md["resolution"].(string); ok {
		form["cola_resolution"] = v
	}
	if v, ok := md["hdr"].(string); ok {
		form["cola_hdr"] = v
	}
	if v, ok := md["video_codec"].(string); ok {
		form["cola_video_codec"] = v
	}
	if tracks, ok := md["audio"].([]string); ok {
		form["cola_audio"] = strings.Join(tracks, ",")
	}
	if subs, ok := md["subtitles"].([]string); ok {
		form["cola_subtitles"] = strings.Join(subs, ",")
	}
	if v, ok := md["release_group"].(string); ok {
		form["cola_release_group"] = v
	}
	if scope, ok := md["release_scope"].(map[string]interface{}); ok {
		if sb, err := json.Marshal(scope); err == nil {
			form["cola_release_scope"] = string(sb)
		}
	} else if _, exists := md["release_scope"]; exists {
		form["cola_release_scope"] = "null"
	}
	if _, ok := md["effect_subtitles"]; ok {
		form["cola_effect_subtitles"] = "true"
	}
	_ = publishTitle // release_name 由 adapter 从 pubReq.Title 直取（不进桥接）

	return string(b), "", ""
}

// categoryOfNewMedia new_media 的 category 值（展示用）。
func categoryOfNewMedia(nm map[string]interface{}) string {
	if v, ok := nm["category"].(string); ok {
		return v
	}
	return "?"
}

// colaScreenshotURLs 截图 URL 过滤（http(s) 直链 ≤2048 去重 ≤20——与
// adapter 投递形态同规；≥3 门在本层判）。
func colaScreenshotURLs(raw []string) []string {
	var out []string
	seen := map[string]bool{}
	for _, u := range raw {
		u = strings.TrimSpace(u)
		if !strings.HasPrefix(u, "http://") && !strings.HasPrefix(u, "https://") {
			continue
		}
		if len(u) > 2048 || seen[u] {
			continue
		}
		seen[u] = true
		out = append(out, u)
		if len(out) >= 20 {
			break
		}
	}
	return out
}

// colaHDRValue hdr 组合映射（40.38 枚举 9 值）。
// 数据源：tp.HDR（dict 显示名词形——"DoVi"/"DoVi HDR"/"HDR10+"/"HDR Vivid"；
// 列覆盖后与生产侧一致）。判据=同包 syncHDRTagFromProfile 先例的 Contains
// 词形链（extract.LookupStandardKey 无 hdr category——不可用）。
// 用户定案（§59.841）：裸 HDR 词形→HDR10（历史词形≈HDR10，Vivid/HLG/
// DV 都有专词；站方派生 tags 亦有"HDR"项）。
// 无 HDR 且 BitDepth=10bit → 10bit；miss 省略。
func colaHDRValue(tp titleparser.TechProfile) string {
	hdr := tp.HDR
	if hdr == "" {
		if strings.EqualFold(strings.TrimSpace(tp.BitDepth), "10bit") {
			return "10bit"
		}
		return ""
	}
	dv := strings.Contains(hdr, "DoVi") || strings.Contains(hdr, "DV") || strings.Contains(hdr, "Dolby")
	hdr10plus := strings.Contains(hdr, "HDR10+")
	hdr10 := strings.Contains(hdr, "HDR10")
	vivid := strings.Contains(hdr, "Vivid")
	hlg := strings.Contains(hdr, "HLG")
	switch {
	case dv && hdr10plus:
		return "Dolby Vision + HDR10+"
	case dv && (hdr10 || strings.Contains(hdr, "HDR")):
		// "DoVi HDR10"/"DoVi HDR"（dict canonical dv_hdr 字面无 10 但语义
		// =DV+HDR10）
		return "Dolby Vision + HDR10"
	case dv:
		return "Dolby Vision"
	case vivid:
		return "HDR Vivid"
	case hdr10plus:
		return "HDR10+"
	case hdr10:
		return "HDR10"
	case hlg:
		return "HLG"
	case strings.Contains(hdr, "HDR"):
		return "HDR10" // 裸 HDR 词形（用户定案）
	case strings.Contains(hdr, "SDR"):
		return "SDR"
	}
	if strings.EqualFold(strings.TrimSpace(tp.BitDepth), "10bit") {
		return "10bit"
	}
	return ""
}

// colaAudioTracks MI 音轨级解析（40.38 audio 自由文本 ≤20 去重——站方表单
// 形态 "DTS-HD MA 5.1"）。本项目无 PTNexus ParseAudioTracksFromMediainfo
// 等价物，基于 titleparser.ParseMISections().Audios 的 Format+Channel(s)
// 新写（§59.841）。MI 缺→tp 派生列单值兜底（AudioCodec+AudioTech+
// AudioChannels——列覆盖终态）。
func colaAudioTracks(miText string, tp titleparser.TechProfile) []string {
	var out []string
	seen := map[string]bool{}
	appendTrack := func(s string) {
		s = strings.TrimSpace(s)
		if s == "" || len(s) > 64 || seen[s] {
			return
		}
		seen[s] = true
		out = append(out, s)
	}

	sections := titleparser.ParseMISections(miText)
	if len(sections.Audios) > 0 {
		for _, aud := range sections.Audios {
			name := strings.TrimSpace(aud["format"])
			if layout := colaChannelLayout(aud["channel(s)"]); layout != "" && name != "" {
				name = name + " " + layout
			}
			appendTrack(name)
		}
	} else {
		// 派生列单值兜底（编码+对象技术+声道："TrueHD Atmos 7.1" 形态）
		parts := make([]string, 0, 3)
		for _, v := range []string{tp.AudioCodec, tp.AudioTechnology} {
			if v = strings.TrimSpace(v); v != "" {
				parts = append(parts, v)
			}
		}
		if ch := strings.TrimSpace(tp.AudioChannels); ch != "" {
			parts = append(parts, ch)
		}
		appendTrack(strings.Join(parts, " "))
	}
	if len(out) > 20 {
		out = out[:20]
	}
	return out
}

// colaChannelLayout MI Channel(s) 值（"6 channels"/"2 channels"）→站方
// 习惯声道布局（1→1.0/2→2.0/6→5.1/8→7.1，其它 "Nch"）。
func colaChannelLayout(raw string) string {
	m := reColaChannels.FindStringSubmatch(raw)
	if m == nil {
		return ""
	}
	n, err := strconv.Atoi(m[1])
	if err != nil {
		return ""
	}
	switch n {
	case 1:
		return "1.0"
	case 2:
		return "2.0"
	case 6:
		return "5.1"
	case 8:
		return "7.1"
	default:
		return strconv.Itoa(n) + "ch"
	}
}

var reColaChannels = regexp.MustCompile(`([0-9]+)\s*(?:channel|ch)`)

// colaSubtitleCodes 字幕语言码（zh/en/ja/other ≤4——40.38 SubtitleLanguage）。
// zh/en 走 meta.Tags canonical 键；ja 走 MI Text 段语言（canonical 无
// japanese_subtitle 键——MI Text 是唯一源，§59.841）。固定顺序去重。
func colaSubtitleCodes(meta *model.TorrentMetadata) []string {
	hasZh, hasEn, hasJa := false, false, false
	for _, t := range parseTagsAssets(meta.Tags) {
		switch t {
		case "tag.chinese_subtitle", "tag.bilingual_subtitle",
			"tag.bilingual_subtitle_chs_eng":
			hasZh = true
		case "tag.english_subtitle":
			hasEn = true
		}
	}
	if !hasJa {
		sections := titleparser.ParseMISections(TechTextOf(meta))
		for _, txt := range sections.Texts {
			lang := strings.ToLower(txt["language"])
			if strings.Contains(lang, "japanese") || lang == "ja" {
				hasJa = true
				break
			}
		}
	}
	var out []string
	for _, c := range []struct {
		hit bool
		val string
	}{{hasZh, "zh"}, {hasEn, "en"}, {hasJa, "ja"}} {
		if c.hit {
			out = append(out, c.val)
		}
	}
	return out
}

// colaHasEffectSubs 特效字幕 tag（effect_subtitles bool——有则投 true）。
func colaHasEffectSubs(meta *model.TorrentMetadata) bool {
	for _, t := range parseTagsAssets(meta.Tags) {
		if t == "tag.special_effects_subs" {
			return true
		}
	}
	return false
}

// colaReleaseScopeOf release_scope 组装（§59.841：§59.424 全局拦分集后
// 恒 complete 形态族——single/multiple 分支到不了，episodes 恒 null）。
// movie/other → 显式 nil（契约要求 release_scope:null）；tv/documentary
// 四键；anime 五键（anime_type 标题词判；movie→season+episodes 恒 null、
// ova/special→season null〔ona 无硬约束按 tv 处理可带季〕）。
// 未知 category 返回 ok=false（防御——不投）。
func colaReleaseScopeOf(category string, tp titleparser.TechProfile) (interface{}, bool) {
	switch category {
	case "movie", "other":
		return nil, true // 显式 null（契约：movie/other release_scope 必须为 null）
	case "anime":
		animeType := colaAnimeTypeOf(tp)
		scope := map[string]interface{}{
			"category":   "anime",
			"anime_type": animeType,
			"season":     nil,
			"scope":      "complete",
			"episodes":   nil,
		}
		switch animeType {
		case "movie":
			// allOf 硬约束：season/episodes 恒 null（已是 nil）
		case "ova", "special":
			// allOf 硬约束：season 恒 null（已是 nil）
		default: // tv/ona：可带季
			if season := colaSeasonNumberOf(tp.SeasonEpisode); season != "" {
				scope["season"] = season
			}
		}
		return scope, true
	case "tv", "documentary":
		scope := map[string]interface{}{
			"category": category,
			"season":   nil,
			"scope":    "complete",
			"episodes": nil,
		}
		if season := colaSeasonNumberOf(tp.SeasonEpisode); season != "" {
			scope["season"] = season
		}
		return scope, true
	}
	return nil, false
}

// colaAnimeTypeOf 动漫子类型标题词判（剧场版→movie/ova/ona/特别篇→
// special/默认 tv——PTNexus 同款词表；haystack=原始标题+主标+副标题）。
func colaAnimeTypeOf(tp titleparser.TechProfile) string {
	haystack := strings.ToLower(tp.RawTitle + " " + tp.MainTitle)
	switch {
	case strings.Contains(haystack, "剧场版"), strings.Contains(haystack, "劇場版"):
		return "movie"
	case strings.Contains(haystack, "ova"):
		return "ova"
	case strings.Contains(haystack, "ona"):
		return "ona"
	case strings.Contains(haystack, "特别篇"), strings.Contains(haystack, "特別篇"):
		return "special"
	default:
		return "tv"
	}
}

// colaSeasonNumberOf "S01"/"S01E03"/"S01-S02"→"1"（TrimLeft 前导零；≤0/miss
// 空串）。注意 Go regexp 无 \b（RE2）——用 E/-/结尾 三锚定。
var reColaSeason = regexp.MustCompile(`(?i)S(\d{1,3})(?:E|-|$)`)

func colaSeasonNumberOf(se string) string {
	m := reColaSeason.FindStringSubmatch(strings.TrimSpace(se))
	if m == nil {
		return ""
	}
	n, err := strconv.Atoi(strings.TrimLeft(m[1], "0"))
	if err != nil || n <= 0 {
		return ""
	}
	return strconv.Itoa(n)
}

// colaReleaseGroupOf 制作组（≤64 自由文本）：meta.ReleaseGroup 列（§59.577
// 键形态 team.xxx/NOGROUP）剥壳优先，回落 tp.ReleaseGroup（标题解析纯组名）；
// NOGROUP/other/其他不投。
func colaReleaseGroupOf(meta *model.TorrentMetadata, tp titleparser.TechProfile) string {
	for _, src := range []string{meta.ReleaseGroup, tp.ReleaseGroup} {
		v := strings.TrimSpace(src)
		if v == "" {
			continue
		}
		v = strings.TrimPrefix(v, "team.")
		if v == "" || strings.EqualFold(v, "NOGROUP") ||
			strings.EqualFold(v, "other") || v == "其他" {
			continue
		}
		if r := []rune(v); len(r) > 64 {
			return string(r[:64])
		}
		return v
	}
	return ""
}

// ── media 分支（§59.841 逻辑死锁定案）──

var (
	reColaDoubanID = regexp.MustCompile(`subject/([0-9]{1,20})`)
	reColaIMDbID   = regexp.MustCompile(`tt([0-9]{7,10})`)
	reColaTMDb     = regexp.MustCompile(`^(?:https?://)?(?:www\.)?themoviedb\.org/((?:movie|tv)/[1-9][0-9]{0,18}(?:-[^/?#\s]+)?(?:/season/[1-9][0-9]{0,3})?)/?$`)
)

// colaMediaReferenceOf 作品标识归一（40.38 MediaReference）：
// 豆瓣 subject URL（唯一合法写法）> IMDb tt 号 > TMDb URL（https://www.
// 归一）。applyPTGenLinkFallback 在 buildExecuteForm 头部已跑——列空已
// 兜底 PTGen 缓存。IMDb 正则带数字边界（https 含 tt 不误匹配）。
func colaMediaReferenceOf(meta *model.TorrentMetadata) string {
	if meta == nil {
		return ""
	}
	if d := strings.TrimSpace(meta.DoubanURL); d != "" {
		if m := reColaDoubanID.FindStringSubmatch(d); len(m) > 1 {
			return "https://movie.douban.com/subject/" + m[1] + "/"
		}
		if colaAllDigits(d) {
			return "https://movie.douban.com/subject/" + d + "/"
		}	}
	if im := strings.TrimSpace(meta.IMDbURL); im != "" {
		if m := reColaIMDbID.FindStringSubmatch(strings.ToLower(im)); len(m) > 1 {
			return "tt" + m[1]
		}
	}
	if tm := strings.TrimSpace(meta.TMDbURL); tm != "" {
		if m := reColaTMDb.FindStringSubmatch(tm); len(m) > 1 {
			return "https://www.themoviedb.org/" + m[1]
		}
	}
	return ""
}

func colaAllDigits(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// colaNewMediaOf 无标识时的 new_media（category=other——§59.841 逻辑死锁：
// 非 other 分支必填「豆瓣/IMDb/TMDb 至少一个」，而无标识恰是走 new_media
// 的前提→无标识内容唯一合法形态 other，仅强制 title；不硬凑非 other
// 必填〔directors/synopsis/poster 等〕）。title 三层兜底（列中文>PTGen
// 中文>主标）；返回 nil=连 title 都缺（调用方显式报错）。
func colaNewMediaOf(meta *model.TorrentMetadata, tp titleparser.TechProfile) map[string]interface{} {
	title := strings.TrimSpace(meta.ChineseTitle)
	if title == "" {
		if src, err := metadata.UnmarshalPTGenSource(meta.PTGenSourceJSON); err == nil && src != nil {
			title = strings.TrimSpace(src.ChineseTitle)
		}
	}
	if title == "" {
		title = strings.TrimSpace(tp.MainTitle)
	}
	if title == "" {
		return nil
	}
	if r := []rune(title); len(r) > 255 {
		title = string(r[:255])
	}
	nm := map[string]interface{}{"category": "other", "title": title}
	if src, err := metadata.UnmarshalPTGenSource(meta.PTGenSourceJSON); err == nil && src != nil {
		if synopsis := strings.TrimSpace(src.Introduction); synopsis != "" {
			if r := []rune(synopsis); len(r) > 16000 {
				synopsis = string(r[:16000])
			}
			nm["synopsis"] = synopsis
		}
	}
	if poster := strings.TrimSpace(meta.Poster); strings.HasPrefix(poster, "https://") && len(poster) <= 2048 {
		nm["poster_url"] = poster
	}
	if y, err := strconv.Atoi(strings.TrimSpace(tp.Year)); err == nil && y >= 1800 && y <= 2200 {
		nm["year"] = y
	}
	return nm
}
