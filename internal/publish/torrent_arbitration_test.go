package publish

import (
	"fmt"
	"strings"
	"testing"

	"github.com/ranfish/pt-forward/internal/model"
	"github.com/ranfish/pt-forward/internal/titleparser"
)

// §59.514 测试锚：.torrent 证据仲裁四案例（优堡拒收实战素材）。

func arbTestMeta(title, subtitle string) *model.TorrentMetadata {
	return &model.TorrentMetadata{
		InfoHash: "testhash0000000000000000000000000000",
		Title:    title,
		Subtitle: subtitle,
		Category: "category.tv_series",
	}
}

// 案例① Quacks：标题裸 E01（站方改坏）+ name S01 + 文件树 E01-E06 六文件
// → 合集修正 S01（name 权威+文件树区间双证据）
func TestArbitrateQuacks(t *testing.T) {
	e := &PublishExecutor{}
	meta := arbTestMeta("Quacks E01 2017 1080p AMZN WEBRip HEVC DDP 2.0-cXcY@FRDS",
		"江湖郎中 / 怪诞医生 | 全6集 | 主演：罗里·金尼尔 | 喜剧 | [英语] | [简中/繁中/英]")
	tp := titleparser.BuildTechProfile(meta.Title, "", "", "", "", "")
	if tp.SeasonEpisode != "E01" || tp.MainTitle != "Quacks" {
		t.Fatalf("前置: SE=%q MainTitle=%q（裸 Exx 提取失败）", tp.SeasonEpisode, tp.MainTitle)
	}
	notes := e.arbitrateFileTree(&tp, map[string]int64{
		"Quacks.E01.2017.1080p.AMZN.WEBrip.x265.10bit.AC3￡cXcY@FRDS.mkv": 1600,
		"Quacks.E02.2017.1080p.AMZN.WEBrip.x265.10bit.AC3￡cXcY@FRDS.mkv": 1600,
		"Quacks.E03.2017.1080p.AMZN.WEBrip.x265.10bit.AC3￡cXcY@FRDS.mkv": 1600,
		"Quacks.E04.2017.1080p.AMZN.WEBrip.x265.10bit.AC3￡cXcY@FRDS.mkv": 1600,
		"Quacks.E05.2017.1080p.AMZN.WEBrip.x265.10bit.AC3￡cXcY@FRDS.mkv": 1600,
		"Quacks.E06.2017.1080p.AMZN.WEBrip.x265.10bit.AC3￡cXcY@FRDS.mkv": 1600,
		"Quacks_文档.txt": 1,
	})
	if tp.SeasonEpisode != "S01" {
		t.Errorf("Quacks 修正后 SE=%q want S01（notes=%v）", tp.SeasonEpisode, notes)
	}
	// §59.424 门：归一后 S01 纯季放行（此前裸 E01 走无信号豁免误发）
	if blocked, _ := episodeReleaseBlocked(meta, &tp, nil); blocked {
		t.Error("归一 S01 后应放行")
	}
}

// 案例② Time：标题 S01 2021（漏标）+ name S01-S02 2021-2023 + 文件树两季
// → 跨季构造 S01-S02+年份区间 2021-2023
func TestArbitrateTime(t *testing.T) {
	e := &PublishExecutor{}
	meta := arbTestMeta("Time S01 2021 1080p AMZN WEBRip HEVC DDP 5.1-cXcY@FRDS",
		"警与囚 第一季 | 全3集")
	tp := titleparser.BuildTechProfile(meta.Title, "", "", "", "", "")
	if tp.SeasonEpisode != "S01" {
		t.Fatalf("前置: SE=%q", tp.SeasonEpisode)
	}
	np := titleparser.BuildTechProfile("日日夜夜_警与囚.S01-S02.Time.2021-2023.1080p.AMZN.WEBrip.x265.AC3￡cXcY@FRDS", "", "", "", "", "")
	if np.SeasonEpisode != "S01-S02" {
		t.Errorf("name SE=%q want S01-S02", np.SeasonEpisode)
	}
	if np.Year != "2021-2023" {
		t.Errorf("name Year=%q want 2021-2023（年份区间锚）", np.Year)
	}
	notes := e.arbitrateFileTree(&tp, map[string]int64{
		"Time.S01E01.2021.1080p.AMZN.WEBrip.x265.10bit.AC3￡cXcY@FRDS.mkv": 2700,
		"Time.S01E02.2021.1080p.AMZN.WEBrip.x265.10bit.AC3￡cXcY@FRDS.mkv": 2700,
		"Time.S01E03.2021.1080p.AMZN.WEBrip.x265.10bit.AC3￡cXcY@FRDS.mkv": 2700,
		"Time.S02E01.2023.1080p.AMZN.WEBrip.x265.10bit.AC3￡cXcY@FRDS.mkv": 2700,
		"Time.S02E02.2023.1080p.AMZN.WEBrip.x265.10bit.AC3￡cXcY@FRDS.mkv": 2700,
		"Time.S02E03.2023.1080p.AMZN.WEBrip.x265.10bit.AC3￡cXcY@FRDS.mkv": 2700,
	})
	if tp.SeasonEpisode != "S01-S02" {
		t.Errorf("Time 跨季构造后 SE=%q want S01-S02（notes=%v）", tp.SeasonEpisode, notes)
	}
	if tp.Year != "2021-2023" {
		t.Errorf("Time 年份区间=%q want 2021-2023", tp.Year)
	}
	// 重组终态
	rt := titleparser.ReassembleFromTechProfile(tp, titleparser.V105TitleFormat())
	if !strings.Contains(rt, "S01-S02") || !strings.Contains(rt, "2021-2023") {
		t.Errorf("重组缺跨季/年区间: %q", rt)
	}
}

// 案例③ From：标题 WEBRip vs name WEB-DL → 规格仲裁修正（站方拒收实证
// WEB-DL≠WEBRip——发布层严格不等）
// §59.514 附二重定性（用户定案）：标题 WEBRip 语义正确（MI 压制铁证）——
// name 的 WEB-DL 是发布组错误标注（站方按文件名字面审核不核对压制参数·
// From 全系列 WEBRip 10/11 站过审）。WEB 族内 name 不覆盖；MI 铁证单方向
// 纠正（WEB-DL+压制痕迹→WEBRip）；反方向无铁证不干预。
func TestArbitrateFrom(t *testing.T) {
	e := &PublishExecutor{}
	// §59.536: 跟随源站标注——标题 WEB-DL + name WEB-DL（发布组标注一致性
	// 场景·MI 即使证压制也不改写——财神强制改回/优堡「与文件名不符」拒实证）
	meta := arbTestMeta("From S04 2026 1080p WEB-DL DDP5.1 x265 10bit-Yumi@FRDS", "第四季")
	tp := titleparser.BuildTechProfile(meta.Title, "", "", "", "", "")
	tp.MIEncoded = true // MI 压制痕迹在场——§59.536 撤销后不再触发改写
	notes := e.arbitrateNameTokens(meta, &tp, "From.S04.2026.1080p.WEB-DL.DDP5.1.x265.10bit-Yumi@FRDS", nil)
	if !strings.EqualFold(tp.Specification, "WEB-DL") {
		t.Errorf("From Spec=%q want WEB-DL（跟随源站标注·MI 不改写·notes=%v）", tp.Specification, notes)
	}
	// 源站原生 WEBRip 同样保真（name 的 WEB-DL 不得覆盖标题 WEBRip——
	// §59.514 附二 name 不参与 WEB 族维持）
	tpB := titleparser.BuildTechProfile("Some Show S01 1080p WEBRip x264-GRP", "", "", "", "", "")
	e.arbitrateNameTokens(meta, &tpB, "Some.Show.S01.1080p.WEB-DL.x264-GRP", nil)
	if !strings.EqualFold(tpB.Specification, "WEBRip") {
		t.Errorf("源站 WEBRip 保真: Spec=%q want WEBRip（name 不覆盖）", tpB.Specification)
	}
}

// 案例④ Railroad：标题无品牌 + name CC → 品牌补全（CC 归一值——§59.514
// 三 pattern 统一）
func TestArbitrateRailroadCC(t *testing.T) {
	e := &PublishExecutor{}
	meta := arbTestMeta("The Underground Railroad E01 2021 1080p BluRay HEVC DTS 5.1 2Audios-cXcY@FRDS", "全10集")
	tp := titleparser.BuildTechProfile(meta.Title, "", "", "", "", "")
	notes := e.arbitrateNameTokens(meta, &tp, "地下铁道S01.The.Underground.Railroad.2021.1080p.CC..Blu-ray.x265.DTS￡cXcY@FRDS", nil)
	if tp.EditionInfo != "CC" {
		t.Errorf("品牌补全=%q want CC（notes=%v）", tp.EditionInfo, notes)
	}
}

// CC 归一统一：三词形（Criterion Collection/Criterion/CC）→ 同值 "CC"
// （§59.207 品牌反驳链同品牌不同串假杀隐患消除）
func TestCCNormalizedSingleValue(t *testing.T) {
	for _, title := range []string{
		"The Hit 1984 Criterion Collection BluRay 1080p x264 LPCM 1.0-LK@UBits",
		"Repo Man 1984 Criterion BluRay 1080p x264-LK@UBits",
		"Repo Man 1984 CC BluRay 1080p x264-LK@UBits",
	} {
		tp := titleparser.BuildTechProfile(title, "", "", "", "", "")
		if tp.EditionInfo != "CC" {
			t.Errorf("%q EditionInfo=%q want CC", title, tp.EditionInfo)
		}
	}
}

// Book of Negroes 型：裸 E01+副标全六集（通道 C）→ 归一 S01；无信号裸 E01 →
// §59.424 拦（真分集）
func TestBareE01GateAndNormalize(t *testing.T) {
	// 有信号（副标全六集）→ 归一 S01 放行
	meta := arbTestMeta("The Book Of Negroes E01 2015 1080p WEBRip HEVC DD 5.1-cXcY@FRDS",
		"【黑人之书】迷你剧 全六集 | 中英字幕")
	tp := titleparser.BuildTechProfile(meta.Title, "", "", "", "", "")
	e := &PublishExecutor{}
	e.normalizeSeasonPackOf(meta, &tp)
	if tp.SeasonEpisode != "S01" {
		t.Errorf("通道 C 归一=%q want S01", tp.SeasonEpisode)
	}
	// 无信号 → 门拦（§59.424 裸形态识别——此前走无 S/E 信号豁免漏拦）
	meta2 := arbTestMeta("Some.Show E01 2020 1080p WEBRip x264-GRP", "主演：X | 剧情")
	tp2 := titleparser.BuildTechProfile(meta2.Title, "", "", "", "", "")
	if tp2.SeasonEpisode != "E01" {
		t.Fatalf("前置: SE=%q", tp2.SeasonEpisode)
	}
	if blocked, _ := episodeReleaseBlocked(meta2, &tp2, nil); !blocked {
		t.Error("无信号裸 E01 应被 §59.424 拦截")
	}
	// BBC 单剧（E01+eps=1）：裸单集归一排除（§59.424 定案不禁亦不归一）
	tp3 := titleparser.BuildTechProfile("BBC One Show E01 2019 1080p WEBRip x264-GRP", "", "", "", "", "")
	titleparser.MergePTGenInto(&tp3, titleparser.PTGenMergeInput{Year: "2019"}, func(string, ...any) {})
	if got := titleparser.NormalizeSeasonPack(tp3.SeasonEpisode, true, 1); got != "E01" {
		t.Errorf("BBC 单剧归一=%q want E01（不归一）", got)
	}
}

// §59.613 案⑤ 优堡分集种沿用全集 name：name S01.Complete 合集声明 ×
// 文件树单视频文件（68MB 单集铁证形态）→ 事实门拦季集仲裁——tp 保持
// 标题分集形态 S01E20 交 §59.424 拦截（243 瓷器 6 颗漏拦案的根修锚）。
func TestArbitrateUBSplitEpisodeGate(t *testing.T) {
	e := &PublishExecutor{}
	meta := arbTestMeta("Visage and Soul 2026 S01E20 1080p WEB-DL H264 AAC-UBWEB",
		"借颜/不一样的她之借颜 | 第20集 | 导演: X")
	meta.Tags = `["chinese_subtitle","episode_split","ongoing","chinese_audio"]`
	tp := titleparser.BuildTechProfile(meta.Title, "", "", "", "", "")
	if tp.SeasonEpisode != "S01E20" {
		t.Fatalf("前置: SE=%q（S01E20 提取失败）", tp.SeasonEpisode)
	}
	// name=优堡全集命名（分集种沿用）+ 文件树单视频文件
	notes := e.arbitrateNameTokens(meta, &tp,
		"[借颜].Visage.and.Soul.2026.S01.Complete.1080p.WEB-DL.H264.AAC-UBWEB",
		map[string]int64{
			"[借颜].Visage.and.Soul.2026.S01.Complete.1080p.WEB-DL.H264.AAC-UBWEB/Visage.and.Soul.2026.S01E20.1080p.WEB-DL.H264.AAC-UBWEB.mkv": 68 * 1024 * 1024,
		})
	if tp.SeasonEpisode != "S01E20" {
		t.Errorf("借颜单集: SE=%q want S01E20（事实门应拦 name 洗白·notes=%v）", tp.SeasonEpisode, notes)
	}
	for _, n := range notes {
		if strings.Contains(n, "季集仲裁(name)") {
			t.Errorf("借颜单集不应出现季集仲裁 note: %q", n)
		}
	}
	// 端到端：门生效后 §59.424 拦截（episode_split 形态无完结信号）
	if blocked, _ := episodeReleaseBlocked(meta, &tp, nil); !blocked {
		t.Error("借颜 S01E20 分集形态应被 §59.424 拦截（门后保持分集形态）")
	}
}

// §59.613 案⑥ 双集包（Rise Again S01E16-S01E17·0.147GB）：两视频文件
// E16/E17 起点≠1 → 事实门拦 → 保持区间形态 → §59.424 拦。
func TestArbitrateUBDoubleEpisodeGate(t *testing.T) {
	e := &PublishExecutor{}
	meta := arbTestMeta("Rise Again 2026 S01E16-S01E17 2160p WEB-DL H265 AAC-UBWEB",
		"白日飞升 | 第16-17集")
	meta.Tags = `["chinese_subtitle","episode_split","ongoing","resolution_4k","chinese_audio"]`
	tp := titleparser.BuildTechProfile(meta.Title, "", "", "", "", "")
	if tp.SeasonEpisode != "S01E16-S01E17" {
		t.Fatalf("前置: SE=%q", tp.SeasonEpisode)
	}
	notes := e.arbitrateNameTokens(meta, &tp,
		"[白日飞升].Rise.Again.2026.S01.Complete.2160p.WEB-DL.H265.AAC-UBWEB",
		map[string]int64{
			"Rise.Again.2026.S01E16.1080p.mkv": 75 * 1024 * 1024,
			"Rise.Again.2026.S01E17.1080p.mkv": 75 * 1024 * 1024,
		})
	if tp.SeasonEpisode != "S01E16-S01E17" {
		t.Errorf("双集包: SE=%q want S01E16-S01E17（起点 E16 矛盾·notes=%v）", tp.SeasonEpisode, notes)
	}
	if blocked, _ := episodeReleaseBlocked(meta, &tp, nil); !blocked {
		t.Error("双集包应被 §59.424 拦截")
	}
}

// §59.613 反例保护① Quacks name 路径（既有案走文件树分支·此处锁 name
// 仲裁分支正例）：标题裸 E01 + name S01 + 文件树 E01-E06 完整区间 →
// 事实门不矛盾 → 采信 name → S01（合集修正正例不回归）。
func TestArbitrateQuacksNamePath(t *testing.T) {
	e := &PublishExecutor{}
	meta := arbTestMeta("Quacks E01 2017 1080p AMZN WEBRip HEVC DDP 2.0-cXcY@FRDS",
		"江湖郎中 | 全6集")
	tp := titleparser.BuildTechProfile(meta.Title, "", "", "", "", "")
	if tp.SeasonEpisode != "E01" {
		t.Fatalf("前置: SE=%q", tp.SeasonEpisode)
	}
	tree := map[string]int64{}
	for i := 1; i <= 6; i++ {
		tree[fmt.Sprintf("Quacks.E%02d.2017.1080p.AMZN.WEBrip.x265.10bit.AC3￡cXcY@FRDS.mkv", i)] = 1600
	}
	notes := e.arbitrateNameTokens(meta, &tp, "Quacks.S01.2017.1080p.AMZN.WEBrip.x265.10bit.AC3￡cXcY@FRDS", tree)
	if tp.SeasonEpisode != "S01" {
		t.Errorf("Quacks name 路径: SE=%q want S01（E01 起完整区间应采信 name·notes=%v）", tp.SeasonEpisode, notes)
	}
	found := false
	for _, n := range notes {
		if strings.Contains(n, "季集仲裁(name): E01 → S01") {
			found = true
		}
	}
	if !found {
		t.Errorf("Quacks 应有季集仲裁 note（notes=%v）", notes)
	}
}

// §59.613 反例保护② Time 跨季（S01E01 起两季六文件 min=1）：采信 name
// S01-S02 跨季构造——季集仲裁（name）+跨季（文件树）双正例不回归。
func TestArbitrateTimeNameGate(t *testing.T) {
	e := &PublishExecutor{}
	meta := arbTestMeta("Time S01 2021 1080p AMZN WEBRip HEVC DDP 5.1-cXcY@FRDS", "警与囚 第一季 | 全3集")
	tp := titleparser.BuildTechProfile(meta.Title, "", "", "", "", "")
	tree := map[string]int64{}
	for _, c := range []struct{ s, e int }{{1, 1}, {1, 2}, {1, 3}, {2, 1}, {2, 2}, {2, 3}} {
		tree[fmt.Sprintf("Time.S%02dE%02d.2021.1080p.AMZN.WEBrip.x265.10bit.AC3￡cXcY@FRDS.mkv", c.s, c.e)] = 2700
	}
	notes := e.arbitrateNameTokens(meta, &tp,
		"日日夜夜_警与囚.S01-S02.Time.2021-2023.1080p.AMZN.WEBrip.x265.AC3￡cXcY@FRDS", tree)
	if tp.SeasonEpisode != "S01-S02" {
		t.Errorf("Time 跨季: SE=%q want S01-S02（E01 起应采信·notes=%v）", tp.SeasonEpisode, notes)
	}
}

// §59.613 反例保护③ 证据缺席两形态：文件树 nil（解析失败/无树）与
// 多视频集号 token 缺席（中文名文件）→ token miss 不覆盖 → 采信 name
// （§59.514 证据分层哲学保持——缺席非矛盾）。
func TestArbitrateGateEvidenceAbsent(t *testing.T) {
	e := &PublishExecutor{}
	// 形态 A：fileTree nil
	meta := arbTestMeta("Some Show E01 2020 1080p WEBRip x264-GRP", "全10集")
	tp := titleparser.BuildTechProfile(meta.Title, "", "", "", "", "")
	notes := e.arbitrateNameTokens(meta, &tp, "Some.Show.S01.2020.1080p.WEBRip.x264-GRP", nil)
	if tp.SeasonEpisode != "S01" {
		t.Errorf("fileTree nil: SE=%q want S01（缺席采信·notes=%v）", tp.SeasonEpisode, notes)
	}
	// 形态 B：多视频但文件名无集号 token（中文形态）
	tp2 := titleparser.BuildTechProfile("Other Show E01 2021 1080p WEB-DL x264-GRP", "", "", "", "", "")
	notes2 := e.arbitrateNameTokens(meta, &tp2, "Other.Show.S01.2021.1080p.WEB-DL.x264-GRP",
		map[string]int64{
			"第一季/第一集.mkv": 1500,
			"第一季/第二集.mkv": 1500,
			"第一季/第三集.mkv": 1500,
		})
	if tp2.SeasonEpisode != "S01" {
		t.Errorf("token 缺席: SE=%q want S01（token miss 不覆盖·notes=%v）", tp2.SeasonEpisode, notes2)
	}
}

// §59.613 附一 刀2 锚：MetaEpisodeBlocked 共享纯函数九态（入口段信号——
// 列表禁选与发布链 v2 兜底直查同源）。
func TestMetaEpisodeBlocked(t *testing.T) {
	mk := func(cat, title, sub, tags string, ptgen string) *model.TorrentMetadata {
		return &model.TorrentMetadata{Category: cat, Title: title, Subtitle: sub, Tags: tags, PTGenSourceJSON: ptgen}
	}
	cases := []struct {
		name    string
		meta    *model.TorrentMetadata
		blocked bool
	}{
		// 阳性（拦·借宴案形态）
		{"借颜单集S01E20无信号", mk("category.tv_series", "Visage and Soul 2026 S01E20 1080p WEB-DL H264 AAC-UBWEB", "借颜 | 第20集 | 导演: X", `["episode_split","ongoing"]`, ""), true},
		{"双集包区间S01E16-E17", mk("category.tv_series", "Rise Again 2026 S01E16-S01E17 2160p WEB-DL", "白日飞升 | 第16-17集", "", ""), true},
		{"单集E01非全集（eps=12）", mk("category.tv_series", "Show S01E01 1080p", "", "", `{"episodes":"12"}`), true},
		{"incomplete不误命中", mk("category.tv_series", "Show S01E05 Incomplete", "", "", ""), true},
		// 阴性（放·四源+范围+形态）
		{"①tags complete放", mk("category.tv_series", "Show S01E05 1080p", "", `["complete"]`, ""), false},
		{"②主标Complete放", mk("category.tv_series", "Show Complete Series 2020", "", "", ""), false},
		{"③副标全N集放", mk("category.tv_series", "Show S01E05 1080p", "全12集完结", "", ""), false},
		{"④全集一集E01∧eps=1放", mk("category.tv_series", "BBC Single Drama S01E01", "", "", `{"episodes":"1"}`), false},
		{"范围外电影豁免", mk("category.movie", "Some Film S01E20 1080p", "第20集", "", ""), false},
		{"纯季S01合集放", mk("category.tv_series", "Show S01 2020 1080p", "", "", ""), false},
		{"跨季S01-S02放", mk("category.tv_series", "Show S01-S02 2020-2022", "", "", ""), false},
	}
	for _, c := range cases {
		blocked, reason := MetaEpisodeBlocked(c.meta)
		if blocked != c.blocked {
			t.Errorf("%s: 期望 blocked=%v 实得 %v（reason=%q）", c.name, c.blocked, blocked, reason)
		}
	}
	// nil 防御
	if b, _ := MetaEpisodeBlocked(nil); b {
		t.Error("nil 输入应不拦")
	}
}

// §59.613 附一 刀2 锚：episodeReleaseBlocked v2 文件树独立信号（优堡反向
// 形态真实增量——标题纯季+文件树单视频文件→拦；完更放行保护——副标全20集
// +文件树单文件→放）。
func TestEpisodeGateFileTreeSignal(t *testing.T) {
	// 优堡反向形态：标题/name 都说 S01 纯季（MetaEpisodeBlocked=false·tp=S01
	// 基线也放）但文件树单视频文件 → 文件树独立信号拦。
	meta := &model.TorrentMetadata{
		Category: "category.tv_series",
		Title:    "Some Show S01 2026 1080p WEB-DL H264 AAC-UBWEB",
		Subtitle: "某剧 | 第一季",
		Tags:     `["chinese_subtitle"]`,
	}
	tp := titleparser.BuildTechProfile(meta.Title, "", "", "", "", "")
	if tp.SeasonEpisode != "S01" {
		t.Fatalf("前置: SE=%q", tp.SeasonEpisode)
	}
	if blocked, _ := MetaEpisodeBlocked(meta); blocked {
		t.Fatal("前置: 纯季形态 meta 直查应不拦")
	}
	if blocked, reason := episodeReleaseBlocked(meta, &tp, map[string]int64{
		"Some.Show.S01E20.1080p.mkv": 68 * 1024 * 1024,
	}); !blocked {
		t.Error("文件树独立信号：标题纯季+单视频文件应拦（优堡反向形态）")
	} else {
		t.Log("文件树独立信号 reason:", reason)
	}
	// 完更放行保护：副标全20集（完结四源）+文件树单文件 → 宁放勿拦。
	meta2 := &model.TorrentMetadata{
		Category: "category.tv_series",
		Title:    "Some Show S01 2026 1080p WEB-DL H264 AAC-UBWEB",
		Subtitle: "某剧 全20集完结",
		Tags:     `["chinese_subtitle"]`,
	}
	tp2 := titleparser.BuildTechProfile(meta2.Title, "", "", "", "", "")
	if blocked, _ := episodeReleaseBlocked(meta2, &tp2, map[string]int64{
		"Some.Show.S01E20.1080p.mkv": 68 * 1024 * 1024,
	}); blocked {
		t.Error("完更放行保护：副标全20集+文件树单文件应放（宁放勿拦）")
	}
	// 借颜案端到端（v2 全信号）：meta 直查命中（标题 S01E20 无信号）——
	// 即使 tp 被洗白 S01+fileTree 也在场 → 拦。
	meta3 := &model.TorrentMetadata{
		Category: "category.tv_series",
		Title:    "Visage and Soul 2026 S01E20 1080p WEB-DL H264 AAC-UBWEB",
		Subtitle: "借颜 | 第20集",
		Tags:     `["episode_split","ongoing"]`,
	}
	tp3 := titleparser.BuildTechProfile("Some.Show.S01.2026", "", "", "", "", "") // tp 已被洗白成纯季形态
	if tp3.SeasonEpisode != "S01" {
		t.Fatalf("前置: 洗白形态 SE=%q", tp3.SeasonEpisode)
	}
	if blocked, _ := episodeReleaseBlocked(meta3, &tp3, nil); !blocked {
		t.Error("v2 meta 直查兜底：tp 被洗白 S01 时仍应拦（借颜案根修的第二深度）")
	}
}

// §59.619 热修锚：电影单视频文件放行（Last Mile 2024 案——v0.0.1718
// fileTree 独立信号丢失双前提致电影误拦回归锚）。
func TestEpisodeGateMovieSingleFilePass(t *testing.T) {
	// 电影单文件（Last Mile 2024 形态：movie·无 S/E·单视频文件·无完结信号）
	meta := &model.TorrentMetadata{
		Category: "category.movie",
		Title:    "Last Mile 2024 2160p WEB-DL 60Fps MAXPLUS H265 AAC-UBWEB",
		Subtitle: "最后的里程/LAST MILE：全面引爆(台)",
		Tags:     `["chinese_subtitle","high_frame_rate"]`,
	}
	tp := titleparser.BuildTechProfile(meta.Title, "", "", "", "", "")
	if blocked, reason := MetaEpisodeBlocked(meta); blocked {
		t.Fatalf("电影 meta 直查应不拦（reason=%q）", reason)
	}
	if blocked, reason := episodeReleaseBlocked(meta, &tp, map[string]int64{
		"Last.Mile.2024.2160p.mkv": 8 * 1024 * 1024 * 1024,
	}); blocked {
		t.Fatalf("电影单文件应放行（§59.619 热修·reason=%q）", reason)
	}
	// 动画电影（无 S/E）单文件同放
	anim := &model.TorrentMetadata{Category: "category.animation", Title: "Suzume 2022 1080p WEB-DL x264-GRP"}
	tpAnim := titleparser.BuildTechProfile(anim.Title, "", "", "", "", "")
	if blocked, reason := episodeReleaseBlocked(anim, &tpAnim, map[string]int64{
		"Suzume.2022.1080p.mkv": 5 * 1024 * 1024 * 1024,
	}); blocked {
		t.Fatalf("动画电影单文件应放行（reason=%q）", reason)
	}
	// 保持：剧集合集声明（tp 纯季）+文件树单文件 → 拦（优堡反向·原场景不回归）
	metaTV := &model.TorrentMetadata{
		Category: "category.tv_series",
		Title:    "Some Show S01 2026 1080p WEB-DL H264 AAC-UBWEB",
		Subtitle: "某剧 | 第一季",
	}
	tpTV := titleparser.BuildTechProfile(metaTV.Title, "", "", "", "", "")
	if tpTV.SeasonEpisode != "S01" {
		t.Fatalf("前置: SE=%q", tpTV.SeasonEpisode)
	}
	if blocked, _ := episodeReleaseBlocked(metaTV, &tpTV, map[string]int64{
		"Some.Show.S01E20.1080p.mkv": 68 * 1024 * 1024,
	}); !blocked {
		t.Fatal("剧集合集声明+文件树单文件应拦（优堡反向形态保持）")
	}
}
