package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	"github.com/ranfish/pt-forward/internal/notification"
	"go.uber.org/zap"
)

// SSENotifyHandler 审计 50 刀4（D-4·U-P1-9）：前端 SSE 通知流端点。
// GET /api/v1/notifications/stream——事件类型 notification.dispatch·
// payload=notification.StreamEvent JSON。
// 模式复刻 sse_log_handler（chain 鉴权+心跳+drop 语义）。
type SSENotifyHandler struct {
	broadcaster *notification.NotificationBroadcaster
	logger      *zap.Logger
}

func NewSSENotifyHandler(broadcaster *notification.NotificationBroadcaster, logger *zap.Logger) *SSENotifyHandler {
	return &SSENotifyHandler{broadcaster: broadcaster, logger: logger}
}

func (h *SSENotifyHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}

	rc := http.NewResponseController(w)
	_ = rc.SetWriteDeadline(time.Time{})

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")

	id, ch := h.broadcaster.Subscribe(256)
	defer h.broadcaster.Unsubscribe(id)
	h.logger.Info("SSE notification stream subscribed",
		zap.Int("subscriber_id", id),
		zap.Int("total_subscribers", h.broadcaster.SubscriberCount()))

	// 初始注释帧（防代理超时+客户端连接确认）
	fmt.Fprint(w, ": connected\n\n")
	flusher.Flush()

	heartbeat := time.NewTicker(30 * time.Second)
	defer heartbeat.Stop()

	for {
		select {
		case <-r.Context().Done():
			return
		case <-heartbeat.C:
			fmt.Fprint(w, ": heartbeat\n\n")
			flusher.Flush()
		case se, ok := <-ch:
			if !ok {
				return
			}
			data, err := json.Marshal(se)
			if err != nil {
				h.logger.Warn("SSE notification marshal failed", zap.Error(err))
				continue
			}
			// U-P1-9 事件类型：notification.dispatch
			fmt.Fprintf(w, "event: notification.dispatch\ndata: %s\n\n", data)
			flusher.Flush()
		}
	}
}
