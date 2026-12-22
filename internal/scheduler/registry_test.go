package scheduler

import (
	"context"
	"errors"
	"testing"
	"time"

	"go.uber.org/zap"
)

func TestRegistry_Register(t *testing.T) {
	r := NewRegistry(zap.NewNop())
	err := r.Register("test", "rss", "*/5 * * * *", func(_ context.Context) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	if len(r.List()) != 1 {
		t.Error("should have 1 task")
	}
}

func TestRegistry_DuplicateRegister(t *testing.T) {
	r := NewRegistry(zap.NewNop())
	if err := r.Register("test", "rss", "*/5 * * * *", func(_ context.Context) error { return nil }); err != nil {
		t.Fatal(err)
	}
	err := r.Register("test", "rss", "*/5 * * * *", func(_ context.Context) error { return nil })
	if err == nil {
		t.Error("expected error for duplicate")
	}
}

func TestRegistry_Trigger(t *testing.T) {
	r := NewRegistry(zap.NewNop())
	called := 0
	if err := r.Register("test", "rss", "*/5 * * * *", func(_ context.Context) error {
		called++
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	if err := r.Trigger(context.Background(), "test"); err != nil {
		t.Fatal(err)
	}
	if called != 1 {
		t.Errorf("expected 1 call, got %d", called)
	}

	entry, _ := r.Get("test")
	if entry.SuccessCount != 1 {
		t.Errorf("expected 1 success, got %d", entry.SuccessCount)
	}
}

func TestRegistry_TriggerNotFound(t *testing.T) {
	r := NewRegistry(zap.NewNop())
	err := r.Trigger(context.Background(), "missing")
	if err == nil {
		t.Error("expected error for missing task")
	}
}

func TestRegistry_TriggerPaused(t *testing.T) {
	r := NewRegistry(zap.NewNop())
	if err := r.Register("test", "rss", "*/5 * * * *", func(_ context.Context) error { return nil }); err != nil {
		t.Fatal(err)
	}
	if err := r.Pause("test"); err != nil {
		t.Fatal(err)
	}

	err := r.Trigger(context.Background(), "test")
	if err == nil {
		t.Error("expected error for paused task")
	}
}

func TestRegistry_TriggerError(t *testing.T) {
	r := NewRegistry(zap.NewNop())
	if err := r.Register("test", "rss", "*/5 * * * *", func(_ context.Context) error {
		return errors.New("fail")
	}); err != nil {
		t.Fatal(err)
	}

	_ = r.Trigger(context.Background(), "test")

	entry, _ := r.Get("test")
	if entry.ErrorCount != 1 {
		t.Errorf("expected 1 error, got %d", entry.ErrorCount)
	}
	if entry.LastError != "fail" {
		t.Errorf("expected 'fail', got %q", entry.LastError)
	}
}

func TestRegistry_PauseResume(t *testing.T) {
	r := NewRegistry(zap.NewNop())
	if err := r.Register("test", "rss", "*/5 * * * *", func(_ context.Context) error { return nil }); err != nil {
		t.Fatal(err)
	}

	if err := r.Pause("test"); err != nil {
		t.Fatal(err)
	}
	entry, _ := r.Get("test")
	if !entry.Paused {
		t.Error("should be paused")
	}

	if err := r.Resume("test"); err != nil {
		t.Fatal(err)
	}
	entry, _ = r.Get("test")
	if entry.Paused {
		t.Error("should be resumed")
	}
}

func TestRegistry_Unregister(t *testing.T) {
	r := NewRegistry(zap.NewNop())
	if err := r.Register("test", "rss", "*/5 * * * *", func(_ context.Context) error { return nil }); err != nil {
		t.Fatal(err)
	}

	if err := r.Unregister("test"); err != nil {
		t.Fatal(err)
	}
	if len(r.List()) != 0 {
		t.Error("should have 0 tasks")
	}
}

func TestRegistry_PauseAll(t *testing.T) {
	r := NewRegistry(zap.NewNop())
	if err := r.Register("t1", "rss", "*/5 * * * *", func(_ context.Context) error { return nil }); err != nil {
		t.Fatal(err)
	}
	if err := r.Register("t2", "rss", "*/5 * * * *", func(_ context.Context) error { return nil }); err != nil {
		t.Fatal(err)
	}

	if err := r.PauseAll(); err != nil {
		t.Fatal(err)
	}
	for _, entry := range r.List() {
		if !entry.Paused {
			t.Errorf("task %s should be paused", entry.Name)
		}
	}
}

func TestNormalizeSchedule(t *testing.T) {
	tests := []struct {
		input  string
		expect string
	}{
		{"*/5 * * * *", "0 */5 * * * *"},
		{"0 */2 * * *", "0 0 */2 * * *"},
		{"0 0 * * *", "0 0 0 * * *"},
		{"0 */6 * * *", "0 0 */6 * * *"},
		{"0 3 * * *", "0 0 3 * * *"},
		{"0 * * * * *", "0 * * * * *"},
		{"", "0 */5 * * * *"},
	}

	for _, tt := range tests {
		got := normalizeSchedule(tt.input)
		if got != tt.expect {
			t.Errorf("normalizeSchedule(%q) = %q, want %q", tt.input, got, tt.expect)
		}
	}
}

func TestRegistry_CronExecution(t *testing.T) {
	r := NewRegistry(zap.NewNop())
	called := make(chan struct{}, 1)

	// §59.759 附三: 原 6 位每秒 cron——统一 5 位（执行验证走 Trigger 主动触发）
	if err := r.Register("fast", "test", "*/5 * * * *", func(_ context.Context) error {
		select {
		case called <- struct{}{}:
		default:
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	ctx := context.Background()
	if err := r.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := r.Stop(); err != nil {
			t.Fatal(err)
		}
	}()

	if err := r.Trigger(ctx, "fast"); err != nil {
		t.Fatal(err)
	}

	select {
	case <-called:
	case <-time.After(3 * time.Second):
		t.Error("handler should have been triggered")
	}
}

func TestRegistry_Reschedule(t *testing.T) {
	r := NewRegistry(zap.NewNop())
	if err := r.Register("test", "rss", "*/5 * * * *", func(_ context.Context) error { return nil }); err != nil {
		t.Fatal(err)
	}

	err := r.Reschedule("test", "*/10 * * * *")
	if err != nil {
		t.Fatal(err)
	}
	entry, _ := r.Get("test")
	// §59.658 审计66 V-03+§59.759 附三【锚翻转】: entry 存 display 5 位形态
	// （原期望 normalize 6 位——用户定案 cron 统一 5 位；内部 6 位仅实现细节）
	if entry.Schedule != "*/10 * * * *" {
		t.Errorf("expected */10 * * * * (display 5-field), got %s", entry.Schedule)
	}
}

func TestRegistry_Reschedule_NotFound(t *testing.T) {
	r := NewRegistry(zap.NewNop())
	err := r.Reschedule("missing", "*/5 * * * *")
	if err == nil {
		t.Error("expected error for missing task")
	}
}

func TestRegistry_Reschedule_InvalidCron(t *testing.T) {
	r := NewRegistry(zap.NewNop())
	if err := r.Register("test", "rss", "*/5 * * * *", func(_ context.Context) error { return nil }); err != nil {
		t.Fatal(err)
	}
	err := r.Reschedule("test", "invalid cron !@#")
	if err == nil {
		t.Error("expected error for invalid cron")
	}
}

func TestRegistry_Pause_NotFound(t *testing.T) {
	r := NewRegistry(zap.NewNop())
	err := r.Pause("missing")
	if err == nil {
		t.Error("expected error")
	}
}

func TestRegistry_Resume_NotFound(t *testing.T) {
	r := NewRegistry(zap.NewNop())
	err := r.Resume("missing")
	if err == nil {
		t.Error("expected error")
	}
}

func TestRegistry_Unregister_NotFound(t *testing.T) {
	r := NewRegistry(zap.NewNop())
	err := r.Unregister("missing")
	if err == nil {
		t.Error("expected error")
	}
}

func TestRegistry_Get_NotFound(t *testing.T) {
	r := NewRegistry(zap.NewNop())
	_, err := r.Get("missing")
	if err == nil {
		t.Error("expected error")
	}
}

func TestRegistry_Register_InvalidSchedule(t *testing.T) {
	r := NewRegistry(zap.NewNop())
	err := r.Register("bad", "rss", "not-a-cron", func(_ context.Context) error { return nil })
	if err == nil {
		t.Error("expected error for invalid schedule")
	}
}

func TestNormalizeSchedule_EdgeCases(t *testing.T) {
	tests := []struct {
		input  string
		expect string
	}{
		{"* * * * *", "0 * * * * *"},
		{"0 0 * * 1", "0 0 0 * * 1"},
		// §59.759 附二: 全角空格容错——中文输入法残留场景（原 countFields
		// 只认半角 → 1 字段 → parse 炸且错误回显肉眼无差——用户报告案）
		{"*/5　*　*　*　*", "0 */5 * * * *"},
		{"　*/5 * * * *　", "0 */5 * * * *"}, // 前后全角空格 trim（5 字段）
	}
	for _, tt := range tests {
		got := normalizeSchedule(tt.input)
		if got != tt.expect {
			t.Errorf("normalizeSchedule(%q) = %q, want %q", tt.input, got, tt.expect)
		}
	}
}

// ===== §59.759 附三: cron 统一 5 位锚 =====

// display 裁剪：6 位〔秒 "0" 前缀〕→ 5 位；非 0 秒保真。
func TestScheduleForDisplay(t *testing.T) {
	cases := []struct{ in, want string }{
		{"0 */10 * * * *", "*/10 * * * *"},
		{"0 0 4 * * *", "0 4 * * *"},
		{"0 * * * * *", "* * * * *"},
		{"*/5 * * * *", "*/5 * * * *"},       // 已 5 位原样
		{"30 */5 * * * *", "30 */5 * * * *"}, // 非 0 秒保真（防御路径）
	}
	for _, c := range cases {
		if got := scheduleForDisplay(c.in); got != c.want {
			t.Errorf("scheduleForDisplay(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

// 秒位自定义拒：6 字段输入首段非 "0" → Register/Reschedule 双拒。
func TestValidateUserSchedule_SecondField(t *testing.T) {
	if err := validateUserSchedule("30 */5 * * * *"); err == nil {
		t.Error("非 0 秒位应拒")
	}
	if err := validateUserSchedule("0 */5 * * * *"); err != nil {
		t.Errorf("0 秒位 6 字段应放行: %v", err)
	}
	if err := validateUserSchedule("*/5 * * * *"); err != nil {
		t.Errorf("5 字段应放行: %v", err)
	}
}

// Register 5 位终态：注册后 entry.Schedule 为 5 位 display 形态。
func TestRegister_DisplayFiveField(t *testing.T) {
	r := NewRegistry(zap.NewNop())
	// 6 位 0 秒输入（历史 override 兼容形态）→ display 5 位
	if err := r.Register("t6", "rss", "0 */7 * * * *", func(_ context.Context) error { return nil }); err != nil {
		t.Fatal(err)
	}
	if e, _ := r.Get("t6"); e.Schedule != "*/7 * * * *" {
		t.Errorf("6 位输入 display 应 5 位, got %s", e.Schedule)
	}
	// 非 0 秒拒
	if err := r.Register("t30", "rss", "30 */7 * * * *", func(_ context.Context) error { return nil }); err == nil {
		t.Error("非 0 秒 Register 应拒")
	}
	// Reschedule 非 0 秒拒
	if err := r.Reschedule("t6", "15 */7 * * * *"); err == nil {
		t.Error("非 0 秒 Reschedule 应拒")
	}
}

// §59.759 附三: Trigger 任务〔非 cron 调度〕停机 drain 锚——wg 入组后
// Stop 等 Trigger 长任务完成（drained 路径；超时分支 Warn 列名由
// TestStopListsRunningTasks_V02 覆盖〔其已改 Trigger goroutine 形态〕）。
func TestStopDrainsTriggeredTask(t *testing.T) {
	r := NewRegistry(zap.NewNop())
	done := make(chan struct{})
	if err := r.Register("trig", "test", "0 3 * * *", func(_ context.Context) error {
		time.Sleep(100 * time.Millisecond)
		close(done)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if err := r.Start(ctx); err != nil {
		t.Fatal(err)
	}
	go func() { _ = r.Trigger(ctx, "trig") }()

	// 等 Trigger 任务 Running → Stop → 断言 Stop 等到任务完成〔非腰斩〕
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if e, err := r.Get("trig"); err == nil && e.Running {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	r.drainTimeout = 2 * time.Second // 足够任务自然完成
	if err := r.Stop(); err != nil {
		t.Fatalf("stop: %v", err)
	}
	select {
	case <-done:
		// ✓ Stop 等到了 Trigger 任务完成（drained 而非腰斩）
	default:
		t.Error("Stop 应 drain Trigger 任务至完成（wg 缺口回涨）")
	}
}
