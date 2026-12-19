package titleparser

import "strings"

// TechProfile 种子技术特征统一模型（§56.34，18 字段 + 过渡字段）。
//
// 作为标题解析 / MediaInfo / DOM 三源技术特征的单一事实来源（SSOT），
// 取代 TitleComponents 的割裂描述，按青蛙站 v1.05 视频标题命名规范统一建模。
//
// 字段权威源（决策 4）：
//   - 技术参数（8 字段）：MediaInfo > 标题
//   - 标题特有（8 字段）：标题 > DOM
//   - 媒介/分类（2 字段）：DOM > 标题
type TechProfile struct {
	// === 标题特有字段（权威源：标题解析，8 字段）===
	MainTitle      string `json:"main_title"`      // 1. 主标题（剧名）
	SeasonEpisode  string `json:"season_episode"`  // 2. 季集信息（S01 / S01E03）
	Year           string `json:"year"`            // 3. 年份
	EditionInfo    string `json:"edition_info"`    // 4. 其他信息（IMAX/Extended/Remastered...）
	RegionCode     string `json:"region_code"`     // 6. 地区码（ITA/USA/JPN，仅原盘类）
	SourcePlatform string `json:"source_platform"` // 7. 内容分发方（NF/AMZN/DSNP）
	ReleaseGroup   string `json:"release_group"`   // 17. 制作组
	// §59.303 组名源限定全段（如 MNHD-FRDS/mUHD-FRDS）——仅重组标题消费（忠实
	// 原意：限定词=压制源标记非组名）；Tab1/簇识别/映射等下游一律读 ReleaseGroup
	// （纯组名）。@FRDS 成员署名两值相等（extractGroup @ 锚本返全段）
	ReleaseGroupFull string `json:"release_group_full,omitempty"`
	// §59.319 附三十二: 原始完整标题——重编码标记排除（x264/x265/Xvid）
	// 扫这里而非 MainTitle（净化剧名不含编码词——雀起乡 Blu-ray.x265
	// 误判原盘案第三层根因）。Mini profile 构造点必传（meta.Title）。
	RawTitle      string `json:"raw_title,omitempty"`
	Stereo3D      string `json:"stereo_3d"`      // 19. 3D 封装（HSBS/HOU/SBS/OU——§59.197 仅标题解析；双显异值=不同封装形态）
	ChinesePrefix string `json:"chinese_prefix"` // 18. 中文名前缀 [中文名]

	// === 技术参数字段（权威源：MediaInfo，8 字段）===
	Resolution     string `json:"resolution"` // 5. 分辨率（4320p/2160p/1080p/720p/480p/1440p）
	HDR            string `json:"hdr"`
	FrameRate      string `json:"frame_rate"`     // §59.226 附二十一: 帧率（MI 原值优先/标题 60fps 兜底）              // 10. HDR 类型（HDR10/HDR10+/DoVi/DoVi HDR/HDR Vivid/HLG）
	BitDepth       string `json:"bit_depth"`      // 11. bit 信息（8bit/10bit）
	MIEncoded      bool   `json:"-"`              // §59.626: General 段压制工具值语义词表（域分离后纯净铁证）
	VideoWLPresent bool   `json:"-"`              // §59.626: Video 段 WL 在场（流编码器域原始信号——IsEncode spec 复合消费）
	MIHasVideo     bool   `json:"-"`              // §59.151: MI 存在 Video 层（判据可信前提）
	MIWebVerdict   string `json:"-"`              // §59.517: WEB 族引擎裁决（official/civilian/空=不判定）
	MIWebRule      string `json:"-"`              // §59.517: 引擎命中规则名（仲裁 note 透出）
	FromBDInfo     bool   `json:"-"`              // §59.319 附十六: MI 输入为 BDInfo 报告（原盘铁证——报告仅原盘存在）
	VideoCodec     string `json:"video_codec"`    // 12. 视频编码（x264/x265/HEVC/AVC/AV1...）
	AudioCodec     string `json:"audio_codec"`    // 13. 音频编码（DDP/DD/DTS/DTS-HD MA/TrueHD/FLAC/AAC...）
	AudioChannels  string `json:"audio_channels"` // 14. 声道数（2.0/5.1/7.1）
	// §59.453: MI General 容器 Format（Matroska/MPEG-4/BDAV...）——
	// 好学格式槽消费（文件格式语义）；标题解析无此维度（MI 唯一源）。
	ContainerFormat string `json:"container_format,omitempty"`
	AudioTechnology string `json:"audio_technology"` // 15. 对象信息（Atmos）
	AudioTracks     int    `json:"audio_tracks"`     // 16. 音轨数

	// === 媒介/分类字段（权威源：DOM，2 字段）===
	SourceType    string `json:"source_type"`   // 8. 片源类型（Blu-ray/UHD Blu-ray/BluRay/DVDRip）
	Specification string `json:"specification"` // 9. 规格（Remux/WEB-DL/WEBRip/HDTV）

	// === 过渡兼容字段（步骤 2/3 增强后迁移到正式字段）===
	ReleaseVersion string `json:"release_version,omitempty"` // 发布版本（PROPER/REPACK），步骤 3 合并到 EditionInfo
	Medium         string `json:"medium,omitempty"`          // 媒介（组合值），步骤 3 拆分到 SourceType + Specification

	// === 音乐字段（§56.35 阶段 3，仅音乐类种子有值，视频类为空）===
	Artist        string `json:"artist,omitempty"`          // 艺术家名
	Album         string `json:"album,omitempty"`           // 专辑名
	ChineseArtist string `json:"chinese_artist,omitempty"`  // 中文艺术家名
	ChineseAlbum  string `json:"chinese_album,omitempty"`   // 中文专辑名
	SampleRate    string `json:"sample_rate,omitempty"`     // 采样率（如 "96.0"）
	AudioBitDepth string `json:"audio_bit_depth,omitempty"` // 位深（如 "24"）
}

// MediumCanonicalOf §59.226 附四: 媒介 canonical 纯函数单点——
// spec/st/IsEncode → canonical 值（Remux/WEB-DL/WEBRip/HDTV/UHDTV/
// Encode/DVD/原盘族）。发布映射（lookupByStdKey 站点适配）与前端
// 展示统一消费同一判定（前端 siteMediumDisplay 规则副本废除）。
//
// 优先级：⓪FromBDInfo 原盘铁证（§59.319 附十六——压制写法启发式不覆盖，
// MTeam 等站方标题恒无连字符致 ③ 误判 Encode——Under Current 案）
// ①spec 显式（Remux/WEB-DL/WEBRip/HDTV/UHDTV/BDRip/DVDRip→Encode）
// ②ST 原盘连字符族 ③ST 压制写法（无连字符 BluRay）→Encode ④UHD Remux
// 联动（§59.226 附八: 2160p ∧ Remux → "UHD Remux"——站点词表独立项）
// ⑤DVD 非 Rip ⑥IsEncode 兜底 ⑦空。
// hasReencodeMark §59.319 附三十二: 重编码标记检测统一单点——扫
// RawTitle（原始标题，Mini profile 构造点传 meta.Title），
// MainTitle 兜底（老调用方只填净化剧名的场景恒 false，无害）。
func hasReencodeMark(p TechProfile) bool {
	if p.RawTitle != "" {
		return HasReencodeCodecInTitle(p.RawTitle)
	}
	return HasReencodeCodecInTitle(p.MainTitle)
}

// hasWebOrRemuxTokenInTitle §59.698 ③④WEB/Remux 词形双通道：标题松散含
// WEB-DL/Remux 族词形 → 已有确定性形态〔不落入 Encode 升格层〕。spec 列
// 只是标题 token 提取的缓存——原始标题才是权威〔242 实证：空格松散命名
// spec 提取 miss 但标题 token 在场〕。词形族 Contains 级（松散命名适配）。
func hasWebOrRemuxTokenInTitle(raw, main string) bool {
	t := strings.ToLower(raw)
	if t == "" {
		t = strings.ToLower(main)
	}
	for _, kw := range []string{"remux", "web-dl", "webdl", "web rip", "webrip", "web-rip"} {
		if strings.Contains(t, kw) {
			return true
		}
	}
	return false
}

// WebMediumKeyOfTitle §59.698 ③WEB 词形→medium 键（spec/SourceType 提取
// miss 的 fallback 消费）：webrip 族→medium.webrip（压制 WEB）；纯 webdl
// 族→medium.webdl。无 WEB 词形返回空。Remux 词形不归此函数〔spec 提取
// 的主通道已覆盖 100%——松散 Remux 形态零实证〕。
func WebMediumKeyOfTitle(raw, main string) string {
	t := strings.ToLower(raw)
	if t == "" {
		t = strings.ToLower(main)
	}
	if t == "" {
		return ""
	}
	for _, kw := range []string{"web rip", "webrip", "web-rip"} {
		if strings.Contains(t, kw) {
			return "medium.webrip"
		}
	}
	for _, kw := range []string{"web-dl", "webdl"} {
		if strings.Contains(t, kw) {
			return "medium.webdl"
		}
	}
	return ""
}

func MediumCanonicalOf(p TechProfile) string {
	spec := p.Specification
	st := p.SourceType
	// §59.319 附十六: BDInfo 报告=原盘实锤（证据等级高于标题写法启发式）——
	// 无连字符压制写法归原盘族+连字符规范化；分辨率联动 UHD
	// §59.319 附二十三: MINBD 排除——x264/x265 重编码后保持 BDMV 结构的
	// "缩小版原盘"（CMCT 等组），有 BDInfo 报告但非原盘（PT 站归 Encode）；
	// 标题的重编码标记（x264/x265）不被铁证覆盖
	if p.FromBDInfo && !HasReencodeCodecInTitle(p.MainTitle) {
		switch st {
		case "UHD Blu-ray", "Blu-ray", "3D Blu-ray", "UHD BluRay", "BluRay", "3D BluRay":
			uhd := strings.EqualFold(p.Resolution, "2160p") || p.Resolution == "4K"
			if uhd {
				return "UHD Blu-ray 原盘"
			}
			if strings.Contains(st, "3D") {
				return "3D Blu-ray 原盘"
			}
			return "Blu-ray 原盘"
		}
	}
	switch spec {
	case "Remux":
		// §59.226 附八: UHD Remux canonical 区分（分辨率联动）
		if strings.EqualFold(p.Resolution, "2160p") || p.Resolution == "4K" {
			return "UHD Remux"
		}
		return "Remux"
	case "WEB-DL":
		// §59.626 单点生产：WEB-DL 标注 + MI 压制铁证（General 值语义词
		// 表·MIEncoded）→ canonical Encode（From 案纠错——Tab1 展示=
		// 发布投递=MI 真相同源单点）。MIEncoded=false（流侧四类形态/
		// 无 MI）→ WEB-DL（12 颗案）。
		if p.MIEncoded {
			return "Encode"
		}
		return "WEB-DL"
	case "WEBRip":
		// §59.166 From S04 案定案: WEBRip 媒介跟 Encode
		return "Encode"
	case "HDTV":
		return "HDTV"
	case "UHDTV":
		return "UHDTV"
	case "BDRip", "DVDRip", "TVRip", "HDDVDRip":
		return "Encode"
	}
	switch st {
	case "UHD Blu-ray", "Blu-ray", "3D Blu-ray":
		// §59.319 附三十二: 连字符原盘分支补重编码排除——标题含
		// x264/x265/xvid 时是压制写法（雀起乡 Blu-ray.x265 误判原盘案），
		// 与 FromBDInfo 分支的 MINBD 排除（附二十三）同语义。
		if hasReencodeMark(p) {
			return "Encode"
		}
		return st + " 原盘"
	case "UHD BluRay", "BluRay", "3D BluRay":
		return "Encode"
	case "HD DVD":
		return "DVD"
	}
	if strings.Contains(st, "DVD") && !strings.Contains(st, "Rip") {
		return "DVD"
	}
	if IsEncode(p) {
		return "Encode"
	}
	return ""
}

// IsEncode 判定 Encode（压制）资源（v1.05：Encode 规格为空，由片源写法/编码族区分）。
//
// 判定信号（任一命中且非 Remux/WEB/HDTV 规格）：
//   - 片源为压制写法（BluRay/UHD BluRay/3D BluRay，无连字符）
//   - 视频编码为压制族（x264/x265/Xvid）
func IsEncode(p TechProfile) bool {
	// §59.151: MI Writing library 铁证优先（Encoded=有编码器写入痕迹——
	// WEB-DL 同 spec 双种子 MI 一编码一原生的实证；spec/标题循环依赖废除）
	if p.MIEncoded {
		// §59.517: WEB 族引擎裁决优先——平台 x264 流（sc0/stitchable 等
		// 组合官方信号）Writing library 在场但视频流未二压 → 非 Encode。
		// 良性混合防御同源：official 裁决只对 WEB 族规格生效（原盘/压制
		// 语境的 Encoded 语义不变）。
		if p.MIWebVerdict == WEBVerdictOfficial && isWebSpecToken(p.Specification) {
			return false
		}
		return true
	}
	// §59.626 spec 复合：Video 段 WL（流编码器域歧义信号）在非「WEB-DL
	// 原流标注」语境保留 §59.151 压制判定（BDAV m2ts/MKV 纯 CLI 压制无
	// General 前端标记——Video x264 是唯一信号；WEBRip=压制标注亦维持）；
	// WEB-DL 标注语境让位（12 颗案——WEB-DL+Video Tencent-V265/x264 流
	// 侧不判压制·信任原流声明）。
	if p.VideoWLPresent && !strings.EqualFold(p.Specification, "WEB-DL") {
		return true
	}
	// §59.694（HDH 案·合取标题自报）：全域无编码痕迹〔MI 工具+标题自报〕
	// 才判原生。原仅查 MI 域——x265 压制的 MI 常双信号缺〔General 仅封装器
	// libmatroska〔词表正确排除〕+Video 段无 WL〕——「MI 无压制痕迹」≠「视频
	// 流原生」——标题 x264/x265/Xvid 自报是压制写法铁证〔§59.319 附三十二
	// 「覆盖一切原盘信号」在 MI 路径的落地——原 :205 位置被本分支先行短路〕。
	// 仲裁层旁证：arbitrateSTScript 已按标题标记降格 SourceType 连写——本
	// 分支原形态=无视仲裁结果。Remux/WEB-DL spec 由 :194 排除天然保护。
	if p.MIHasVideo && !p.MIEncoded && !hasReencodeMark(p) {
		// MI 存在 Video 层且全域无编码痕迹 = 原生（原盘直流/未重编码 WEB-DL）
		if p.Specification != "BDRip" && p.Specification != "DVDRip" && p.Specification != "TVRip" {
			// §59.698 ②排除法升格层：MKV 容器+无 spec 声明+标题无 Remux/WEB
			// 词形+无压制铁证 → Encode〔剩余唯一解〕。十环境实证：Remux 可
			// 判别率 1650/1650=100%〔token/spec 双通道零沉默〕——落入此层者
			// 物理上只剩 Encode〔73 颗 lowbr 码率全<10Mbps 自洽〕。「先排除
			// 确定的，留下不确定，由不确定升格为确定」——消灭「无证据=默认
			// 原生」错误源〔HDH 案根因〕。原生仅剩 BDAV/BDInfo 容器〔真原盘〕。
			if p.ContainerFormat == "Matroska" && p.Specification == "" &&
				!hasWebOrRemuxTokenInTitle(p.RawTitle, p.MainTitle) {
				return true
			}
			return false
		}
	}
	switch p.Specification {
	case "Remux", "WEB-DL", "WEBRip", "HDTV", "UHDTV", "BDRip", "DVDRip", "TVRip":
		return false
	}
	switch p.SourceType {
	case "BluRay", "UHD BluRay", "3D BluRay":
		return true
	}
	// §59.319 附三十二: 标题重编码标记（x264/x265/Xvid）=压制写法，
	// 覆盖一切原盘信号（连字符不宣示原盘——雀起乡 Blu-ray.x265 案）。
	// 置于编码族 switch 前：mini profile 的 VideoCodec 列归一化为
	// HEVC（丢 x265）时 RawTitle 是唯一线索（构造点必传 meta.Title）。
	// spec 排除已先行（Remux/WEB/HDTV 不受影响）。
	if hasReencodeMark(p) {
		return true
	}
	switch p.VideoCodec {
	case "x264", "x265", "Xvid":
		return p.SourceType != "Blu-ray" && p.SourceType != "UHD Blu-ray" && p.SourceType != "3D Blu-ray"
	}
	return false
}

// TechProfileFromTitle 从 TitleComponents 构造 TechProfile（仅标题源，无 MediaInfo 纠正）。
//
// 步骤 1 过渡实现：只映射 TitleComponents 中已有的字段。
// EditionInfo / RegionCode / SourceType / Specification / AudioChannels /
// AudioTechnology / AudioTracks 留待步骤 2（ParseTitle 增强）填充。
func TechProfileFromTitle(c TitleComponents) TechProfile {
	return TechProfile{
		MainTitle:        c.MainTitle,
		SeasonEpisode:    c.SeasonEpisode,
		Year:             c.Year,
		ReleaseVersion:   c.ReleaseVersion,
		Resolution:       c.Resolution,
		SourcePlatform:   c.SourcePlatform,
		HDR:              c.HDRFormat,
		VideoCodec:       c.VideoCodec,
		BitDepth:         c.BitDepth,
		AudioCodec:       c.AudioCodec,
		ReleaseGroup:     c.ReleaseGroup,
		ReleaseGroupFull: c.ReleaseGroupFull,
		ChinesePrefix:    c.ChinesePrefix,
		Medium:           c.Medium,
	}
}

// TechProfileToComponents 从 TechProfile 回填 TitleComponents（兼容旧接口）。
//
// 用于 InferCategory（只依赖 SeasonEpisode）和前端兼容（result["title_components"]）。
// 技术参数字段（Resolution/VideoCodec/AudioCodec/HDR/BitDepth）是 MediaInfo 合并后的值。
func TechProfileToComponents(p TechProfile) TitleComponents {
	return TitleComponents{
		MainTitle:        p.MainTitle,
		SeasonEpisode:    p.SeasonEpisode,
		Year:             p.Year,
		ReleaseVersion:   p.ReleaseVersion,
		Resolution:       p.Resolution,
		SourcePlatform:   p.SourcePlatform,
		Medium:           p.Medium,
		HDRFormat:        p.HDR,
		VideoCodec:       p.VideoCodec,
		BitDepth:         p.BitDepth,
		AudioCodec:       p.AudioCodec,
		ReleaseGroup:     p.ReleaseGroup,
		ReleaseGroupFull: p.ReleaseGroupFull,
		ChinesePrefix:    p.ChinesePrefix,
	}
}

// HasReencodeCodecInTitle §59.319 附二十三: 标题含重编码标记——
// x264/x265/Xvid 词形（词边界防误命中如 "x264" 在文件名中为编码声明）。
// MINBD（CMCT 等组的"缩小版原盘"）标题必带 x264/x265——是重编码的
// 明确声明，不被 FromBDInfo 原盘铁证覆盖（PT 站归 Encode 非原盘）。
// §59.578 附: 导出（tag_inferer 结构通道复用——MiniBD 排除单源）。
func HasReencodeCodecInTitle(title string) bool {
	lower := strings.ToLower(title)
	// §59.698 ①AV1 词表扩展：AV1=CLI 编码器名（发布者自报压制）——与
	// x264/x265 同构。「真原盘恒无 AV1」（碟片标准 AVC/HEVC/MPEG-2）——
	// 零误伤的物理保证比 x264 更强（243 实测 63 颗族群）。VP9 不加（全库
	// 零实证——零案例哲学）。
	for _, codec := range []string{"x264", "x265", "xvid", "av1"} {
		if strings.Contains(lower, codec) {
			return true
		}
	}
	return false
}
