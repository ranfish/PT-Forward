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

// §59.841 锚：可乐 automation 三步发布。所有请求仅带 X-API-Key、
// 禁带 Cookie/Authorization/Origin；Domain=httptest、BaseURL=不可达 api
// 主机（防误走 resolveBaseURL——三步全在 www 主机）。

// newColaUploadTestAdapter 发布链测试适配器（沿用获取链锚模式）。
func newColaUploadTestAdapter(t *testing.T, handler http.HandlerFunc) (*ColaAdapter, *model.SiteConfig) {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	a := NewColaAdapter(NewHTTPDoer(), nil)
	cfg := &model.SiteConfig{
		Domain:  srv.URL,
		BaseURL: "http://api.colapt.invalid",
		APIKey:  "rcapi_test",
		Cookie:  "reelcore_session=test",
	}
	return a, cfg
}

// colaTestBridge 桥接 JSON 构造（executor 产物模拟）。
func colaTestBridge(t *testing.T, metadata map[string]interface{}, mediaID string, newMedia map[string]interface{}) string {
	t.Helper()
	b, err := json.Marshal(map[string]interface{}{
		"metadata": metadata,
		"media_id": mediaID,
		"new_media": func() interface{} {
			if newMedia == nil {
				return nil
			}
			return newMedia
		}(),
	})
	if err != nil {
		t.Fatalf("marshal bridge: %v", err)
	}
	return string(b)
}

func colaTestUploadRequest(bridge string) *model.PublishRequest {
	return &model.PublishRequest{
		TorrentData: []byte("d8:announce12:http://x/4:infod4:name1:aee"),
		Title:       "Movie.2023.2160p.BluRay.REMUX.HDR.HEVC-GROUP",
		Subtitle:    "中文名 2023",
		Description: "[quote]简介[/quote]",
		MediaInfo:   "General\nComplete name : x.mkv",
		Screenshots: []string{
			"https://img.example/1.jpg",
			"https://img.example/2.jpg",
			"https://img.example/3.jpg",
		},
		FormFields: map[string]string{"media_info": "General\nVideo\nFormat : HEVC"},
		Anonymous:  true,
		ExtraFields: map[string]string{
			"cola_publish": bridge,
		},
	}
}

// assertColaAutomationRequest 三步请求公共断言（头纪律+路径）。
func assertColaAutomationRequest(t *testing.T, r *http.Request, method, path string) {
	t.Helper()
	if r.Method != method {
		t.Errorf("method=%s want %s", r.Method, method)
	}
	if r.URL.Path != path {
		t.Errorf("path=%s want %s", r.URL.Path, path)
	}
	if got := r.Header.Get("X-API-Key"); got != "rcapi_test" {
		t.Errorf("X-API-Key=%q", got)
	}
	if got := r.Header.Get("Cookie"); got != "" {
		t.Errorf("Cookie 应为空，got %q", got)
	}
	if got := r.Header.Get("Authorization"); got != "" {
		t.Errorf("Authorization 应为空，got %q", got)
	}
	if got := r.Header.Get("Origin"); got != "" {
		t.Errorf("Origin 应为空，got %q", got)
	}
}

// TestColaUploadTorrentThreeSteps 三步全流程：上传二进制+201→metadata
// PUT（expected_revision+桥接字段+pubReq 直取字段+movie 显式
// release_scope:null）→submit（Idempotency-Key+media_id）→响应。
func TestColaUploadTorrentThreeSteps(t *testing.T) {
	bridge := colaTestBridge(t, map[string]interface{}{
		"source":        "Remux",
		"resolution":    "2160p",
		"video_codec":   "HEVC / H.265",
		"hdr":           "Dolby Vision",
		"release_scope": nil, // movie 显式 null（契约要求）
	}, "https://movie.douban.com/subject/1292052/", nil)

	var submitBodyBytes []byte
	a, cfg := newColaUploadTestAdapter(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/automation/torrents":
			assertColaAutomationRequest(t, r, http.MethodPost, "/api/v1/automation/torrents")
			if ct := r.Header.Get("Content-Type"); ct != "application/x-bittorrent" {
				t.Errorf("upload Content-Type=%q want application/x-bittorrent", ct)
			}
			body, _ := io.ReadAll(r.Body)
			if !strings.HasPrefix(string(body), "d8:announce") {
				t.Errorf("upload body 非 .torrent 二进制: %q", string(body[:20]))
			}
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"id":12345,"revision":1,"status":"pending","info_hash":"4a4a1f493d93372b62ae8bbff7b493b677e6cee3","submitted_at":null,"publication_stage":"draft"}`))
		case r.Method == http.MethodPut && r.URL.Path == "/api/v1/automation/torrents/12345/metadata":
			assertColaAutomationRequest(t, r, http.MethodPut, "/api/v1/automation/torrents/12345/metadata")
			if ct := r.Header.Get("Content-Type"); ct != "application/json" {
				t.Errorf("metadata Content-Type=%q", ct)
			}
			body, _ := io.ReadAll(r.Body)
			var md map[string]interface{}
			if err := json.Unmarshal(body, &md); err != nil {
				t.Fatalf("metadata body 非 JSON: %v", err)
			}
			// expected_revision=上传回传 revision
			if md["expected_revision"].(float64) != 1 {
				t.Errorf("expected_revision=%v want 1", md["expected_revision"])
			}
			// 桥接字段透传
			if md["source"] != "Remux" || md["resolution"] != "2160p" || md["hdr"] != "Dolby Vision" {
				t.Errorf("桥接字段: source=%v resolution=%v hdr=%v", md["source"], md["resolution"], md["hdr"])
			}
			// movie 显式 release_scope:null（契约要求——非省略）
			if v, ok := md["release_scope"]; !ok || v != nil {
				t.Errorf("release_scope 应显式 null（movie），got %v ok=%v", v, ok)
			}
			// pubReq 直取字段
			if md["release_name"] != "Movie.2023.2160p.BluRay.REMUX.HDR.HEVC-GROUP" {
				t.Errorf("release_name=%v", md["release_name"])
			}
			if md["subtitle"] != "中文名 2023" {
				t.Errorf("subtitle=%v", md["subtitle"])
			}
			if md["description"] != "[quote]简介[/quote]" {
				t.Errorf("description=%v", md["description"])
			}
			// media_info：FormFields["media_info"]（TechTextOf 三源）优先
			if md["media_info"] != "General\nVideo\nFormat : HEVC" {
				t.Errorf("media_info=%v", md["media_info"])
			}
			if md["anonymous"] != true {
				t.Errorf("anonymous=%v", md["anonymous"])
			}
			// §59.841 附三（首颗实证）: screenshots 恢复投递（submit 校验列表）
			shots, _ := md["screenshots"].([]interface{})
			if len(shots) != 3 {
				t.Errorf("screenshots=%v（3 张 URL 直投——submit 门槛）", md["screenshots"])
			}
			_, _ = w.Write([]byte(`{"id":12345,"revision":2,"status":"pending","publication_stage":"draft"}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/automation/torrents/12345/submit":
			assertColaAutomationRequest(t, r, http.MethodPost, "/api/v1/automation/torrents/12345/submit")
			if k := r.Header.Get("Idempotency-Key"); len(k) < 16 || len(k) > 128 {
				t.Errorf("Idempotency-Key 长度 %d（契约 16..128）", len(k))
			}
			body, _ := io.ReadAll(r.Body)
			submitBodyBytes = body
			_, _ = w.Write([]byte(`{"id":12345,"status":"pending","revision":3,"submitted_at":"2026-12-29T12:00:00Z","publication_stage":"submitted","site_revision":0,"site_write_state":"idle"}`))
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
		}
	})

	resp, err := a.UploadTorrent(context.Background(), cfg, colaTestUploadRequest(bridge))
	if err != nil {
		t.Fatalf("err=%v", err)
	}
	// submit body：expected_revision=PUT 响应重读值 2（非上传值 1）+ media_id
	var sub map[string]interface{}
	if err := json.Unmarshal(submitBodyBytes, &sub); err != nil {
		t.Fatalf("submit body: %v", err)
	}
	if sub["expected_revision"].(float64) != 2 {
		t.Errorf("submit expected_revision=%v want 2（PUT 重读）", sub["expected_revision"])
	}
	if sub["media_id"] != "https://movie.douban.com/subject/1292052/" {
		t.Errorf("submit media_id=%v", sub["media_id"])
	}
	if _, has := sub["new_media"]; has {
		t.Error("submit 不应带 new_media（media_id 分支二选一）")
	}
	// 响应
	if !resp.Success || resp.TorrentID != "12345" {
		t.Errorf("resp: %+v", resp)
	}
	if resp.DetailURL != cfg.Domain+"/torrents/12345" {
		t.Errorf("DetailURL=%q（{origin}/torrents/{id}）", resp.DetailURL)
	}
	if resp.IDSource != "api" {
		t.Errorf("IDSource=%q want api", resp.IDSource)
	}
	if resp.InfoHash != "4a4a1f493d93372b62ae8bbff7b493b677e6cee3" {
		t.Errorf("InfoHash=%q", resp.InfoHash)
	}
}

// TestColaUploadTorrentNewMediaBranch 无标识→new_media 分支（§59.841
// 逻辑死锁：无标识唯一合法形态 other）。
func TestColaUploadTorrentNewMediaBranch(t *testing.T) {
	bridge := colaTestBridge(t, nil, "", map[string]interface{}{"category": "other", "title": "某作品"})
	a, cfg := newColaUploadTestAdapter(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/automation/torrents":
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"id":7,"revision":1,"status":"pending","publication_stage":"draft"}`))
		case r.Method == http.MethodPut:
			_, _ = w.Write([]byte(`{"id":7,"revision":1}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/automation/torrents/7/submit":
			body, _ := io.ReadAll(r.Body)
			var sub map[string]interface{}
			_ = json.Unmarshal(body, &sub)
			if sub["media_id"] != nil {
				t.Errorf("media_id 应缺省，got %v", sub["media_id"])
			}
			nm, ok := sub["new_media"].(map[string]interface{})
			if !ok || nm["category"] != "other" || nm["title"] != "某作品" {
				t.Errorf("new_media=%v", sub["new_media"])
			}
			_, _ = w.Write([]byte(`{"id":7,"status":"approved","revision":2,"submitted_at":"2026-12-29T12:00:00Z","publication_stage":"published","site_revision":0,"site_write_state":"idle"}`))
		default:
			t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
		}
	})
	resp, err := a.UploadTorrent(context.Background(), cfg, colaTestUploadRequest(bridge))
	if err != nil {
		t.Fatalf("err=%v", err)
	}
	if !resp.Success || resp.TorrentID != "7" {
		t.Errorf("resp: %+v", resp)
	}
}

// TestColaUploadTorrentConflict409 上传 409 查重族（契约 duplicate+实测
// torrent_conflict）→ AppError 15002（executor 现有 duplicate 终态分支）。
func TestColaUploadTorrentConflict409(t *testing.T) {
	for _, code := range []string{"duplicate", "torrent_conflict"} {
		t.Run(code, func(t *testing.T) {
			a, cfg := newColaUploadTestAdapter(t, func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(http.StatusConflict)
				_, _ = w.Write([]byte(`{"error":{"code":"` + code + `","message":"torrent already exists"}}`))
			})
			_, err := a.UploadTorrent(context.Background(), cfg, colaTestUploadRequest(colaTestBridge(t, nil, "tt1234567", nil)))
			if err == nil {
				t.Fatal("want error")
			}
			var appErr *model.AppError
			if !errors.As(err, &appErr) || appErr.Code != 15002 {
				t.Fatalf("want code 15002（duplicate 终态映射）, got %v", err)
			}
			if !strings.Contains(err.Error(), code) {
				t.Errorf("错误文案应含站方 code %q: %v", code, err)
			}
		})
	}
}

// TestColaUploadTorrentSubmit503Recheck submit 503→读回 submitted（幂等键
// 已被受理）→按成功返回（wiki「请求结果未知时读该记录核对再继续」）。
func TestColaUploadTorrentSubmit503Recheck(t *testing.T) {
	a, cfg := newColaUploadTestAdapter(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/automation/torrents":
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"id":9,"revision":1,"status":"pending","publication_stage":"draft"}`))
		case r.Method == http.MethodPut:
			_, _ = w.Write([]byte(`{"id":9,"revision":1}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/automation/torrents/9/submit":
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte(`{"error":{"code":"outcome_unknown","message":"site write pending"}}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/automation/torrents/9":
			assertColaAutomationRequest(t, r, http.MethodGet, "/api/v1/automation/torrents/9")
			_, _ = w.Write([]byte(`{"id":9,"status":"pending","publication_stage":"submitted","submitted_at":"2026-12-29T12:00:00Z","revision":2}`))
		default:
			t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
		}
	})
	resp, err := a.UploadTorrent(context.Background(), cfg, colaTestUploadRequest(colaTestBridge(t, nil, "tt1234567", nil)))
	if err != nil {
		t.Fatalf("503 读回 submitted 应判成功: %v", err)
	}
	if !resp.Success || resp.TorrentID != "9" {
		t.Errorf("resp: %+v", resp)
	}
}

// TestColaUploadTorrentSubmit503Draft 读回仍 draft（提交未生效）→ 报原错
// （附草稿 id——驳回≠作废）。
func TestColaUploadTorrentSubmit503Draft(t *testing.T) {
	a, cfg := newColaUploadTestAdapter(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/automation/torrents":
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"id":11,"revision":1,"status":"pending","publication_stage":"draft"}`))
		case r.Method == http.MethodPut:
			_, _ = w.Write([]byte(`{"id":11,"revision":1}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/automation/torrents/11/submit":
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte(`{"error":{"code":"outcome_unknown","message":"site write pending"}}`))
		case r.Method == http.MethodGet:
			_, _ = w.Write([]byte(`{"id":11,"status":"pending","publication_stage":"draft","submitted_at":null,"revision":1}`))
		default:
			t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
		}
	})
	_, err := a.UploadTorrent(context.Background(), cfg, colaTestUploadRequest(colaTestBridge(t, nil, "tt1234567", nil)))
	if err == nil {
		t.Fatal("读回 draft 应报错")
	}
	if !strings.Contains(err.Error(), "id=11") {
		t.Errorf("错误应附草稿 id: %v", err)
	}
}

// TestColaUploadTorrentSubmit2xxBadJSON submit 200 但响应非 JSON——不改判
// 失败（提交已完成·站方契约铁律）。
func TestColaUploadTorrentSubmit2xxBadJSON(t *testing.T) {
	a, cfg := newColaUploadTestAdapter(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/automation/torrents":
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"id":13,"revision":1,"status":"pending","publication_stage":"draft"}`))
		case r.Method == http.MethodPut:
			_, _ = w.Write([]byte(`{"id":13,"revision":1}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/automation/torrents/13/submit":
			_, _ = w.Write([]byte("<html>ok</html>"))
		default:
			t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
		}
	})
	resp, err := a.UploadTorrent(context.Background(), cfg, colaTestUploadRequest(colaTestBridge(t, nil, "tt1234567", nil)))
	if err != nil {
		t.Fatalf("submit 2xx 解析失败不应改判: %v", err)
	}
	if !resp.Success || resp.TorrentID != "13" {
		t.Errorf("resp: %+v", resp)
	}
}

// TestColaUploadTorrentMissingInputs 前置校验：空种子/无 Key/无桥接。
func TestColaUploadTorrentMissingInputs(t *testing.T) {
	a, cfg := newColaUploadTestAdapter(t, func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("不应发出请求: %s %s", r.Method, r.URL.Path)
	})
	req := colaTestUploadRequest(colaTestBridge(t, nil, "tt1234567", nil))

	// 空种子
	reqEmpty := colaTestUploadRequest(colaTestBridge(t, nil, "tt1234567", nil))
	reqEmpty.TorrentData = nil
	if _, err := a.UploadTorrent(context.Background(), cfg, reqEmpty); err == nil {
		t.Error("空种子应报错")
	}
	// 无 API Key
	cfgNoKey := *cfg
	cfgNoKey.APIKey = ""
	if _, err := a.UploadTorrent(context.Background(), &cfgNoKey, req); err == nil ||
		!strings.Contains(err.Error(), "API Key") {
		t.Errorf("无 Key 应报错: %v", err)
	}
	// 无桥接
	reqNoBridge := colaTestUploadRequest("")
	if _, err := a.UploadTorrent(context.Background(), cfg, reqNoBridge); err == nil ||
		!strings.Contains(err.Error(), "cola_publish") {
		t.Errorf("无桥接应报错: %v", err)
	}
}

// TestColaUploadTorrentErrorEnvelope automation 错误信封分支：429 限流/
// 401 凭据/403 额度（httpError——非 authError）。
func TestColaUploadTorrentErrorEnvelope(t *testing.T) {
	cases := []struct {
		name     string
		status   int
		body     string
		wantCode int
		wantText string
	}{
		{"429 限流", http.StatusTooManyRequests,
			`{"error":{"code":"rate_limited","message":"too many"}}`, ErrAdapterRateLimit, "rate_limited"},
		{"401 无效凭据", http.StatusUnauthorized,
			`{"error":{"code":"invalid_credentials","message":"bad key"}}`, ErrAdapterAuth, "invalid_credentials"},
		{"403 发布额度（httpError 非凭据）", http.StatusForbidden,
			`{"error":{"code":"daily_publication_limit_reached","message":"limit"}}`, ErrAdapterHTTP, "daily_publication_limit_reached"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			a, cfg := newColaUploadTestAdapter(t, func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(c.status)
				_, _ = w.Write([]byte(c.body))
			})
			_, err := a.UploadTorrent(context.Background(), cfg, colaTestUploadRequest(colaTestBridge(t, nil, "tt1234567", nil)))
			if err == nil {
				t.Fatal("want error")
			}
			var appErr *model.AppError
			if !errors.As(err, &appErr) || appErr.Code != c.wantCode {
				t.Fatalf("want code=%d, got %v", c.wantCode, err)
			}
			if !strings.Contains(err.Error(), c.wantText) {
				t.Fatalf("应含 %q: %v", c.wantText, err)
			}
		})
	}
}

// TestColaTruncateBytes UTF-8 字节截断不切多字节字符（description 65535
// x-max-utf8-bytes 语义——非 rune 数）。
func TestColaTruncateBytes(t *testing.T) {
	s := strings.Repeat("中", 30000) // 90000 字节
	got := colaTruncateBytes(s, 65535)
	if len(got) > 65535 {
		t.Errorf("字节超限: %d", len(got))
	}
	if len(got)%3 != 0 { // 中=3 字节——截断点应落在字符边界
		t.Errorf("截断切断多字节字符: len=%d", len(got))
	}
	if colaTruncateRunes("中文名", 2) != "中文" {
		t.Errorf("rune 截断")
	}
}

// TestColaUploadTorrentDraftRevisionZero 201 响应缺 revision（契约 required
// 的防御位）——显式 parseError 而非带 0 走 PUT 撞 400。
func TestColaUploadTorrentDraftRevisionZero(t *testing.T) {
	a, cfg := newColaUploadTestAdapter(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/automation/torrents" {
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"id":21,"status":"pending","publication_stage":"draft"}`))
			return
		}
		t.Errorf("revision 缺失不应走到后续步骤: %s %s", r.Method, r.URL.Path)
	})
	_, err := a.UploadTorrent(context.Background(), cfg, colaTestUploadRequest(colaTestBridge(t, nil, "tt1234567", nil)))
	if err == nil || !strings.Contains(err.Error(), "id/revision") {
		t.Fatalf("want parseError（含 id/revision 提示）, got %v", err)
	}
}


// TestColaUploadTorrentSubmitFallback §59.841 附三: submit 回退链三跳——
// #1 引用被拒（作品库无）→ #2 new_media 被拒（douban taken·库被并发建）
// → #3 引用终跳成功。
func TestColaUploadTorrentSubmitFallback(t *testing.T) {
	bridge := colaTestBridge(t, nil, "https://movie.douban.com/subject/1299502/",
		map[string]interface{}{"category": "movie", "title": "霹雳火", "directors": []string{"陈嘉上"}})
	calls := 0
	a, cfg := newColaUploadTestAdapter(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/automation/torrents":
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"id":62940,"revision":1,"status":"pending","publication_stage":"draft"}`))
		case r.Method == http.MethodPut:
			_, _ = w.Write([]byte(`{"id":62940,"revision":1}`))
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/submit"):
			calls++
			body, _ := io.ReadAll(r.Body)
			var m map[string]interface{}
			_ = json.Unmarshal(body, &m)
			if calls == 1 {
				// #1 引用：拒（作品不存在——非截图/凭据族→回退）
				if m["media_id"] == nil {
					t.Errorf("#1 应带 media_id")
				}
				w.WriteHeader(http.StatusNotFound)
				_, _ = w.Write([]byte(`{"error":{"code":"not_found","message":"title not found","reason":"media.missing"}}`))
			} else if calls == 2 {
				// #2 new_media：拒（douban taken——终跳引用）
				if m["new_media"] == nil {
					t.Errorf("#2 应带 new_media")
				}
				w.WriteHeader(http.StatusConflict)
				_, _ = w.Write([]byte(`{"error":{"code":"duplicate","message":"Douban ID 1299502 is already used by title #25300","reason":"media.external_id_bound","fields":{"douban_id":[{"message":"already used","reason":"publication.douban_id_taken"}]}}}`))
			} else {
				// #3 引用终跳：过
				if m["media_id"] == nil {
					t.Errorf("#3 应回 media_id")
				}
				_, _ = w.Write([]byte(`{"id":62940,"status":"pending","revision":4,"submitted_at":"2026-12-29T15:00:00Z","publication_stage":"submitted","site_revision":0,"site_write_state":"idle"}`))
			}
		default:
			t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
		}
	})
	resp, err := a.UploadTorrent(context.Background(), cfg, colaTestUploadRequest(bridge))
	if err != nil {
		t.Fatalf("回退链应终跳成功: %v", err)
	}
	if calls != 3 {
		t.Errorf("submit 尝试次数=%d want 3", calls)
	}
	if !resp.Success || resp.TorrentID != "62940" {
		t.Errorf("resp: %+v", resp)
	}
}

// TestColaUploadTorrentSubmitNoFallbackScreenshot §59.841 附三: 截图族
// 错误不回退（重试同错无意义）——原样报错（文案含站方 fields 金子）。
func TestColaUploadTorrentSubmitNoFallbackScreenshot(t *testing.T) {
	bridge := colaTestBridge(t, nil, "https://movie.douban.com/subject/1299502/",
		map[string]interface{}{"category": "movie", "title": "X"})
	calls := 0
	a, cfg := newColaUploadTestAdapter(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/automation/torrents":
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"id":62941,"revision":1}`))
		case r.Method == http.MethodPut:
			_, _ = w.Write([]byte(`{"id":62941,"revision":1}`))
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/submit"):
			calls++
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":{"code":"invalid_request","message":"The screenshot list isn't valid","reason":"publication.screenshots_invalid","fields":{"screenshots":[{"message":"API uploads need at least 3 screenshots; there are 0.","reason":"publication.screenshots_minimum","params":{"min":3,"n":0}}]}}}`))
		default:
			t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
		}
	})
	_, err := a.UploadTorrent(context.Background(), cfg, colaTestUploadRequest(bridge))
	if err == nil {
		t.Fatal("截图族应报错不回退")
	}
	if calls != 1 {
		t.Errorf("submit 尝试次数=%d want 1（截图族不回退）", calls)
	}
	// 错误信封金子完整透出（fields 精确根因——§59.841 附三 62932 重放形态）
	for _, kw := range []string{"screenshots", "at least 3", "screenshots_minimum"} {
		if !strings.Contains(err.Error(), kw) {
			t.Errorf("错误应含 %q（fields 透出）: %v", kw, err)
		}
	}
}

// TestColaSubmitFallback503NoRetry §59.841 附四自查 finding: #1 503
// （outcome_unknown——站方可能已受理）不进回退链 #2（重复提交风险）——
// 上抛主函数读回核对路径。
func TestColaSubmitFallback503NoRetry(t *testing.T) {
	bridge := colaTestBridge(t, nil, "https://movie.douban.com/subject/1299502/",
		map[string]interface{}{"category": "movie", "title": "X"})
	calls, newMediaSent := 0, false
	a, cfg := newColaUploadTestAdapter(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/automation/torrents":
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"id":62950,"revision":1}`))
		case r.Method == http.MethodPut:
			_, _ = w.Write([]byte(`{"id":62950,"revision":1}`))
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/submit"):
			calls++
			body, _ := io.ReadAll(r.Body)
			if strings.Contains(string(body), `"new_media"`) {
				newMediaSent = true
			}
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte(`{"error":{"code":"outcome_unknown","message":"site write pending","reason":"service_unavailable"}}`))
		default:
			// recheck GET（读回核对）与 doer 传输层 503 重试均合法
		}
	})
	_, err := a.UploadTorrent(context.Background(), cfg, colaTestUploadRequest(bridge))
	if err == nil {
		t.Fatal("503 读回失败应报错")
	}
	// 503 不进回退链 #2（新幂等键 new_media=重复提交风险）——判据：
	// 全部 submit 尝试（含 doer 传输层 503 重试·同 body）均无 new_media
	if newMediaSent {
		t.Error("503 触发了 new_media 回退（重复提交风险——应上抛读回核对）")
	}
	if calls < 1 {
		t.Errorf("submit 尝试次数=%d", calls)
	}
}

// TestColaLookupSiteCategoryGetMediaFail §59.841 附十一修订锚:
// ensure 200 但 getMedia 失败 → 仍返回 media_id（category 空）——
// 不丢失 Found 信息（哆啦A梦 63080 实证 bug：旧版绑在一起返回空串
// →误判 Found=false→走 new_media→douban_id_taken→duplicate）。
func TestColaLookupSiteCategoryGetMediaFail(t *testing.T) {
	a, cfg := newColaUploadTestAdapter(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/automation/media/ensure":
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"created":false,"media_id":"rc72256"}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/automation/media/rc72256":
			// getMedia 失败（500）
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte(`{"error":{"code":"internal_error","message":"db timeout"}}`))
		default:
			t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
		}
	})
	mediaID, category, err := a.LookupSiteCategory(context.Background(), cfg, "30249161")
	if err != nil {
		t.Fatalf("err=%v", err)
	}
	if mediaID != "rc72256" {
		t.Errorf("mediaID=%q（ensure 200 信息不丢失）", mediaID)
	}
	if category != "" {
		t.Errorf("category=%q（getMedia 失败→空·本地兜底）", category)
	}
}
