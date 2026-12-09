package scheduler

import (
	"context"
	"strings"
	"testing"
	"time"

	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"
)

// §59.658 锚：审计 66 篇 V-02——Stop drain 超时分支列运行中任务名
// （原只说 forcing stop——「Registry 已停·任务仍在跑」窗口内是谁在
// 跑不可见）。
func TestStopListsRunningTasks_V02(t *testing.T) {
	core, logs := observer.New(zap.WarnLevel)
	reg := NewRegistry(zap.New(core))
	if err := reg.Register("slow_task", "maintenance", "*/1 * * * * *",
		func(ctx context.Context) error {
			time.Sleep(300 * time.Millisecond)
			return nil
		}); err != nil {
		t.Fatalf("register: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := reg.Start(ctx); err != nil {
		t.Fatalf("start: %v", err)
	}

	// 等任务被 cron 打进 Running（每秒一发·最多等 3s）
	deadline := time.Now().Add(3 * time.Second)
	running := false
	for time.Now().Before(deadline) {
		if e, err := reg.Get("slow_task"); err == nil && e.Running {
			running = true
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if !running {
		t.Fatal("V-02: 任务未进入 Running（cron 未发）")
	}

	reg.drainTimeout = 50 * time.Millisecond
	_ = reg.Stop() // 任务睡 300ms > 50ms → 走超时分支

	var found bool
	for _, e := range logs.TakeAll() {
		if strings.Contains(e.Message, "forcing stop") {
			// zap observer 将 zap.Strings 包装为 []interface{}
			if tasks, ok := e.ContextMap()["running_tasks"].([]interface{}); ok {
				for _, n := range tasks {
					if s, _ := n.(string); s == "slow_task" {
						found = true
					}
				}
			}
		}
	}
	if !found {
		t.Error("V-02: 超时分支 Warn 应列运行中任务名 slow_task")
	}
}
