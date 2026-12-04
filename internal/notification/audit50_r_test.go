package notification

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ranfish/pt-forward/internal/model"
)

// 审计 50 刀4 回归审核锚：四修验证——①Send 委托归一（门控对 Send 生效）
// ②Dispatch failover ③并发扇出 ④"all" 通配。Close 接线（main 停机链）
// 属 main 层——B4 锚（Close flush）已有行为覆盖。

// R1（修①·Send 委托）：Send 路径经过 emit（broadcaster 收到——旧链零
// emit 的断点实证修复）。
func TestAudit50_R1_SendDelegates(t *testing.T) {
	svc, db := newAudit50Service(t)
	b := NewNotificationBroadcaster()
	svc.SetBroadcaster(b)
	_, ch := b.Subscribe(16)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer srv.Close()
	svc.client = srv.Client()
	db.Create(&model.NotificationChannel{
		Name: "c", Type: "webhook", Enabled: true, Healthy: true,
		Config: fmt.Sprintf(`{"url":"%s"}`, srv.URL), Events: "*",
	})

	// Send（非 Dispatch）也 emit
	svc.Send(context.Background(), model.FormattedMessage{Title: "t1", Message: "m", Level: "error"})
	select {
	case se := <-ch:
		if se.Title != "t1" {
			t.Errorf("R1: Send 应经 Dispatch emit·got %+v", se)
		}
	default:
		t.Fatal("R1: Send 委托后应 emit（旧链零 emit 断点修复实证）")
	}
}

// R2（修①·Send dedup）：Send 路径经过 dedup 门（同消息两连发——第二次跳过）。
func TestAudit50_R1_SendDedup(t *testing.T) {
	svc, db := newAudit50Service(t)

	var calls int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&calls, 1)
	}))
	defer srv.Close()
	svc.client = srv.Client()
	db.Create(&model.NotificationChannel{
		Name: "c", Type: "webhook", Enabled: true, Healthy: true,
		Config: fmt.Sprintf(`{"url":"%s"}`, srv.URL), Events: "*",
	})

	ctx := context.Background()
	msg := model.FormattedMessage{Title: "同题", Message: "m", Level: "error"}
	svc.Send(ctx, msg)
	svc.Send(ctx, msg) // 同 Level:Title → dedup

	if got := atomic.LoadInt32(&calls); got != 1 {
		t.Errorf("R2: Send 第二次应被 dedup 拦·calls=%d", got)
	}
}

// R3（修②·Dispatch failover）：主失败→fallback 成功→nil（Send 的 failover
// 能力在 Dispatch 路径等价存在——刀2 能力回退修复实证）。
func TestAudit50_R3_DispatchFailover(t *testing.T) {
	svc, db := newAudit50Service(t)

	var primaryCalls, fallbackCalls int32
	mux := http.NewServeMux()
	mux.HandleFunc("/primary", func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&primaryCalls, 1)
		w.WriteHeader(500) // 主恒失败
	})
	mux.HandleFunc("/fallback", func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&fallbackCalls, 1)
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	svc.client = srv.Client()

	db.Create(&model.NotificationChannel{
		Name: "primary", Type: "webhook", Enabled: true, Healthy: true,
		Config: fmt.Sprintf(`{"url":"%s/primary"}`, srv.URL), Events: "*",
		FailoverGroupID: "g1",
	})
	db.Create(&model.NotificationChannel{
		Name: "fallback", Type: "webhook", Enabled: true, Healthy: true,
		Config: fmt.Sprintf(`{"url":"%s/fallback"}`, srv.URL), Events: "*",
		FailoverGroupID: "g1",
	})

	err := svc.Dispatch(context.Background(), "publish.failed",
		model.FormattedMessage{Title: "t", Message: "m", Level: "error"})
	if err != nil {
		t.Errorf("R3: fallback 成功应返回 nil（V-4 语义经 Dispatch 路径）·got %v", err)
	}
	if atomic.LoadInt32(&primaryCalls) != 2 { // 1 原始+1 重试（U-P1-3）
		t.Errorf("R3: primary 应 2 次（1+1 重试）·got %d", primaryCalls)
	}
	if atomic.LoadInt32(&fallbackCalls) < 1 {
		t.Error("R3: fallback 应至少被调 1 次")
	}
}

// R4（修③·并发扇出）：三通道（各自 sleep 300ms）总耗时 < 900ms 串行下限。
func TestAudit50_R3_ConcurrentFanout(t *testing.T) {
	svc, db := newAudit50Service(t)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(300 * time.Millisecond)
	}))
	defer srv.Close()
	svc.client = srv.Client()

	for i := 0; i < 3; i++ {
		db.Create(&model.NotificationChannel{
			Name: fmt.Sprintf("c%d", i), Type: "webhook", Enabled: true, Healthy: true,
			Config: fmt.Sprintf(`{"url":"%s"}`, srv.URL), Events: "*",
		})
	}

	start := time.Now()
	svc.Dispatch(context.Background(), "system.site.frozen",
		model.FormattedMessage{Title: "t", Message: "m", Level: "error"})
	elapsed := time.Since(start)

	// 串行 3×300ms=900ms+；并发 ≈300ms+调度。上限 700ms（含重试豁免——
	// 服务端不失败故零重试）。
	if elapsed > 700*time.Millisecond {
		t.Errorf("R4: 三通道应并发（~300ms）·串行形态 %v", elapsed)
	}
}

// R5（修④·"all" 通配）：Events="all" 通道经 Dispatch 收到通知
// （存量行为不回退——Send 委托后 "all" 语义保留）。
func TestAudit50_R5_AllWildcard(t *testing.T) {
	svc, db := newAudit50Service(t)

	var calls int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&calls, 1)
	}))
	defer srv.Close()
	svc.client = srv.Client()

	db.Create(&model.NotificationChannel{
		Name: "legacy", Type: "webhook", Enabled: true, Healthy: true,
		Config: fmt.Sprintf(`{"url":"%s"}`, srv.URL), Events: "all", // 存量形态
	})

	svc.Dispatch(context.Background(), "publish.failed",
		model.FormattedMessage{Title: "t", Message: "m", Level: "error"})
	if got := atomic.LoadInt32(&calls); got != 1 {
		t.Errorf("R5: Events=\"all\" 应通配全收·got %d", got)
	}
}

// R6（修④·flush 静默门）：夜间 quiet hours 时聚合 flush 被压制
// （记 history suppressed·不发送——用户 QuietHours 配置不被 digest 绕过）。
func TestAudit50_R6_FlushQuietHours(t *testing.T) {
	svc, db := newAudit50Service(t)

	var calls int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&calls, 1)
	}))
	defer srv.Close()
	svc.client = srv.Client()

	// 通道配静默时段=全天（00:00-23:59——恒压制）
	db.Create(&model.NotificationChannel{
		Name: "quiet", Type: "webhook", Enabled: true, Healthy: true,
		Config: fmt.Sprintf(`{"url":"%s"}`, srv.URL), Events: "*",
		QuietHoursStart: "00:00", QuietHoursEnd: "23:59",
	})
	var ch model.NotificationChannel
	db.First(&ch, "name = ?", "quiet")

	// 直接调 flushAggregated（聚合 flush 闭包路径）
	svc.flushAggregated(context.Background(), ch.ID,
		model.FormattedMessage{Title: "夜间摘要", Message: "m", Level: "info"})

	if atomic.LoadInt32(&calls) != 0 {
		t.Errorf("R6: 静默时段 flush 应被压制·实际发送 %d 次", calls)
	}
	// suppressed 记录在案
	var hist model.NotificationHistory
	if err := db.First(&hist, "channel_id = ?", ch.ID).Error; err != nil {
		t.Fatal("R6: 应有 suppressed history 记录")
	}
	if hist.Success {
		t.Error("R6: suppressed 记录 success 应为 false")
	}
}
