package adapter

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/ranfish/pt-forward/internal/model"
)

func colaCrossSeedConfig(srvURL string) *model.SiteConfig {
	return &model.SiteConfig{
		// §59.838: Domain=www 主机（本测试=httptest 服务）；BaseURL 故意
		// 指向不可达的 api 兼容面——防误走 resolveBaseURL 的回归锚。
		Domain:  srvURL,
		BaseURL: "http://api.colapt.invalid",
		APIKey:  "rcapi_test",
	}
}

func TestColaBatchCrossSeedHashes_Basic(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Errorf("method=%s want POST", r.Method)
		}
		if r.URL.Path != "/api/v1/torrents/hashes" {
			t.Errorf("path=%s want /api/v1/torrents/hashes", r.URL.Path)
		}
		if got := r.Header.Get("X-API-Key"); got != "rcapi_test" {
			t.Errorf("X-API-Key=%q", got)
		}
		if got := r.Header.Get("Cookie"); got != "" {
			t.Errorf("Cookie should be empty, got %q", got)
		}
		if got := r.Header.Get("Authorization"); got != "" {
			t.Errorf("Authorization should be empty, got %q", got)
		}
		if got := r.Header.Get("Origin"); got != "" {
			t.Errorf("Origin should be empty, got %q", got)
		}
		if got := r.Header.Get("Content-Type"); got != "application/json" {
			t.Errorf("Content-Type=%q", got)
		}
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Fatalf("read body: %v", err)
		}
		var req struct {
			InfoHashes []string `json:"info_hashes"`
		}
		if err := json.Unmarshal(body, &req); err != nil {
			t.Fatalf("unmarshal body: %v", err)
		}
		if len(req.InfoHashes) != 2 {
			t.Fatalf("info_hashes len=%d want 2", len(req.InfoHashes))
		}
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"checked": 2,
			"matched": []map[string]interface{}{
				{
					"client_hash":      strings.ToUpper(req.InfoHashes[0]),
					"id":               12325,
					"info_hash":        "29A75C4ABA1F49569C41EFAD22FCA0CB3A6A6F39",
					"source_info_hash": req.InfoHashes[0],
					"size_bytes":       "10315999264",
					"via":              "source_info_hash",
				},
				{
					"client_hash": strings.ToUpper(req.InfoHashes[1]),
					"id":          99999,
					"info_hash":   "BBBB",
					"via":         "info_hash",
				},
			},
			"unmatched": 0,
		})
	}))
	defer srv.Close()

	a := NewColaAdapter(NewHTTPDoer(), nil)
	hashes := []string{"1a8b7af3a76d0cf836a9dae3cbe9233759988803", "ffffffffffffffffffffffffffffffffffffffff"}
	out, err := a.BatchCrossSeedHashes(context.Background(), colaCrossSeedConfig(srv.URL), hashes)
	if err != nil {
		t.Fatalf("err=%v", err)
	}
	if len(out) != 1 {
		t.Fatalf("out len=%d want 1（via=info_hash 行应被过滤）", len(out))
	}
	got := out[0]
	if got.QueryHash != "1a8b7af3a76d0cf836a9dae3cbe9233759988803" {
		t.Errorf("QueryHash=%q（client_hash 小写归一）", got.QueryHash)
	}
	if got.TargetInfoHash != "29a75c4aba1f49569c41efad22fca0cb3a6a6f39" {
		t.Errorf("TargetInfoHash=%q（info_hash 小写归一）", got.TargetInfoHash)
	}
	if got.TorrentID != "12325" {
		t.Errorf("TorrentID=%q", got.TorrentID)
	}
	if got.Size != 10315999264 {
		t.Errorf("Size=%d（size_bytes 字符串解析）", got.Size)
	}
}

func TestColaBatchCrossSeedHashes_Chunk500(t *testing.T) {
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		body, _ := io.ReadAll(r.Body)
		var req struct {
			InfoHashes []string `json:"info_hashes"`
		}
		if err := json.Unmarshal(body, &req); err != nil {
			t.Errorf("unmarshal body: %v", err)
		}
		if len(req.InfoHashes) > 500 {
			t.Errorf("batch len=%d want ≤500", len(req.InfoHashes))
		}
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"matched": []map[string]interface{}{
				{
					"client_hash": req.InfoHashes[0],
					"id":          10000 + calls,
					"info_hash":   strings.Repeat("b", 40),
					"size_bytes":  "1",
					"via":         "source_info_hash",
				},
			},
		})
	}))
	defer srv.Close()

	a := NewColaAdapter(NewHTTPDoer(), nil)
	hashes := make([]string, 1001)
	for i := range hashes {
		hashes[i] = strings.Repeat("a", 39) + string(rune('0'+i%10))
	}
	out, err := a.BatchCrossSeedHashes(context.Background(), colaCrossSeedConfig(srv.URL), hashes)
	if err != nil {
		t.Fatalf("err=%v", err)
	}
	if calls != 3 {
		t.Fatalf("calls=%d want 3（500/500/1）", calls)
	}
	if len(out) != 3 {
		t.Fatalf("out len=%d want 3（每批 1 命中）", len(out))
	}
}

func TestColaBatchCrossSeedHashes_RateLimit429(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Retry-After", "60")
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = w.Write([]byte(`{"error":{"code":"rate_limited","message":"too many requests"}}`))
	}))
	defer srv.Close()

	a := NewColaAdapter(NewHTTPDoer(), nil)
	_, err := a.BatchCrossSeedHashes(context.Background(), colaCrossSeedConfig(srv.URL), []string{"a"})
	if err == nil {
		t.Fatal("want error")
	}
	var appErr *model.AppError
	if !errors.As(err, &appErr) || appErr.Code != ErrAdapterRateLimit {
		t.Fatalf("want ErrAdapterRateLimit, got=%v", err)
	}
	if !strings.Contains(err.Error(), "Retry-After: 60") || !strings.Contains(err.Error(), "too many requests") {
		t.Fatalf("429 文案应含 Retry-After 与站方 message: %v", err)
	}
}

func TestColaBatchCrossSeedHashes_ScopeDenied403(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"error":{"code":"api_key_scope_denied","message":"this API key lacks the read scope"}}`))
	}))
	defer srv.Close()

	a := NewColaAdapter(NewHTTPDoer(), nil)
	_, err := a.BatchCrossSeedHashes(context.Background(), colaCrossSeedConfig(srv.URL), []string{"a"})
	if err == nil {
		t.Fatal("want error")
	}
	if !strings.Contains(err.Error(), "api_key_scope_denied") || !strings.Contains(err.Error(), "read scope") {
		t.Fatalf("403 信封应透传 code/message: %v", err)
	}
	var appErr *model.AppError
	if !errors.As(err, &appErr) || appErr.Code != ErrAdapterAuth {
		t.Fatalf("want ErrAdapterAuth, got=%v", err)
	}
}

func TestColaBatchCrossSeedHashes_EmptyAndNoKey(t *testing.T) {
	a := NewColaAdapter(NewHTTPDoer(), nil)
	out, err := a.BatchCrossSeedHashes(context.Background(), colaCrossSeedConfig("http://x"), nil)
	if err != nil || len(out) != 0 {
		t.Fatalf("空输入应 (nil,nil), got out=%v err=%v", out, err)
	}
	cfg := colaCrossSeedConfig("http://x")
	cfg.APIKey = ""
	_, err = a.BatchCrossSeedHashes(context.Background(), cfg, []string{"a"})
	if err == nil || !strings.Contains(err.Error(), "API Key") {
		t.Fatalf("缺 API Key 应报 config error: %v", err)
	}
}
