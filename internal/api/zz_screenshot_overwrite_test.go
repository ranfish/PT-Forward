package api

// §59.605 专项锚：重截簇级覆盖+物化钩补全+reviewed 圈法扩展。
// 案源：243 Inside Out 2015 DoVi——tab3 重截新图落库后 GET 仍返回簇内
// rss_detail 老图行（5891 批）——三锁定机制（传播 bump updated_at/全簇
// 同刻 tie/id 升序偏向最老行）使用户看到旧图。用户定案：重截=对旧图
// 不满意——簇内旧链接直接作废（种子信息以簇为单位·截图也是种子信息）。

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"go.uber.org/zap"

	"github.com/ranfish/pt-forward/internal/model"
)

// 本案形态造簇：3 hash×5 行——
//
//	selfHash:   2 行（不可说 rss_detail 主行 + 青蛙 rss_detail 同 hash 异站行）
//	sib1/sib2:  3 行（rss_detail 老图行 + cluster×2）
//
// 全部预置 OLD 图（模拟 9-22 老批残留）。
func insideOutFixture(t *testing.T) *PublishTorrentsHandler {
	t.Helper()
	db := clusterTestDB(t)
	if err := db.AutoMigrate(&model.ClusterScreenshotCache{}); err != nil {
		t.Fatal(err)
	}
	h := &PublishTorrentsHandler{db: db, logger: zap.NewNop()}
	const selfHash = "insideoutself0000000000000000000000000000"
	const sib1 = "insideoutsib100000000000000000000000000000"
	const sib2 = "insideoutsib200000000000000000000000000000"
	for _, hh := range []string{selfHash, sib1, sib2} {
		db.Create(&model.TorrentSnapshot{Hash: hh, ClientUID: 2, Name: "Inside.Out.2015", SavePath: "/ssd"})
	}
	old := `["https://pixhost/OLD_shot_0.jpg","https://pixhost/OLD_shot_1.jpg"]`
	// selfHash 2 行（同 hash 异站——243 案青蛙行形态）
	db.Create(&model.TorrentMetadata{InfoHash: selfHash, SiteName: "不可说", Title: "Inside Out", Screenshots: old, FetchSource: "rss_detail"})
	db.Create(&model.TorrentMetadata{InfoHash: selfHash, SiteName: "青蛙", Title: "Inside Out", Screenshots: old, FetchSource: "rss_detail"})
	// sib1: rss_detail 老图行（243 案 47283 形态——本案病灶行）
	db.Create(&model.TorrentMetadata{InfoHash: sib1, SiteName: "不可说", Title: "Inside Out", Screenshots: old, FetchSource: "rss_detail"})
	// sib2: cluster 行×2（不同站·传播副本形态）
	db.Create(&model.TorrentMetadata{InfoHash: sib2, SiteName: "不可说", Title: "Inside Out", Screenshots: old, FetchSource: "cluster"})
	db.Create(&model.TorrentMetadata{InfoHash: sib2, SiteName: "家园", Title: "Inside Out", Screenshots: old, FetchSource: "cluster"})
	return h
}

// 锚1（端到端·本案复现形态）：簇级覆盖后 5 行全部=新图——含 rss_detail
// 老图行（47283 型）与同 hash 异站行（青蛙型）。行选择器无论选谁都是新图。
func TestOverwriteClusterScreenshots_InsideOutCase(t *testing.T) {
	h := insideOutFixture(t)
	db := h.db
	newShots := `["https://pixhost/NEW_shot_0.jpg","https://pixhost/NEW_shot_1.jpg"]`

	h.overwriteClusterScreenshots(context.Background(), 2, "/ssd", "Inside.Out.2015",
		"insideoutself0000000000000000000000000000", newShots)

	var rows []model.TorrentMetadata
	db.Where("info_hash IN ?", []string{
		"insideoutself0000000000000000000000000000",
		"insideoutsib100000000000000000000000000000",
		"insideoutsib200000000000000000000000000000",
	}).Find(&rows)
	if len(rows) != 5 {
		t.Fatalf("应有 5 行: %d", len(rows))
	}
	for _, r := range rows {
		if r.Screenshots != newShots {
			t.Errorf("行 %s/%s 应=新图: %q", r.InfoHash[:12], r.SiteName, r.Screenshots)
		}
	}
}

// 锚2（阴性A+C）：空 JSON/[] 不覆盖（失败保留旧图）；快照圈空时
// selfHash 保底覆盖请求行（防新图丢失）。
func TestOverwriteClusterScreenshots_Guards(t *testing.T) {
	h := insideOutFixture(t)
	db := h.db
	const selfHash = "insideoutself0000000000000000000000000000"

	// A: 空/[] 不覆盖
	h.overwriteClusterScreenshots(context.Background(), 2, "/ssd", "Inside.Out.2015", selfHash, "")
	h.overwriteClusterScreenshots(context.Background(), 2, "/ssd", "Inside.Out.2015", selfHash, "[]")
	var row model.TorrentMetadata
	db.Where("info_hash = ? AND site_name = ?", selfHash, "不可说").First(&row)
	if row.Screenshots == "" || row.Screenshots == "[]" {
		t.Errorf("空结果不应清旧图: %q", row.Screenshots)
	}

	// C: 快照圈空（不同 name 圈不到）→ selfHash 保底
	h.overwriteClusterScreenshots(context.Background(), 2, "/nonexistent", "别的种子", selfHash,
		`["https://pixhost/BAILOUT.jpg"]`)
	var bailed []model.TorrentMetadata
	db.Where("info_hash = ? AND screenshots = ?", selfHash, `["https://pixhost/BAILOUT.jpg"]`).Find(&bailed)
	if len(bailed) != 2 {
		t.Errorf("圈空保底应覆盖 selfHash 全部行（含异站行）: %d", len(bailed))
	}
}

// 锚3（刀2 行为锚）：force（noCache）链——策略产出新图后 rss_detail 非空
// 老图兄弟行被覆盖（旧行为=补空传播不盖非空行→本案病灶）。
func TestApplyScreenshotStrategy_ForceOverwritesOldRows(t *testing.T) {
	h := insideOutFixture(t)
	db := h.db
	mock := &mockShotStrategy{result: []string{"https://pixhost/NEWF0.jpg", "https://pixhost/NEWF1.jpg"}}
	h.shotStrategy = mock
	const selfHash = "insideoutself0000000000000000000000000000"

	// force=true（单种重获语义——skipCache 第 7 参）
	h.applyScreenshotStrategy(2, selfHash, "不可说", "Inside.Out.2015", "/ssd", true, true)

	var sib1 model.TorrentMetadata
	db.Where("info_hash = ? AND site_name = ?", "insideoutsib100000000000000000000000000000", "不可说").First(&sib1)
	if sib1.Screenshots == "" || !containsShot(sib1.Screenshots, "NEWF0") {
		t.Errorf("force 链 rss_detail 老图行应被覆盖为新图: %q", sib1.Screenshots)
	}
	var frog model.TorrentMetadata
	db.Where("info_hash = ? AND site_name = ?", selfHash, "青蛙").First(&frog)
	if !containsShot(frog.Screenshots, "NEWF0") {
		t.Errorf("force 链同 hash 异站行应被覆盖: %q", frog.Screenshots)
	}
}

// 锚4（阴性B）：非 force 链（普通批量/缓存 miss 配置策略）——rss_detail
// 非空老图兄弟行保持（补空语义锁定·防将来误改 propagate 为覆盖）。
func TestApplyScreenshotStrategy_NonForcePreservesOldRows(t *testing.T) {
	h := insideOutFixture(t)
	db := h.db
	if err := db.AutoMigrate(&model.ClusterScreenshotCache{}); err != nil {
		t.Fatal(err)
	}
	mock := &mockShotStrategy{result: []string{"https://pixhost/NF0.jpg", "https://pixhost/NF1.jpg"}}
	h.shotStrategy = mock
	h.screenshotCacheDays = 30
	const selfHash = "insideoutself0000000000000000000000000000"

	// force=false（普通批量语义）
	h.applyScreenshotStrategy(2, selfHash, "不可说", "Inside.Out.2015", "/ssd", true, false)

	// 本行写入策略产出
	var self model.TorrentMetadata
	db.Where("info_hash = ? AND site_name = ?", selfHash, "不可说").First(&self)
	if !containsShot(self.Screenshots, "NF0") {
		t.Errorf("非 force 链本行应写策略产出: %q", self.Screenshots)
	}
	// rss_detail 老图兄弟行不被覆盖
	var sib1 model.TorrentMetadata
	db.Where("info_hash = ? AND site_name = ?", "insideoutsib100000000000000000000000000000", "不可说").First(&sib1)
	if !containsShot(sib1.Screenshots, "OLD_shot_0") {
		t.Errorf("非 force 链 rss_detail 老图行应保持（补空语义）: %q", sib1.Screenshots)
	}
}

// 锚5（缺口1·reviewed 圈法扩展）：同 hash 异站行 reviewed 同步——
// 243 案青蛙行 reviewed 恒 0 实锤修复。含单 hash 簇形态（无兄弟快照·
// selfHash 分支兜底）。
func TestPropagateClusterReviewed_SameHashCrossSite(t *testing.T) {
	db := clusterTestDB(t)
	h := &PublishTorrentsHandler{db: db, logger: zap.NewNop()}
	const selfHash = "reviewself000000000000000000000000000000"
	db.Create(&model.TorrentSnapshot{Hash: selfHash, ClientUID: 1, Name: "R", SavePath: "/r"})
	db.Create(&model.TorrentMetadata{InfoHash: selfHash, SiteName: "不可说", Title: "R", FetchSource: "rss_detail"})
	db.Create(&model.TorrentMetadata{InfoHash: selfHash, SiteName: "青蛙", Title: "R", FetchSource: "rss_detail", Reviewed: false})

	h.propagateClusterReviewed(context.Background(), 1, "/r", "R", selfHash, true)

	var rows []model.TorrentMetadata
	db.Where("info_hash = ?", selfHash).Find(&rows)
	if len(rows) != 2 {
		t.Fatalf("应有 2 行: %d", len(rows))
	}
	for _, r := range rows {
		if !r.Reviewed {
			t.Errorf("同 hash 异站行 %s 应同步 reviewed=true", r.SiteName)
		}
	}
}

// 锚6（音乐种阴性·刀3c 伴随）：音乐种分流跳过截图策略（HasMusic 守卫
// 不被误删——音乐种判定字段全同步落库·物化一次算准·零补钩依赖此分流）。
func TestRunFetchPostArtifacts_MusicSkipsScreenshotStrategy(t *testing.T) {
	db := clusterTestDB(t)
	// §59.647 追记一: 幂等前置清理（cache=shared 修复后 count>1 的首轮
	// 行残留撞 UNIQUE 显性化——原「池连接彩票」间歇失败的真身）
	const mHash = "musichash00000000000000000000000000000000"
	db.Where("hash = ?", mHash).Delete(&model.TorrentSnapshot{})
	db.Where("info_hash = ?", mHash).Delete(&model.TorrentMetadata{})
	mock := &mockShotStrategy{result: []string{"https://pixhost/M.jpg"}}
	h := &PublishTorrentsHandler{db: db, logger: zap.NewNop(), shotStrategy: mock}
	db.Create(&model.TorrentSnapshot{Hash: mHash, ClientUID: 1, Name: "M", SavePath: "/m"})
	db.Create(&model.TorrentMetadata{
		InfoHash: mHash, SiteName: "皇后", Title: "Album X",
		DetailSourceJSON: `{"music":{"artist":"A","album":"B"}}`,
		FetchSource:      "rss_detail",
	})

	// §59.647 追记一: 参数 meta 必须携带 music 字段——音乐守卫读参数
	// （seed_fetch :300 HasMusic(meta.DetailSourceJSON)）·原测试构造缺该
	// 字段=守卫恒不命中→靠「裸 file::memory: 连接隔离下 goroutine DB
	// 重查 miss」的假绿（cache=shared 修复揭穿——called=1 显性化）
	meta := &model.TorrentMetadata{InfoHash: mHash, SiteName: "皇后",
		DetailSourceJSON: `{"music":{"artist":"A","album":"B"}}`}
	h.runFetchPostArtifacts(context.Background(), meta, 1, "/m", "M", false, false, "")

	if mock.called != 0 {
		t.Errorf("音乐种不应触发截图策略: called=%d", mock.called)
	}
}

func containsShot(col, needle string) bool {
	var shots []string
	if err := json.Unmarshal([]byte(col), &shots); err != nil {
		return false
	}
	for _, s := range shots {
		if strings.Contains(s, needle) {
			return true
		}
	}
	return false
}
