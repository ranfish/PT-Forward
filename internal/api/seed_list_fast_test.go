package api

// §59.600 C2 刀1 锚四枚：等价（双路对拍）/分页/ε 语义/谓词表。
//
// 阴性对照（三阴性）：
// A=破坏 seedFastStatusWhere 的 status IN（改 = ·空值行随桶拉取断裂）
//   → ε 锚红（count 丢空值行）
// B=破坏快路径 ORDER BY（排序键改 id）→ 等价锚红（序漂移）
// C=破坏 loadSeedSnapshotsPage 的 LIMIT → 分页锚红（整页返回）
//
// 等价锚纪律：fixture 唯一 updated_at（消排序 tie flaky·§59.600 设计）。

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/ranfish/pt-forward/internal/model"
	"github.com/ranfish/pt-forward/internal/publish"
	"go.uber.org/zap"
)

// fastTestQ: 测试查询构造——page/pageSize 恒定默认（绕开解析器零值坑：
// 直构 q 的 page=0/pageSize=0 会让两路径各自出现空页/负 offset 形态）。
func fastTestQ(mut func(*listSeedsQuery)) listSeedsQuery {
	q := listSeedsQuery{page: 1, pageSize: 50}
	if mut != nil {
		mut(&q)
	}
	return q
}

// seedFastFixture: 等价面夹具——11 幸存行（A0-A5 pending/B0-B1 reviewed
// 带 meta/C0 unfetched/D0 pending+旧行 forbidden/E0 pending+progress0.5 副本
// /F0 空值+meta/G0 空值无 meta）+2 附加行。旧行先行插入（小 id）·
// updated_at 唯一（tie 纪律）。
func seedFastFixture(t *testing.T, env *testEnv) {
	t.Helper()
	now := time.Now()
	mk := func(hash, name string, client uint, path string, status string, prog float64, mins int) model.TorrentSnapshot {
		return model.TorrentSnapshot{
			Hash: hash, Name: name, ClientUID: client, SavePath: path,
			Progress: prog, Status: status,
			TrackerDomain: "tracker.example",
			CreatedAt:     now, UpdatedAt: now.Add(time.Duration(-mins) * time.Minute),
		}
	}
	rows := []model.TorrentSnapshot{
		// 旧行先行（小 id）：D0 三元组的 forbidden 旧行（**同名同三元组**——
		// 幸存行语义锚：status 谓词若误进去重子查询·此行将在 forbidden 桶泄漏）
		mk("fold01", "Fast Seed D 2020", 1, "/fast", "forbidden", 1.0, 99),
		// E0 三元组的 progress=0.5 副本（copy_count=2——页模式计数口径）
		mk("fdup01", "Fast Seed E 2020", 1, "/fast", "pending", 0.5, 98),
		// H 簇旧行（§59.601 辅种形态：meta 挂旧行 hash——幸存行无 meta·
		// 空值触发 heal 落库=簇状态 reviewed——对拍覆盖物化簇语义）
		mk("fh0001", "Fast Seed H 2020", 1, "/fast", "reviewed", 1.0, 96),
		// 幸存行 11 个（updated_at 递减·唯一）
		mk("fa0000", "Fast Seed A0 2020", 1, "/fast", "pending", 1.0, 2),
		mk("fa0001", "Fast Seed A1 2020", 1, "/fast", "pending", 1.0, 1),
		mk("fa0002", "Fast Seed A2 2020", 1, "/fast", "pending", 1.0, 3),
		mk("fa0003", "Fast Seed A3 2020", 1, "/fast", "pending", 1.0, 4),
		mk("fa0004", "Fast Seed A4 2020", 1, "/fast", "pending", 1.0, 5),
		mk("fa0005", "Fast Seed A5 2020", 1, "/fast", "pending", 1.0, 6),
		mk("fb0000", "Fast Seed B0 2020", 1, "/fast", "reviewed", 1.0, 7),
		mk("fb0001", "Fast Seed B1 2020", 1, "/fast", "reviewed", 1.0, 8),
		mk("fc0000", "Fast Seed C0 2020", 1, "/fast", "unfetched", 1.0, 9),
		mk("fd0000", "Fast Seed D 2020", 1, "/fast", "pending", 1.0, 10),
		mk("fe0000", "Fast Seed E 2020", 1, "/fast", "pending", 1.0, 11),
		mk("ff0000", "Fast Seed F0 2020", 1, "/fast", "", 1.0, 12),
		mk("fg0000", "Fast Seed G0 2020", 1, "/fast", "", 1.0, 13),
		// H 簇幸存行（大 id·status 预空——heal 后应=簇状态 reviewed）
		mk("fh0000", "Fast Seed H 2020", 1, "/fast", "", 1.0, 14),
	}
	for i := 0; i < len(rows); i += 500 {
		end := i + 500
		if end > len(rows) {
			end = len(rows)
		}
		if err := env.db.Create(rows[i:end]).Error; err != nil {
			t.Fatalf("夹具插入失败: %v", err)
		}
	}
	var seeded int64
	env.db.Model(&model.TorrentSnapshot{}).Count(&seeded)
	if seeded != int64(len(rows)) {
		t.Fatalf("夹具前置断言失败: 应 %d 实 %d（虚锚防线）", len(rows), seeded)
	}
	// metas：B0/B1 reviewed·F0（reviewed=false→兜底分类 pending）·D0 旧行
	// ·H 簇旧行（fh0001——幸存行 heal 后=簇状态 reviewed 的判定源）
	metas := []model.TorrentMetadata{
		{InfoHash: "fb0000", SiteName: "站点B", Title: "Fast Seed B0 Title", Reviewed: true, Description: "d", MediaInfo: "mi", FetchSource: "batch_fetch", CreatedAt: now, UpdatedAt: now},
		{InfoHash: "fb0001", SiteName: "站点B", Title: "Fast Seed B1 Title", Reviewed: true, Description: "d", MediaInfo: "mi", FetchSource: "batch_fetch", CreatedAt: now, UpdatedAt: now},
		{InfoHash: "ff0000", SiteName: "站点F", Title: "Fast Seed F0 Title", Reviewed: false, Description: "d", MediaInfo: "mi", FetchSource: "batch_fetch", CreatedAt: now, UpdatedAt: now},
		{InfoHash: "fold01", SiteName: "站点D", Title: "Old Fast Seed D Title", Reviewed: true, Description: "d", MediaInfo: "mi", FetchSource: "batch_fetch", CreatedAt: now, UpdatedAt: now},
		{InfoHash: "fh0001", SiteName: "站点H", Title: "Fast Seed H Title", Reviewed: true, Description: "d", MediaInfo: "mi", FetchSource: "batch_fetch", CreatedAt: now, UpdatedAt: now},
	}
	if err := env.db.Create(&metas).Error; err != nil {
		t.Fatalf("meta 夹具插入失败: %v", err)
	}
}

// runSeedListPath: 直调路径处理器（等价锚双路对拍的可直调形态）→
// 解包信封取 items/total。
func runSeedListPath(t *testing.T, h *PublishTorrentsHandler, fast bool, q listSeedsQuery) ([]map[string]interface{}, int64) {
	t.Helper()
	w := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodGet, "/api/v1/publish/seeds", nil)
	if fast {
		h.handleListSeedsFast(w, r, q)
	} else {
		h.handleListSeedsFull(w, r, q)
	}
	var envelope struct {
		Code int `json:"code"`
		Data struct {
			Items []map[string]interface{} `json:"items"`
			Total int64                    `json:"total"`
		} `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &envelope); err != nil {
		t.Fatalf("响应解包失败: %v body=%s", err, w.Body.String()[:min(200, w.Body.Len())])
	}
	if envelope.Code != 0 {
		t.Fatalf("非 0 code: %d", envelope.Code)
	}
	return envelope.Data.Items, envelope.Data.Total
}

// itemProjection: 等价比对投影（时间字段外的语义面：hash/序/title/
// site_name/status/copy_count/sites/is_music）。
func itemProjection(items []map[string]interface{}) []string {
	out := make([]string, 0, len(items))
	for _, it := range items {
		sites := []string{}
		if raw, ok := it["sites"].([]interface{}); ok {
			for _, s := range raw {
				sites = append(sites, fmt.Sprint(s))
			}
		}
		title, _ := it["title"].(string)
		site, _ := it["site_name"].(string)
		out = append(out, fmt.Sprintf("%v|%v|%v|%v|%v|%v|%v",
			it["hash"], it["status"], title, site, it["copy_count"],
			strings.Join(sites, ","), it["is_music"]))
	}
	return out
}

// 锚①（等价锚）: 双路对拍——快路径与全量路径在可推查询形态上
// items 序+total 逐项一致。夹具首调 heal 会落库空值行（F0/G0）——
// 两路径均在 heal 后态对拍（确定性：Fast 恒先行）。
func TestSeedListFastPathEquivalence(t *testing.T) {
	env := setupTestEnv(t)
	seedFastFixture(t, env)
	h := NewPublishTorrentsHandler(context.Background(), env.db, zap.NewNop(), publish.NewPipeline(env.db, zap.NewNop(), nil))

	// §59.601 H 簇 heal 落库验证：辅种形态幸存空值行（fh0000·无 meta）
	// +旧行 meta（fh0001·reviewed）→ heal 扩簇物化=簇状态 reviewed
	// （行级判定形态则 unfetched——243 回归形态）。此后两路径对拍在
	// heal 后态（既有设计：F0/G0 一并落库）。
	if _, _ = runSeedListPath(t, h, true, fastTestQ(nil)); true {
		var h0 model.TorrentSnapshot
		env.db.Where("hash = ?", "fh0000").First(&h0)
		if h0.Status != "reviewed" {
			t.Fatalf("等价锚: H 簇幸存空值行 heal 后应=簇状态 reviewed（物化簇语义断裂·实 %q）", h0.Status)
		}
		var h1 model.TorrentSnapshot
		env.db.Where("hash = ?", "fh0001").First(&h1)
		if h1.Status != "reviewed" {
			t.Fatalf("等价锚: H 簇旧行应与幸存行同值（一簇一值·实 %q）", h1.Status)
		}
	}
	cases := []struct {
		name string
		mut  func(*listSeedsQuery)
	}{
		{"默认无筛选", nil},
		{"status=pending", func(q *listSeedsQuery) { q.statusFilter = "pending" }},
		{"status=reviewed", func(q *listSeedsQuery) { q.statusFilter = "reviewed" }},
		{"status=unfetched", func(q *listSeedsQuery) { q.statusFilter = "unfetched" }},
		{"status=forbidden（旧行不泄漏）", func(q *listSeedsQuery) { q.statusFilter = "forbidden" }},
		{"excludeForbidden", func(q *listSeedsQuery) { q.excludeForbidden = true }},
		{"scope 限定", func(q *listSeedsQuery) { q.clientUID = 1; q.savePath = "/fast" }},
		{"search 拉丁", func(q *listSeedsQuery) { q.search = "Seed B" }},
		{"search 无命中", func(q *listSeedsQuery) { q.search = "nomatchxyz" }},
		{"分页第 2 页", func(q *listSeedsQuery) { q.pageSize = 5; q.page = 2 }},
		{"分页超界", func(q *listSeedsQuery) { q.pageSize = 5; q.page = 9 }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			q := fastTestQ(tc.mut)
			fastItems, fastTotal := runSeedListPath(t, h, true, q)
			fullItems, fullTotal := runSeedListPath(t, h, false, q)
			if fastTotal != fullTotal {
				t.Fatalf("等价锚: total 不一致 fast=%d full=%d", fastTotal, fullTotal)
			}
			fp, gp := itemProjection(fastItems), itemProjection(fullItems)
			if len(fp) != len(gp) {
				t.Fatalf("等价锚: items 数不一致 fast=%d full=%d\nfast=%v\nfull=%v", len(fp), len(gp), fp, gp)
			}
			for i := range fp {
				if fp[i] != gp[i] {
					t.Fatalf("等价锚: 第 %d 项漂移\nfast=%v\nfull=%v", i, fp[i], gp[i])
				}
			}
		})
	}
}

// 锚②（分页锚）: 快路径 SQL 分页——页边界/超界/total 不随页变。
func TestSeedListFastPathPagination(t *testing.T) {
	env := setupTestEnv(t)
	seedFastFixture(t, env)
	h := NewPublishTorrentsHandler(context.Background(), env.db, zap.NewNop(), publish.NewPipeline(env.db, zap.NewNop(), nil))

	// heal 先行（把 F0/G0 落库——分页面对 heal 后态·确定性）
	if _, total := runSeedListPath(t, h, true, fastTestQ(nil)); total == 0 {
		t.Fatal("分页锚前置: 首查应非空")
	}
	// heal 后：13 幸存三元组全有 status（F0→pending·G0→unfetched）
	// pageSize=5 → 3 页（5/5/3）+ 第 4 页空
	for _, tc := range []struct {
		page, wantLen int
		wantTotal     int64
	}{
		{1, 5, 14}, {2, 5, 14}, {3, 4, 14}, {4, 0, 14}, {99, 0, 14},
	} {
		items, total := runSeedListPath(t, h, true, fastTestQ(func(q *listSeedsQuery) {
			q.pageSize = 5
			q.page = tc.page
		}))
		if len(items) != tc.wantLen || total != tc.wantTotal {
			t.Fatalf("分页锚: page=%d 应 (%d items, total=%d) 实 (%d, %d)", tc.page, tc.wantLen, tc.wantTotal, len(items), total)
		}
	}
	// 跨页不重不漏（hash 并集=全量集合）
	seen := map[string]bool{}
	for p := 1; p <= 3; p++ {
		items, _ := runSeedListPath(t, h, true, fastTestQ(func(q *listSeedsQuery) { q.pageSize = 5; q.page = p }))
		for _, it := range items {
			hh := fmt.Sprint(it["hash"])
			if seen[hh] {
				t.Fatalf("分页锚: hash 跨页重复 %s", hh)
			}
			seen[hh] = true
		}
	}
	if len(seen) != 14 {
		t.Fatalf("分页锚: 跨页并集应 14 实 %d", len(seen))
	}
}

// 锚③（ε 语义锚）: 直调 countSeedsFast（无 heal 干扰）——空值行随桶
// 计入 count（status IN (?, ”) 裁决点1 方案 A 的 SQL 语义锁）。
// items 不计走他桶空行（行级过滤丢弃）为文档化 ε（稳态≈0·B2 收敛）。
func TestSeedListFastPathEmptyCountSemantics(t *testing.T) {
	env := setupTestEnv(t)
	seedFastFixture(t, env)
	h := NewPublishTorrentsHandler(context.Background(), env.db, zap.NewNop(), publish.NewPipeline(env.db, zap.NewNop(), nil))
	ctx := context.Background()

	// pending+空值=A6+D0/E0/F0/G0/H0=11（幸存 pending 8+空值 3——fold01
	// 旧行不在幸存集（MAX(id) 去重·forbidden 态不入 pending 桶）·H0 为
	// §59.601 辅种形态幸存空值行）
	total, err := h.countSeedsFast(ctx, fastTestQ(func(q *listSeedsQuery) { q.statusFilter = "pending" }))
	if err != nil {
		t.Fatalf("ε 锚: count 失败: %v", err)
	}
	if total != 11 {
		t.Fatalf("ε 锚: pending+空值应 11 实 %d（status IN (?, '') 断裂——空值行未随桶拉取）", total)
	}
	// 空值行在页上（直调页装载·无 heal）——8 pending+3 空值
	rows, err := h.loadSeedSnapshotsPage(ctx, fastTestQ(func(q *listSeedsQuery) { q.statusFilter = "pending" }))
	if err != nil {
		t.Fatalf("ε 锚: 页装载失败: %v", err)
	}
	empty := 0
	for _, s := range rows {
		if s.Status == "" {
			empty++
		}
	}
	if len(rows) != 11 || empty != 3 {
		t.Fatalf("ε 锚: 页行应 11（含 3 空值）实 %d（空值 %d）", len(rows), empty)
	}
}

// 锚④（谓词表锚）: isPushableSeedQuery 参数完备矩阵（九参数对照——
// 防漏筛：新增过滤参数必须同步判定+本表）。
func TestIsPushableSeedQuery(t *testing.T) {
	cases := []struct {
		name string
		mut  func(*listSeedsQuery)
		want bool
	}{
		{"默认无筛选", nil, true},
		{"status pending", func(q *listSeedsQuery) { q.statusFilter = "pending" }, true},
		{"status unfetched", func(q *listSeedsQuery) { q.statusFilter = "unfetched" }, true},
		{"status forbidden", func(q *listSeedsQuery) { q.statusFilter = "forbidden" }, true},
		{"status incomplete", func(q *listSeedsQuery) { q.statusFilter = "incomplete" }, true},
		{"status unsupported", func(q *listSeedsQuery) { q.statusFilter = "unsupported" }, true},
		{"status reviewed", func(q *listSeedsQuery) { q.statusFilter = "reviewed" }, true},
		{"status observing（前置短路·表锁形态）", func(q *listSeedsQuery) { q.statusFilter = "observing" }, true},
		{"status system_forbidden", func(q *listSeedsQuery) { q.statusFilter = "system_forbidden" }, false},
		{"readyFilter", func(q *listSeedsQuery) { q.readyFilter = "true" }, false},
		{"publishState", func(q *listSeedsQuery) { q.publishState = "publishable" }, false},
		{"publishTargetSite", func(q *listSeedsQuery) { q.publishTargetSite = "瓷器" }, false},
		{"search 拉丁", func(q *listSeedsQuery) { q.search = "Avengers" }, true},
		{"search CJK", func(q *listSeedsQuery) { q.search = "复仇者" }, false},
		{"search 混含 CJK", func(q *listSeedsQuery) { q.search = "复仇者1080p" }, false},
		{"excludeForbidden", func(q *listSeedsQuery) { q.excludeForbidden = true }, true},
		{"scope", func(q *listSeedsQuery) { q.clientUID = 1; q.savePath = "/x" }, true},
		{"可推组合", func(q *listSeedsQuery) {
			q.statusFilter = "pending"
			q.clientUID = 1
			q.savePath = "/x"
			q.excludeForbidden = true
			q.search = "x264"
		}, true},
		{"带 ready 降级", func(q *listSeedsQuery) {
			q.statusFilter = "pending"
			q.readyFilter = "true"
		}, false},
		{"分页参数不影响", func(q *listSeedsQuery) { q.page = 3; q.pageSize = 100 }, true},
	}
	for _, tc := range cases {
		got := isPushableSeedQuery(fastTestQ(tc.mut))
		if got != tc.want {
			t.Errorf("谓词表锚[%s]: 应 %v 实 %v", tc.name, tc.want, got)
		}
	}
}
