package scheduler

import (
	"context"
	"sync"
	"testing"
	"time"
	"go.uber.org/zap"
)

// TestAudit37_B1_RaceFree §37 刀2 B1: 并发 Trigger + List/Get，-race 零 DATA RACE
func TestAudit37_B1_RaceFree(t *testing.T) {
	logger := zap.NewNop()
	r := NewRegistry(logger)

	handler := func(ctx context.Context) error {
		time.Sleep(50 * time.Microsecond)
		return nil
	}

	if err := r.Register("test-task", "test", "0 0 * * * *", handler); err != nil {
		t.Fatal(err)
	}
	r.Start(context.Background())
	defer r.Stop()

	var wg sync.WaitGroup

	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 0; i < 200; i++ {
			_ = r.Trigger(context.Background(), "test-task")
		}
	}()

	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 0; i < 200; i++ {
			list := r.List()
			for _, e := range list {
				_ = e.Running
				_ = e.LastRunAt
				_ = e.LastError
				_ = e.SuccessCount
				_ = e.ErrorCount
				_ = e.ConsecutiveErrors
				_ = e.Paused
			}
			e, _ := r.Get("test-task")
			_ = e.Running
			_ = e.LastError
		}
	}()

	wg.Wait()
}

// TestAudit37_B2_StatsSemantics §37 刀2 B2: 串行 Trigger 统计语义不变
func TestAudit37_B2_StatsSemantics(t *testing.T) {
	r := NewRegistry(zap.NewNop())

	// 成功
	r.Register("ok", "test", "0 0 * * * *", func(_ context.Context) error { return nil })
	r.Trigger(context.Background(), "ok")
	e, _ := r.Get("ok")
	if e.SuccessCount != 1 || e.ErrorCount != 0 || e.LastError != "" || e.Running {
		t.Errorf("success: count=%d err=%d lastErr=%q running=%v", e.SuccessCount, e.ErrorCount, e.LastError, e.Running)
	}
	if e.LastRunAt == nil {
		t.Error("LastRunAt should be set")
	}

	// 失败
	r.Register("fail", "test", "0 0 * * * *", func(_ context.Context) error { return context.DeadlineExceeded })
	_ = r.Trigger(context.Background(), "fail")
	e2, _ := r.Get("fail")
	if e2.ErrorCount != 1 || e2.ConsecutiveErrors != 1 || e2.LastError == "" {
		t.Errorf("fail: errCount=%d consec=%d lastErr=%q", e2.ErrorCount, e2.ConsecutiveErrors, e2.LastError)
	}
}

// TestAudit37_B3_PauseSemantics §37 刀2 B3: Paused/Resume 语义不变
func TestAudit37_B3_PauseSemantics(t *testing.T) {
	r := NewRegistry(zap.NewNop())
	r.Register("p", "test", "0 0 * * * *", func(_ context.Context) error { return nil })

	r.Pause("p")
	err := r.Trigger(context.Background(), "p")
	if err == nil {
		t.Error("paused trigger should error")
	}
	e, _ := r.Get("p")
	if !e.Paused {
		t.Error("should be paused")
	}

	r.Resume("p")
	err = r.Trigger(context.Background(), "p")
	if err != nil {
		t.Errorf("resumed trigger should succeed: %v", err)
	}
	e, _ = r.Get("p")
	if e.Paused {
		t.Error("should be resumed")
	}
}

// TestAudit37_B4_SnapshotIsolation §37 刀2 B4: 快照修改不影响内部状态
func TestAudit37_B4_SnapshotIsolation(t *testing.T) {
	r := NewRegistry(zap.NewNop())
	r.Register("iso", "test", "0 0 * * * *", func(_ context.Context) error { return nil })
	r.Trigger(context.Background(), "iso")

	// 获取快照并修改
	e, _ := r.Get("iso")
	e.Running = true
	e.SuccessCount = 999
	e.LastError = "tampered"
	if e.LastRunAt != nil {
		*e.LastRunAt = time.Time{} // zero time
	}

	// 内部状态不受影响
	e2, _ := r.Get("iso")
	if e2.Running {
		t.Error("internal Running should be false")
	}
	if e2.SuccessCount != 1 {
		t.Errorf("internal SuccessCount should be 1, got %d", e2.SuccessCount)
	}
	if e2.LastError != "" {
		t.Errorf("internal LastError should be empty, got %q", e2.LastError)
	}
	if e2.LastRunAt == nil || e2.LastRunAt.IsZero() {
		t.Error("internal LastRunAt should be non-zero")
	}
}
