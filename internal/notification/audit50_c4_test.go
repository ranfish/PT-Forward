package notification

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/ranfish/pt-forward/internal/model"
)

// 审计 50 刀4 锚：D-4 SSE 推送（Broadcaster+Dispatch emit）/ D-5 events_gen
// （事件表完整性+resolveMode 四级+未知事件路径）。

// D1（D-5·事件表）：25 事件（§16.3b.2 表格实 23 种——设计标称 22 系文档
// 计数出入·以表格行为准〔system 段 10 种非 9：6+5+2+10=23·零杜撰铁律〕
// +NF-2 2 种）+结构完整性。
func TestAudit50_C4_EventTable(t *testing.T) {
	// §59.767 翻转标注: 27→25（-system.lifecycle_member_paused/
	// system.lifecycle_group_deleted——lifecycle 整域退役〔§59.767〕；
	// 两事件发射方从未存在〔Dispatch 零命中——死定义非活事件随拆〕）
	// §59.771 翻转: 26→25（-system.backpressure_queue_full——发射方从未
	// 存在〔背压 §59.767 退役后的死定义〕；+publish.site_resumed 已含）
	if got := EventDefCount(); got != 25 {
		t.Errorf("D1: 事件表应 25 种（表格 23+NF-2 2-死事件 1+§59.768 1）·got %d", got)
	}
	// 四大类抽样+字段完整性
	samples := map[string]EventDef{
		"seeding.push_failed":     {Level: "Error", DefaultMode: "realtime"},
		"seeding.torrent.added":   {Level: "Success", DefaultMode: "batch"},
		"publish.completed":       {Level: "Success", DefaultMode: "digest"},
		"reseed.injected":         {Level: "Success", DefaultMode: "batch"},
		"system.site.frozen":      {Level: "Error", DefaultMode: "realtime"},
		"system.transfer.success": {Level: "Info", DefaultMode: "batch"},
	}
	for name, want := range samples {
		def, ok := LookupEventDef(name)
		if !ok {
			t.Errorf("D1: 缺事件 %s", name)
			continue
		}
		if def.Level != want.Level || def.DefaultMode != want.DefaultMode {
			t.Errorf("D1: %s = (%s,%s)·want (%s,%s)", name, def.Level, def.DefaultMode, want.Level, want.DefaultMode)
		}
	}
	// 未知事件
	if _, ok := LookupEventDef("unknown.thing"); ok {
		t.Error("D1: 未知事件应 ok=false")
	}
}

// D2（D-5·resolveMode 四级）：事件默认模式作第 3 级（overrides/defaults 空时生效）。
func TestAudit50_C4_ResolveModeEventDefault(t *testing.T) {
	ch := &model.NotificationChannel{} // 无 overrides

	// publish.completed 事件默认 digest（无任何配置→事件默认）
	if got := resolveMode(ch, "publish.completed", nil); got != "digest" {
		t.Errorf("D2: publish.completed 事件默认应 digest·got %s", got)
	}
	// seeding.push_failed 事件默认 realtime
	if got := resolveMode(ch, "seeding.push_failed", nil); got != "realtime" {
		t.Errorf("D2: seeding.push_failed 事件默认应 realtime·got %s", got)
	}
	// defaults 优先于事件默认（第 2 级 > 第 3 级）
	if got := resolveMode(ch, "publish.completed", map[string]string{"publish.completed": "realtime"}); got != "realtime" {
		t.Errorf("D2: defaults 应优先于事件默认·got %s", got)
	}
	// overrides 优先于事件默认（第 1 级 > 第 3 级）
	ch2 := &model.NotificationChannel{Overrides: `{"seeding.push_failed": "digest"}`}
	if got := resolveMode(ch2, "seeding.push_failed", nil); got != "digest" {
		t.Errorf("D2: overrides 应优先于事件默认·got %s", got)
	}
	// 未知事件：兜底 realtime（U-P1-4 fallback）
	if got := resolveMode(ch, "unknown.thing", nil); got != "realtime" {
		t.Errorf("D2: 未知事件应兜底 realtime·got %s", got)
	}
}

// D3（D-4·Broadcaster）：Subscribe/Broadcast/非阻塞 drop/Unsubscribe。
func TestAudit50_C4_Broadcaster(t *testing.T) {
	b := NewNotificationBroadcaster()

	id, ch := b.Subscribe(4)
	if b.SubscriberCount() != 1 {
		t.Fatalf("D3: 订阅应 1·got %d", b.SubscriberCount())
	}

	msg := model.FormattedMessage{Title: "t1", Message: "m", Level: "error", Priority: 1}
	b.Broadcast("publish.failed", msg)
	select {
	case se := <-ch:
		if se.Event != "publish.failed" || se.Title != "t1" || se.Priority != 1 {
			t.Errorf("D3: 载荷不符 %+v", se)
		}
		if se.Timestamp.IsZero() {
			t.Error("D3: 时间戳应非零")
		}
	default:
		t.Fatal("D3: 应收到广播")
	}

	// 非阻塞 drop：缓冲 4·连发 10 不阻塞
	for i := 0; i < 10; i++ {
		b.Broadcast("e", model.FormattedMessage{Title: "x"})
	}
	// 未读计数 ≤4（drop 生效——超过缓冲的丢弃）
	unread := 0
	for {
		select {
		case <-ch:
			unread++
		default:
			goto done
		}
	}
done:
	if unread > 4 {
		t.Errorf("D3: 非阻塞 drop 应限制在缓冲内·未读 %d", unread)
	}

	// Unsubscribe 幂等
	b.Unsubscribe(id)
	b.Unsubscribe(id) // 重复退订安全
	if b.SubscriberCount() != 0 {
		t.Error("D3: 退订后应 0")
	}
}

// D4（D-4·Dispatch emit）：Dispatch 时广播到流（emit 在 dedup 前——
// 前端实时性与通知侧去重解耦）。
func TestAudit50_C4_DispatchEmit(t *testing.T) {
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

	ctx := context.Background()
	msg := model.FormattedMessage{Title: "第一", Message: "m", Level: "error"}

	svc.Dispatch(ctx, "publish.failed", msg)
	select {
	case se := <-ch:
		if se.Title != "第一" {
			t.Errorf("D4: 广播应含消息·got %+v", se)
		}
	default:
		t.Fatal("D4: Dispatch 应 emit")
	}

	// dedup 后第二次 Dispatch：通知侧去重但前端流**仍 emit**（解耦语义）
	svc.Dispatch(ctx, "publish.failed", msg)
	select {
	case se := <-ch:
		if se.Title != "第一" {
			t.Errorf("D4: dedup 后流仍应 emit·got %+v", se)
		}
	default:
		t.Fatal("D4: dedup 后流应仍 emit（emit 在 dedup 前）")
	}
}

// D5（D-4·nil broadcaster 安全）：未注入时 Dispatch 正常（不 panic）。
func TestAudit50_C4_NilBroadcasterSafe(t *testing.T) {
	svc, db := newAudit50Service(t)
	if svc.broadcaster != nil {
		t.Fatal("D5: 默认应为 nil")
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer srv.Close()
	svc.client = srv.Client()
	db.Create(&model.NotificationChannel{
		Name: "c", Type: "webhook", Enabled: true, Healthy: true,
		Config: fmt.Sprintf(`{"url":"%s"}`, srv.URL), Events: "*",
	})

	// 不 panic 即过
	_ = svc.Dispatch(context.Background(), "publish.failed",
		model.FormattedMessage{Title: "t", Message: "m", Level: "error"})
}

// D6（D-4·SSE 帧格式）：StreamEvent JSON 序列化（snake_case 对齐 raw map 惯例）。
func TestAudit50_C4_StreamEventJSON(t *testing.T) {
	se := StreamEvent{
		Event: "publish.failed", Title: "t", Message: "m",
		Level: "error", Priority: 1, Timestamp: time.Now(),
	}
	data, err := json.Marshal(se)
	if err != nil {
		t.Fatalf("D6: %v", err)
	}
	for _, key := range []string{`"event"`, `"title"`, `"message"`, `"level"`, `"priority"`, `"timestamp"`} {
		if !containsStr(string(data), key) {
			t.Errorf("D6: JSON 缺字段 %s·got %s", key, data)
		}
	}
}
