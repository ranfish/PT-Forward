package util

import (
	"regexp"
	"strings"
	"sync/atomic"
)

// ExtractGroupName 从标题末尾提取制作组名。
//
// 支持三种分隔符（按优先级）：
//   - "-"  标准格式：Title.2024-CMRG → CMRG
//   - "@"  老种子格式：-uploader@GROUP → GROUP
//   - "￡"  SSD 特有格式：￡CMCT发布者 → CMCT（取连续英文）
//
// 所有分支统一剥离尾部中文（发布者名），自动忽略 NOGROUP/N/A/NONE/UNKNOWN，
// 自动去除文件扩展名。
// groupLexicon §59.233: 组名映射资产扫描注册表（ExtractGroupName v2 第一层）。
// 词条源=release_group_mappings（sites.json groups seed + UI 词条）——
// 启动加载注入 + RefreshCache 联动重建（handleCreateGroupMapping 挂钩）。
// atomic.Pointer 编译缓存（§59.186 懒编译并发首写 fatal 教训——重建全量替换）。
var groupLexicon atomic.Pointer[regexp.Regexp]

// specialGroupTokens §59.843: 特例整体 token——合法组名含点/内部连字符
// 的形态（提取器 isValidGroupName 拒点+dash 层切内部连字符的缺口）。
// 站规黑名单点名但常规通道提取 miss 的组（YTS.MX 带点·VCB-Studio
// 带内部连字符且无映射行——DYZ-Movie 带连字符但在映射表·词表层先中
// 无需特例）。白名单收紧语义：不放开所有特殊字符（点号防误判保留）。
var specialGroupTokens = []string{"YTS.MX", "VCB-Studio"}

// SetGroupLexicon §59.233: 注入组名词表（重建 alternation 编译正则——
// 词长降序防短词先中；(?i) 扫描返回标题原词）。
func SetGroupLexicon(words []string) {
	filtered := make([]string, 0, len(words))
	for _, w := range words {
		w = strings.TrimSpace(w)
		if len(w) >= 2 {
			filtered = append(filtered, regexp.QuoteMeta(w))
		}
	}
	if len(filtered) == 0 {
		groupLexicon.Store(nil)
		return
	}
	// 词长降序（长词优先防子串抢占）
	for i := 0; i < len(filtered); i++ {
		for j := i + 1; j < len(filtered); j++ {
			if len(filtered[j]) > len(filtered[i]) {
				filtered[i], filtered[j] = filtered[j], filtered[i]
			}
		}
	}
	re, err := regexp.Compile(`(?i)(?:^|[\s._\-￡])(` + strings.Join(filtered, "|") + `)\b`)
	if err != nil {
		return
	}
	groupLexicon.Store(re)
}

// reTailSuffix §59.233: 尾部约束——命中词右侧仅剩分隔/空白/括号尾缀
// （"(已审)"/"[Free]" 类；V1.05 组名仅出现在尾部——非尾部排除，§59.233 ②定案）。
var reTailSuffix = regexp.MustCompile(`^[\s._\-]*(\([^)]*\)|\[[^\]]*\])?[\s._\-]*$`)

// matchGroupLexicon §59.233: 资产扫描——尾部约束内命中返回标题原词。
func matchGroupLexicon(clean string) string {
	re := groupLexicon.Load()
	if re == nil {
		return ""
	}
	for _, loc := range re.FindAllStringSubmatchIndex(clean, -1) {
		if loc[2] < 0 || loc[3] < 0 {
			continue
		}
		tail := clean[loc[3]:]
		if reTailSuffix.MatchString(tail) {
			return clean[loc[2]:loc[3]] // 标题原词（§59.233 ③定案）
		}
	}
	return ""
}

// ExtractGroupName 官方组版（§59.211 方案 B：@ 后段）——映射/选站/
// 状态判定消费。完整署名（Tab1 展示/重组）用 ExtractGroupNameFull。
func ExtractGroupName(title string) string {
	return extractGroupName(title, false)
}

// ExtractGroupNameFull §59.343: 完整署名版（@/£ 子组整段保留——
// §59.179 titleparser 展示语义）——Tab1/标题重组消费。
func ExtractGroupNameFull(title string) string {
	return extractGroupName(title, true)
}

func extractGroupName(title string, full bool) string {
	title = strings.TrimSpace(title)
	if title == "" {
		return ""
	}

	clean := title
	// §59.342: .torrent 补入——syncer 快照名是 .torrent 文件名（教皇的驱魔人
	// 案：尾部 "FRDS.torrent" 词表/dash 全 miss → 空组名 → no_mapping 误标）
	for _, ext := range []string{".mkv", ".mp4", ".avi", ".ts", ".wmv", ".flv", ".torrent", ".iso"} { // §59.577: .iso 补——TNND@CMCT.iso 案
		if strings.HasSuffix(strings.ToLower(clean), ext) {
			clean = clean[:len(clean)-len(ext)]
			break
		}
	}

	// §59.64: 克隆站等站点把促销状态渲染进种子标题尾部——
	// "…10bit-Yumi@FRDS\u00a0\u00a0\u00a0 [2X 50%]"（NBSP 分隔，243 The.Boys 实锤）。
	// NBSP(U+00A0) ≥128 会被 isValidGroupName 判非 ASCII 连坐整个候选（→ 空组名，
	// 编辑器报"缺失字段：release_group"）；普通空格变体则产出脏组名"BHD [Free]"
	// （release_group_mappings 必失配）。归一 NBSP + 循环剥离尾部 [..] 标记后提取。
	clean = strings.ReplaceAll(clean, "\u00a0", " ")
	for {
		trimmed := strings.TrimRight(clean, " ")
		if !strings.HasSuffix(trimmed, "]") {
			break
		}
		open := strings.LastIndex(trimmed, "[")
		if open <= 0 {
			break
		}
		clean = strings.TrimRight(trimmed[:open], " ")
	}
	// §59.342: 尾部噪声词 "torrent" 剥离——站方标题/清洗链的 ".torrent" 剥点
	// 留词形态（DB title "…mUHD-FRDS torrent"——dash 提取得 "FRDS torrent"
	// 脏组名词表 miss）。循环剥净（防御多连）。
	for {
		trimmed := strings.TrimRight(clean, " ")
		lower := strings.ToLower(trimmed)
		if strings.HasSuffix(lower, " torrent") {
			clean = trimmed[:len(trimmed)-len(" torrent")]
			continue
		}
		break
	}

	// §59.843: 特例 token 整体识别——合法组名含点/内部连字符的形态
	// （isValidGroupName 拒点+dash 层切内部连字符的提取缺口）。白名单
	// token 尾部匹配（前置分隔符锚定防 "XXYTS.MX" 误命中）——不放开
	// 所有特殊字符（保留点号防误判语义）。一处生效全通道（compliance
	// forbidden_group/发布链源站拦截/gate/teamMapping）。
	for _, tok := range specialGroupTokens {
		tokLower := strings.ToLower(tok)
		if !strings.HasSuffix(strings.ToLower(clean), tokLower) {
			continue
		}
		head := clean[:len(clean)-len(tok)]
		if head == "" || strings.ContainsAny(head[len(head)-1:], "-._ ") {
			return clean[len(clean)-len(tok):] // 原词大小写忠实
		}
	}

	// §59.343: £ 优先于 dash——titleparser.extractGroup 的 §59.211 补
	// 上移合并（dash 在 S01-S02/Blu-ray 多连字符名下产垃圾段——
	// "克兰弗德S01-S02...Blu-ray...￡cXcY@FRDS" 曾提取垃圾；£ 是无歧义
	// 组署名锚。连续英文+@子组标记段 ≥2 字符即中）。
	if pIdx := strings.LastIndex(clean, "￡"); pIdx >= 0 {
		rest := clean[pIdx+len("￡"):]
		var b strings.Builder
		for _, r := range rest {
			if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || r == '@' || (r >= '0' && r <= '9') {
				b.WriteRune(r)
			} else {
				break
			}
		}
		if b.Len() >= 2 {
			seg := b.String()
			// §59.343: 双出参——官方组版 @ 后段（§59.211 方案 B：映射/选站
			// 消费"￡cXcY@FRDS"→FRDS）；完整署名版整段（§59.179：Tab1 展示/
			// 重组忠实显示"￡cXcY@FRDS"全段）。
			if !full {
				if at := strings.LastIndex(seg, "@"); at >= 0 && at < len(seg)-1 {
					return seg[at+1:]
				}
			}
			return seg
		}
	}

	// §59.233 第一层：映射资产扫描（尾部约束内命中返回标题原词）。
	// @ 形态标题跳过（既有 @ 后段=官方组规则优先——§59.211；@ 是最强
	// 无歧义锚不依赖词表，DIY@ 通用前缀由后段规则天然剥离）。
	if !strings.Contains(clean, "@") {
		if g := matchGroupLexicon(clean); g != "" {
			return g
		}
	}

	// 尝试 "-" 分隔符
	lastDash := strings.LastIndex(clean, "-")
	// §59.193: 词内连字符（媒介/音频复合词 Blu-ray/WEB-DL/DTS-HD）非组分隔——
	// "…Live Aid 4K Blu-ray" 曾误提取组名 "ray"（Queen 案）。取连字符前词段
	// （至空格/点），为已知媒介片段时该连字符不构成分隔。
	// §59.196 修订: 需双侧证据——前段为媒介/音频片段 AND 后段为已知复合续段
	// （ray/dl/hd/ma/x 等）。仅前段命中曾误杀 "DTS-CMCT" 形态（DTS 片段为
	// DTS-HD 而设，后随组名时实为音频+组分隔——永安镇故事集案：组名提取
	// 失败→恢复链源站优先阶段整段跳过→未能从不可说恢复）。
	// §59.343: lastDash >= 0——前导连字符残留（"-FRDS"，titleparser 清理链
	// 剥除复合音频 token "DTS-HD MA" 后的形态）也是组段（§59.97 同款语义）。
	if lastDash >= 0 {
		fragStart := strings.LastIndexAny(clean[:lastDash], " ._")
		frag := strings.ToLower(clean[fragStart+1 : lastDash])
		afterTok := clean[lastDash+1:]
		if sp := strings.IndexAny(afterTok, " ._"); sp >= 0 {
			afterTok = afterTok[:sp]
		}
		afterLower := strings.ToLower(afterTok)
		switch frag {
		case "blu", "web", "dts", "dts-hd", "true", "hd":
			switch afterLower {
			case "ray", "dl", "rip", "hd", "ma", "x", "hra", "dvd":
				lastDash = -1
			}
		}
	}
	if lastDash >= 0 && lastDash < len(clean)-1 {
		group := strings.TrimSpace(clean[lastDash+1:])
		// §59.343: dash 段 DIY@ 伪复合剥离（两版一致语义——DIY 是通用标记
		// 非组员；"-DIY@CMCT" 形态 dash 紧邻 @ 前置 @ 段正则不匹配落此处）
		if strings.HasPrefix(strings.ToUpper(group), "DIY@") && len(group) > len("DIY@")+1 {
			return group[len("DIY@"):]
		}
		// §59.343: 官方组版 @ 后段（§59.211 方案 B）；完整署名版保留整段
		if !full {
			if atIdx := strings.LastIndex(group, "@"); atIdx >= 0 && atIdx < len(group)-1 {
				group = group[atIdx+1:]
			}
		}
		group = stripTrailingNonASCII(strings.TrimSpace(group))
		upper := strings.ToUpper(group)
		ignore := map[string]bool{"NOGROUP": true, "N/A": true, "NONE": true, "UNKNOWN": true}
		if !ignore[upper] && len(group) >= 2 && len(group) <= 30 && isValidGroupName(group) {
			return group
		}
	}

	// 尝试 "￡" 分隔符（SSD 特有格式）
	if pIdx := strings.LastIndex(clean, "￡"); pIdx >= 0 && pIdx < len(clean)-len("￡") {
		rest := clean[pIdx+len("￡"):]
		// §59.211 终案（用户方案 B）: @ 后段=官方组——与 dash 规则语义统一
		// （"-JK@UBits"→"UBits" §59.184 附二先例）。"￡cXcY@FRDS"→"FRDS"
		// （子组前缀无判别价值：同官方组不同子组=同族；完整署名由 titleparser
		// 保留供 Tab1 展示/重组）。此前遇 @ 截断取 "cXcY" 致映射永久 miss。
		if at := strings.LastIndex(rest, "@"); at >= 0 && at < len(rest)-1 {
			rest = rest[at+1:]
		}
		var b strings.Builder
		for _, r := range rest {
			if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') {
				b.WriteRune(r)
			} else {
				break
			}
		}
		if b.Len() >= 2 {
			return b.String()
		}
	}

	// §59.360 续二: 尾 token @ 复合统一层——分隔符泛化（用户架构视角：
	// "点是分隔符，token 才是本质"——同一个 @ 复合 token 在 dash/空格/
	// 点/£ 四种分隔符下应同结果；v0.0.1196 的"空格尾段"是分隔符特例
	// 补丁，点形态（快照名/种子名——孤儿恢复链输入形态）实锤 miss）。
	// 尾 token = 最后一个分隔符（./_/空格/tab/dash/£）之后到结尾；
	// 含 @ 且两侧各 ≥2 字符即组段（@ 无歧义锚零误伤——普通标题词
	// 不含 @；尾 token 无 @ 不触发，裸名走词表扫描层统一管）。
	// DIY@ 通用前缀剥离与 dash 分支两版一致（DIY 非组员完整署名也剥）。
	if sp := strings.LastIndexAny(clean, " ._\t-￡"); sp >= 0 && sp < len(clean)-1 {
		seg := clean[sp+1:]
		if at := strings.LastIndex(seg, "@"); at >= 2 && at < len(seg)-1 {
			if strings.HasPrefix(strings.ToUpper(seg), "DIY@") && len(seg) > len("DIY@")+1 {
				seg = seg[len("DIY@"):]
			} else if !full {
				seg = seg[at+1:]
			}
			seg = stripTrailingNonASCII(strings.TrimSpace(seg))
			if len(seg) >= 2 && len(seg) <= 30 && isValidGroupName(seg) {
				return seg
			}
		}
	}

	return ""
}

// stripTrailingNonASCII 剥离尾部的非 ASCII 字符（中文发布者名）。
// 例: "CMCT九洲客" → "CMCT", "CMCTV蒙太奇" → "CMCTV"
func stripTrailingNonASCII(s string) string {
	out := []rune(s)
	for len(out) > 0 {
		r := out[len(out)-1]
		if r >= 128 {
			out = out[:len(out)-1]
		} else {
			break
		}
	}
	return string(out)
}

// isValidGroupName 判定 "-" 分支提取的候选是否为合法制作组名。
// 含非 ASCII 字符（CJK/特殊符号）或点时返回 false——
// "2016.国语中字￡CMCT" 不是组名，应 fall through 到 ￡ 分支。
func isValidGroupName(s string) bool {
	for _, r := range s {
		if r >= 128 || r == '.' {
			return false
		}
	}
	return true
}
