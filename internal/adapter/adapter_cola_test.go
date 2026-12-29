package adapter

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/ranfish/pt-forward/internal/model"
)

// §59.838 附: 可乐 open API 获取链测试锚（2026-12-29 迁移）。
// 所有 open API 请求必须走 config.Domain（www 主机）+ X-API-Key，且禁止
// 混带 Cookie/Authorization/Origin；旧兼容面 BaseURL 故意指向不可达地址。

func newColaOpenAPITestAdapter(t *testing.T, handler http.HandlerFunc) (*ColaAdapter, *model.SiteConfig) {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	a := NewColaAdapter(NewHTTPDoer(), nil)
	cfg := &model.SiteConfig{
		Domain:              srv.URL,
		BaseURL:             "http://api.colapt.invalid",
		APIKey:              "rcapi_test",
		Cookie:              "reelcore_session=test",
		DownloadHourlyLimit: 1000,
	}
	return a, cfg
}

func assertColaOpenAPIRequest(t *testing.T, r *http.Request, method, path string) {
	t.Helper()
	if r.Method != method {
		t.Errorf("method=%s want %s", r.Method, method)
	}
	if r.URL.Path != path {
		t.Errorf("path=%s want %s", r.URL.Path, path)
	}
	if got := r.Header.Get("X-API-Key"); got != "rcapi_test" {
		t.Errorf("X-API-Key=%q want rcapi_test", got)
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
}

// promotion 分数→档位映射锚（open API getTorrent.promotion 与 Web 同构）
func TestColaDiscountPromotionMapping(t *testing.T) {
	cases := []struct {
		name string
		body string
		want model.DiscountLevel
	}{
		{"免费 num=0", `{"promotion":{"download":{"num":0,"den":1},"upload":{"num":1,"den":1}}}`, model.DiscountFree},
		{"2x 免费", `{"promotion":{"download":{"num":0,"den":1},"upload":{"num":2,"den":1}}}`, model.Discount2xFree},
		{"50% 比例", `{"promotion":{"download":{"num":1,"den":2},"upload":{"num":1,"den":1}}}`, model.DiscountPercent50},
		{"70% 比例", `{"promotion":{"download":{"num":7,"den":10},"upload":{"num":1,"den":1}}}`, model.DiscountPercent70},
		{"75% 比例", `{"promotion":{"download":{"num":3,"den":4},"upload":{"num":1,"den":1}}}`, model.DiscountPercent75},
		{"未知比例回 NONE", `{"promotion":{"download":{"num":4,"den":5},"upload":{"num":1,"den":1}}}`, model.DiscountNone},
		{"den=0 防御", `{"promotion":{"download":{"num":0,"den":0},"upload":{"num":1,"den":1}}}`, model.DiscountNone},
		{"num 缺失不误判免费", `{"promotion":{"download":{"den":1},"upload":{"den":1}}}`, model.DiscountNone},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			a, cfg := newColaOpenAPITestAdapter(t, func(w http.ResponseWriter, r *http.Request) {
				assertColaOpenAPIRequest(t, r, http.MethodGet, "/api/v1/torrents/13115")
				_, _ = w.Write([]byte(c.body))
			})
			dr, err := a.DetectDiscount(context.Background(), cfg, "13115")
			if err != nil {
				t.Fatalf("err=%v", err)
			}
			if dr.Level != c.want {
				t.Errorf("level=%s want=%s", dr.Level, c.want)
			}
		})
	}
}

func TestColaDiscountWebFallbackWithoutAPIKey(t *testing.T) {
	a, cfg := newColaOpenAPITestAdapter(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/torrents/13115" {
			t.Errorf("path=%s", r.URL.Path)
		}
		if r.Header.Get("Cookie") == "" {
			t.Error("Web 面回退请求缺 Cookie")
		}
		if r.Header.Get("X-API-Key") != "" {
			t.Error("Web 面回退禁止混带 X-API-Key")
		}
		_, _ = w.Write([]byte(`{"promotion":{"download":{"num":0,"den":1},"upload":{"num":1,"den":1}}}`))
	})
	cfg.APIKey = ""
	dr, err := a.DetectDiscount(context.Background(), cfg, "13115")
	if err != nil {
		t.Fatalf("err=%v", err)
	}
	if dr.Level != model.DiscountFree {
		t.Errorf("level=%s want FREE", dr.Level)
	}
}

// open API getTorrent 字段映射锚（含文件树/发布时间/描述）
func TestColaDetailOpenAPIFields(t *testing.T) {
	a, cfg := newColaOpenAPITestAdapter(t, func(w http.ResponseWriter, r *http.Request) {
		assertColaOpenAPIRequest(t, r, http.MethodGet, "/api/v1/torrents/13115")
		_, _ = w.Write([]byte(`{
			"id": 13115,
			"release_name":"Bluey.S02.2020.1080p.DSNP.WEB-DL.H.264-FROGWeb",
			"subtitle":"Bluey Season2",
			"description":"[b]简介[/b]",
			"size_bytes":"11632068466",
			"info_hash":"4A4A1F493D93372B62AE8BBFF7B493B677E6CEE3",
			"video_codec":"AVC / H.264",
			"audio":["E-AC-3 5.1"],
			"resolution":"1080p",
			"source":"WEB-DL",
			"release_group":"FROGWeb",
			"media_info":"General\nComplete name: x.mkv",
			"screenshots":["https://img.example/1.jpg","https://img.example/2.jpg"],
			"tags":["完结","国语"],
			"published_at":"2026-12-04T14:06:43.896879Z",
			"files":[{"ordinal":0,"path":"Bluey.S02E01.mkv","size_bytes":"123456789"}]
		}`))
	})
	d, err := a.GetTorrentDetail(context.Background(), cfg, "13115")
	if err != nil {
		t.Fatalf("err=%v", err)
	}
	if d.Title != "Bluey.S02.2020.1080p.DSNP.WEB-DL.H.264-FROGWeb" {
		t.Errorf("title=%q", d.Title)
	}
	if d.Description != "[b]简介[/b]" {
		t.Errorf("description=%q", d.Description)
	}
	if d.Size != 11632068466 {
		t.Errorf("size=%d（size_bytes 字符串数字解析）", d.Size)
	}
	if d.InfoHash != "4a4a1f493d93372b62ae8bbff7b493b677e6cee3" {
		t.Errorf("infoHash=%q（期望小写归一）", d.InfoHash)
	}
	if d.Codec != "AVC / H.264" || d.AudioCodec != "E-AC-3 5.1" || d.Resolution != "1080p" || d.Source != "WEB-DL" {
		t.Errorf("规格字段: codec=%q audio=%q res=%q source=%q", d.Codec, d.AudioCodec, d.Resolution, d.Source)
	}
	if d.ReleaseGroup != "FROGWeb" {
		t.Errorf("group=%q", d.ReleaseGroup)
	}
	if len(d.Screenshots) != 2 || len(d.Tags) != 2 {
		t.Errorf("screenshots=%d tags=%d", len(d.Screenshots), len(d.Tags))
	}
	if d.PublishedAt == nil || d.PublishedAt.UTC().Format(time.RFC3339Nano) != "2026-12-04T14:06:43.896879Z" {
		t.Errorf("publishedAt=%v", d.PublishedAt)
	}
	if len(d.FileTree) != 1 || d.FileTree[0].Path != "Bluey.S02E01.mkv" || d.FileTree[0].Size != 123456789 {
		t.Errorf("fileTree=%+v", d.FileTree)
	}
}

func TestColaDetailWebFallbackWithoutAPIKey(t *testing.T) {
	a, cfg := newColaOpenAPITestAdapter(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/torrents/13115" {
			t.Errorf("path=%s", r.URL.Path)
		}
		if r.Header.Get("Cookie") == "" {
			t.Error("Web 面回退请求缺 Cookie")
		}
		if r.Header.Get("X-API-Key") != "" {
			t.Error("Web 面回退禁止混带 X-API-Key")
		}
		_, _ = w.Write([]byte(`{"release_name":"Bluey","size_bytes":"10","info_hash":"ABCD"}`))
	})
	cfg.APIKey = ""
	d, err := a.GetTorrentDetail(context.Background(), cfg, "13115")
	if err != nil {
		t.Fatalf("err=%v", err)
	}
	if d.Title != "Bluey" || d.Size != 10 || d.InfoHash != "abcd" {
		t.Errorf("detail=%+v", d)
	}
}

// listMedia 搜索：view=torrents 全局按 torrent 分页，解析 items[].versions[]，
// version.promotion 优先，缺省回落 best_promotion。
func TestColaSearchOpenAPI(t *testing.T) {
	body := `{
		"items":[
			{
				"group_id":"torrent:13115",
				"best_promotion":{"download":{"num":0,"den":1},"upload":{"num":1,"den":1}},
				"versions":[{
					"id":13115,
					"release_name":"Bluey S01 2160p",
					"size_bytes":"11632068466",
					"seeders":3,
					"leechers":2,
					"published_at":"2026-12-04T14:06:43Z"
				}]
			},
			{
				"group_id":"torrent:13116",
				"best_promotion":null,
				"versions":[
					{
						"id":13116,
						"release_name":"Bluey S02 1080p",
						"size_bytes":"2000",
						"seeders":1,
						"leechers":0,
						"promotion":{"download":{"num":1,"den":2},"upload":{"num":1,"den":1}}
					},
					{
						"id":13117,
						"release_name":"Bluey S03 720p",
						"size_bytes":"1000",
						"seeders":0,
						"leechers":0
					}
				]
			}
		],
		"page":1,"page_size":25,"total":3,"total_pages":1
	}`
	calls := 0
	a, cfg := newColaOpenAPITestAdapter(t, func(w http.ResponseWriter, r *http.Request) {
		calls++
		assertColaOpenAPIRequest(t, r, http.MethodGet, "/api/v1/media")
		q := r.URL.Query()
		if q.Get("view") != "torrents" {
			t.Errorf("view=%q want torrents", q.Get("view"))
		}
		if q.Get("q") != "Bluey" {
			t.Errorf("q=%q", q.Get("q"))
		}
		if q.Get("page") != "1" || q.Get("page_size") != "25" {
			t.Errorf("page/page_size=%q/%q", q.Get("page"), q.Get("page_size"))
		}
		if calls == 1 {
			if q.Get("sort") != "latest" {
				t.Errorf("sort=%q want latest", q.Get("sort"))
			}
			if q.Get("category") != "movie" {
				t.Errorf("category=%q want movie（未知分类已省略）", q.Get("category"))
			}
		}
		_, _ = w.Write([]byte(body))
	})

	opts := &model.SearchOptions{Category: "电影,unknown", SortBy: "time", MaxResults: 50}
	res, err := a.SearchTorrents(context.Background(), cfg, "Bluey", opts)
	if err != nil {
		t.Fatalf("err=%v", err)
	}
	if len(res) != 3 {
		t.Fatalf("len=%d want 3", len(res))
	}
	if res[0].TorrentID != "13115" || res[0].Title != "Bluey S01 2160p" || res[0].Size != 11632068466 {
		t.Errorf("res[0]=%+v", res[0])
	}
	if res[0].Seeders != 3 || res[0].Leechers != 2 {
		t.Errorf("res[0] peers=%d/%d", res[0].Seeders, res[0].Leechers)
	}
	if res[0].Discount != model.DiscountFree {
		t.Errorf("res[0].Discount=%s want FREE（best_promotion 回落）", res[0].Discount)
	}
	if res[0].PublishAt.UTC().Format(time.RFC3339) != "2026-12-04T14:06:43Z" {
		t.Errorf("res[0].PublishAt=%v", res[0].PublishAt)
	}
	if res[1].Discount != model.DiscountPercent50 || res[2].Discount != model.DiscountNone {
		t.Errorf("res discounts=%s/%s", res[1].Discount, res[2].Discount)
	}
	for _, r := range res {
		if r.Adult {
			t.Errorf("Adult 标记不应存在: %+v", r)
		}
	}

	// FreeOnly 客户端过滤（open API 无 free 参数）
	optsFree := &model.SearchOptions{MaxResults: 50, FreeOnly: true}
	free, err := a.SearchTorrents(context.Background(), cfg, "Bluey", optsFree)
	if err != nil {
		t.Fatalf("free err=%v", err)
	}
	if len(free) != 1 || free[0].TorrentID != "13115" {
		t.Fatalf("free results=%v", free)
	}
}

func TestColaSearchOpenAPIPagination(t *testing.T) {
	calls := 0
	a, cfg := newColaOpenAPITestAdapter(t, func(w http.ResponseWriter, r *http.Request) {
		calls++
		page := r.URL.Query().Get("page")
		id := 1
		if page == "2" {
			id = 2
		}
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"items": []map[string]interface{}{{
				"best_promotion": map[string]interface{}{"download": map[string]interface{}{"num": 1, "den": 1}, "upload": map[string]interface{}{"num": 1, "den": 1}},
				"versions":       []map[string]interface{}{{"id": id, "release_name": "T", "size_bytes": "1"}},
			}},
			"page":        1,
			"page_size":   1,
			"total":       2,
			"total_pages": 2,
		})
	})
	res, err := a.SearchTorrents(context.Background(), cfg, "T", &model.SearchOptions{MaxResults: 2})
	if err != nil {
		t.Fatalf("err=%v", err)
	}
	if calls != 2 {
		t.Errorf("calls=%d want 2", calls)
	}
	if len(res) != 2 || res[0].TorrentID != "1" || res[1].TorrentID != "2" {
		t.Fatalf("res=%v", res)
	}
}

func TestColaFetchUserStatsOpenAPI(t *testing.T) {
	a, cfg := newColaOpenAPITestAdapter(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/me/stats":
			assertColaOpenAPIRequest(t, r, http.MethodGet, "/api/v1/me/stats")
			_, _ = w.Write([]byte(`{
				"user":{"id":907,"username":"ranfish","avatar_url":null},
				"billed_uploaded_bytes":"95972284773",
				"billed_downloaded_bytes":"0",
				"ratio":null,
				"points_balance":"32717.7493",
				"class_name":"迷你罐",
				"seeding":10,
				"seeding_bytes":"3359286459617"
			}`))
		case "/api/v1/me/seeding":
			assertColaOpenAPIRequest(t, r, http.MethodGet, "/api/v1/me/seeding")
			if r.URL.Query().Get("page_size") != "1" {
				t.Errorf("page_size=%q want 1", r.URL.Query().Get("page_size"))
			}
			_, _ = w.Write([]byte(`{"items":[{"id":916,"seeders":5,"size_bytes":"4938849081"}],"page":1,"page_size":1,"total":217,"total_pages":217}`))
		default:
			t.Errorf("unexpected path=%s", r.URL.Path)
		}
	})
	stats, err := a.FetchUserStats(context.Background(), cfg)
	if err != nil {
		t.Fatalf("err=%v", err)
	}
	if stats.Username != "ranfish" || stats.UserClass != "迷你罐" {
		t.Errorf("identity=%+v", stats)
	}
	if stats.UploadBytes != 95972284773 || stats.DownloadBytes != 0 {
		t.Errorf("traffic=%d/%d", stats.UploadBytes, stats.DownloadBytes)
	}
	if stats.SeedingCount != 217 {
		t.Errorf("SeedingCount=%d want 217（me/seeding total 覆盖投影）", stats.SeedingCount)
	}
	if stats.SeedingSize != 3359286459617 {
		t.Errorf("SeedingSize=%d", stats.SeedingSize)
	}
	if stats.BonusPoints != 32717.7493 {
		t.Errorf("BonusPoints=%v", stats.BonusPoints)
	}
	if stats.Ratio != 0 {
		t.Errorf("Ratio=%v want 0", stats.Ratio)
	}
}

func TestColaFetchUserStatsSeeding503Fallback(t *testing.T) {
	a, cfg := newColaOpenAPITestAdapter(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/me/stats":
			_, _ = w.Write([]byte(`{
				"user":{"username":"ranfish"},
				"billed_uploaded_bytes":"1500",
				"billed_downloaded_bytes":"1000",
				"ratio":"1.5000",
				"points_balance":"1.25",
				"class_name":"罐",
				"seeding":7,
				"seeding_bytes":"12345"
			}`))
		case "/api/v1/me/seeding":
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte(`{"error":{"code":"service_unavailable","message":"tracker peers unavailable"}}`))
		default:
			t.Errorf("unexpected path=%s", r.URL.Path)
		}
	})
	stats, err := a.FetchUserStats(context.Background(), cfg)
	if err != nil {
		t.Fatalf("err=%v", err)
	}
	if stats.SeedingCount != 7 || stats.SeedingSize != 12345 {
		t.Errorf("fallback seeding=%d/%d", stats.SeedingCount, stats.SeedingSize)
	}
	if stats.Ratio != 1.5 || stats.BonusPoints != 1.25 {
		t.Errorf("ratio=%v bonus=%v", stats.Ratio, stats.BonusPoints)
	}
	if stats.UploadBytes != 1500 || stats.DownloadBytes != 1000 {
		t.Errorf("traffic=%d/%d", stats.UploadBytes, stats.DownloadBytes)
	}
}

func TestColaDownloadOpenAPI(t *testing.T) {
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/torrents/42/download-links":
			assertColaOpenAPIRequest(t, r, http.MethodPost, "/api/v1/torrents/42/download-links")
			_, _ = w.Write([]byte(`{"download_url":"` + srv.URL + `/downloads/token/42?exp=1&sig=abc"}`))
		case r.Method == http.MethodGet && r.URL.Path == "/downloads/token/42":
			if r.Header.Get("X-API-Key") != "" {
				t.Error("签名下载 URL 禁止带 X-API-Key")
			}
			if r.Header.Get("Cookie") != "" {
				t.Error("签名下载 URL 禁止带 Cookie")
			}
			if r.Header.Get("Authorization") != "" {
				t.Error("签名下载 URL 禁止带 Authorization")
			}
			_, _ = w.Write([]byte("d8:announce12:http://x/4:infod4:name1:aee"))
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	a := NewColaAdapter(NewHTTPDoer(), nil)
	cfg := &model.SiteConfig{
		Domain:              srv.URL,
		BaseURL:             "http://api.colapt.invalid",
		APIKey:              "rcapi_test",
		Cookie:              "reelcore_session=test",
		DownloadHourlyLimit: 1000,
	}
	data, err := a.DownloadTorrent(context.Background(), cfg, "42")
	if err != nil {
		t.Fatalf("err=%v", err)
	}
	if !strings.HasPrefix(string(data), "d8:announce") {
		t.Fatalf("data=%q", data)
	}
}

func TestColaOpenAPIErrorEnvelope(t *testing.T) {
	cases := []struct {
		name       string
		status     int
		body       string
		retryAfter string
		wantCode   int
		wantText   string
	}{
		{
			name: "401 无效凭据", status: http.StatusUnauthorized,
			body:     `{"error":{"code":"invalid_credentials","message":"bad key"}}`,
			wantCode: ErrAdapterAuth, wantText: "invalid_credentials",
		},
		{
			name: "403 key scope 不足", status: http.StatusForbidden,
			body:     `{"error":{"code":"api_key_scope_denied","message":"this API key lacks the read scope"}}`,
			wantCode: ErrAdapterAuth, wantText: "api_key_scope_denied",
		},
		{
			name: "404 不存在", status: http.StatusNotFound,
			body:     `{"error":{"code":"not_found","message":"torrent not found"}}`,
			wantCode: ErrAdapterNotFound, wantText: "not_found",
		},
		{
			name: "429 限流", status: http.StatusTooManyRequests,
			body:       `{"error":{"code":"rate_limited","message":"too many requests"}}`,
			retryAfter: "42",
			wantCode:   ErrAdapterRateLimit, wantText: "Retry-After: 42",
		},
		{
			name: "400 invalid_request", status: http.StatusBadRequest,
			body:     `{"error":{"code":"invalid_request","message":"unknown query"}}`,
			wantCode: ErrAdapterHTTP, wantText: "unknown query",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			a, cfg := newColaOpenAPITestAdapter(t, func(w http.ResponseWriter, r *http.Request) {
				if c.retryAfter != "" {
					w.Header().Set("Retry-After", c.retryAfter)
				}
				w.WriteHeader(c.status)
				_, _ = w.Write([]byte(c.body))
			})
			_, err := a.GetTorrentDetail(context.Background(), cfg, "13115")
			if err == nil {
				t.Fatal("want error")
			}
			var appErr *model.AppError
			if !errors.As(err, &appErr) || appErr.Code != c.wantCode {
				t.Fatalf("want code=%d, got err=%v", c.wantCode, err)
			}
			if !strings.Contains(err.Error(), c.wantText) {
				t.Fatalf("error should contain %q: %v", c.wantText, err)
			}
		})
	}
}

// TestColaDownloadOpenAPILinks201 §59.841 附五: download-links 成功码 201
// Created（62940 实证——旧单码 200 判定把 201 当错误→推种三连失败）。
func TestColaDownloadOpenAPILinks201(t *testing.T) {
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/torrents/62940/download-links":
			assertColaOpenAPIRequest(t, r, http.MethodPost, "/api/v1/torrents/62940/download-links")
			w.WriteHeader(http.StatusCreated) // 201 Created——站方实证成功码
			_, _ = w.Write([]byte(`{"download_url":"` + srv.URL + `/downloads/token/62940?exp=1&sig=abc"}`))
		case r.Method == http.MethodGet && r.URL.Path == "/downloads/token/62940":
			_, _ = w.Write([]byte("d8:announce12:http://x/4:infod4:name1:aee"))
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
		}
	}))
	defer srv.Close()

	a := NewColaAdapter(NewHTTPDoer(), nil)
	cfg := &model.SiteConfig{Domain: srv.URL, BaseURL: "http://api.colapt.invalid", APIKey: "rcapi_test", DownloadHourlyLimit: 1000}
	data, err := a.DownloadTorrent(context.Background(), cfg, "62940")
	if err != nil {
		t.Fatalf("201 应判成功（62940 实证）: %v", err)
	}
	if !strings.HasPrefix(string(data), "d8:announce") {
		t.Fatalf("data=%q", data)
	}
}
