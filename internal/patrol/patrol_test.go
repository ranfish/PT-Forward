package patrol

// §59.799: patrol 单测随解耦整文件迁移（原 internal/seeding/patrol_test.go
// 7 测——TestMarkUnregistered 断言改信号源；TestTrackerDomain 留 seeding
// 〔model 行为测试〕）。

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/ranfish/pt-forward/internal/model"
	"go.uber.org/zap"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"
)

func newPatrolTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(t.TempDir()+"/patrol.db"), &gorm.Config{
		Logger: gormlogger.Discard,
	})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := model.AutoMigrate(db); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return db
}

func newPatrolTestService(t *testing.T) (*Service, *gorm.DB) {
	t.Helper()
	db := newPatrolTestDB(t)
	return NewService(db, zap.NewNop()), db
}

func TestHitKeyword(t *testing.T) {
	kws := []string{"torrent not found", "unregistered", "Torrent not registered with this tracker"}
	cases := []struct {
		msg  string
		want bool
	}{
		{"Torrent not found", true},
		{"TORRENT NOT FOUND", true},
		{"torrent not found with this tracker", true},
		{"Unregistered torrent", true},
		{"Torrent not registered with this tracker", true},
		{"connection timed out", false},
		{"", false},
		{"success", false},
	}
	for _, c := range cases {
		if got := HitKeyword(c.msg, kws); got != c.want {
			t.Errorf("HitKeyword(%q) = %v, want %v", c.msg, got, c.want)
		}
	}
	if HitKeyword("anything", []string{""}) {
		t.Error("empty keyword must be skipped")
	}
}

// TestPatrolCooldown 冷却写入与判定（遗漏 A）。
func TestPatrolCooldown(t *testing.T) {
	s, _ := newPatrolTestService(t)
	now := time.Now()

	if s.inUnregCooldown(1, "hash1", now, 30*time.Minute) {
		t.Error("no entry → not in cooldown")
	}
	s.setUnregCooldown(1, "hash1", now)

	if !s.inUnregCooldown(1, "hash1", now.Add(10*time.Minute), 30*time.Minute) {
		t.Error("within window → in cooldown")
	}
	if s.inUnregCooldown(1, "hash1", now.Add(31*time.Minute), 30*time.Minute) {
		t.Error("past window → expired")
	}
	if s.inUnregCooldown(2, "hash1", now, 30*time.Minute) {
		t.Error("different client → separate")
	}
}

// TestMarkUnregistered §59.799 适配：纯标记语义（写信号源 unregistered_marks，
// 不改任何刷流记录 status——检测无副作用）。
func TestMarkUnregistered(t *testing.T) {
	s, db := newPatrolTestService(t)

	s.Mark(context.Background(), 1, "aa", "torrent not found", "pt.keepfrds.com")

	var got model.UnregisteredMark
	if err := db.Where("client_uid = ? AND info_hash = ?", 1, "aa").First(&got).Error; err != nil {
		t.Fatalf("mark row not found: %v", err)
	}
	if got.Msg != "torrent not found" {
		t.Errorf("msg snapshot = %q", got.Msg)
	}
	if got.Tracker != "pt.keepfrds.com" {
		t.Errorf("tracker = %q", got.Tracker)
	}
	if got.MarkedAt.IsZero() {
		t.Error("marked_at not set")
	}
	// 幂等：重复标记不产生第二行（唯一索引 OR IGNORE）
	s.Mark(context.Background(), 1, "aa", "torrent not found", "pt.keepfrds.com")
	var n int64
	db.Model(&model.UnregisteredMark{}).Count(&n)
	if n != 1 {
		t.Errorf("重复标记应幂等 1 行, got %d", n)
	}
}

// patrolMockClient §59.31 二审 NEW-1：qb 分发/上限/游标单测的 mock 下载器。
type patrolMockClient struct {
	// GetTrackerMessagesAll 返回表：hash → 消息列表（不存在 = 模拟 API 错误）
	msgs   map[string][]model.TrackerMessage
	errSet map[string]bool
	calls  []string // 记录调用顺序
}

func (m *patrolMockClient) GetTrackerMessagesAll(_ context.Context, hash string) ([]model.TrackerMessage, error) {
	m.calls = append(m.calls, hash)
	if m.errSet[hash] {
		return nil, fmt.Errorf("simulated api error")
	}
	return m.msgs[hash], nil
}

// TestPatrolDispatch 两路分发语义：有信号者进池扫（带冷却），无信号者进全量兜底。
func TestPatrolDispatch(t *testing.T) {
	s, db := newPatrolTestService(t)

	// 构造 3 个候选：hash-a 有信号，hash-b/c 无信号
	mock := &patrolMockClient{
		msgs: map[string][]model.TrackerMessage{
			"hash-a": {{URL: "https://t.example.com/announce", Msg: "torrent not found"}},
			"hash-b": {{URL: "https://t.example.com/announce", Msg: ""}},
			"hash-c": {{URL: "https://t.example.com/announce", Msg: ""}},
		},
	}

	// 直接调 confirmBatch/fullScanBatch 的等价组合（框架查 DB clients 表，
	// 单测无该表行 → 分档走 default 兜底，与原 seeding 版同款处理）
	s.confirmBatch(context.Background(), 1, mock, []string{"hash-a"}, []string{"torrent not found"})
	s.fullScanBatch(context.Background(), 1, mock, []string{"hash-b", "hash-c"}, []string{"torrent not found"})

	// hash-a 应被标记（信号源行存在）
	var nA int64
	db.Model(&model.UnregisteredMark{}).Where("client_uid = ? AND info_hash = ?", 1, "hash-a").Count(&nA)
	if nA != 1 {
		t.Errorf("hash-a should be marked via suspect pool, rows=%d", nA)
	}
	var nB, nC int64
	db.Model(&model.UnregisteredMark{}).Where("client_uid = ? AND info_hash = ?", 1, "hash-b").Count(&nB)
	db.Model(&model.UnregisteredMark{}).Where("client_uid = ? AND info_hash = ?", 1, "hash-c").Count(&nC)
	if nB != 0 || nC != 0 {
		t.Errorf("hash-b/c should not be marked, b=%d c=%d", nB, nC)
	}
}

// TestPatrolCapAttempts 上限按尝试计（含失败，二审 NEW-2）。
func TestPatrolCapAttempts(t *testing.T) {
	s, _ := newPatrolTestService(t)

	// 60 个候选全部 API 失败（错误风暴）
	var suspects []string
	mock := &patrolMockClient{errSet: map[string]bool{}}
	for i := 0; i < 60; i++ {
		h := fmt.Sprintf("err-%02d", i)
		suspects = append(suspects, h)
		mock.errSet[h] = true
	}

	s.confirmBatch(context.Background(), 1, mock, suspects, []string{"torrent not found"})

	if len(mock.calls) > s.patrolBatchSize() {
		t.Errorf("error storm: %d attempts exceed cap %d", len(mock.calls), s.patrolBatchSize())
	}
}

// TestPatrolCursorRoundRobin 全量兜底游标轮转（排序后确定性）。
func TestPatrolCursorRoundRobin(t *testing.T) {
	s, _ := newPatrolTestService(t)

	mock := &patrolMockClient{msgs: map[string][]model.TrackerMessage{}}
	var rest []string
	// §59.31 四审：倒序构造输入——排序守护必须依赖无序输入（正序输入时
	// 删掉 sort.Strings 断言仍绿 = 假守护）
	for i := 6; i >= 0; i-- {
		h := fmt.Sprintf("h%d", i)
		rest = append(rest, h)
		mock.msgs[h] = []model.TrackerMessage{{URL: "https://t.example.com/announce", Msg: ""}}
	}

	// batchSize=50 > 7 → 一 tick 全扫完，游标=7；下一 tick wrap 到 0 重扫
	s.fullScanBatch(context.Background(), 2, mock, rest, []string{"kw"})
	if len(mock.calls) != 7 {
		t.Fatalf("first pass: %d calls, want 7", len(mock.calls))
	}
	mock.calls = nil
	s.fullScanBatch(context.Background(), 2, mock, rest, []string{"kw"})
	if len(mock.calls) != 7 {
		t.Fatalf("after wrap: %d calls, want 7 (cursor wrapped)", len(mock.calls))
	}
	// §59.31 三审缺口1：排序确定性守护——按 hash 升序（删 sort.Strings 此处失败）
	for i, call := range mock.calls {
		if want := fmt.Sprintf("h%d", i); call != want {
			t.Errorf("call[%d] = %q, want %q (sorted round-robin)", i, call, want)
		}
	}
}

// TestDetectFrameworkDispatch §59.804（V-2038-02 / V-2041-01c 行为锚）：
// Detect 分档显式断言——clients 表 type=transmission 走 TR 分支零额外 RPC
// （torrentMap 自带消息直接匹配）；无 clients 行（framework 空）兜底走 qB
// 分支（fullScanBatch 有 GetTrackerMessagesAll 调用）。
func TestDetectFrameworkDispatch(t *testing.T) {
	ctx := context.Background()

	t.Run("transmission_zero_rpc", func(t *testing.T) {
		s, db := newPatrolTestService(t)
		if err := db.Create(&model.ClientConfig{ID: 1, Name: "tr1", Type: "transmission", URL: "http://x", Username: "u", Password: "p", Enabled: true}).Error; err != nil {
			t.Fatalf("create client: %v", err)
		}
		mock := &patrolMockClient{msgs: map[string][]model.TrackerMessage{}}
		s.Detect(ctx, 1, mock, map[string]*model.TorrentInfo{
			"h1": {Hash: "h1", TrackerMsgs: []model.TrackerMessage{{URL: "https://t.example.com/announce", Msg: "torrent not found"}}},
		})
		if len(mock.calls) != 0 {
			t.Errorf("TR 分支应零额外 RPC, calls=%v", mock.calls)
		}
		var n int64
		db.Model(&model.UnregisteredMark{}).Where("client_uid = ? AND info_hash = ?", 1, "h1").Count(&n)
		if n != 1 {
			t.Errorf("TR 分支应从 torrentMap 直接标记, rows=%d", n)
		}
	})

	t.Run("unknown_framework_qb_fallback", func(t *testing.T) {
		s, db := newPatrolTestService(t)
		// 不建 clients 行 → clientFramework 返回空 → qB 全量兜底
		mock := &patrolMockClient{msgs: map[string][]model.TrackerMessage{
			"q1": {{URL: "https://t.example.com/announce", Msg: "torrent not found"}},
		}}
		s.Detect(ctx, 2, mock, map[string]*model.TorrentInfo{
			"q1": {Hash: "q1"},
		})
		if len(mock.calls) == 0 {
			t.Error("空 framework 应兜底走 qB 分支（有 RPC），got 0 calls")
		}
		var n int64
		db.Model(&model.UnregisteredMark{}).Where("client_uid = ? AND info_hash = ?", 2, "q1").Count(&n)
		if n != 1 {
			t.Errorf("qB 兜底分支应标记, rows=%d", n)
		}
	})
}

// TestConfirmBatchCooldownNoRefetch §59.804（V-2039-04 / V-2041-01d 行为锚）：
// 纯关键词语义下「查询不命中即冷却」——首轮查询 1 次；冷却窗口内次轮零查询；
// entry 过期（>30min 默认窗口）后重查。mock.calls 计数驱动。
func TestConfirmBatchCooldownNoRefetch(t *testing.T) {
	s, _ := newPatrolTestService(t)
	ctx := context.Background()
	mock := &patrolMockClient{msgs: map[string][]model.TrackerMessage{
		"cool-hash": {{URL: "https://t.example.com/announce", Msg: "Success"}},
	}}

	// 首轮：查询 1 次（不命中）→ 写冷却
	s.confirmBatch(ctx, 1, mock, []string{"cool-hash"}, DefaultKeywords)
	if len(mock.calls) != 1 {
		t.Fatalf("first round: calls=%d want 1", len(mock.calls))
	}

	// 次轮：冷却命中 → 零查询
	s.confirmBatch(ctx, 1, mock, []string{"cool-hash"}, DefaultKeywords)
	if len(mock.calls) != 1 {
		t.Fatalf("second round within cooldown: calls=%d want 1 (no refetch)", len(mock.calls))
	}

	// 冷却过期（entry 回拨 31min > 默认 30min 窗口）→ 重查
	s.setUnregCooldown(1, "cool-hash", time.Now().Add(-31*time.Minute))
	s.confirmBatch(ctx, 1, mock, []string{"cool-hash"}, DefaultKeywords)
	if len(mock.calls) != 2 {
		t.Fatalf("after cooldown expiry: calls=%d want 2 (refetch)", len(mock.calls))
	}
}
