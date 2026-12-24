package api

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/ranfish/pt-forward/internal/blocklist"
)

// mockManualSvc §59.797: 手动端点小接口桩（不打真网——Fetch/Push 可控）。
// Service 隐式满足 blocklistManualService 接口。
type mockManualSvc struct {
	fetchErr error
	pushErr  error
	pushes   int
}

func (m *mockManualSvc) Fetch(ctx context.Context) (bool, error) {
	return false, m.fetchErr
}
func (m *mockManualSvc) PushAllWithSummary(ctx context.Context, endpoint string) error {
	m.pushes++
	return m.pushErr
}
func (m *mockManualSvc) DownloadURL(ctx context.Context, fallback string) string {
	return fallback
}

// compile-time: Service 满足手动端点依赖面
var _ blocklistManualService = (*blocklist.Service)(nil)

// TestBlocklistManualUpdateEndpoint §59.797 V-2035-01 锚: 手动通道
// 强制补推语义——nil 503 / Fetch 失败 502 / push 失败 502 / 成功 200
// 且 PushAllWithSummary 无条件调用（不看 changed）。
func TestBlocklistManualUpdateEndpoint(t *testing.T) {
	// nil svc → 503
	w := httptest.NewRecorder()
	HandleBlocklistManualUpdate(w, httptest.NewRequest(http.MethodPost, "/api/v1/blocklist/update", nil), nil, "http://x:8765/api/v1/public/blocklist.gz")
	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("nil svc 应 503, got %d", w.Code)
	}

	// Fetch 失败 → 502 且不推送
	svc := &mockManualSvc{fetchErr: errors.New("net down")}
	w = httptest.NewRecorder()
	HandleBlocklistManualUpdate(w, httptest.NewRequest(http.MethodPost, "/api/v1/blocklist/update", nil), svc, "http://x:8765/api/v1/public/blocklist.gz")
	if w.Code != http.StatusBadGateway {
		t.Fatalf("fetch 失败应 502, got %d", w.Code)
	}
	if svc.pushes != 0 {
		t.Error("fetch 失败不应推送")
	}

	// push 失败 → 502（汇总回传——手动通道假成功根除）
	svc = &mockManualSvc{pushErr: errors.New("client 2: timeout")}
	w = httptest.NewRecorder()
	HandleBlocklistManualUpdate(w, httptest.NewRequest(http.MethodPost, "/api/v1/blocklist/update", nil), svc, "http://x:8765/api/v1/public/blocklist.gz")
	if w.Code != http.StatusBadGateway {
		t.Fatalf("push 失败应 502, got %d body=%s", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), "client 2") {
		t.Error("502 body 应含失败实例明细")
	}

	// 成功 → 200 且无条件推送（hash 未变也推——V-2035-01 强制补推）
	svc = &mockManualSvc{}
	w = httptest.NewRecorder()
	HandleBlocklistManualUpdate(w, httptest.NewRequest(http.MethodPost, "/api/v1/blocklist/update", nil), svc, "http://x:8765/api/v1/public/blocklist.gz")
	if w.Code != http.StatusOK {
		t.Fatalf("成功应 200, got %d", w.Code)
	}
	if svc.pushes != 1 {
		t.Fatalf("手动通道应强制推送 1 次, got %d", svc.pushes)
	}

	// GET → 405
	w = httptest.NewRecorder()
	HandleBlocklistManualUpdate(w, httptest.NewRequest(http.MethodGet, "/api/v1/blocklist/update", nil), svc, "http://x")
	if w.Code != http.StatusMethodNotAllowed {
		t.Fatalf("GET 应 405, got %d", w.Code)
	}
}
