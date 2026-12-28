package titleparser

import (
	"regexp"
	"strconv"
	"strings"
)

// ReassembleFromTechProfile 从 TechProfile 按目标站模板重组标题（§56.34 步骤 3）。
//
// 与 Reassemble(TitleComponents) 的区别：
//   - 支持全部 v1.05 字段（edition_info/hdr/audio_channels/audio_technology 等）
//   - "medium" 字段从 SourceType + Specification 复合拼接
//   - "audio_full" 字段从 AudioCodec + AudioTechnology + AudioChannels + AudioTracks 复合拼接
//   - "bit_depth" 字段按 v1.05 规则（仅 AVC 系 10bit 输出 Hi10P）
//
// 不支持 site hook（hook 绑定 TitleComponents，如需 hook 继续用 Reassemble）。
// NormalizeSeasonPack §59.308: 完结季包季集归一——源站 RSS 常用全季区间形态
// "S01E01-S01E10"（v1.05 分集区间形态），幸运种审正则抓尾 token 判"单集 E10"→
// TAGS_COMPLETE_NO_SERIES_ALLOWED（海的开始案 90 分拒）。v1.05 权威：单季合集=S01。
// 通道 A（tags 含 complete——副标题"全N集"/源站 tag 提取，完结声明权威在标签域）
// 或通道 B（ptgenEpisodes>0 且区间 E01 起、末集=总集数——PTGen 数据加强）命中时，
// E01 起始的集区间归一为纯季号。真分集包（非 E01 起）不动。
// §59.514 刀1: 裸区间兼容（(S\d+)? 可选——Quacks E01-E06 形态站方改坏；
// 归一输出 S01 是 v1.05 规定写法非编造——信号已确认单季合集身份）。
// 单集形态（无区间）不进归一：BBC 单剧 E01∧eps=1 是合法完整形态
// （§59.424 定案不禁亦不归一）；裸单集 E01 错标修正归防线②仲裁层
// （文件树证据构造 S01——归一无文件证据不敢越权）。
func NormalizeSeasonPack(se string, tagsComplete bool, ptgenEpisodes int) string {
	if se == "" {
		return se
	}
	// 匹配 SxxEyy(-SxxEyy | -Eyy) 形态且起始 E01（§59.514: 裸 Eyy 同构）
	if m := reSeasonRangeStartE01.FindStringSubmatch(se); m != nil {
		if !tagsComplete && !(ptgenEpisodes > 0 && sameAtoi(m[2], ptgenEpisodes)) {
			return se
		}
		if m[1] != "" {
			return m[1] // 纯季号 S01（标题自带季号）
		}
		return "S01" // §59.514: 裸 E01 起区间（无 S 前缀）→ v1.05 单季合集写法
	}
	// §59.514: 裸单集 E01 归一（Quacks 型错标——合集被标首集号）：完结
	// 信号在场 ∧ 非 BBC 单剧（PTGen eps=1 是全集一集的合法形态·§59.424
	// 定案不禁亦不归一）→ S01。无信号裸单集=真分集不归一（§59.424 拦）。
	if m := reSeasonSingleE01.FindStringSubmatch(se); m != nil {
		if tagsComplete && ptgenEpisodes != 1 {
			return "S01"
		}
	}
	return se
}

// reSeasonSingleE01 裸单集 E01 形态（无区间后缀·§59.514 归一通道）。
var reSeasonSingleE01 = regexp.MustCompile(`^(?:S\d+)?E01$`)

var reSeasonRangeStartE01 = regexp.MustCompile(`^(S\d+)?E01-S?\d*E?(\d+)$`)

func sameAtoi(s string, n int) bool {
	v, err := strconv.Atoi(s)
	return err == nil && v == n
}

func ReassembleFromTechProfile(p TechProfile, tf TitleFormat) string {
	if tf.SkipReassemble {
		return ""
	}
	// 音乐类检测：Artist 非空时用音乐范式重组（§56.35 阶段 3）
	if p.Artist != "" {
		return reassembleMusic(p, tf)
	}
	// 按分类切换 paradigm（§56.35 阶段 3：ZMPT 电影 dot / 电视剧 space）
	if tf.Category != "" && len(tf.Paradigms) > 0 {
		if paradigm, ok := tf.Paradigms[tf.Category]; ok {
			tf.Paradigm = paradigm
		}
	}
	applyParadigm(&tf)
	if tf.Separator == "" {
		tf.Separator = " "
	}
	if tf.GroupConnector == "" {
		tf.GroupConnector = "-"
	}

	var parts []string
	for _, field := range tf.Order {
		val := getFieldValueFromTechProfile(p, field, tf)
		if val == "" {
			continue
		}
		if field == "group" {
			if len(parts) > 0 {
				parts[len(parts)-1] = parts[len(parts)-1] + tf.GroupConnector + val
			}
		} else {
			if tf.Separator == "." {
				val = strings.ReplaceAll(val, " ", ".")
			}
			// §59.274: 相邻槽终态去重护栏——相邻两槽输出完全相等（EqualFold）
			// 时折叠。v1.05 语法中相邻同 token 永不合法（跨槽重复族三次复发：
			// WEB×WEB-DL §59.257 / platform×medium §59.273 / ST×SPEC §59.273
			// 附——逐对修不可持续，终态护栏兜未知组合）。组名除外（group 走
			// 连接符分支不经此）。
			if len(parts) > 0 && strings.EqualFold(parts[len(parts)-1], val) {
				continue
			}
			parts = append(parts, val)
		}
	}

	result := strings.Join(parts, tf.Separator)

	if tf.RemoveSourcePrefix && !tf.ChinesePrefix {
		result = removeSourcePrefix(result)
	}
	for _, forbidden := range tf.Forbidden {
		result = strings.ReplaceAll(result, forbidden, "")
	}
	if tf.StripChinese {
		result = normalizeHalfWidth(result)
		result = stripChineseChars(result)
	}
	result = cleanSeparators(result, tf.Separator)
	if tf.ChinesePrefix && p.ChinesePrefix != "" {
		result = "[" + p.ChinesePrefix + "] " + result
	}
	if tf.BracketsForbidden {
		result = strings.ReplaceAll(result, "[", "")
		result = strings.ReplaceAll(result, "]", "")
	}
	if tf.ParensForbidden {
		result = strings.ReplaceAll(result, "(", "")
		result = strings.ReplaceAll(result, ")", "")
	}
	for _, rp := range tf.ReplacePatterns {
		if rp.From == "" {
			continue
		}
		if re, err := regexp.Compile(rp.From); err == nil {
			result = re.ReplaceAllString(result, rp.To)
		}
	}
	if tf.MaxTitleLength > 0 {
		if runes := []rune(result); len(runes) > tf.MaxTitleLength {
			result = string(runes[:tf.MaxTitleLength])
		}
	}

	return strings.TrimSpace(result)
}

// V105TitleFormat 返回 v1.05 完整顺序的 TitleFormat（17 字段 + group）。
func V105TitleFormat() TitleFormat {
	return TitleFormat{
		Separator: " ",
		Order: []string{
			"title", "season", "year", "edition_info",
			"resolution", "region_code", "platform",
			"source_type", "specification", "stereo_3d",
			"hdr", "bit_depth",
			"video_codec",
			// §59.175 定案（原文实证）：Atmos 属"对象信息"字段，位于声道数【后】
			// （qingwapt v1.05 原文常见错误明列"在声道数左侧写了Atmos"——
			// "TrueHD Atmos 7.1" 是错误形态；正确 = TrueHD 7.1 Atmos）
			"audio_codec", "audio_channels", "audio_technology", "audio_tracks",
			"group",
		},
		GroupConnector: "-",
		StripChinese:   true,
		// §59.744: v1.05 规范——HDR10 类型词应写 HDR〔非 HDR10+〕。
		// 铁证：The.Orphans 源站写 HDR → 系统改成 HDR10〔审核拒 A4〕。
		// tag.json hdr10 的 variants=["HDR"] 权威写法。
		HDR10ToHDR: true,
	}
}

// getFieldValueFromTechProfile 按 title_format 字段名从 TechProfile 取值。
// 应用 func_overrides 格式化（codecStyle/normalizeResolution/normalizeAudio 等）。
func getFieldValueFromTechProfile(p TechProfile, field string, tf TitleFormat) string {
	switch field {
	case "title":
		return p.MainTitle
	case "year":
		return p.Year
	case "season":
		return p.SeasonEpisode
	case "edition_info":
		return p.EditionInfo
	case "resolution":
		return normalizeResolution(p.Resolution, tf.ResolutionCase)
	case "region_code":
		// §59.226 附二十: 媒介门——V1.05 "地区码（仅原盘类）"。
		// 非原盘/Remux 类不写（存储保留提取值供验证层比对）。
		if !isDiscMedia(p) {
			return ""
		}
		return p.RegionCode
	case "platform":
		// §59.273: platform 槽与媒介槽同值去重（"HDTV HDTV" CCTV6 湾区晚会案
		// ——§59.235 P1 只修 medium 内部 ST==SPEC，platform×medium 跨槽同值
		// 重复未覆盖；同型参照 §59.257 WEB 省略）
		if p.SourcePlatform != "" &&
			(strings.EqualFold(p.SourcePlatform, p.SourceType) || strings.EqualFold(p.SourcePlatform, p.Specification)) {
			return ""
		}
		return p.SourcePlatform
	case "source_type":
		// §59.257: v1.05 WEB类省略片源类型（qingwapt.md "WEB类：省略此项"）——
		// §59.226 附六 ST="WEB" 是 medium/canonical 层语义（识别 WEB 语境），
		// 标题输出层与规格 WEB-DL/WEBRip 同现即重复（"WEB WEB-DL" 243 实证）
		if p.SourceType == "WEB" && (p.Specification == "WEB-DL" || p.Specification == "WEBRip") {
			return ""
		}
		// §59.273 附: ST==SPEC 同值去重（V105TitleFormat 17 字段序含 source_type
		// 与 specification 双独立槽——ST=HDTV×SPEC=HDTV 双发 "HDTV HDTV"；
		// BTV Vortex/EBCTV Mr.Vampire 案。specification 槽为规格语义权威，
		// source_type 槽让位）
		if p.Specification != "" && strings.EqualFold(p.SourceType, p.Specification) {
			return ""
		}
		return p.SourceType
	case "specification":
		return p.Specification
	case "stereo_3d":
		// §59.258: v1.05 规格值域含 HOU/HSBS（qingwapt.md 规格列表）——
		// Stereo3D 提取已有（§59.197 反驳链），重组输出层此前缺失（243 加勒比海盗4 案）
		return p.Stereo3D
	case "medium":
		return normalizeMedium(composeMedium(p))
	case "hdr":
		return normalizeHDR(p.HDR, tf.HDR10ToHDR)
	case "bit_depth":
		return formatBitDepthForTitle(p)
	case "video_codec":
		vc := p.VideoCodec
		if tf.Separator == "." {
			vc = VideoTitleForm(vc)
		}
		return codecStyle(vc, composeMedium(p))
	case "audio_codec":
		// §59.258: title_form 是点分隔资产形态（§59.27 P3）——空格分隔模式
		// 用 canonical（"DTS-HD MA"），点模式才套 TitleForm（"DTS-HD.MA"）
		if tf.Separator == "." {
			return normalizeAudio(AudioTitleForm(p.AudioCodec))
		}
		return normalizeAudio(p.AudioCodec)
	case "audio_full":
		return composeAudio(p)
	case "audio_channels":
		if shouldOmitChannels(p.AudioCodec, p.AudioChannels) {
			return ""
		}
		return p.AudioChannels
	case "audio_technology":
		return p.AudioTechnology
	case "audio_tracks":
		return audioCountWord(p.AudioTracks, tf.AudioCountSuffix)
	case "group":
		// §59.303 源限定全段优先（忠实原意：MNHD-FRDS/mUHD-FRDS 标题直出）
		if p.ReleaseGroupFull != "" {
			return p.ReleaseGroupFull
		}
		return p.ReleaseGroup
	case "release_version":
		return p.ReleaseVersion
	default:
		return ""
	}
}

// ComposeMedium §59.235 P1 附: 媒介组合值公共单点（源=规格合一去重——
// v0.0.967 修 composeMedium 漏了 API 内联副本的教训：拼接双实现漏修）。
// API 层（handleGetSeed "medium" 键）与重组层（本文件）统一消费。
func ComposeMedium(sourceType, specification string) string {
	p := TechProfile{SourceType: sourceType, Specification: specification}
	return composeMedium(p)
}

// composeMedium 从 SourceType + Specification 拼接媒介组合值。
// 当 SourceType + Specification 均为空时 fallback 到过渡字段 Medium（兼容旧数据）。
func composeMedium(p TechProfile) string {
	var parts []string
	if p.SourceType != "" {
		parts = append(parts, p.SourceType)
	}
	// §59.235 P1: 源=规格合一去重——ST 扩展（§59.233）后 HDTV/UHDTV
	// 双填（ST==SPEC）拼接成 "HDTV HDTV"（刘老庄案——codecStyle 媒介
	// 上下文参数与 API medium 键污染）。同值只出一个。
	if p.Specification != "" && !strings.EqualFold(p.Specification, p.SourceType) {
		parts = append(parts, p.Specification)
	}
	composed := strings.Join(parts, " ")
	if composed != "" {
		return composed
	}
	return p.Medium
}

// composeAudio 按 v1.05 格式拼接完整音频串（编码 Atmos 声道 音轨数）。
//
// 省略规则：
//   - AAC/MP2/MP3 且声道=2.0 → 省略声道
//   - Atmos 在声道前（v1.05 实例：TrueHD Atmos 7.1）
//   - 音轨数 > 1 时输出（如 2Audios）
func composeAudio(p TechProfile) string {
	if p.AudioCodec == "" {
		return ""
	}
	var parts []string
	parts = append(parts, p.AudioCodec)

	if p.AudioTechnology == "Atmos" {
		parts = append(parts, "Atmos")
	}

	if p.AudioChannels != "" {
		omit := shouldOmitChannels(p.AudioCodec, p.AudioChannels)
		if !omit {
			parts = append(parts, p.AudioChannels)
		}
	}

	if p.AudioTracks > 1 {
		parts = append(parts, strconv.Itoa(p.AudioTracks)+"Audios")
	}

	return strings.Join(parts, " ")
}

// shouldOmitChannels AAC/MP2/MP3 且 2.0 时省略声道（v1.05 :188）。
func shouldOmitChannels(codec, channels string) bool {
	upper := strings.ToUpper(codec)
	if (upper == "AAC" || upper == "MP2" || upper == "MP3") && channels == "2.0" {
		return true
	}
	return false
}

// formatBitDepthForTitle v1.05 :146-148：仅 AVC 系 10bit 输出 Hi10P（编码前）。
func formatBitDepthForTitle(p TechProfile) string {
	if p.BitDepth != "10bit" {
		return ""
	}
	upper := strings.ToUpper(p.VideoCodec)
	if strings.Contains(upper, "AVC") || strings.Contains(upper, "X264") ||
		strings.Contains(upper, "H.264") || strings.Contains(upper, "H264") {
		return "Hi10P"
	}
	return ""
}

// codecStyle 按媒介上下文转换视频编码写法（§56.35 阶段 1，v1.05 :150-160）。
//
// 原盘/Remux → AVC / HEVC
// WEB-DL     → H.264 / H.265
// HDTV       → H264 / H265（无点）
// 压制（Encode/WEBRip/BDRip/驼峰 BluRay）→ x264 / x265（§59.825）
//
// Writing Library 明确有 x264/x265 时（压制编码器），WEB/HDTV 也可写 x264/x265。
func codecStyle(codec, medium string) string {
	upper := strings.ToUpper(codec)
	family := ""
	switch {
	case strings.Contains(upper, "HEVC") || strings.Contains(upper, "H.265") ||
		strings.Contains(upper, "H265") || strings.Contains(upper, "X265"):
		family = "h265"
	case strings.Contains(upper, "AVC") || strings.Contains(upper, "H.264") ||
		strings.Contains(upper, "H264") || strings.Contains(upper, "X264"):
		family = "h264"
	default:
		return codec // AV1/VP9/MPEG-2 等非 H.264/H.265 族，原样返回
	}

	// x264/x265 是压制编码器，直接返回（不转换）
	if strings.Contains(upper, "X264") || strings.Contains(upper, "X265") {
		if family == "h264" {
			return "x264"
		}
		return "x265"
	}

	switch classifyMediumForCodec(medium) {
	case "disc":
		if family == "h264" {
			return "AVC"
		}
		return "HEVC"
	case "web":
		if family == "h264" {
			return "H.264"
		}
		return "H.265"
	case "hdtv":
		if family == "h264" {
			return "H264"
		}
		return "H265"
	// §59.825: 压制类（WEBRip/BDRip/Encode/驼峰 BluRay）→ x264/x265。
	// v1.05 权威（qingwapt.md 视频编码按媒介严格区分）：原盘 AVC/HEVC、
	// WEB H.264/H.265、HDTV H264/H265、压制 x264/x265——「原盘用
	// AVC/HEVC，压制用 x264/x265，严禁混用」。此前 encode 落 default
	// 原样保留 AVC/HEVC（馒头审核实抓：Godfather III 1080p NF WEBRip
	// AVC → 「實際是壓制檔,應使用 x264/H.264/x265/H.265」禁用整改）。
	// §59.532 的「空隙残留不杜撰」只约束 MI 合并层（无编码器词不把
	// HEVC 改写成 x265 的原始事实）——投递/标题层按媒介语义归一。
	case "encode":
		if family == "h264" {
			return "x264"
		}
		return "x265"
	default:
		return codec // 无法判断媒介，原样返回
	}
}

// classifyMediumForCodec 从媒介字符串推断编码写法分类。
func classifyMediumForCodec(medium string) string {
	upper := strings.ToUpper(medium)
	if strings.Contains(upper, "WEB-DL") || strings.Contains(upper, "WEBDL") {
		return "web"
	}
	if strings.Contains(upper, "WEBRIP") || strings.Contains(upper, "BDRIP") || strings.Contains(upper, "ENCODE") {
		return "encode"
	}
	if strings.Contains(upper, "UHDTV") || strings.Contains(upper, "HDTV") {
		return "hdtv"
	}
	// §59.532 解挂：驼峰 BLURAY（无连字符）=压制写法（v1.05 :34/§59.349
	// 连字符=原盘）→ encode 类。原 BLURAY 与 BLU-RAY 同归 disc——压制片源
	// （composeMedium 走 SourceType 驼峰形态）被归原盘类（Zhizn HEVC 输出
	// 路径之一·AVC 族同型 BluRay AVC 同坑）。§59.825 起 codecStyle
	// encode 分支输出 x264/x265（v1.05 严禁媒介/编码词混用）。
	if strings.Contains(upper, "BLURAY") {
		return "encode"
	}
	if strings.Contains(upper, "REMUX") || strings.Contains(upper, "BLU-RAY") {
		return "disc"
	}
	return ""
}

// normalizeResolution 分辨率大小写（§56.35：DuckBooBee 要求大写 P）。
// 默认转为小写（v1.05 规范：p 不写 P）。upper 模式只转 p→P，不影响 i。
// §59.504: 无像素形态时兜底归一 4k→2160p / 8k→4320p——parser 在标题
// 只有 "4K"/"8K" 无像素词时原值返回（reResolutionTok 像素优先·全无则
// 原值），"4k" 直通标题=词形违规（v1.05 规范不写 4K）。PT 惯例
// 4K≈2160p/8K≈4320p。仅输出层归一——tp.Resolution 本身不变（验证层
// §59.190 4K 语境交 size 仲裁逻辑零影响）。
func normalizeResolution(res, caseMode string) string {
	res = strings.ToLower(res)
	switch res {
	case "4k":
		res = "2160p"
	case "8k":
		res = "4320p"
	}
	if caseMode == "upper" && strings.HasSuffix(res, "p") {
		return res[:len(res)-1] + "P"
	}
	return res
}

// normalizeAudio 音频编码归一化（§56.35：AC3→DD, E-AC3→DDP）。
func normalizeAudio(codec string) string {
	upper := strings.ToUpper(codec)
	switch {
	case strings.Contains(upper, "E-AC-3") || strings.Contains(upper, "EAC3") ||
		strings.Contains(upper, "DDP") || strings.Contains(upper, "DD+"):
		return "DDP"
	case strings.Contains(upper, "AC-3") || strings.Contains(upper, "AC3"):
		return "DD"
	// §59.514 附十 A: 有损 DTS-ES 标题写法归一 DTS——v1.05 音频表无
	// DTS-ES 行（ES=Extended Surround 有损矩阵变体·家族归属 DTS）；
	// canonical 身份层不动（匹配/比较仍区分·docs/31 :64626 映射表）
	case strings.Contains(upper, "DTS-ES") || strings.Contains(upper, "DTS ES"):
		return "DTS"
	default:
		return codec
	}
}

// normalizeHDR HDR 格式归一化（§56.35：青蛙 HDR10→HDR 泛指）。
func normalizeHDR(hdr string, hdr10ToHDR bool) string {
	if hdr10ToHDR && hdr == "HDR10" {
		return "HDR"
	}
	// §59.226 附十三: SDR 不写出（V1.05 "SDR 资源不填此项"——不写即 SDR）
	if hdr == "SDR" {
		return ""
	}
	return hdr
}

// normalizeMedium 媒介归一化（预留扩展点）。
// isDiscMedia §59.226 附二十: 原盘族媒介判定（地区码媒介门——
// V1.05 仅原盘类标地区码）。原盘连字符族 + Remux（原盘无损重封装）。
func isDiscMedia(p TechProfile) bool {
	if p.Specification == "Remux" {
		return true
	}
	switch p.SourceType {
	case "UHD Blu-ray", "Blu-ray", "3D Blu-ray", "HD DVD", "DVD":
		return true
	}
	return false
}

func normalizeMedium(medium string) string {
	return medium
}

// audioCountWord 音轨数 → 标题字符串（§56.35：支持 audio_count_suffix 站点覆盖）。
func audioCountWord(n int, suffix string) string {
	if n <= 1 {
		return ""
	}
	if suffix == "none" {
		return strconv.Itoa(n) + "Audio"
	}
	return strconv.Itoa(n) + "Audios"
}

// applyParadigm 根据范式自动推断 separator（§56.35 阶段 2）。
//
// 仅当 Separator 未显式配置时生效。StripChinese/ChinesePrefix 仍由站点显式配置。
//
//	dot              → "."
//	space            → " "
//	chinese_prefixed → " "
func applyParadigm(tf *TitleFormat) {
	if tf.Paradigm == "" || tf.Separator != "" {
		return
	}
	switch tf.Paradigm {
	case "dot":
		tf.Separator = "."
	case "space", "chinese_prefixed":
		tf.Separator = " "
	}
}

// reSourceTagPrefix 匹配开头的 [xxx] 源站标签前缀（1-15 字符）。
var reSourceTagPrefix = regexp.MustCompile(`^\[[^\]]{1,15}\]\s*`)

// removeSourcePrefix 移除标题开头的 [站名] 源站标签前缀（§56.35 阶段 2）。
func removeSourcePrefix(s string) string {
	return reSourceTagPrefix.ReplaceAllString(s, "")
}

// normalizeHalfWidth 将全角字符归一化为半角 ASCII（§56.35 阶段 3：片名标点保护）。
//
// §56.26 规则 #50：全角标点 → 半角（：→: ，→, ！→! 等）。
// 在 stripChineseChars 之前执行，确保全角标点被转换为半角（而非删除）。
//
//	0xFF01-0xFF5E（全角字母数字标点）→ 减 0xFEE0 → 0x21-0x7E（半角）
//	0x3000（全角空格）→ 0x20（半角空格）
func normalizeHalfWidth(s string) string {
	var result []rune
	for _, r := range s {
		switch {
		case r >= 0xFF01 && r <= 0xFF5E:
			result = append(result, r-0xFEE0)
		case r == 0x3000:
			result = append(result, ' ')
		default:
			result = append(result, r)
		}
	}
	return string(result)
}
