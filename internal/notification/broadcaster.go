package notification

import (
	"sync"
	"time"

	"github.com/ranfish/pt-forward/internal/model"
)

// Broadcaster 事件（SSE 消息载荷——U-P1-9 payload=FormattedMessage+event）。
type StreamEvent struct {
	Event     string                `json:"event"`               // 触发的通知事件名（如 publish.failed）
	Title     string                `json:"title"`               // FormattedMessage.Title
	Message   string                `json:"message"`             // FormattedMessage.Message
	Level     string                `json:"level"`               // FormattedMessage.Level
	Priority  int                   `json:"priority"`            // D-2 优先级（1=高/2=中/3=低）
	Timestamp time.Time             `json:"timestamp"`           // emit 时间
}

// NotificationBroadcaster D-4（U-P1-9）：SSE 通知流广播器。
// 模式复刻 internal/api LogBroadcaster（Subscribe/Unsubscribe/Broadcast
// 非阻塞 drop——订阅者缓冲满丢消息保服务不阻塞）。
// 挂载：/api/v1/notifications/stream（sse_notify_handler）。
// emit 侧：Service.Dispatch（emitToStream——设计原文「Dispatch 同时 emit」）。
type NotificationBroadcaster struct {
	mu          sync.RWMutex
	subscribers map[int]chan *StreamEvent
	nextID      int
}

func NewNotificationBroadcaster() *NotificationBroadcaster {
	return &NotificationBroadcaster{
		subscribers: make(map[int]chan *StreamEvent),
	}
}

// Subscribe 订阅通知流（bufSize<=0 → 256 默认——对齐 LogBroadcaster 惯例）。
func (b *NotificationBroadcaster) Subscribe(bufSize int) (int, <-chan *StreamEvent) {
	if bufSize <= 0 {
		bufSize = 256
	}
	ch := make(chan *StreamEvent, bufSize)
	b.mu.Lock()
	defer b.mu.Unlock()
	b.nextID++
	id := b.nextID
	b.subscribers[id] = ch
	return id, ch
}

// Unsubscribe 退订（幂等——未知 id 安全 no-op）。
func (b *NotificationBroadcaster) Unsubscribe(id int) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if ch, ok := b.subscribers[id]; ok {
		delete(b.subscribers, id)
		close(ch)
	}
}

// Broadcast 广播（非阻塞——满缓冲 drop：实时流丢旧比阻塞 Dispatch 重要）。
func (b *NotificationBroadcaster) Broadcast(event string, msg model.FormattedMessage) {
	se := &StreamEvent{
		Event:     event,
		Title:     msg.Title,
		Message:   msg.Message,
		Level:     msg.Level,
		Priority:  msg.Priority,
		Timestamp: time.Now(),
	}
	b.mu.RLock()
	defer b.mu.RUnlock()
	for _, ch := range b.subscribers {
		select {
		case ch <- se:
		default:
			// 订阅者缓冲满，drop（实时流语义）
		}
	}
}

// SubscriberCount 订阅计数（诊断/测试）。
func (b *NotificationBroadcaster) SubscriberCount() int {
	b.mu.RLock()
	defer b.mu.RUnlock()
	return len(b.subscribers)
}
