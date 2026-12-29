package adapter

// §59.836 好学 pieces-hash 辅种锚（docs/32/hxpt.md §六）：
// POST /api/v1/crossseed/lookup · Token 鉴权 · pieces_sha1 批量 ≤500 ·
// results 仅命中项（query 回标）· 403 缺 crossseed scope · 429 rate limit。

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/ranfish/pt-forward/internal/model"
	"go.uber.org/zap"
)

type hxptPiecesHashReqBody struct {
	PiecesSHA1 []string `json:"pieces_sha1"`
}

func hxptTestConfig(baseURL, token string) *model.SiteConfig {
	return &model.SiteConfig{
		Domain:  "www.hxpt.org",
		BaseURL: baseURL,
		APIKey:  token,
	}
}

func newHxpt(t *testing.T) *HxptAdapter {
	t.Helper()
	return NewHxptAdapter(NewHTTPDoer(), zap.NewNop())
}

func TestHxptPiecesHash_Supports(t *testing.T) {
	if !newHxpt(t).SupportsSearchByPiecesHash() {
		t.Fatal("HxptAdapter.SupportsSearchByPiecesHash 应 true（§59.836）")
	}
}

// 批量命中：POST /api/v1/crossseed/lookup，Token 鉴权 + 浏览器 UA；results 仅
// 命中项按 query 回标，miss 不入 map；query 小写时回填调用方原始入参键。
func TestHxptPiecesHash_BatchHit(t *testing.T) {
	var mu sync.Mutex
	var gotBody hxptPiecesHashReqBody
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Errorf("method=%s want POST", r.Method)
		}
		if r.URL.Path != "/api/v1/crossseed/lookup" {
			t.Errorf("path=%s want /api/v1/crossseed/lookup", r.URL.Path)
		}
		if r.Header.Get("Authorization") != "Token fxo_test_token" {
			t.Errorf("Authorization 头错: %q", r.Header.Get("Authorization"))
		}
		if ct := r.Header.Get("Content-Type"); ct != "application/json" {
			t.Errorf("Content-Type=%q want application/json", ct)
		}
		if !strings.Contains(r.Header.Get("User-Agent"), "Mozilla") {
			t.Errorf("浏览器 UA 缺失")
		}
		var body hxptPiecesHashReqBody
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("解析请求体失败: %v", err)
		}
		mu.Lock()
		gotBody = body
		mu.Unlock()
		_, _ = w.Write([]byte(`{"code":0,"message":"ok","data":{"results":[
			{"download_url":"/api/v1/crossseed/dl/23970","match":"pieces_sha1","name":"Hit One","query":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","size":1,"torrent_id":23970},
			{"download_url":"/api/v1/crossseed/dl/23972","match":"pieces_sha1","name":"Hit Two","query":"cccccccccccccccccccccccccccccccccccccccc","size":2,"torrent_id":23972}
		]}}`))
	}))
	defer srv.Close()

	a := newHxpt(t)
	cfg := hxptTestConfig(srv.URL, "fxo_test_token")
	// 大写入参 + 站方小写 query 回标：应回填原始入参键（防引擎 map 查不到）。
	out, err := a.SearchByPiecesHash(context.Background(), cfg, []string{
		"AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA",
		"bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb",
		"cccccccccccccccccccccccccccccccccccccccc",
	})
	if err != nil {
		t.Fatalf("BatchHit: %v", err)
	}
	mu.Lock()
	sent := append([]string(nil), gotBody.PiecesSHA1...)
	mu.Unlock()
	if len(sent) != 3 {
		t.Fatalf("应一次批量请求 3 个指纹（got=%d）", len(sent))
	}
	if len(out) != 2 {
		t.Fatalf("应命中 2 个（miss 不入 map）: %v", out)
	}
	if out["AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"] != 23970 {
		t.Fatalf("大写入参命中键错: %v", out)
	}
	if out["cccccccccccccccccccccccccccccccccccccccc"] != 23972 {
		t.Fatalf("命中 tid 错: %v", out)
	}
	if _, ok := out["bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"]; ok {
		t.Fatalf("miss 不应出现: %v", out)
	}
}

// 切块：站方上限两类合计 ≤500，调用方传 600 时按 500 切块（600→500/100），
// 各块命中合并返回。
func TestHxptPiecesHash_Chunk500(t *testing.T) {
	var mu sync.Mutex
	var sizes []int
	reqSeq := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body hxptPiecesHashReqBody
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("解析请求体失败: %v", err)
		}
		mu.Lock()
		reqSeq++
		id := reqSeq
		sizes = append(sizes, len(body.PiecesSHA1))
		mu.Unlock()
		if len(body.PiecesSHA1) == 0 {
			t.Errorf("空批量不应发出")
			_, _ = w.Write([]byte(`{"code":0,"data":{"results":[]}}`))
			return
		}
		if len(body.PiecesSHA1) > hxptPiecesHashMaxBatch {
			t.Errorf("单请求超过站方上限: %d", len(body.PiecesSHA1))
		}
		_, _ = fmt.Fprintf(w, `{"code":0,"message":"ok","data":{"results":[{"match":"pieces_sha1","query":%q,"torrent_id":%d}]}}`, body.PiecesSHA1[0], 30000+id)
	}))
	defer srv.Close()

	hashes := make([]string, 0, 600)
	for i := 0; i < 600; i++ {
		hashes = append(hashes, fmt.Sprintf("%040x", i+1))
	}
	a := newHxpt(t)
	out, err := a.SearchByPiecesHash(context.Background(), hxptTestConfig(srv.URL, "tok"), hashes)
	if err != nil {
		t.Fatalf("Chunk500: %v", err)
	}
	mu.Lock()
	gotSizes := append([]int(nil), sizes...)
	mu.Unlock()
	if len(gotSizes) != 2 || gotSizes[0] != 500 || gotSizes[1] != 100 {
		t.Fatalf("切块尺寸错: %v（want [500 100]）", gotSizes)
	}
	if len(out) != 2 || out[hashes[0]] != 30001 || out[hashes[500]] != 30002 {
		t.Fatalf("跨块命中合并错: %v", out)
	}
}

func TestHxptPiecesHash_Empty(t *testing.T) {
	a := newHxpt(t)
	out, err := a.SearchByPiecesHash(context.Background(), &model.SiteConfig{}, nil)
	if err != nil || len(out) != 0 {
		t.Fatalf("空输入应返回空 map 无错（out=%v err=%v）", out, err)
	}
	_, err = a.SearchByPiecesHash(context.Background(), hxptTestConfig("http://127.0.0.1:1", ""), []string{"ph"})
	if err == nil || !strings.Contains(err.Error(), "API Token") {
		t.Fatalf("缺 Token 应 configError（got=%v）", err)
	}
}

// 403 / code 2003：Token 缺 crossseed scope，错误文案要显式提示。
func TestHxptPiecesHash_ForbiddenScope(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"code":2003,"message":"token lacks required scope: crossseed"}`))
	}))
	defer srv.Close()

	a := newHxpt(t)
	_, err := a.SearchByPiecesHash(context.Background(), hxptTestConfig(srv.URL, "tok"), []string{"ph"})
	if err == nil || !strings.Contains(err.Error(), "crossseed scope") || !strings.Contains(err.Error(), "403") {
		t.Fatalf("403 应提示缺 crossseed scope（got=%v）", err)
	}
	if !strings.Contains(err.Error(), "lacks required scope") {
		t.Fatalf("403 应保留站方 message（got=%v）", err)
	}
}

// 403 / code 2003（HTTP 200 信封形态）：Token 缺 crossseed scope 同样要显式
// 提示并保留站方 message（§59.837 补锚）。
func TestHxptPiecesHash_EnvelopeForbiddenScope(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"code":2003,"message":"token lacks required scope: crossseed"}`))
	}))
	defer srv.Close()

	a := newHxpt(t)
	_, err := a.SearchByPiecesHash(context.Background(), hxptTestConfig(srv.URL, "tok"), []string{"ph"})
	if err == nil || !strings.Contains(err.Error(), "crossseed scope") {
		t.Fatalf("信封 2003 应提示缺 crossseed scope（got=%v）", err)
	}
	if !strings.Contains(err.Error(), "lacks required scope") {
		t.Fatalf("信封 2003 应保留站方 message（got=%v）", err)
	}
}

// 429 + Retry-After：错误文案含 "rate limit"（引擎 preload 据此中止该站剩余
// 批次）、Retry-After 与站方 message，并归 ErrAdapterRateLimit。
func TestHxptPiecesHash_RateLimit429(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Retry-After", "60")
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = w.Write([]byte(`{"code":1015,"message":"too many requests"}`))
	}))
	defer srv.Close()

	a := newHxpt(t)
	_, err := a.SearchByPiecesHash(context.Background(), hxptTestConfig(srv.URL, "tok"), []string{"ph"})
	if err == nil {
		t.Fatal("429 应返回错误")
	}
	if !strings.Contains(err.Error(), "rate limit") || !strings.Contains(err.Error(), "Retry-After: 60") {
		t.Fatalf("429 文案应含 rate limit 与 Retry-After: %v", err)
	}
	if !strings.Contains(err.Error(), "too many requests") {
		t.Fatalf("429 应保留站方 message（got=%v）", err)
	}
	var appErr *model.AppError
	if !errors.As(err, &appErr) || appErr.Code != ErrAdapterRateLimit {
		t.Fatalf("429 应归 ErrAdapterRateLimit（got=%v）", err)
	}
}

// HTTP 200 但信封 code=1015：同样按限流处理。
func TestHxptPiecesHash_EnvelopeRateLimit(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"code":1015,"message":"daily quota exceeded"}`))
	}))
	defer srv.Close()

	a := newHxpt(t)
	_, err := a.SearchByPiecesHash(context.Background(), hxptTestConfig(srv.URL, "tok"), []string{"ph"})
	if err == nil || !strings.Contains(err.Error(), "rate limit") || !strings.Contains(err.Error(), "daily quota exceeded") {
		t.Fatalf("信封 1015 应提示 rate limit + 站方消息（got=%v）", err)
	}
}

// 信封 code!=0 非限流/非 scope（如 1002 指纹校验）：保留站方 message。
func TestHxptPiecesHash_EnvelopeError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"code":1002,"message":"fingerprint must be hex40"}`))
	}))
	defer srv.Close()

	a := newHxpt(t)
	_, err := a.SearchByPiecesHash(context.Background(), hxptTestConfig(srv.URL, "tok"), []string{"bad"})
	if err == nil || !strings.Contains(err.Error(), "fingerprint must be hex40") {
		t.Fatalf("信封错误应透传站方 message（got=%v）", err)
	}
}
