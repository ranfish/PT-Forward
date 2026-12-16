package api

// §59.630 刀2 锚测试：AutoPublishWorker——查询面三件套/分流/⑱a 异步族
// 判定/盖章四件套/预判五态置灰（轻量行为锚——真实组件构造）。

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"go.uber.org/zap"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/ranfish/pt-forward/internal/model"
	"github.com/ranfish/pt-forward/internal/publish"
	"github.com/ranfish/pt-forward/internal/site"
)

func newAutoPublishTestHandler(t *testing.T) *PublishTorrentsHandler {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(t.TempDir()+"/worker.db"), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.AutoMigrate(
		&model.AutoPublishTask{}, &model.AutoPublishRecord{},
		&model.TorrentSnapshot{}, &model.TorrentMetadata{}, &model.ClientConfig{},
		&model.Site{}, &model.PublishCandidate{}, &model.PublishResultRecord{},
		&model.SiteCoverageCache{},
	); err != nil {
		t.Fatalf("automigrate: %v", err)
	}
	return &PublishTorrentsHandler{db: db, logger: zap.NewNop(), baseCtx: context.Background()}
}

// B1：⑱a onlyAsyncMissing——异步产物族判定（screenshots/mediainfo→true；
// 混入同步字段→false；空→false）
func TestOnlyAsyncMissing(t *testing.T) {
	cases := []struct {
		missing []string
		want    bool
	}{
		{[]string{"screenshots"}, true},
		{[]string{"mediainfo"}, true},
		{[]string{"screenshots", "mediainfo"}, true},
		{[]string{"title"}, false},
		{[]string{"screenshots", "title"}, false},
		{nil, false},
	}
	for _, c := range cases {
		if got := onlyAsyncMissing(c.missing); got != c.want {
			t.Errorf("onlyAsyncMissing(%v)=%v·want %v", c.missing, got, c.want)
		}
	}
}

// B2：盖章四件套——②权威行+③簇同步+④物化（快照 Status pending→reviewed）
func TestStampReviewed_FullChain(t *testing.T) {
	h := newAutoPublishTestHandler(t)
	ctx := context.Background()

	// 构造：快照（簇）+两个 metadata 行（主行+兄弟行）
	now := time.Now()
	h.db.Create(&model.TorrentSnapshot{Hash: "hashA", ClientUID: 1, SavePath: "/p", Name: "簇X",
		IsHidden: false, Progress: 1.0, Status: "pending", CreatedAt: now, UpdatedAt: now})
	h.db.Create(&model.TorrentSnapshot{Hash: "hashB", ClientUID: 1, SavePath: "/p", Name: "簇X",
		IsHidden: false, Progress: 1.0, Status: "pending", CreatedAt: now, UpdatedAt: now})
	h.db.Create(&model.TorrentMetadata{InfoHash: "hashA", SiteName: "站A", Title: "T", Reviewed: false})
	h.db.Create(&model.TorrentMetadata{InfoHash: "hashB", SiteName: "站B", Title: "T", Reviewed: false})

	if err := h.stampReviewed(ctx, "hashA", h.logger); err != nil {
		t.Fatalf("stampReviewed: %v", err)
	}

	// ② 权威行置位
	var m1 model.TorrentMetadata
	h.db.Where("info_hash = ? AND site_name = ?", "hashA", "站A").First(&m1)
	if !m1.Reviewed {
		t.Error("B2: 权威行未置 reviewed")
	}
	// ③ 簇同步（兄弟行也置——§59.93 全簇）
	var m2 model.TorrentMetadata
	h.db.Where("info_hash = ? AND site_name = ?", "hashB", "站B").First(&m2)
	if !m2.Reviewed {
		t.Error("B2: 簇同步未生效（兄弟行未置）——§59.93 缺失")
	}
	// ④ 物化重算（快照 Status pending→reviewed——§59.598 钩②）
	var s1 model.TorrentSnapshot
	h.db.Where("hash = ?", "hashA").First(&s1)
	if s1.Status != "reviewed" {
		t.Errorf("B2: 快照物化未更新（pending→应 reviewed·got %s）——四件套④缺失", s1.Status)
	}
}

// B3：查询面三件套——水位线+progress 门+unfetched（构造快照矩阵验证命中集）
func TestQueryNewClusters_ThreeGates(t *testing.T) {
	w := &AutoPublishWorker{h: newAutoPublishTestHandler(t),
		logger: zap.NewNop(), db: nil}
	w.db = w.h.db
	db := w.h.db
	ctx := context.Background()

	t0 := time.Now().Add(-1 * time.Hour)
	task := &model.AutoPublishTask{ID: 1, ClientUID: 1, SavePath: "/p", Enabled: true}
	task.EnabledAt = &t0

	mkSnap := func(hash, name string, status string, progress float64, created time.Time) *model.TorrentSnapshot {
		return &model.TorrentSnapshot{Hash: hash, ClientUID: 1, SavePath: "/p", Name: name,
			Status: status, Progress: progress, IsHidden: false, CreatedAt: created, UpdatedAt: created}
	}
	older, newer := t0.Add(-time.Hour), t0.Add(10*time.Minute)

	// 矩阵：
	db.Create(mkSnap("h1", "簇1", "unfetched", 1.0, newer))       // 应命中（三关全过）
	db.Create(mkSnap("h2", "簇2", "unfetched", 1.0, older))       // 不命中（水位线前存量）
	db.Create(mkSnap("h3", "簇3", "unfetched", 0.5, newer))       // 不命中（progress 门）
	db.Create(mkSnap("h4", "簇4", "pending", 1.0, newer))         // 不命中（非 unfetched）
	db.Create(mkSnap("h5", "簇5", "", 1.0, newer))                // 命中（空值=自愈候选——IN 含）
	db.Create(mkSnap("h5b", "簇5", "unfetched", 1.0, newer))      // 簇5 幸存行（MAX(id)=h5b 行·命中）
	// §59.719 刀A：已登记簇〔任意状态〕不应命中——anti-join
	db.Create(mkSnap("h6", "簇6", "unfetched", 1.0, newer))       // 已登记〔done〕——不命中
	db.Create(&model.AutoPublishRecord{TaskID: 1, ClientUID: 1, SavePath: "/p", Name: "簇6", InfoHash: "h6", Status: "done"})
	db.Create(mkSnap("h7", "簇7", "unfetched", 1.0, newer))       // 已登记〔failed 非终态〕——不命中〔归既有复查管道〕
	db.Create(&model.AutoPublishRecord{TaskID: 1, ClientUID: 1, SavePath: "/p", Name: "簇7", InfoHash: "h7", Status: "failed"})
	db.Create(mkSnap("h8", "簇8", "unfetched", 1.0, newer))       // 未登记——命中〔真新簇〕

	var rows []newClusterRow
	db.WithContext(ctx).
		Table("torrent_snapshots AS s").
		Select("s.id, s.client_uid, s.save_path, s.name, s.hash").
		Where("s.id IN (?)",
			db.Table("torrent_snapshots").
				Select("MAX(id) AS id").
				Where("is_hidden = ? AND progress >= ?", false, 1.0).
				Where("client_uid = ? AND save_path = ?", task.ClientUID, task.SavePath).
				Group("client_uid, save_path, name")).
		Where("s.status IN ?", []string{"unfetched", ""}).
		Where("EXISTS (SELECT 1 FROM torrent_snapshots n WHERE n.client_uid = s.client_uid AND n.save_path = s.save_path AND n.name = s.name AND n.created_at > ?)",
			task.EnabledAt).
		// §59.719 刀A: anti-join——已登记簇不再进新簇段〔死循环消灭〕
		Where("NOT EXISTS (SELECT 1 FROM auto_publish_records r WHERE r.task_id = ? AND r.client_uid = s.client_uid AND r.save_path = s.save_path AND r.name = s.name)",
			task.ID).
		Scan(&rows)

	got := map[string]bool{}
	for _, r := range rows {
		got[r.Name] = true
	}
	if !got["簇1"] {
		t.Error("B3: 簇1 应命中（三关全过）")
	}
	if got["簇2"] {
		t.Error("B3: 簇2 不应命中（存量——水位线前）")
	}
	if got["簇3"] {
		t.Error("B3: 簇3 不应命中（progress<1.0——下载中）")
	}
	if got["簇4"] {
		t.Error("B3: 簇4 不应命中（非 unfetched）")
	}
	if !got["簇5"] {
		t.Error("B3: 簇5 应命中（空值行+幸存行 unfetched）")
	}
	// §59.719 刀A：已登记簇不进新簇段
	if got["簇6"] {
		t.Error("§59.719: 簇6〔已登记 done〕不应命中——anti-join")
	}
	if got["簇7"] {
		t.Error("§59.719: 簇7〔已登记 failed 非终态〕不应命中——归既有复查管道")
	}
	if !got["簇8"] {
		t.Error("§59.719: 簇8〔未登记真新簇〕应命中")
	}
}

// B4：updateStatus 流转+detail 备注（waiting 原因可溯）
func TestUpdateStatus_FlowAndDetail(t *testing.T) {
	w := &AutoPublishWorker{h: newAutoPublishTestHandler(t),
		logger: zap.NewNop(), db: nil}
	w.db = w.h.db
	db := w.h.db
	rec := &model.AutoPublishRecord{TaskID: 1, ClientUID: 1, SavePath: "/p", Name: "簇A", Status: "discovered"}
	db.Create(rec)

	w.updateStatus(rec, "waiting_artifacts", "transient: timeout")
	var got model.AutoPublishRecord
	db.First(&got, rec.ID)
	if got.Status != "waiting_artifacts" {
		t.Errorf("B4: status 未更新（%s）", got.Status)
	}
	if got.Detail == "" {
		t.Error("B4: waiting 原因未落 detail（瞬态原因不可溯）")
	}
}

// B5（回归审核缺陷①修正锚）：resolveClusterMeta 扩簇——辅种 hash 进、主种 best 出
func TestResolveClusterMeta_ClusterExpansion(t *testing.T) {
	w := &AutoPublishWorker{h: newAutoPublishTestHandler(t), logger: zapNop()}
	w.db = w.h.db
	db := w.h.db

	// 簇：hashA（主种·有完整 metadata）+hashB（辅种·幸存行·无 metadata）
	now := time.Now()
	db.Create(&model.TorrentSnapshot{Hash: "hashA", ClientUID: 1, SavePath: "/p", Name: "簇M",
		IsHidden: false, Progress: 1.0, Status: "pending", CreatedAt: now, UpdatedAt: now})
	db.Create(&model.TorrentSnapshot{Hash: "hashB", ClientUID: 1, SavePath: "/p", Name: "簇M",
		IsHidden: false, Progress: 1.0, Status: "pending", CreatedAt: now, UpdatedAt: now})
	db.Create(&model.TorrentMetadata{InfoHash: "hashA", SiteName: "站A", Title: "主种完整标题", Reviewed: false})

	// 从辅种 hash 查——扩簇应找到主种 meta（原缺陷①：单 hash 查 nil）
	meta := w.resolveClusterMeta(context.Background(), "hashB")
	if meta == nil {
		t.Fatal("B5: 扩簇失败——辅种 hash 查不到主种 metadata（缺陷①回归）")
	}
	if meta.InfoHash != "hashA" {
		t.Errorf("B5: best 应为主种 hashA·got %s", meta.InfoHash)
	}
}

func zapNop() *zap.Logger { return zap.NewNop() }

// B6（回归审核缺陷③修正锚）：publishCluster executor nil 边界不 panic
func TestPublishCluster_ExecutorNilGuard(t *testing.T) {
	w := &AutoPublishWorker{h: newAutoPublishTestHandler(t), logger: zapNop()}
	w.db = w.h.db
	db := w.h.db
	rec := &model.AutoPublishRecord{TaskID: 1, ClientUID: 1, SavePath: "/p", Name: "簇N", InfoHash: "x"}
	db.Create(rec)
	meta := &model.TorrentMetadata{InfoHash: "x", SiteName: "s", Title: "t"}
	w.publishCluster(context.Background(), rec, meta) // executor nil→failed 不 panic
	var got model.AutoPublishRecord
	db.First(&got, rec.ID)
	if got.Status != "failed" {
		t.Errorf("B6: executor nil 应 failed·got %s", got.Status)
	}
}

// B7（刀5·预判置灰族·disabled 维度）：disabledSites 判定（无行/未启用=置灰·
// enabled 站放行）
func TestPublishCluster_DisabledSites(t *testing.T) {
	w := &AutoPublishWorker{h: newAutoPublishTestHandler(t), logger: zapNop()}
	w.db = w.h.db
	db := w.h.db
	ctx := context.Background()

	db.Create(&model.Site{ID: 1, Domain: "d1.com", Name: "normal站", PublishFormConfig: `{"enabled":true}`})
	db.Create(&model.Site{ID: 2, Domain: "d2.com", Name: "off站", PublishFormConfig: `{"enabled":false}`})

	got := w.disabledSites(ctx, []string{"normal站", "off站", "unknown站"})
	if got["normal站"] {
		t.Error("B7: enabled 站被误置灰")
	}
	if !got["off站"] {
		t.Error("B7: form_config disabled 站未置灰")
	}
	if !got["unknown站"] {
		t.Error("B7: 不存在站未置灰（无行=disabled）")
	}
}

type testSiteDetail struct {
	Site   string `json:"site"`
	Status string `json:"status"`
	Reason string `json:"reason"`
}

func parseDetailForTest(detail string) []testSiteDetail {
	out := []testSiteDetail{}
	if detail != "" {
		_ = json.Unmarshal([]byte(detail), &out)
	}
	return out
}

// B8（刀5·⑯a covered 置灰）：三面之一（发布史）命中站置灰 skipped_covered
func TestCoveredGray_PublishHistory(t *testing.T) {
	h := newAutoPublishTestHandler(t)
	db := h.db
	// 快照簇+发布记录（面3）
	now := time.Now()
	db.Create(&model.TorrentSnapshot{Hash: "hashK", ClientUID: 1, SavePath: "/p", Name: "簇K",
		IsHidden: false, Progress: 1.0, Status: "pending", CreatedAt: now, UpdatedAt: now})
	db.Create(&model.PublishCandidate{InfoHash: "hashK", PublishStatus: model.CandidatePublishing})
	var cand model.PublishCandidate
	db.First(&cand, "info_hash = ?", "hashK")
	db.Create(&model.PublishResultRecord{CandidateID: cand.ID, TargetSite: "站Z", Status: "pushed"})

	covered := publish.CoveredSitesOfCluster(context.Background(), db, site.NewTrackerMatcher(db), "hashK")
	if !covered["站Z"] {
		t.Error("B8: 发布史（面3）未命中 covered——⑯a 判据断链")
	}
}

// §59.692 刀2 补（回归审核发现）：审核门负路径——组名命中 109 黑名单拒盖章。
func TestStampReviewed_BannedGroupGate(t *testing.T) {
	h := newAutoPublishTestHandler(t)
	ctx := context.Background()
	now := time.Now()

	// 黑名单组（CatEDU∈109）→ stampReviewed 拒签
	h.db.Create(&model.TorrentSnapshot{Hash: "bgA", ClientUID: 1, SavePath: "/p", Name: "黑名单簇",
		IsHidden: false, Progress: 1.0, Status: "pending", CreatedAt: now, UpdatedAt: now})
	h.db.Create(&model.TorrentMetadata{InfoHash: "bgA", SiteName: "站A", Title: "Course.2024-CatEDU", Reviewed: false})

	if err := h.stampReviewed(ctx, "bgA", h.logger); err == nil {
		t.Fatal("审核门未拦截：CatEDU 命中 109 黑名单仍盖章——硬门失效")
	}
	var m model.TorrentMetadata
	h.db.Where("info_hash = ?", "bgA").First(&m)
	if m.Reviewed {
		t.Error("拒签后 reviewed 仍被置位——门形同虚设")
	}

	// 阴性对照：无组名标题（组名空→门放行——9 字段链主管）
	h.db.Create(&model.TorrentMetadata{InfoHash: "bgB", SiteName: "站B", Title: "无组名标题", Reviewed: false})
	if err := h.stampReviewed(ctx, "bgB", h.logger); err != nil {
		t.Fatalf("阴性对照误拦：无组名应放行·got %v", err)
	}
}

// §59.692 刀2 补（回归审核发现）：routeCluster 对 group_banned 终态分流——
// skipped 而非 default 死循环 waiting_artifacts。
func TestRouteCluster_GroupBanned(t *testing.T) {
	w := &AutoPublishWorker{h: newAutoPublishTestHandler(t), logger: zapNop()}
	w.db = w.h.db
	db := w.h.db
	now := time.Now()

	db.Create(&model.TorrentSnapshot{Hash: "gbA", ClientUID: 1, SavePath: "/p", Name: "簇GB",
		IsHidden: false, Progress: 1.0, Status: "pending", CreatedAt: now, UpdatedAt: now})
	db.Create(&model.TorrentMetadata{InfoHash: "gbA", SiteName: "站A", Title: "Course.2024-CatEDU", Reviewed: false})
	rec := &model.AutoPublishRecord{TaskID: 1, ClientUID: 1, SavePath: "/p", Name: "簇GB", InfoHash: "gbA"}
	db.Create(rec)

	w.routeCluster(context.Background(), rec)

	var got model.AutoPublishRecord
	db.First(&got, rec.ID)
	if got.Status != "skipped" {
		t.Errorf("group_banned 应 skipped 终态·got %s——落 default=waiting_artifacts 死循环复查（刀2 补缺失）", got.Status)
	}
}

// §59.693: disabled=配置态零动作零记账——off 站不进循环〔detail 零行〕。
// 零值 executor：Execute 失败（recover 兜底）——关键断言=off 站零出现。
func TestPublishCluster_DisabledSilentFilter(t *testing.T) {
	w := &AutoPublishWorker{h: newAutoPublishTestHandler(t), logger: zapNop()}
	w.h.executor = &publish.PublishExecutor{}
	w.db = w.h.db
	db := w.h.db
	now := time.Now()

	db.Create(&model.Site{ID: 1, Domain: "d1.com", Name: "on站", PublishFormConfig: `{"enabled":true}`})
	db.Create(&model.Site{ID: 2, Domain: "d2.com", Name: "off站", PublishFormConfig: `{"enabled":false}`})
	db.Create(&model.TorrentSnapshot{Hash: "dfA", ClientUID: 1, SavePath: "/p", Name: "簇DF",
		IsHidden: false, Progress: 1.0, Status: "reviewed", CreatedAt: now, UpdatedAt: now})
	db.Create(&model.TorrentMetadata{InfoHash: "dfA", SiteName: "on站", Title: "Movie.2026-Course-FRDS", Reviewed: true})
	ts, _ := json.Marshal([]string{"on站", "off站"})
	db.Create(&model.AutoPublishTask{ID: 77, ClientUID: 1, SavePath: "/p", TargetSites: string(ts), Enabled: true})
	rec := &model.AutoPublishRecord{TaskID: 77, ClientUID: 1, SavePath: "/p", Name: "簇DF", InfoHash: "dfA"}
	db.Create(rec)

	// meta.SiteName=""——主循环 exclusionBlocked 短路〔preflightNoTransfer :138
	// sourceSite 空提前 return〕——绕开零值 executor 的 pipe deref；goroutine 内
	// Execute 零值 panic 由 recover 兜底〔failed 行=on 站进过循环的执行证据〕。
	w.publishCluster(context.Background(), rec, &model.TorrentMetadata{InfoHash: "dfA", SiteName: "", Title: "Movie.2026-Course-FRDS", Reviewed: true})

	var got model.AutoPublishRecord
	db.First(&got, rec.ID)
	if strings.Contains(got.Detail, "off站") {
		t.Errorf("§59.693: off 站应静默过滤〔detail 零行〕·实得 detail=%s——记账形态回归", got.Detail)
	}
	if !strings.Contains(got.Detail, "on站") {
		t.Error("§59.693: on 站应正常进执行循环〔零值 executor 失败也应有行〕——过滤误伤")
	}
}

// §59.693: 全关任务=无有效配置——簇 skipped 终态〔非 done〕+detail 零行。
func TestPublishCluster_AllDisabledSkipped(t *testing.T) {
	w := &AutoPublishWorker{h: newAutoPublishTestHandler(t), logger: zapNop()}
	w.h.executor = &publish.PublishExecutor{}
	w.db = w.h.db
	db := w.h.db

	db.Create(&model.Site{ID: 3, Domain: "d3.com", Name: "全关站", PublishFormConfig: `{"enabled":false}`})
	ts, _ := json.Marshal([]string{"全关站", "不存在站"})
	db.Create(&model.AutoPublishTask{ID: 78, ClientUID: 1, SavePath: "/p", TargetSites: string(ts), Enabled: true})
	rec := &model.AutoPublishRecord{TaskID: 78, ClientUID: 1, SavePath: "/p", Name: "簇AD", InfoHash: "adA"}
	db.Create(rec)

	w.publishCluster(context.Background(), rec, &model.TorrentMetadata{InfoHash: "adA", SiteName: "s", Title: "T", Reviewed: true})

	var got model.AutoPublishRecord
	db.First(&got, rec.ID)
	if got.Status != "skipped" {
		t.Errorf("§59.693: 全关任务簇应 skipped〔无有效目标站〕·got %s——空集终态语义错位", got.Status)
	}
	// 站级记账零出现〔disabled 站不进循环〕——任务级 note 走 updateStatus
	// 的 detail 简单形态〔Site="" 行〕——不算站级记账。
	if strings.Contains(got.Detail, "全关站") || strings.Contains(got.Detail, "不存在站") {
		t.Errorf("§59.693: disabled 站级记账回归·detail=%s", got.Detail)
	}
	if !strings.Contains(got.Detail, "no enabled target") {
		t.Errorf("§59.693: 任务级 skipped note 缺失〔无有效目标语义〕·detail=%s", got.Detail)
	}
}

// §59.695（千王案·方案 A）：全站禁转族拦截→簇 skipped(forbidden)〔非 done〕。
// 真构造复现千王形态：meta 双行〔朋友行干净+织梦行限时禁转+NoTransferUntil
// nil=拦〕——classify 选行〔组映射优先=干净行〕放行盖章——publishCluster
// 的 checkFlagsFromMetadata 多行聚合〔织梦行〕全站拦。
func TestPublishCluster_AllExcludedSkippedForbidden(t *testing.T) {
	w := &AutoPublishWorker{h: newAutoPublishTestHandler(t), logger: zapNop()}
	// Pipeline 真构造〔checkFlagsFromMetadata 只消费 db——织梦行限时禁转
	// 先拦·gate 段不到·detector 不需要〕——导出构造器〔settingsRepo nil
	// 容错：本链不消费〕
	pipe := publish.NewPipeline(w.h.db, zap.NewNop(), nil)
	w.h.executor = publish.NewPublishExecutor(pipe)
	w.db = w.h.db
	db := w.h.db
	now := time.Now()

	db.Create(&model.Site{ID: 1, Domain: "d1.com", Name: "站A", PublishFormConfig: `{"enabled":true}`})
	db.Create(&model.Site{ID: 2, Domain: "d2.com", Name: "站B", PublishFormConfig: `{"enabled":true}`})
	db.Create(&model.TorrentSnapshot{Hash: "aeF1", ClientUID: 1, SavePath: "/p", Name: "簇AE",
		IsHidden: false, Progress: 1.0, Status: "reviewed", CreatedAt: now, UpdatedAt: now})
	// 双行 meta：朋友行干净〔classify 组映射选它〕+织梦行限时禁转
	// 〔NoTransferUntil nil=拦——聚合层全站拦〕
	db.Create(&model.TorrentMetadata{InfoHash: "aeF1", SiteName: "朋友", Title: "Movie.2026-FRDS", Reviewed: true, Flags: "[]"})
	flagsJSON, _ := json.Marshal([]string{"限时禁转"})
	db.Create(&model.TorrentMetadata{InfoHash: "aeF1", SiteName: "织梦", Title: "Movie.2026-FRDS", Reviewed: true, Flags: string(flagsJSON)})
	ts, _ := json.Marshal([]string{"站A", "站B"})
	db.Create(&model.AutoPublishTask{ID: 88, ClientUID: 1, SavePath: "/p", TargetSites: string(ts), Enabled: true})
	rec := &model.AutoPublishRecord{TaskID: 88, ClientUID: 1, SavePath: "/p", Name: "簇AE", InfoHash: "aeF1"}
	db.Create(rec)

	w.publishCluster(context.Background(), rec, &model.TorrentMetadata{InfoHash: "aeF1", SiteName: "朋友", Title: "Movie.2026-FRDS", Reviewed: true, Flags: "[]"})

	var got model.AutoPublishRecord
	db.First(&got, rec.ID)
	if got.Status != "skipped" {
		t.Errorf("§59.695: 全站禁转拦截应 skipped〔非 done——千王案竞态收敛根修〕·got %q", got.Status)
	}
	if !strings.Contains(got.Detail, `"reason":"forbidden"`) {
		t.Errorf("§59.695: detail 应含簇级 forbidden 行〔reactivate 零改动命中形态〕·got %s", got.Detail)
	}
	if !strings.Contains(got.Detail, "skipped_exclusion") {
		t.Errorf("§59.695: detail 应含站级 skipped_exclusion 行〔可溯性〕·got %s", got.Detail)
	}
}
