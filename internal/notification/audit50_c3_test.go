package notification

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/ranfish/pt-forward/internal/model"
)

// 审计 50 刀3 锚：D-1 dedup / D-2 priority / D-3 rate limit / D-7 digest 模板。

// C1（D-1·dedup 入口级）：同 event:Title TTL 窗口内第二次 Dispatch 跳过
// （fan-out 不受损——多通道首轮全收）。
func TestAudit50_C3_Dedup(t *testing.T) {
	svc, db := newAudit50Service(t)

	// §59.647 追记: 并发 webhook 回调计数 atomic 化（race 检测下
	// calls++ 闭包竞态——full-race CI 红实证〔schedule run 72939361〕）
	var calls int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt64(&calls, 1)
	}))
	defer srv.Close()
	svc.client = srv.Client()

	db.Create(&model.NotificationChannel{
		Name: "c1", Type: "webhook", Enabled: true, Healthy: true,
		Config: fmt.Sprintf(`{"url":"%s"}`, srv.URL), Events: "*",
	})
	db.Create(&model.NotificationChannel{
		Name: "c2", Type: "webhook", Enabled: true, Healthy: true,
		Config: fmt.Sprintf(`{"url":"%s"}`, srv.URL), Events: "*",
	})

	ctx := context.Background()
	msg := model.FormattedMessage{Title: "同一事件", Message: "m", Level: "error"}

	// 首次：两通道都投（fan-out 不受损——dedup 是入口级非通道级）
	if err := svc.Dispatch(ctx, "publish.success", msg); err != nil {
		t.Fatalf("C1: 首次 Dispatch 应成功: %v", err)
	}
	if atomic.LoadInt64(&calls) != 2 {
		t.Errorf("C1: 首次应 2 通道全收·got %d", calls)
	}
	// 第二次同 event:Title：dedup 跳过
	if err := svc.Dispatch(ctx, "publish.success", msg); err != nil {
		t.Fatalf("C1: dedup 跳过应返回 nil: %v", err)
	}
	if atomic.LoadInt64(&calls) != 2 {
		t.Errorf("C1: dedup 后不应再投·got %d", calls)
	}
	// 不同 Title：不 dedup
	msg2 := model.FormattedMessage{Title: "另一事件", Message: "m", Level: "error"}
	svc.Dispatch(ctx, "publish.success", msg2)
	if atomic.LoadInt64(&calls) != 4 {
		t.Errorf("C1: 不同资源应放行（+2 通道）·got %d", calls)
	}
	// 空标题：不 dedup（防御——resourceID 空跳过）
	svc.isDuplicate("any", "")
}

// C2（D-2·priority）：Level 推导（error→1/warn→2/info→3）+显式值+MinPriority 门。
func TestAudit50_C3_Priority(t *testing.T) {
	svc, _ := newAudit50Service(t)

	cases := []struct {
		level string
		prio  int
		want  int
	}{
		{"error", 0, 1},
		{"warn", 0, 2},
		{"warning", 0, 2},
		{"info", 0, 3},
		{"", 0, 3},
		{"info", 1, 1}, // 显式值优先
	}
	for _, tc := range cases {
		msg := model.FormattedMessage{Level: tc.level, Priority: tc.prio}
		if got := svc.effectivePriority(msg); got != tc.want {
			t.Errorf("C2: (%s,%d)→%d·want %d", tc.level, tc.prio, got, tc.want)
		}
	}
}

// C2b（D-2·Dispatch 门）：MinPriority=2 通道收 error(1)拒 info(3)。
func TestAudit50_C3_PriorityDispatch(t *testing.T) {
	svc, db := newAudit50Service(t)

	// §59.647 追记: 并发 webhook 回调计数 atomic 化（race 检测下
	// calls++ 闭包竞态——full-race CI 红实证〔schedule run 72939361〕）
	var calls int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt64(&calls, 1)
	}))
	defer srv.Close()
	svc.client = srv.Client()

	db.Create(&model.NotificationChannel{
		Name: "strict", Type: "webhook", Enabled: true, Healthy: true,
		Config: fmt.Sprintf(`{"url":"%s"}`, srv.URL), Events: "*",
		MinPriority: 2, // 只收 error/warn（1/2）
	})

	ctx := context.Background()
	// error→1 ≤ 2：投
	svc.Dispatch(ctx, "e1", model.FormattedMessage{Title: "t1", Message: "m", Level: "error"})
	if atomic.LoadInt64(&calls) != 1 {
		t.Fatalf("C2b: error 应投·got %d", calls)
	}
	// info→3 > 2：拒
	svc.Dispatch(ctx, "e2", model.FormattedMessage{Title: "t2", Message: "m", Level: "info"})
	if atomic.LoadInt64(&calls) != 1 {
		t.Errorf("C2b: info 应被 MinPriority 拒·got %d", calls)
	}
	// 显式 Priority=1 的 info：投（显式优先）
	svc.Dispatch(ctx, "e3", model.FormattedMessage{Title: "t3", Message: "m", Level: "info", Priority: 1})
	if atomic.LoadInt64(&calls) != 2 {
		t.Errorf("C2b: 显式 priority=1 应投·got %d", calls)
	}
}

// C3（D-3·rate limit）：小时窗口失败计数 >= MaxErrorsPerHour → 拒。
func TestAudit50_C3_RateLimit(t *testing.T) {
	svc, _ := newAudit50Service(t)

	ch := &model.NotificationChannel{ID: 1, MaxErrorsPerHour: 2}
	// 首窗：0 失败 → 放行
	if !svc.allowByRate(ch) {
		t.Fatal("C3: 首次应放行")
	}
	// 2 次失败 → 计数=2 → 拒
	svc.recordRateFail(1)
	svc.recordRateFail(1)
	if svc.allowByRate(ch) {
		t.Fatal("C3: 2 失败后（=阈值）应拒")
	}
	// 零=不限
	ch2 := &model.NotificationChannel{ID: 2, MaxErrorsPerHour: 0}
	if !svc.allowByRate(ch2) {
		t.Fatal("C3: 零值应不限")
	}
}

// C4（D-7·digest 自定义模板）：模板渲染（TimeRange/Groups 字段）+坏模板 fallback。
func TestAudit50_C3_DigestTemplate(t *testing.T) {
	ag := newTestAggregator(nil, nil)

	entries := []digestEntry{
		{msg: model.FormattedMessage{Title: "e1", Level: "error"}, addedAt: mustParseTime(t, "2026-12-04T10:00:00+08:00")},
		{msg: model.FormattedMessage{Title: "e2", Level: "error"}, addedAt: mustParseTime(t, "2026-12-04T10:05:00+08:00")},
		{msg: model.FormattedMessage{Title: "i1", Level: "info"}, addedAt: mustParseTime(t, "2026-12-04T10:06:00+08:00")},
	}

	// 自定义模板：设计 U-P1-2 原文字段
	tpl := `📊 通知摘要（{{.TimeRange}}）
{{range .Groups}}
【{{.EventType}}】{{.Count}} 条
{{range .Items}}• {{.Title}}
{{end}}{{end}}`
	msg := ag.buildDigestMessage(entries, tpl)
	if !containsStr(msg.Message, "【error】2 条") {
		t.Errorf("C4: 缺分组 error/2·got %q", msg.Message)
	}
	if !containsStr(msg.Message, "【info】1 条") {
		t.Errorf("C4: 缺分组 info/1·got %q", msg.Message)
	}
	if !containsStr(msg.Message, "10:00") || !containsStr(msg.Message, "10:06") {
		t.Errorf("C4: TimeRange 应 10:00~10:06·got %q", msg.Message)
	}
	if !containsStr(msg.Message, "e2") {
		t.Error("C4: 自定义模板条目应完整（无 5 条截断）")
	}

	// 坏模板：fallback 内置（不丢通知）
	bad := `{{.Broken`
	msg2 := ag.buildDigestMessage(entries, bad)
	if !containsStr(msg2.Message, "📊 通知摘要（共 3 条）") {
		t.Errorf("C4: 坏模板应 fallback 内置·got %q", msg2.Message)
	}

	// 空模板：内置
	msg3 := ag.buildDigestMessage(entries, "")
	if msg3.Message != msg2.Message {
		t.Error("C4: 空模板与 fallback 应同为内置")
	}
}
