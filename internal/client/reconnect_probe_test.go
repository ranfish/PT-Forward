package client

import (
	"os"
	"strings"
	"testing"
	"time"
)

// TestReconnectProbeTimeout §59.784 刀1 锚：失联重连探测超时=30s。
// 242 实证机理：qB 恢复期响应 10-30s——10s 探测永不命中〔19h 不自愈〕。
// 源码形态锚〔常量值+两处消费点〕——删常量或回退 10s 必红。
func TestReconnectProbeTimeout(t *testing.T) {
	if reconnectProbeTimeout != 30*time.Second {
		t.Errorf("reconnectProbeTimeout=%v，期望 30s〔qB 恢复期慢响应容忍——242 案〕", reconnectProbeTimeout)
	}
	src, err := os.ReadFile("manager.go")
	if err != nil {
		t.Fatalf("read source: %v", err)
	}
	code := string(src)
	n := strings.Count(code, "context.WithTimeout(ctx, reconnectProbeTimeout)")
	if n != 3 {
		t.Errorf("reconnectProbeTimeout 消费点期望 3 处〔healthCheckConnected×2〔ping 失联+IP banned〕+tryReconnect〕，实际 %d", n)
	}
	if strings.Contains(code, "context.WithTimeout(ctx, 10*time.Second)\n\t\t\tif err := connector.Connect") {
		t.Error("healthCheckConnected 回退 10s 硬编码——恢复期探测失效回归")
	}
}
