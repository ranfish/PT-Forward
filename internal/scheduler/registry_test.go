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

// §59.763【锚翻转】: 原 TestNormalizeSchedule（normalize 6 位输出主表）删除
// ——normalize 收敛进 cron5 单点私有（appendSecond 拼秒），三分支删除
// （空默认/6 位直通/`*` 特例）。5 位唯一语义锚在 cron5 包
// （TestValidateCron5/TestParseCron5）。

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

// ===== §59.759 附三: cron 统一 5 位锚 =====

// §59.763【锚删除】: 原 TestScheduleForDisplay（6 位裁秒 display）——
// display 逻辑随 5 位唯一失去意义（display=净化值——语义锚在
// TestRegister_DisplayFiveField/cron5 包）。

// §59.763【锚翻转】: 原 TestValidateUserSchedule_SecondField（6 字段
// 0 秒放行）——5 位唯一后 6 字段全系统拒（原 validateUserSchedule
// 函数删除）。新口径锚见 cron5 包 TestValidateCron5。

// Register 5 位唯一终态【§59.763 翻转】: 6 位输入（原容错直通形态）
// → Register 拒；5 位输入 → entry.Schedule=净化值。
func TestRegister_DisplayFiveField(t *testing.T) {
	r := NewRegistry(zap.NewNop())
	// 5 位输入 → display=净化值
	if err := r.Register("t5", "rss", "*/7 * * * *", func(_ context.Context) error { return nil }); err != nil {
		t.Fatal(err)
	}
	if e, _ := r.Get("t5"); e.Schedule != "*/7 * * * *" {
		t.Errorf("5 位输入 display 应净化值, got %s", e.Schedule)
	}
	// §59.763 翻转: 6 位 0 秒输入（原 display 5 位容错）→ 拒
	if err := r.Register("t6", "rss", "0 */7 * * * *", func(_ context.Context) error { return nil }); err == nil {
		t.Error("6 位输入 Register 应拒（5 位唯一）")
	}
	// 单 `*` 输入（原 normalize 特例补全每分钟）→ 拒
	if err := r.Register("t1", "rss", "*", func(_ context.Context) error { return nil }); err == nil {
		t.Error("单字段 `*` Register 应拒（裁自动补全宽容）")
	}
	// 空串（原 normalize 默认 5m）→ 拒
	if err := r.Register("t0", "rss", "", func(_ context.Context) error { return nil }); err == nil {
		t.Error("空串 Register 应拒（业务默认归调用方）")
	}
	// 全角输入 → 净化收
	if err := r.Register("tf", "rss", "*/5　*　*　*　*", func(_ context.Context) error { return nil }); err != nil {
		t.Errorf("全角输入应容错收: %v", err)
	}
	if e, _ := r.Get("tf"); e.Schedule != "*/5 * * * *" {
		t.Errorf("全角 display 应净化值, got %s", e.Schedule)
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
