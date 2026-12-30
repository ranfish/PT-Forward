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
	"context"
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

// colaEnsureResult §59.841 附十一: ensure 预查结果（Web 流程复刻——
// ensure 200 → 站方有作品走 rc 引用+category 覆盖；404 → 走 new_media
// 建组；失败 → 双带回退链兜底）。
type colaEnsureResult struct {
	Done     bool   // 预查执行成功（网络通）
	Found    bool   // 站方有此作品（ensure 200）
	MediaID  string // rc 形式（ensure 返回）
	Category string // 站内 category（getMedia 取）
}

// colaBuildPublish 组装可乐发布桥接 + form 展示键（DryRun 可见——§59.453
// 挂载教训）。返回 (payloadJSON, blockStatus, blockMsg)：blockStatus 非空
// =本地拦截（ineligible/failed，调用方 return 拒发）。
// lookup=查组预查结果（Web 流程复刻·用户定案 §59.841 附）。
func colaBuildPublish(cfg *model.PublishFormConfig, form map[string]string,
	meta *model.TorrentMetadata, tp titleparser.TechProfile, ensure *colaEnsureResult) (string, string, string) {

	if cfg == nil || meta == nil || form == nil {
		return "", "failed", "可乐发布注入缺少配置/元数据/表单"
	}
	// ① 截图门（§59.841 附三·首颗实证修正：站方 **submit** 阶段校验截图
	// 列表〔243 Bad Blood 1986·400 "The screenshot list isn't valid"——
	// wiki「API 提交 ≥3 张不同有效直链」的 submit 门槛真身；Web 04 步
	// 「内容含图免 3 张」系前端自动提取行为，API 侧须显式投递〕。
	// ≥3 张 http(s) 直链（字段投递+description 内嵌 [img] 双通道并行）
	shots := colaScreenshotURLs(parseScreenshotsCol(meta.Screenshots))
	if len(shots) < 3 {
		return "", "ineligible", fmt.Sprintf(
			"可乐发布需要至少 3 张截图（当前有效 http(s) 直链 %d 张）——站方提交时校验截图列表（首颗实证），请先在种子配置页完善截图（图床直链）后再发布", len(shots))
	}
	// ② category（type 域映射产物；§59.289 fail-fast 已保证非空——此处
	// 显式空态门〔空态三问：目标不存在必须显式选择，不静默〕）
	category := form[cfg.FormFields[model.FieldDomainType]]
	if category == "" {
		return "", "failed", "可乐分类缺失（type 域映射产物为空——检查 form_config value_mappings.type 覆盖度）"
	}
	// §59.841 附十一: ensure 结果驱动 category 覆盖 + media 分支
	siteCategory := ""
	if ensure != nil {
		siteCategory = ensure.Category
	}
	if siteCategory != "" && siteCategory != category {
		form["cola_category_site"] = siteCategory // DryRun 预警
		category = siteCategory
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

	// media 分支（§59.841 附三终版·用户定案「引用优先+错误码回退」）：
	//   有标识 → MediaID=引用（豆瓣 subject URL 归一——62932 实证 200：
	//     站方解析到作品库已有作品复用〔title #25300·含未发布层〕）
	//     + NewMedia=完整建档备用（adapter submit 回退链消费——引用被拒
	//     〔作品库真无〕→ new_media 兜底；new_media 被拒〔douban_id_taken
	//     预查盲区/竞态——库被并发建〕→ 终跳回引用）
	//   无标识 → NewMedia+other（§59.841 逻辑死锁：无标识唯一合法形态）
	//   listMedia 预查已删（§59.841 附三实证盲区：GET /media 仅含已发布
	//   种子——作品库未发布层查不到〔霹雳火 title #25300 存在但 total=0〕
	//   ——预查结果不可靠且 rc 与引用等价）
	payload := &colaPublishPayload{Metadata: md}
	identifiers := colaIdentifiersOf(meta)
	hasIdentifier := identifiers.doubanID != "" || identifiers.imdbID != "" || identifiers.tmdbURL != ""

	switch {
	// §59.841 附十一: ensure 200 → 站方有作品 → 直接 rc 引用（Web 面等价：
	// 查到已有 → 使用这部影片）——跳过豆瓣引用（rc 最精确·无需站方再解析）
	case ensure != nil && ensure.Done && ensure.Found:
		payload.MediaID = ensure.MediaID

	// ensure 404 → 站方无作品 → 直接 new_media 建组（Web 面等价：未建组
	// → 新建作品→PT-Gen 解析填入）——跳过引用（必然 404·浪费请求）
	case ensure != nil && ensure.Done && !ensure.Found && hasIdentifier:
		nm, nmStatus, nmMsg := colaNewMediaFull(meta, tp, category, identifiers)
		if nmStatus != "" {
			return "", nmStatus, nmMsg
		}
		payload.NewMedia = nm

	// ensure 失败（网络）或无标识 → 双带回退链兜底（adapter #1→#2→#3）
	case hasIdentifier:
		if ref := colaMediaReferenceOf(meta); ref != "" {
			payload.MediaID = ref
			if nm, nmStatus, _ := colaNewMediaFull(meta, tp, category, identifiers); nmStatus == "" {
				payload.NewMedia = nm
			}
		}

	// 无标识 → other 最小建档
	default:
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
	if payload.MediaID != "" {
		form["cola_media_ref"] = payload.MediaID // rc<n>（预查命中的站内组）
	} else if payload.NewMedia != nil {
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
			if season := colaSeasonRangeOf(tp.SeasonEpisode); season != "" {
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
		if season := colaSeasonRangeOf(tp.SeasonEpisode); season != "" {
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

// colaSeasonRangeOf 季范围（§59.841 附·Web 表单原文 "a number (1), a range
// (1-3) or a comma-separated list (1,3-5)"——ReleaseScope.season string(1..64)
// 契约同形）：单季 "S01E03"/"S01"→"1"；多季合集 "S01-S02"→"1-2"（§59.424
// 放行的全系列形态投范围）；miss 空串。注意 Go regexp 无 \b（RE2）。
var reColaSeasons = regexp.MustCompile(`(?i)S(\d{1,3})`)

func colaSeasonRangeOf(se string) string {
	matches := reColaSeasons.FindAllStringSubmatch(strings.TrimSpace(se), -1)
	if len(matches) == 0 {
		return ""
	}
	first, err1 := strconv.Atoi(strings.TrimLeft(matches[0][1], "0"))
	if err1 != nil || first <= 0 {
		return ""
	}
	if len(matches) == 1 {
		return strconv.Itoa(first)
	}
	last, err2 := strconv.Atoi(strings.TrimLeft(matches[len(matches)-1][1], "0"))
	if err2 != nil || last <= 0 {
		return strconv.Itoa(first) // 尾季解析失败退化单季
	}
	if first > last {
		first, last = last, first
	}
	if first == last {
		return strconv.Itoa(first)
	}
	return strconv.Itoa(first) + "-" + strconv.Itoa(last)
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

// ── media 分支（§59.841 附·Web 流程复刻）──

// colaIdentifiers 外部标识三元组（各归一形态）。
type colaIdentifiers struct {
	doubanID string // 裸数字（subject/ 尾提取或纯数字）
	imdbID   string // tt<digits>
	tmdbURL  string // https://www.themoviedb.org/... 归一
}

// colaIdentifiersOf meta 三列归一（applyPTGenLinkFallback 前置已兜底 PTGen 缓存）。
func colaIdentifiersOf(meta *model.TorrentMetadata) colaIdentifiers {
	var out colaIdentifiers
	if meta == nil {
		return out
	}
	if d := strings.TrimSpace(meta.DoubanURL); d != "" {
		if m := reColaDoubanID.FindStringSubmatch(d); len(m) > 1 {
			out.doubanID = m[1]
		} else if colaAllDigits(d) {
			out.doubanID = d
		}
	}
	if im := strings.TrimSpace(meta.IMDbURL); im != "" {
		if m := reColaIMDbID.FindStringSubmatch(strings.ToLower(im)); len(m) > 1 {
			out.imdbID = "tt" + m[1]
		}
	}
	if tm := strings.TrimSpace(meta.TMDbURL); tm != "" {
		if m := reColaTMDb.FindStringSubmatch(tm); len(m) > 1 {
			out.tmdbURL = "https://www.themoviedb.org/" + m[1]
		}
	}
	return out
}

// colaNewMediaFull 完整建档 new_media（预查未命中+标识在场——非 other 分支：
// UploadNewMedia allOf 必填=标识至少一/title 或 original_title/poster_url(https)/
// synopsis/actors(键在可空)/directors(≥1)/metadata_source 成对——PTGen 数据
// 恰好全在场〔有标识=PTGen 在〕）。剧组缺失→ineligible 拦（修正原「回退
// other」定案：scope.category 与 new_media.category 不一致会触发站方
// scope_category_mismatch 拒收——拦比错误分类诚实，行动指引走站内建组后
// 预查命中 rc）。
func colaNewMediaFull(meta *model.TorrentMetadata, tp titleparser.TechProfile,
	category string, ids colaIdentifiers) (map[string]interface{}, string, string) {

	src, _ := metadata.UnmarshalPTGenSource(meta.PTGenSourceJSON)
	// directors ≥1 硬必填（缺失拦截）
	var directors []string
	if src != nil {
		for _, d := range src.Director {
			if d = strings.TrimSpace(d); d != "" && len([]rune(d)) <= 255 {
				directors = append(directors, d)
			}
		}
	}
	if len(directors) == 0 {
		return nil, "ineligible", "可乐作品未建档且元数据缺少导演（UploadNewMedia 非 other 分支 directors 必填 ≥1）——请在站内 Web 先建组（发种页投豆瓣链接自动建档）后重发，或在种子配置页完善 PTGen 元数据"
	}

	title := strings.TrimSpace(meta.ChineseTitle)
	if title == "" && src != nil {
		title = strings.TrimSpace(src.ChineseTitle)
	}
	if title == "" {
		title = strings.TrimSpace(tp.MainTitle)
	}
	if title == "" {
		return nil, "ineligible", "可乐作品未建档且标题缺失（new_media title 必填）——请完善元数据后重发"
	}
	if r := []rune(title); len(r) > 255 {
		title = string(r[:255])
	}

	nm := map[string]interface{}{"category": category, "title": title, "directors": directors}
	if ids.doubanID != "" {
		nm["douban_id"] = ids.doubanID
	}
	if ids.imdbID != "" {
		nm["imdb_id"] = ids.imdbID
	}
	if ids.tmdbURL != "" {
		nm["tmdb_url"] = ids.tmdbURL
	}
	if poster := strings.TrimSpace(meta.Poster); strings.HasPrefix(poster, "https://") && len(poster) <= 2048 {
		nm["poster_url"] = poster
	}
	if src != nil {
		if synopsis := strings.TrimSpace(src.Introduction); synopsis != "" {
			if r := []rune(synopsis); len(r) > 16000 {
				synopsis = string(r[:16000])
			}
			nm["synopsis"] = synopsis
		}
		// actors（键必须在·可空数组——PersonInfo{Name,Character}→Actor）
		actors := make([]map[string]interface{}, 0, len(src.Cast))
		for _, p := range src.Cast {
			name := strings.TrimSpace(p.Name)
			if name == "" || len([]rune(name)) > 255 {
				continue
			}
			actor := map[string]interface{}{"name": name, "character": nil}
			if ch := strings.TrimSpace(p.Character); ch != "" && len([]rune(ch)) <= 255 {
				actor["character"] = ch
			}
			actors = append(actors, actor)
			if len(actors) >= 100 {
				break
			}
		}
		nm["actors"] = actors
	}
	if y, err := strconv.Atoi(strings.TrimSpace(tp.Year)); err == nil && y >= 1800 && y <= 2200 {
		nm["year"] = y
	} else if src != nil {
		if y, err := strconv.Atoi(strings.TrimSpace(src.Year)); err == nil && y >= 1800 && y <= 2200 {
			nm["year"] = y
		}
	}
	// metadata_source 成对（标识同源——豆瓣>IMDb>TMDb）
	switch {
	case ids.doubanID != "":
		nm["metadata_source"] = "douban"
		nm["metadata_source_id"] = ids.doubanID
	case ids.imdbID != "":
		nm["metadata_source"] = "imdb"
		nm["metadata_source_id"] = ids.imdbID
	case ids.tmdbURL != "":
		nm["metadata_source"] = "tmdb"
		nm["metadata_source_id"] = ids.tmdbURL
	}
	return nm, "", ""
}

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


// colaIntroQuote §59.841 附三定案: 内容三段结构（用户终版口径）：
//
//	[quote]tab2 声明[/quote]
//	[img]海报[/img]                          ← 简介自带首行海报·原位保留
//	[quote]tab4 简介正文[/quote]              ← 仅正文包 quote（海报行之后到简介结束）
//
// 尾部 [img] 截图块**不投递**（§59.841 附三实证：API 硬要求 04 步
// screenshots 字段 ≥3——description 不内嵌截图；assembleDescription 的
// 尾块被本函数剥除）。声明分离=quote 深度配平（首颗实证：tab2 声明含
// 嵌套 quote〔Sources/字幕/官组/禁转块〕——strings.Index 首个 [/quote]
// 是嵌套层闭合——拦腰截断产生悬挂 [quote]）。可乐特化覆写
// 〔piggoDescrPtgen 站点特化先例同位〕。
func colaIntroQuote(descr string) string {
	lines := strings.Split(descr, "\n")
	// ① 尾部回扫：连续 [img]…[/img] 行块（剥除不投——04 步字段承载）
	i := len(lines)
	for i > 0 {
		l := strings.TrimSpace(lines[i-1])
		if l == "" {
			j := i - 1
			for j > 0 && strings.TrimSpace(lines[j-1]) == "" {
				j--
			}
			if j == 0 || !strings.HasPrefix(strings.TrimSpace(lines[j-1]), "[img]") {
				i = j
				break
			}
			i = j
			continue
		}
		if !strings.HasPrefix(l, "[img]") {
			break
		}
		i--
	}
	head := strings.TrimRight(strings.Join(lines[:i], "\n"), "\n")

	// ② head 分离声明区（§59.841 附八：声明区=**连续平级 quote 块序列**
	// 全保留——源站引用块〔如有〕+致谢两句块各自独立平级；单块深度配平
	// 后**继续推进下一块**——附三的单块配平在源站引用闭合即止→致谢被误
	// 入简介区二次包 quote〔双开+尾闭错位〕；首个非 [quote] 开头=简介区
	// 起点〔封面 [img]/正文〕；块内嵌套仍深度配平〔附三根因〕）
	statement, intro := "", head
	if strings.HasPrefix(head, "[quote]") {
		pos := 0
		for pos < len(head) {
			// 跳过块间空白（\n/空格）
			for pos < len(head) && (head[pos] == '\n' || head[pos] == ' ') {
				pos++
			}
			if pos >= len(head) || !strings.HasPrefix(head[pos:], "[quote]") {
				break // 非块开头——声明区结束
			}
			// 单块深度配平找闭合
			depth, close := 0, -1
			for k := pos; k+len("[/quote]") <= len(head); k++ {
				switch {
				case strings.HasPrefix(head[k:], "[quote]"):
					depth++
					k += len("[quote]") - 1
				case strings.HasPrefix(head[k:], "[/quote]"):
					depth--
					if depth == 0 {
						close = k + len("[/quote]")
					}
					k += len("[/quote]") - 1
				}
				if close >= 0 {
					break
				}
			}
			if close < 0 {
				break // 未闭合块（防御）——声明区到此
			}
			pos = close
		}
		if pos > 0 {
			statement = strings.TrimSpace(head[:pos])
			intro = strings.TrimSpace(head[pos:])
		}
	}

	// ③ 简介首行海报行原位保留（独立段）；其后正文包 quote
	posterLine, body := "", intro
	if intro != "" {
		first := intro
		if k := strings.IndexByte(intro, '\n'); k >= 0 {
			first = intro[:k]
		}
		first = strings.TrimSpace(first)
		if strings.HasPrefix(first, "[img]") && strings.HasSuffix(first, "[/img]") {
			posterLine = first
			body = strings.TrimSpace(intro[len(first):])
		}
	}

	var b strings.Builder
	if statement != "" {
		b.WriteString(statement)
		b.WriteString("\n\n")
	}
	if posterLine != "" {
		b.WriteString(posterLine)
		b.WriteString("\n\n")
	}
	if body != "" {
		b.WriteString("[quote]")
		b.WriteString(body)
		b.WriteString("[/quote]")
	}
	return b.String()
}

// colaSiteCategoryer §59.841 附十一: ensure 预查能力断言。
type colaSiteCategoryer interface {
	LookupSiteCategory(ctx context.Context, config *model.SiteConfig, doubanID string) (string, error)
}

// colaEnsureMedia §59.841 附十一: ensure 预查（Web 流程复刻——查全库
// 含未发布层·结果驱动 media 分支）。返回 nil=预查失败（双带兜底）。
func (e *PublishExecutor) colaEnsureMedia(ctx context.Context, targetSite string, meta *model.TorrentMetadata) *colaEnsureResult {
	if e.pipe.siteProvider == nil || meta == nil {
		return nil
	}
	ids := colaIdentifiersOf(meta)
	id := ids.doubanID
	if id == "" {
		id = ids.imdbID
	}
	if id == "" {
		return nil // 无标识不走预查
	}
	ad, err := e.pipe.siteProvider.GetAdapter(ctx, targetSite)
	if err != nil {
		return nil
	}
	lookuper, ok := ad.(colaSiteCategoryer)
	if !ok {
		return nil
	}
	sc, err2 := e.pipe.siteProvider.GetSiteConfig(ctx, targetSite)
	if err2 != nil {
		return nil
	}
	cat, err3 := lookuper.LookupSiteCategory(ctx, sc, id)
	if err3 != nil {
		return nil // ensure 失败（网络/404 均归此类——404 时 cat 为空）
	}
	// LookupSiteCategory 内部：ensure 200→getMedia→category；404→""
	// 404（站方库没有）时 cat 为空但 err 为 nil——需要区分
	// 改进：让 LookupSiteCategory 返回 (found bool, category string, err error)
	// 但为了不改接口——暂时用 cat 空判断 404
	if cat == "" {
		return &colaEnsureResult{Done: true, Found: false}
	}
	return &colaEnsureResult{Done: true, Found: true, Category: cat}
}
