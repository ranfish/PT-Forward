package notification

import (
	"context"
	"testing"
	"time"

	"github.com/ranfish/pt-forward/internal/model"
	"go.uber.org/zap"
)

// 审计 50 刀2 锚：聚合三档——resolveMode/batch 缓冲+TTL/digest 分组汇总/
// Close flush 防丢/分片截断。

func newTestAggregator(nowFn func() time.Time, flushed *[]model.FormattedMessage) *Aggregator {
	return newAggregator(zap.NewNop(), nowFn, func(ctx context.Context, id uint, msg model.FormattedMessage) {
		*flushed = append(*flushed, msg)
	})
}

// B1：resolveMode 四级优先（overrides > defaults 精确 > defaults 前缀 > 兜底）
func TestAudit50_C2_ResolveMode(t *testing.T) {
	ch := &model.NotificationChannel{Overrides: `{"publish.*": "batch"}`}
	defaults := map[string]string{"seeding.added": "digest", "system.*": "batch"}

	cases := []struct {
		event string
		want  string
	}{
		{"publish.success", "batch"},  // overrides 前缀命中
		{"seeding.added", "digest"},   // defaults 精确
		{"system.error", "batch"},     // defaults 前缀
		{"unknown.event", "realtime"}, // 兜底
	}
	for _, tc := range cases {
		if got := resolveMode(ch, tc.event, defaults); got != tc.want {
			t.Errorf("resolveMode(%s)=%s·want %s", tc.event, got, tc.want)
		}
	}
	// 无 overrides/defaults → 兜底
	ch2 := &model.NotificationChannel{}
	if got := resolveMode(ch2, "any", nil); got != "realtime" {
		t.Errorf("空配置应兜底 realtime·got %s", got)
	}
}

// B2：batch 缓冲+FlushBatch 汇总（N 条合并为一条·分片 ≤10）
func TestAudit50_C2_BatchBufferAndFlush(t *testing.T) {
	var flushed []model.FormattedMessage
	ag := newTestAggregator(nil, &flushed)

	ch := &model.NotificationChannel{ID: 7}
	for i := 0; i < 12; i++ {
		ag.bufferBatch(ch, model.FormattedMessage{Title: tName(i), Level: "info"})
	}
	b, d := ag.PendingCounts()
	if b != 12 || d != 0 {
		t.Fatalf("B2: 缓冲应 12/0·got %d/%d", b, d)
	}

	ag.FlushBatch(context.Background(), 7)
	if len(flushed) != 1 {
		t.Fatalf("B2: flush 应 1 条汇总·got %d", len(flushed))
	}
	// 分片：12 条→标题「批量通知（12 条）」+列表截断到 10
	if !containsStr(flushed[0].Title, "12") {
		t.Errorf("B2: 标题应含计数 12·got %s", flushed[0].Title)
	}
	if containsStr(flushed[0].Message, tName(11)) {
		t.Error("B2: 第 11 条（索引 10）应被截断不出现")
	}
	if !containsStr(flushed[0].Message, tName(9)) {
		t.Error("B2: 第 10 条（索引 9）应在列表中")
	}
	// flush 后缓冲清空
	b, _ = ag.PendingCounts()
	if b != 0 {
		t.Error("B2: flush 后缓冲应清零")
	}
}

// B3：digest 分组汇总（按 Level 分组+每组 ≤5+统计头）
func TestAudit50_C2_DigestGrouping(t *testing.T) {
	var flushed []model.FormattedMessage
	ag := newTestAggregator(nil, &flushed)

	ch := &model.NotificationChannel{ID: 8}
	// 3 组：error×3·info×7·warn×1
	for i := 0; i < 3; i++ {
		ag.bufferDigest(ch, model.FormattedMessage{Title: "err" + tName(i), Level: "error"})
	}
	for i := 0; i < 7; i++ {
		ag.bufferDigest(ch, model.FormattedMessage{Title: "info" + tName(i), Level: "info"})
	}
	ag.bufferDigest(ch, model.FormattedMessage{Title: "warn0", Level: "warn"})

	ag.FlushDigest(context.Background())
	if len(flushed) != 1 {
		t.Fatalf("B3: digest flush 应 1 条·got %d", len(flushed))
	}
	msg := flushed[0]
	// 总计 11
	if !containsStr(msg.Title, "11") {
		t.Errorf("B3: 标题应含 11·got %s", msg.Title)
	}
	// 三组头
	for _, g := range []string{"error", "info", "warn"} {
		if !containsStr(msg.Message, "【"+g+"】") {
			t.Errorf("B3: 缺分组头 [%s]", g)
		}
	}
	// info 组截断（7 条→列 5+「+2 条」）
	if containsStr(msg.Message, "info" + tName(5)) {
		t.Error("B3: info 第 6 条应截断")
	}
	if !containsStr(msg.Message, "+2") {
		t.Error("B3: 截断计数应显示 +2")
	}
}

// B4：Close 优雅关闭——flush 所有 batch+digest（#425 防丢）
func TestAudit50_C2_CloseFlush(t *testing.T) {
	var flushed []model.FormattedMessage
	ag := newTestAggregator(nil, &flushed)

	chB := &model.NotificationChannel{ID: 1}
	chD := &model.NotificationChannel{ID: 2}
	ag.bufferBatch(chB, model.FormattedMessage{Title: "b1", Level: "info"})
	ag.bufferBatch(chB, model.FormattedMessage{Title: "b2", Level: "info"})
	ag.bufferDigest(chD, model.FormattedMessage{Title: "d1", Level: "error"})

	ag.Close(context.Background())
	// batch flush 1 条（2 合 1）+digest flush 1 条
	if len(flushed) != 2 {
		t.Fatalf("B4: Close 应 flush 2 条（batch 汇总+digest 汇总）·got %d", len(flushed))
	}
	b, d := ag.PendingCounts()
	if b != 0 || d != 0 {
		t.Error("B4: Close 后缓冲应全清")
	}
}

// B5：batch TTL 超时自动 flush（最早条目 >5min）
func TestAudit50_C2_BatchTTL(t *testing.T) {
	var flushed []model.FormattedMessage
	// 时钟注入：当前=10:00·条目 addedAt=09:54（6min 前 > TTL）
	fakeNow := mustParseTime(t, "2026-12-04T10:00:00+08:00")
	addedAt := mustParseTime(t, "2026-12-04T09:54:00+08:00")

	ag := &Aggregator{
		batchBuf:  map[uint][]batchEntry{},
		digestBuf: map[uint][]model.FormattedMessage{},
		logger:    zap.NewNop(),
		nowFn:     func() time.Time { return fakeNow },
		flushFn: func(ctx context.Context, id uint, msg model.FormattedMessage) {
			flushed = append(flushed, msg)
		},
	}
	ag.batchBuf[1] = []batchEntry{{msg: model.FormattedMessage{Title: "old"}, addedAt: addedAt}}

	// 再 buffer 一条新消息→触发 TTL 检查→自动 flush
	ag.bufferBatch(&model.NotificationChannel{ID: 1}, model.FormattedMessage{Title: "new", Level: "info"})

	if len(flushed) != 1 {
		t.Fatalf("B5: TTL 过期应自动 flush 1 条·got %d", len(flushed))
	}
	if !containsStr(flushed[0].Title, "2") {
		t.Errorf("B5: 汇总应含 2 条（old+new）·got %s", flushed[0].Title)
	}
}

func tName(i int) string {
	return "msg" + string(rune('A'+i))
}

func containsStr(s, sub string) bool {
	return len(s) >= len(sub) && (s == sub || indexOfStr(s, sub) >= 0)
}

func indexOfStr(s, sub string) int {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return i
		}
	}
	return -1
}

func mustParseTime(t *testing.T, s string) (tm time.Time) {
	tm, err := time.Parse(time.RFC3339, s)
	if err != nil {
		t.Fatalf("parse %s: %v", s, err)
	}
	return
}
