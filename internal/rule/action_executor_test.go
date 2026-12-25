package rule

import (
	"context"
	"errors"
	"testing"

	"go.uber.org/zap"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/ranfish/pt-forward/internal/model"
)

// mockClient 记录指令调用序列（十动作分派验证）。
type mockClient struct {
	deleteHashes   []string
	pauseHashes    []string
	resumeHashes   []string
	reannounceC    int
	recheckC       int
	uploadLimits   map[string]int64
	clears         []string // §59.670 刀2：ClearUploadLimit 调用记录
	superSeeding   map[string]bool
	categories     map[string]string
	tags           map[string][]string
	savePaths      map[string]string
	failOn         map[string]error
	trackerMsgs    []model.TrackerMessage
	trackerLookups int
}

func (m *mockClient) GetName() string { return "mock" }
func (m *mockClient) DeleteTorrent(_ context.Context, hash string, _ bool) error {
	if err := m.failOn["delete"]; err != nil {
		return err
	}
	m.deleteHashes = append(m.deleteHashes, hash)
	return nil
}
func (m *mockClient) PauseTorrent(_ context.Context, hash string) error {
	if err := m.failOn["pause"]; err != nil {
		return err
	}
	m.pauseHashes = append(m.pauseHashes, hash)
	return nil
}
func (m *mockClient) ResumeTorrent(_ context.Context, hash string) error {
	m.resumeHashes = append(m.resumeHashes, hash)
	return nil
}
func (m *mockClient) Reannounce(_ context.Context, _ string) error { m.reannounceC++; return nil }
func (m *mockClient) Recheck(_ context.Context, _ string) error    { m.recheckC++; return nil }
func (m *mockClient) SetUploadLimit(_ context.Context, h string, v int64) error {
	if m.uploadLimits == nil {
		m.uploadLimits = map[string]int64{}
	}
	m.uploadLimits[h] = v
	return nil
}

// ClearUploadLimit §59.670 刀1 mock 桩（record 调用供断言）。
func (m *mockClient) ClearUploadLimit(_ context.Context, h string) error {
	m.clears = append(m.clears, h)
	if m.uploadLimits == nil {
		m.uploadLimits = map[string]int64{}
	}
	delete(m.uploadLimits, h)
	return nil
}
func (m *mockClient) SetSuperSeeding(_ context.Context, h string, e bool) error {
	if m.superSeeding == nil {
		m.superSeeding = map[string]bool{}
	}
	m.superSeeding[h] = e
	return nil
}
func (m *mockClient) SetCategory(_ context.Context, h string, c string) error {
	if m.categories == nil {
		m.categories = map[string]string{}
	}
	m.categories[h] = c
	return nil
}
func (m *mockClient) SetTorrentTags(_ context.Context, h string, tags []string) error {
	if m.tags == nil {
		m.tags = map[string][]string{}
	}
	m.tags[h] = tags
	return nil
}
func (m *mockClient) SetSavePath(_ context.Context, h string, sp string) error {
	if m.savePaths == nil {
		m.savePaths = map[string]string{}
	}
	m.savePaths[h] = sp
	return nil
}

// §59.803: 删前复核数据源桩（默认空消息=无删种信号）。
func (m *mockClient) GetTrackerMessagesAll(_ context.Context, _ string) ([]model.TrackerMessage, error) {
	m.trackerLookups++
	if err := m.failOn["tracker_messages"]; err != nil {
		return nil, err
	}
	return m.trackerMsgs, nil
}

func newActionTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(t.TempDir()+"/ae.db"), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := db.AutoMigrate(&model.RuleExecution{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return db
}

func (m *mockClient) WithFail(action string, err error) *mockClient {
	if m.failOn == nil {
		m.failOn = map[string]error{}
	}
	m.failOn[action] = err
	return m
}

// B1：十动作分派（每动作指令正确路由）
func TestActionExecutor_Dispatch(t *testing.T) {
	db := newActionTestDB(t)
	e := NewActionExecutor(db, zap.NewNop())
	ctx := context.Background()

	cases := []struct {
		action string
		params string
		verify func(m *mockClient) bool
	}{
		{"pause", "", func(m *mockClient) bool { return len(m.pauseHashes) == 1 }},
		{"resume", "", func(m *mockClient) bool { return len(m.resumeHashes) == 1 }},
		{"upload_limit", `{"limit_bytes_per_sec":1048576}`, func(m *mockClient) bool { return m.uploadLimits["h1"] == 1048576 }},
		{"limit_speed", "", func(m *mockClient) bool { return false }}, // 参数 0→fail（下方单独测）
		{"super_seeding", `{"enable":true}`, func(m *mockClient) bool { return m.superSeeding["h1"] }},
		{"set_category", `{"category":"catA"}`, func(m *mockClient) bool { return m.categories["h1"] == "catA" }},
		{"set_tags", `{"tags":["t1","t2"]}`, func(m *mockClient) bool { return len(m.tags["h1"]) == 2 }},
		{"set_save_path", `{"save_path":"/new"}`, func(m *mockClient) bool { return len(m.savePaths) == 0 }}, // §59.652 手动专用拦截（不执行）
		{"reannounce", "", func(m *mockClient) bool { return m.reannounceC == 1 }},
		{"recheck", "", func(m *mockClient) bool { return m.recheckC == 0 }}, // §59.652 手动专用拦截（不执行）
	}
	for _, tc := range cases {
		m := &mockClient{}
		r := &model.DeleteRule{ID: 1, Alias: "r", Action: tc.action, ActionParams: tc.params}
		if tc.action == "limit_speed" {
			r.LimitSpeedBytes = 2097152 // 散字段兜底路径
			tc.verify = func(m *mockClient) bool { return m.uploadLimits["h1"] == 2097152 }
		}
		// §59.652：手动专用动作（recheck/set_save_path）预期 false=拦截正确
		manualOnly := tc.action == "recheck" || tc.action == "set_save_path"
		ok, _ := e.Execute(ctx, ActionInput{Client: m, ClientUID: 5, InfoHash: "h1", Name: "n", SavePath: "/p", Rule: r})
		if !ok && tc.action != "limit_speed" && !manualOnly {
			t.Errorf("B1: %s 执行失败", tc.action)
			continue
		}
		if manualOnly && ok {
			t.Errorf("B1: %s 应被手动专用拦截（返回 false）", tc.action)
			continue
		}
		if tc.action == "limit_speed" && !ok {
			t.Errorf("B1: limit_speed 散字段兜底失败")
			continue
		}
		if !tc.verify(m) {
			t.Errorf("B1: %s 指令路由验证失败", tc.action)
		}
	}
}

// B2：执行记录（含失败行——重试轨迹）
func TestActionExecutor_Records(t *testing.T) {
	db := newActionTestDB(t)
	e := NewActionExecutor(db, zap.NewNop())
	ctx := context.Background()

	// 成功
	m1 := &mockClient{}
	e.Execute(ctx, ActionInput{Client: m1, ClientUID: 5, InfoHash: "hOK", Name: "n1", SavePath: "/p",
		Rule: &model.DeleteRule{ID: 1, Alias: "r1", Action: "pause"}})
	// 失败
	m2 := (&mockClient{}).WithFail("delete", errors.New("not found"))
	e.Execute(ctx, ActionInput{Client: m2, ClientUID: 5, InfoHash: "hFAIL", Name: "n2", SavePath: "/p",
		Rule: &model.DeleteRule{ID: 1, Alias: "r1", Action: "delete"}})

	var recs []model.RuleExecution
	db.Order("id").Find(&recs)
	if len(recs) != 2 {
		t.Fatalf("B2: 应 2 行·got %d", len(recs))
	}
	if recs[0].Result != "ok" || recs[0].Action != "pause" || recs[0].InfoHash != "hOK" || recs[0].ClientUID != 5 {
		t.Errorf("B2: 成功行字段错: %+v", recs[0])
	}
	if recs[1].Result != "fail" || recs[1].Reason == "" {
		t.Errorf("B2: 失败行应含 reason: %+v", recs[1])
	}
}

// B3：delete 安全语义（簇连带+ReannounceBefore+单删数据保护）
func TestActionExecutor_DeleteSemantics(t *testing.T) {
	db := newActionTestDB(t)
	e := NewActionExecutor(db, zap.NewNop())
	ctx := context.Background()

	// 簇：h1（目标）+h2（同伴·同 save_path+name）+h3（无关）
	mk := func(h, name, path string) *model.TorrentInfo {
		return &model.TorrentInfo{Hash: h, Name: name, SavePath: path}
	}
	all := []*model.TorrentInfo{mk("h1", "簇A", "/p"), mk("h2", "簇A", "/p"), mk("h3", "簇B", "/q")}

	// 连带删除
	m := &mockClient{}
	r := &model.DeleteRule{ID: 1, Alias: "r", Action: "delete", DeleteCompanions: true, ReannounceBefore: true}
	ok, _ := e.Execute(ctx, ActionInput{Client: m, ClientUID: 5, InfoHash: "h1", Name: "簇A", SavePath: "/p", Rule: r, AllTorrents: all})
	if !ok {
		t.Fatal("B3: delete 执行失败")
	}
	if len(m.deleteHashes) != 2 { // h1+h2（同伴连带）
		t.Errorf("B3: 簇连带应删 2 颗·got %v", m.deleteHashes)
	}
	if m.reannounceC != 1 {
		t.Error("B3: ReannounceBefore 未执行（统计保真语义缺失）")
	}

	// 不连带（单删——DeleteCompanions=false）
	m2 := &mockClient{}
	r2 := &model.DeleteRule{ID: 2, Alias: "r2", Action: "delete", DeleteCompanions: false}
	e.Execute(ctx, ActionInput{Client: m2, ClientUID: 5, InfoHash: "h1", Name: "簇A", SavePath: "/p", Rule: r2, AllTorrents: all})
	if len(m2.deleteHashes) != 1 {
		t.Errorf("B3: 不连带应删 1 颗·got %v", m2.deleteHashes)
	}
}

// B4：未知动作（fail+记录）
func TestActionExecutor_UnknownAction(t *testing.T) {
	db := newActionTestDB(t)
	e := NewActionExecutor(db, zap.NewNop())
	ok, reason := e.Execute(context.Background(), ActionInput{
		Client: &mockClient{}, ClientUID: 1, InfoHash: "h", Name: "n", SavePath: "/p",
		Rule: &model.DeleteRule{ID: 1, Alias: "r", Action: "nonexistent"},
	})
	if ok {
		t.Fatal("B4: 未知动作不应成功")
	}
	if reason == "" {
		t.Error("B4: 失败原因应为空")
	}
	var rec model.RuleExecution
	db.Last(&rec)
	if rec.Result != "fail" {
		t.Error("B4: 失败记录未落")
	}
}

// B5（刀5·安全语义显式锚）：单删数据保护——单颗删除+有同伴 → DeleteData 强制
// false（PlanDelete 内置——同伴共享数据保护·终稿⑧）。mockClient DeleteTorrent
// 记录 deleteFiles 参数验证。
type deleteFileRecorder struct {
	mockClient
	deleteFilesSeen map[string]bool
}

func (d *deleteFileRecorder) DeleteTorrent(_ context.Context, hash string, deleteFiles bool) error {
	if d.deleteFilesSeen == nil {
		d.deleteFilesSeen = map[string]bool{}
	}
	d.deleteFilesSeen[hash] = deleteFiles
	return nil
}

func TestActionExecutor_SingleDeleteDataProtection(t *testing.T) {
	db := newActionTestDB(t)
	e := NewActionExecutor(db, zap.NewNop())
	ctx := context.Background()

	// 簇：h1+h2 同名同路径（互为同伴）——单删 h1（DeleteCompanions=false）
	mk := func(h, name, path string) *model.TorrentInfo {
		return &model.TorrentInfo{Hash: h, Name: name, SavePath: path}
	}
	all := []*model.TorrentInfo{mk("h1", "簇X", "/p"), mk("h2", "簇X", "/p")}

	rec := &deleteFileRecorder{}
	r := &model.DeleteRule{ID: 1, Alias: "r", Action: "delete", DeleteCompanions: false}
	ok, _ := e.Execute(ctx, ActionInput{Client: rec, ClientUID: 5, InfoHash: "h1", Name: "簇X", SavePath: "/p", Rule: r, AllTorrents: all})
	if !ok {
		t.Fatal("B5: 单删执行失败")
	}
	// h1 被删且 deleteFiles=false（数据保护——h2 还在共享数据）
	if rec.deleteFilesSeen["h1"] != false {
		t.Errorf("B5: 单颗删除 deleteFiles 应强制 false（数据保护）·got %v", rec.deleteFilesSeen["h1"])
	}
	if _, deleted := rec.deleteFilesSeen["h2"]; deleted {
		t.Error("B5: 不连带模式下同伴 h2 不应被删")
	}
}

// §59.652 幂等门五态矩阵：门跳过/门执行/参数旁路/手动专用拦截/无判据放行。
// 外加 set_tags 全等判定（替换语义——非 ⊆）。
func TestActionExecutor_IdempotencyGate(t *testing.T) {
	db := newActionTestDB(t)
	e := NewActionExecutor(db, zap.NewNop())
	ctx := context.Background()
	pausedTi := func(hash string, paused bool) *model.TorrentInfo {
		return &model.TorrentInfo{Hash: hash, IsPaused: paused}
	}
	countExecs := func(ruleID uint) int64 {
		var n int64
		db.Model(&model.RuleExecution{}).Where("rule_id = ?", ruleID).Count(&n)
		return n
	}

	// ① 门跳过：pause 且 IsPaused=true → 不执行不落记录
	m := &mockClient{}
	r := &model.DeleteRule{ID: 101, Alias: "g1", Action: "pause"}
	ok, reason := e.Execute(ctx, ActionInput{Client: m, InfoHash: "h1", Rule: r,
		AllTorrents: []*model.TorrentInfo{pausedTi("h1", true)}})
	if !ok || len(m.pauseHashes) != 0 || countExecs(101) != 0 {
		t.Errorf("① 门跳过失败: ok=%v reason=%s pause=%d execs=%d", ok, reason, len(m.pauseHashes), countExecs(101))
	}

	// ② 门执行：IsPaused=false → 执行+记录
	m = &mockClient{}
	r = &model.DeleteRule{ID: 102, Alias: "g2", Action: "pause"}
	ok, _ = e.Execute(ctx, ActionInput{Client: m, InfoHash: "h1", Rule: r,
		AllTorrents: []*model.TorrentInfo{pausedTi("h1", false)}})
	if !ok || len(m.pauseHashes) != 1 || countExecs(102) != 1 {
		t.Errorf("② 门执行失败: pause=%d execs=%d", len(m.pauseHashes), countExecs(102))
	}

	// ③ 参数旁路：set_category 参数空 → 门不跳过 → dispatch fail 显性可见
	m = &mockClient{}
	r = &model.DeleteRule{ID: 103, Alias: "g3", Action: "set_category", ActionParams: ""}
	ti := &model.TorrentInfo{Hash: "h1", Category: ""} // 种子恰好无分类——门不得吞参数错误
	ok, reason = e.Execute(ctx, ActionInput{Client: m, InfoHash: "h1", Rule: r,
		AllTorrents: []*model.TorrentInfo{ti}})
	if ok || len(m.categories) != 0 || countExecs(103) != 1 {
		t.Errorf("③ 参数旁路失败: ok=%v（应 false）reason=%s execs=%d", ok, reason, countExecs(103))
	}

	// ④ 手动专用拦截：recheck/set_save_path → false+reason+fail 记录
	for _, tc := range []struct {
		action string
		params string
		ruleID uint
	}{{"recheck", "", 104}, {"set_save_path", `{"save_path":"/x"}`, 105}} {
		m = &mockClient{}
		r = &model.DeleteRule{ID: tc.ruleID, Alias: "g4", Action: tc.action, ActionParams: tc.params}
		ok, _ = e.Execute(ctx, ActionInput{Client: m, InfoHash: "h1", Rule: r})
		if ok || m.recheckC != 0 || len(m.savePaths) != 0 || countExecs(tc.ruleID) != 1 {
			t.Errorf("④ 拦截失败 %s: ok=%v recheck=%d savePath=%d execs=%d", tc.action, ok, m.recheckC, len(m.savePaths), countExecs(tc.ruleID))
		}
	}

	// ⑤ 无判据放行：AllTorrents=nil → 门放行（有判据才拦）
	m = &mockClient{}
	r = &model.DeleteRule{ID: 106, Alias: "g5", Action: "pause"}
	ok, _ = e.Execute(ctx, ActionInput{Client: m, InfoHash: "h1", Rule: r, AllTorrents: nil})
	if !ok || len(m.pauseHashes) != 1 || countExecs(106) != 1 {
		t.Errorf("⑤ 无判据放行失败: pause=%d execs=%d", len(m.pauseHashes), countExecs(106))
	}

	// ⑥ set_tags 全等判定（替换语义——非 ⊆）：
	//    a. 种子有额外标签 {a,b,c} vs 目标 {a,b} → 不等 → 执行（该移除多余）
	//    b. 集合相等（顺序无关）→ 跳过
	//    c. 完全不同 → 执行
	m = &mockClient{}
	r = &model.DeleteRule{ID: 107, Alias: "g6", Action: "set_tags", ActionParams: `{"tags":["a","b"]}`}
	ti = &model.TorrentInfo{Hash: "h1", Tags: []string{"a", "b", "c"}} // ⊆ 误判形态——必须执行
	ok, _ = e.Execute(ctx, ActionInput{Client: m, InfoHash: "h1", Rule: r, AllTorrents: []*model.TorrentInfo{ti}})
	if !ok || len(m.tags["h1"]) != 2 || countExecs(107) != 1 {
		t.Errorf("⑥a 全等判定失败: 执行=%v tags=%v", ok, m.tags["h1"])
	}
	m = &mockClient{}
	ti = &model.TorrentInfo{Hash: "h1", Tags: []string{"b", "a"}} // 顺序无关相等 → 跳过
	ok, reason = e.Execute(ctx, ActionInput{Client: m, InfoHash: "h1", Rule: r, AllTorrents: []*model.TorrentInfo{ti}})
	if !ok || len(m.tags) != 0 || countExecs(107) != 1 { // execs 仍=1（⑥a 那行·⑥b 零新增）
		t.Errorf("⑥b 相等跳过失败: reason=%s tags=%v execs=%d", reason, m.tags, countExecs(107))
	}

	// ⑦ set_category 门执行：配置 catA vs 种子 catB → 执行
	m = &mockClient{}
	r = &model.DeleteRule{ID: 108, Alias: "g7", Action: "set_category", ActionParams: `{"category":"catA"}`}
	ti = &model.TorrentInfo{Hash: "h1", Category: "catB"}
	ok, _ = e.Execute(ctx, ActionInput{Client: m, InfoHash: "h1", Rule: r, AllTorrents: []*model.TorrentInfo{ti}})
	if !ok || m.categories["h1"] != "catA" || countExecs(108) != 1 {
		t.Errorf("⑦ category 门执行失败: cats=%v", m.categories)
	}
	// ⑧ set_category 门跳过：相等 → 跳过
	m = &mockClient{}
	ti = &model.TorrentInfo{Hash: "h1", Category: "catA"}
	ok, reason = e.Execute(ctx, ActionInput{Client: m, InfoHash: "h1", Rule: r, AllTorrents: []*model.TorrentInfo{ti}})
	if !ok || len(m.categories) != 0 || countExecs(108) != 1 {
		t.Errorf("⑧ category 跳过失败: reason=%s cats=%v execs=%d", reason, m.categories, countExecs(108))
	}
}
