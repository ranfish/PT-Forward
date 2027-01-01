package api

import (
	"context"
	"strings"
	"testing"

	"github.com/ranfish/pt-forward/internal/description"
	"github.com/ranfish/pt-forward/internal/model"
	"github.com/ranfish/pt-forward/internal/publish"
	"github.com/ranfish/pt-forward/internal/setting"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

// §59.516 v0.0.1461 锚：简介引用清洗任务——残留行净化（引用块整删·正文
// 保留）·干净行零触碰·幂等（二轮 changed=0）。
func TestDeclBackfillTask(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := db.AutoMigrate(&model.TorrentMetadata{}, &setting.Setting{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	f := publish.NewDeclarationFilter(setting.NewRepository(db), nil)
	h := &PublishTorrentsHandler{db: db, declFilter: f}
	rows := []model.TorrentMetadata{
		{InfoHash: "aa", Statement: "[quote][color=#ff0000]您的保种是(1PTBA)站长久发展的重要保证！自觉保种[/color][/quote]正文声明保留"},
		{InfoHash: "bb", Description: "[quote]郑重声明：本站提供的所有作品均是用户自行搜集并且上传[/quote]简介正文保留"},
		{InfoHash: "cc", Statement: "干净的声明"},
	}
	for i := range rows {
		if err := db.Create(&rows[i]).Error; err != nil {
			t.Fatalf("seed: %v", err)
		}
	}
	ctx := context.Background()
	patterns := f.GetPatterns(ctx)
	if len(patterns) == 0 {
		t.Fatal("前置：生效词表为空")
	}
	h.declBackfill.total = len(rows)
	h.runDeclBackfillTask(rows, patterns)

	// ① 残留净化：quote 块剥除·正文保留
	var aa model.TorrentMetadata
	db.Where("info_hash = ?", "aa").First(&aa)
	if aa.Statement != "正文声明保留" {
		t.Errorf("aa statement=%q（应剥 quote 块留正文）", aa.Statement)
	}
	var bb model.TorrentMetadata
	db.Where("info_hash = ?", "bb").First(&bb)
	if bb.Description != "简介正文保留" {
		t.Errorf("bb description=%q（应剥 quote 块留正文）", bb.Description)
	}
	// ② 干净行零触碰
	var cc model.TorrentMetadata
	db.Where("info_hash = ?", "cc").First(&cc)
	if cc.Statement != "干净的声明" {
		t.Errorf("cc statement=%q（干净行不应被改）", cc.Statement)
	}
	// ③ 计数：changed=2·done=3·failed=0
	if h.declBackfill.changed != 2 || h.declBackfill.done != 3 || h.declBackfill.failed != 0 {
		t.Errorf("计数 changed=%d done=%d failed=%d（应 2/3/0）", h.declBackfill.changed, h.declBackfill.done, h.declBackfill.failed)
	}
	// ④ 幂等：二轮（重新查询——生产语义=任务启动时读库·已净化行零变化）
	var fresh []model.TorrentMetadata
	db.Where("info_hash IN ?", []string{"aa", "bb", "cc"}).Find(&fresh)
	h.declBackfill.changed = 0
	h.declBackfill.done = 0
	h.declBackfill.active = true
	h.declBackfill.finished = false
	h.declBackfill.total = len(fresh)
	h.runDeclBackfillTask(fresh, patterns)
	if h.declBackfill.changed != 0 || h.declBackfill.done != 3 {
		t.Errorf("幂等失败：changed=%d done=%d（应 0/3）", h.declBackfill.changed, h.declBackfill.done)
	}
}

// §59.746 附锚：SelectRows 全库口径（用户定案三按钮统一全库——原「生效
// 词 LIKE 超集 ∪ re-append 候选」预筛退役·v0.0.1523 转义锚的使命随之
// 终结）。全库=返回全部行·Filter/ComposeStatement 逐行仲裁幂等。
func TestDeclBackfillSelectRows(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := db.AutoMigrate(&model.TorrentMetadata{}, &setting.Setting{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	f := publish.NewDeclarationFilter(setting.NewRepository(db), nil)
	h := &PublishTorrentsHandler{db: db, declFilter: f}
	seed := []model.TorrentMetadata{
		// ① 空 statement + 官组（正常组名）→ 全库口径下也选中
		{InfoHash: "sel1", DetailSourceJSON: `{"site_name":"朋友","release_group":"FRDS"}`},
		// ② 空 statement + NOGROUP → 全库口径下也选中（Filter 仲裁零变化）
		{InfoHash: "skip1", DetailSourceJSON: `{"site_name":"朋友","release_group":"NOGROUP"}`},
		// ③ 含水印词 statement → 选中（Filter 将清洗）
		{InfoHash: "sel2", Statement: "含互珍互重，禁转PTT的声明"},
		// ④ 干净且非空 statement → 选中（Filter 仲裁零变化）
		{InfoHash: "skip5", Statement: "干净声明", DetailSourceJSON: `{"site_name":"朋友"}`},
	}
	for i := range seed {
		if err := db.Create(&seed[i]).Error; err != nil {
			t.Fatalf("seed: %v", err)
		}
	}
	ctx := context.Background()
	rows, err := h.declBackfillSelectRows(ctx)
	if err != nil {
		t.Fatalf("select: %v", err)
	}
	if len(rows) != 4 {
		t.Errorf("全库口径应返回全部 4 行, got %d", len(rows))
	}
	got := map[string]bool{}
	for _, r := range rows {
		got[r.InfoHash] = true
	}
	for _, want := range []string{"sel1", "sel2", "skip1", "skip5"} {
		if !got[want] {
			t.Errorf("全库口径漏行 %s", want)
		}
	}
}

// §59.542 追记五锚：空 statement + 官组 → 行级直接 re-append——原实现被
// `row.Statement != ""` 守卫整体跳过（即使预选中也不处理）。
// 追记六锚升级：组名从 title 提取（发布链 :3053 同源）——detail_source_json
// 的 release_group 是槽位键（team.other）·误用致「team.other官组作品」错形态。
func TestDeclBackfillEmptyStatementReappend(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := db.AutoMigrate(&model.TorrentMetadata{}, &setting.Setting{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	f := publish.NewDeclarationFilter(setting.NewRepository(db), nil)
	h := &PublishTorrentsHandler{db: db, declFilter: f}
	rows := []model.TorrentMetadata{
		// ① 空 statement + title 含真实组名（Pope 案形态：detail_source
		// 是槽位键 team.other·title 里才是 FRDS 真身）→ 致谢用 FRDS
		{InfoHash: "ee", SiteName: "柠檬不甜", Title: "The Pope's Exorcist 2023 2160p UHD BluRay DoVi HDR x265 TrueHD 7.1 Atmos-mUHD-FRDS", DetailSourceJSON: `{"site_name":"柠檬不甜","release_group":"team.other"}`},
		// ② 空 statement + title 无组名 + 槽位键 → 不 append（组名提取空）
		{InfoHash: "ff", SiteName: "朋友", Title: "Some Movie 2023 1080p BluRay", DetailSourceJSON: `{"site_name":"朋友","release_group":"NOGROUP"}`},
	}
	for i := range rows {
		if err := db.Create(&rows[i]).Error; err != nil {
			t.Fatalf("seed: %v", err)
		}
	}
	ctx := context.Background()
	patterns := f.GetPatterns(ctx)
	h.declBackfill.total = len(rows)
	h.runDeclBackfillTask(rows, patterns)

	var ee model.TorrentMetadata
	db.Where("info_hash = ?", "ee").First(&ee)
	if ee.Statement == "" {
		t.Fatal("ee statement 仍为空（空 statement+官组未 re-append）")
	}
	if !strings.Contains(ee.Statement, "FRDS") || !strings.Contains(ee.Statement, "互珍互重，禁转PTT") {
		t.Errorf("ee statement=%q（应含真实组名 FRDS+禁转PTT 两句致谢）", ee.Statement)
	}
	if strings.Contains(ee.Statement, "team.other") {
		t.Errorf("ee statement=%q（致谢组名误用槽位键 team.other——应从 title 提取真实组名）", ee.Statement)
	}
	if !strings.Contains(ee.Statement, "color=blue") {
		t.Errorf("ee statement=%q（应为 blue 原生形态）", ee.Statement)
	}
	var ff model.TorrentMetadata
	db.Where("info_hash = ?", "ff").First(&ff)
	if ff.Statement != "" {
		t.Errorf("ff statement=%q（无组名应保持空）", ff.Statement)
	}
	// 计数：changed=1（ee）·done=2·failed=0
	if h.declBackfill.changed != 1 || h.declBackfill.done != 2 || h.declBackfill.failed != 0 {
		t.Errorf("计数 changed=%d done=%d failed=%d（应 1/2/0）", h.declBackfill.changed, h.declBackfill.done, h.declBackfill.failed)
	}
	// 幂等：二轮零变化（Filter 剥掉再加回 final==原值不 UPDATE）
	var fresh []model.TorrentMetadata
	db.Where("info_hash IN ?", []string{"ee", "ff"}).Find(&fresh)
	h.declBackfill.changed = 0
	h.declBackfill.done = 0
	h.declBackfill.active = true
	h.declBackfill.finished = false
	h.declBackfill.total = len(fresh)
	h.runDeclBackfillTask(fresh, patterns)
	if h.declBackfill.changed != 0 {
		t.Errorf("幂等失败：changed=%d（应 0）", h.declBackfill.changed)
	}
}

// §59.577 附（1633·猫 tid=802365 Send Help SPHD 案）: 编码日志纳入清洗
// 范围（用户定案——词表签名生效）+ backfill 三辨门对齐（外站组行不 append
// 官组块——旧 buildThanks 无三辨门的错形态防回归锚）。
func TestDeclBackfillEncoderLog(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := db.AutoMigrate(&model.TorrentMetadata{}, &setting.Setting{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	f := publish.NewDeclarationFilter(setting.NewRepository(db), nil)
	h := &PublishTorrentsHandler{db: db, declFilter: f}
	// 三辨门注入（生产=main 装配期闭包；测试模拟同形态）——测完恢复 nil
	// 防污染同包其它测试（TestDeclBackfillEmptyStatementReappend 依赖
	// nil→全按官组的兼容语义）。
	description.SetGroupKindChecker(func(g string) description.GroupKind {
		if g == "SPHD" {
			return description.GroupKindExternal
		}
		if g == "ZZZUNK" {
			return description.GroupKindUnknown
		}
		return description.GroupKindOfficial
	})
	defer description.SetGroupKindChecker(nil)

	rows := []model.TorrentMetadata{
		// ① 猫案复刻：statement=纯编码日志 quote（191 字实证形态）+ title
		// 含外站组 SPHD → 清洗后小组模板（非官组块——三辨门）
		{InfoHash: "enc1", SiteName: "猫", Title: "Send Help 2026 2160p UHD BluRay DoVi HDR10+ x265 TrueHD 7.1 Atmos 2Audios-SPHD",
			Statement: "[quote]x265 [INFO]: frame I:  1252, Avg QP:11.54  kb/s: 85071.08\nx265 [INFO]: frame P:  32378, Avg QP:12.22  kb/s: 54477.34\nx265 [INFO]: frame B: 128971, Avg QP:14.00  kb/s: 38788.84[/quote]"},
		// ② 对照：未知组 → 不合成（诚实——原样空）
		{InfoHash: "enc2", SiteName: "猫", Title: "Some Movie 2026 1080p BluRay x264-ZZZUNK",
			Statement: "[quote]x264 [info]: frame I:   700, Avg QP:15.00  kb/s: 12000.00[/quote]"},
	}
	for i := range rows {
		if err := db.Create(&rows[i]).Error; err != nil {
			t.Fatalf("seed: %v", err)
		}
	}
	ctx := context.Background()
	patterns := f.GetPatterns(ctx)
	// §59.746 附：全库口径——SelectRows 返回全部行（含词命中/不命中的）。
	selected, err := h.declBackfillSelectRows(ctx)
	if err != nil {
		t.Fatalf("select: %v", err)
	}
	if len(selected) != 2 {
		t.Fatalf("全库口径应返回全部 2 行, got %d", len(selected))
	}
	h.declBackfill.total = len(rows)
	h.runDeclBackfillTask(rows, patterns)

	var enc1 model.TorrentMetadata
	db.Where("info_hash = ?", "enc1").First(&enc1)
	if strings.Contains(enc1.Statement, "x265 [INFO]") {
		t.Errorf("enc1 statement=%q（编码日志应被清洗）", enc1.Statement)
	}
	if !strings.Contains(enc1.Statement, "SPHD小组作品") {
		t.Errorf("enc1 statement=%q（外站组应 append 小组模板）", enc1.Statement)
	}
	if strings.Contains(enc1.Statement, "SPHD官组作品") {
		t.Errorf("enc1 statement=%q（外站组错 append 官组块——三辨门失效）", enc1.Statement)
	}
	var enc2 model.TorrentMetadata
	db.Where("info_hash = ?", "enc2").First(&enc2)
	if enc2.Statement != "" {
		t.Errorf("enc2 statement=%q（未知组应不合成——原样空）", enc2.Statement)
	}
	// 计数：changed=2（enc1 小组模板+enc2 净化为空均真实落库变化）·
	// done=2·failed=0
	if h.declBackfill.changed != 2 || h.declBackfill.done != 2 || h.declBackfill.failed != 0 {
		t.Errorf("计数 changed=%d done=%d failed=%d（应 2/2/0）", h.declBackfill.changed, h.declBackfill.done, h.declBackfill.failed)
	}
	// 幂等：二轮零变化
	var fresh []model.TorrentMetadata
	db.Where("info_hash IN ?", []string{"enc1", "enc2"}).Find(&fresh)
	h.declBackfill.changed = 0
	h.declBackfill.done = 0
	h.declBackfill.active = true
	h.declBackfill.finished = false
	h.declBackfill.total = len(fresh)
	h.runDeclBackfillTask(fresh, patterns)
	if h.declBackfill.changed != 0 {
		t.Errorf("幂等失败：changed=%d（应 0）", h.declBackfill.changed)
	}
}

// TestDeclBackfillReorderByStrip §59.862: ④类行全量重排版——旧顺序致谢
// 合成体（未命中过滤词表·原被 HasOfficialThanks 幂等门短路保留旧排版）
// → 先剥再加 → §59.861 新顺序（致谢前置·源站引用下移）；二轮幂等稳定。
func TestDeclBackfillReorderByStrip(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := db.AutoMigrate(&model.TorrentMetadata{}, &setting.Setting{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	f := publish.NewDeclarationFilter(setting.NewRepository(db), nil)
	h := &PublishTorrentsHandler{db: db, declFilter: f}
	tail := "[quote][b][color=red][size=5]互珍互重，禁转PTT[/size][/color][/b][/quote]"
	head := "[quote][b][color=blue][size=5]FRDS官组作品，感谢原制作者发布。[/size][/color][/b][/quote]"
	source := "[quote]源站引用[/quote]"
	// ④类行：§59.861 前的旧顺序合成体（源站引用在前·致谢在后）+ 不含
	// 过滤词表模式（走未命中路径）
	oldOrder := source + "\n\n" + head + "\n" + tail
	row := model.TorrentMetadata{
		InfoHash: "re1", SiteName: "柠檬不甜",
		Title:     "The Pope's Exorcist 2023 2160p UHD BluRay DoVi HDR x265 TrueHD 7.1 Atmos-mUHD-FRDS",
		Statement: oldOrder,
	}
	if err := db.Create(&row).Error; err != nil {
		t.Fatalf("seed: %v", err)
	}
	ctx := context.Background()
	patterns := f.GetPatterns(ctx)
	h.declBackfill.total = 1
	h.runDeclBackfillTask([]model.TorrentMetadata{row}, patterns)

	var got model.TorrentMetadata
	db.Where("info_hash = ?", "re1").First(&got)
	// 新顺序：致谢前置（致谢块在源站引用之前）·源站引用保留且唯一
	idxThanks := strings.Index(got.Statement, "FRDS官组作品")
	idxSource := strings.Index(got.Statement, "源站引用")
	if idxThanks == -1 || idxSource == -1 || idxThanks > idxSource {
		t.Errorf("§59.862 ④类行应重排版（致谢前置·源站下移）: %q", got.Statement)
	}
	if strings.Count(got.Statement, "FRDS官组作品") != 1 || strings.Count(got.Statement, "源站引用") != 1 {
		t.Errorf("致谢/源站引用应各一份（防双份累积）: %q", got.Statement)
	}
	// 二轮幂等：新顺序落库后再跑（生产语义=任务启动时读库）→ 值不变
	h.declBackfill.changed = 0
	h.declBackfill.total = 1
	h.runDeclBackfillTask([]model.TorrentMetadata{got}, patterns)
	var got2 model.TorrentMetadata
	db.Where("info_hash = ?", "re1").First(&got2)
	if got2.Statement != got.Statement {
		t.Errorf("二轮应幂等稳定（新顺序落库后值不变）: 一轮=%q 二轮=%q", got.Statement, got2.Statement)
	}
}
