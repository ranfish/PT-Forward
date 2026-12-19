package adapter

import (
	"bytes"
	"fmt"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"testing"

	"github.com/ranfish/pt-forward/internal/model"
	"go.uber.org/zap"
)

func TestGazelle_Framework(t *testing.T) {
	a := NewGazelleAdapter(NewHTTPDoer(), zap.NewNop())
	if a.Framework() != "gazelle" {
		t.Errorf("expected gazelle, got %s", a.Framework())
	}
}

func TestGazelle_DownloadTorrent_OK(t *testing.T) {
	payload := []byte("d4:infod...e")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("id") != "42" {
			t.Error("missing id")
		}
		if r.URL.Query().Get("passkey") != "pk1" {
			t.Error("missing passkey")
		}
		_, _ = w.Write(payload)
	}))
	defer srv.Close()

	doer := &HTTPDoer{Client: srv.Client()}
	a := NewGazelleAdapter(doer, zap.NewNop())
	config := &model.SiteConfig{Domain: srv.URL, Passkey: "pk1"}

	data, err := a.DownloadTorrent(context.Background(), config, "42")
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != string(payload) {
		t.Error("data mismatch")
	}
}

func TestGazelle_DownloadTorrent_NotFound(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	}))
	defer srv.Close()

	doer := &HTTPDoer{Client: srv.Client()}
	a := NewGazelleAdapter(doer, zap.NewNop())
	config := &model.SiteConfig{Domain: srv.URL, Passkey: "pk1"}

	_, err := a.DownloadTorrent(context.Background(), config, "42")
	if err == nil {
		t.Fatal("expected error for 404")
	}
	var appErr *model.AppError
	if !errors.As(err, &appErr) || appErr.Code != ErrAdapterNotFound {
		t.Errorf("expected ErrAdapterNotFound, got %v", err)
	}
}

func TestGazelle_DownloadTorrent_AuthKey(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("authkey") != "ak1" {
			t.Error("missing authkey")
		}
		_, _ = w.Write([]byte("ok"))
	}))
	defer srv.Close()

	doer := &HTTPDoer{Client: srv.Client()}
	a := NewGazelleAdapter(doer, zap.NewNop())
	config := &model.SiteConfig{Domain: srv.URL, AuthKey: "ak1"}

	_, err := a.DownloadTorrent(context.Background(), config, "1")
	if err != nil {
		t.Fatal(err)
	}
}

func TestGazelle_DownloadTorrent_Error(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusForbidden)
	}))
	defer srv.Close()

	doer := &HTTPDoer{Client: srv.Client()}
	a := NewGazelleAdapter(doer, zap.NewNop())
	config := &model.SiteConfig{Domain: srv.URL}

	_, err := a.DownloadTorrent(context.Background(), config, "1")
	if err == nil {
		t.Error("expected error")
	}
}

func TestGazelle_GetTorrentDetail_API(t *testing.T) {
	// §59.462: sections/ajax 实测结构（status+平铺 categoryName+版本四槽）
	apiResp := map[string]interface{}{
		"status": "success",
		"response": map[string]interface{}{
			"torrent": map[string]interface{}{
				"size":       1073741824,
				"infoHash":   "AABBCCDDEEFF00112233445566778899aabbccdd",
				"seeders":    10,
				"leechers":   5,
				"codec":      "x264",
				"resolution": "1080p",
				"container":  "MKV",
				"processing": "Encode",
				"source":     "Blu-ray",
				"fileName":   "movie.mkv",
			},
			"group": map[string]interface{}{
				"name":         "Movie 2024",
				"subName":      "测试影片",
				"year":         2024,
				"categoryName": "Movies",
			},
		},
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if err := json.NewEncoder(w).Encode(apiResp); err != nil {
			t.Errorf("encode: %v", err)
		}
	}))
	defer srv.Close()

	doer := &HTTPDoer{Client: srv.Client()}
	a := NewGazelleAdapter(doer, zap.NewNop())
	config := &model.SiteConfig{Domain: srv.URL, APIKey: "test-key"}

	detail, err := a.GetTorrentDetail(context.Background(), config, "1")
	if err != nil {
		t.Fatal(err)
	}
	if detail.Title != "Movie 2024" {
		t.Errorf("title: %s", detail.Title)
	}
	if detail.Size != 1073741824 {
		t.Errorf("size: %d", detail.Size)
	}
	// §59.462: 实测结构无独立 Category 槽（纯电影站 Movies 恒定）——断言版本槽
	if detail.Codec != "x264" || detail.Resolution != "1080p" || detail.ReleaseGroup != "Encode" {
		t.Errorf("版本槽: codec=%q res=%q processing=%q", detail.Codec, detail.Resolution, detail.ReleaseGroup)
	}
}

// §59.466 附: cookie-only 也走 detailViaAPI（ajax.php 认 cookie——海豚
// 无 api.php 端点实证；旧 detailViaWeb HTML 弱解析已删——死代码清理）。
func TestGazelle_GetTorrentDetail_CookieAPI(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.Contains(r.URL.Path, "ajax.php") {
			t.Errorf("应走 ajax.php API 路: %s", r.URL.Path)
		}
		_, _ = w.Write([]byte(`{"status":"success","response":{
			"group":{"name":"Cookie Movie","year":2023,"categoryName":"Movies"},
			"torrent":{"infoHash":"ABCDEF","size":100}
		}}`))
	}))
	defer srv.Close()

	doer := &HTTPDoer{Client: srv.Client()}
	a := NewGazelleAdapter(doer, zap.NewNop())
	config := &model.SiteConfig{Domain: srv.URL, Cookie: "sid=test"}

	detail, err := a.GetTorrentDetail(context.Background(), config, "1")
	if err != nil {
		t.Fatal(err)
	}
	if detail.Title != "Cookie Movie" {
		t.Errorf("title: %s", detail.Title)
	}
}

func TestGazelle_DetectDiscount(t *testing.T) {
	a := NewGazelleAdapter(NewHTTPDoer(), zap.NewNop())
	_, err := a.DetectDiscount(context.Background(), &model.SiteConfig{}, "1")
	if err == nil {
		t.Fatal("expected error when no BaseURL configured")
	}
}

func TestGazelle_DetectHR(t *testing.T) {
	a := NewGazelleAdapter(NewHTTPDoer(), zap.NewNop())
	_, err := a.DetectHR(context.Background(), &model.SiteConfig{}, "1")
	if err == nil {
		t.Fatal("expected error when no BaseURL configured")
	}
}

func TestGazelle_GetPreciseSLData_API(t *testing.T) {
	apiResp := map[string]interface{}{
		"response": map[string]interface{}{
			"torrent": map[string]interface{}{
				"seeders":  20,
				"leechers": 8,
			},
		},
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if err := json.NewEncoder(w).Encode(apiResp); err != nil {
			t.Errorf("encode: %v", err)
		}
	}))
	defer srv.Close()

	doer := &HTTPDoer{Client: srv.Client()}
	a := NewGazelleAdapter(doer, zap.NewNop())
	config := &model.SiteConfig{Domain: srv.URL, APIKey: "key"}

	sl, err := a.GetPreciseSLData(context.Background(), config, "1")
	if err != nil {
		t.Fatal(err)
	}
	if sl.Seeders != 20 {
		t.Errorf("seeders: %d", sl.Seeders)
	}
	if sl.Leechers != 8 {
		t.Errorf("leechers: %d", sl.Leechers)
	}
}

// §59.466 附: cookie-only 也走 slViaAPI（对齐 detail——slViaWeb 已删）。
func TestGazelle_GetPreciseSLData_CookieAPI(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.Contains(r.URL.Path, "ajax.php") {
			t.Errorf("应走 ajax.php: %s", r.URL.Path)
		}
		_, _ = w.Write([]byte(`{"response":{"torrent":{"seeders":15,"leechers":3}}}`))
	}))
	defer srv.Close()

	doer := &HTTPDoer{Client: srv.Client()}
	a := NewGazelleAdapter(doer, zap.NewNop())
	config := &model.SiteConfig{Domain: srv.URL, Cookie: "sid=test"}

	sl, err := a.GetPreciseSLData(context.Background(), config, "1")
	if err != nil {
		t.Fatal(err)
	}
	if sl.Seeders != 15 || sl.Leechers != 3 {
		t.Errorf("sl: %+v", sl)
	}
}

func TestGazelle_UploadTorrent_Success(t *testing.T) {
	// §59.70X Web 通道：GET upload.php（auth 预取）→ POST（302+Location）→
	// 组页反查（tid 锚）
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "GET" {
			// auth 预取〔/upload.php〕或组页反查〔/torrents.php?id=〕
			if strings.Contains(r.URL.Path, "upload.php") {
				_, _ = w.Write([]byte(`<input type="hidden" name="auth" value="aaaabbbbccccddddeeeeffff00001111"/><form id="upload_table">x</form>`))
				return
			}
			// 组页
			_, _ = w.Write([]byte(`<tr id="torrent555">x</tr><tr id="torrent500">y</tr>`))
			return
		}
		// POST upload
		w.Header().Set("Location", "/torrents.php?id=42")
		w.WriteHeader(http.StatusFound)
	}))
	defer srv.Close()

	doer := &HTTPDoer{Client: srv.Client()}
	a := NewGazelleAdapter(doer, zap.NewNop())
	config := &model.SiteConfig{Domain: srv.URL, Cookie: "sid=test"}

	result, err := a.UploadTorrent(context.Background(), config, &model.PublishRequest{
		TorrentData: []byte("d4:infod...e"),
		Title:       "Test Movie",
		Description: "A test",
		// §59.704 刀B: 建组 image 必填前置门——真实场景海报经 rehost 后
		// 在场（挂组/建组分支前值就绪）
		ExtraFields: map[string]string{"gpw_image": "https://img.example/p.jpg"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !result.Success {
		t.Error("expected success")
	}
	// 组页反查取最新 tid（555>500）
	if result.TorrentID != "555" {
		t.Errorf("expected 555, got %s", result.TorrentID)
	}
}

func TestGazelle_UploadTorrent_EmptyData(t *testing.T) {
	a := NewGazelleAdapter(NewHTTPDoer(), zap.NewNop())
	_, err := a.UploadTorrent(context.Background(), &model.SiteConfig{}, &model.PublishRequest{})
	if err == nil {
		t.Error("expected error")
	}
}

func TestGazelle_UploadTorrent_Fail(t *testing.T) {
	// §59.70X Web 通道失败形态：error() 页（Description 含错误文案）
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "GET" {
			_, _ = w.Write([]byte(`<input type="hidden" name="auth" value="aaaabbbbccccddddeeeeffff00001111"/><form id="upload_table">x</form>`))
			return
		}
		// POST 失败：error() 页形态（BodyHeader-nav 错误 + p Description）
		_, _ = w.Write([]byte(`<html><body><h2 class="BodyHeader-nav">错误</h2><p>Invalid param: bad id parameter</p></body></html>`))
	}))
	defer srv.Close()

	doer := &HTTPDoer{Client: srv.Client()}
	a := NewGazelleAdapter(doer, zap.NewNop())
	config := &model.SiteConfig{Domain: srv.URL, Cookie: "sid=test"}

	result, err := a.UploadTorrent(context.Background(), config, &model.PublishRequest{
		TorrentData: []byte("data"),
		// §59.704 刀B: 建组 image 前置门放行（本测试锚=站方 JSON 错误
		// 响应路径——保持原语义）
		ExtraFields: map[string]string{"gpw_image": "https://img.example/p.jpg"},
	})
	if err == nil {
		t.Fatal("expected error for upload failure")
	}
	var appErr *model.AppError
	if !errors.As(err, &appErr) || appErr.Code != 15001 {
		t.Fatalf("expected AppError 15001, got %v", err)
	}
	// §59.752/V-1905-02: 失败锚验站方文案（原只验码——body 双读致
	// 文案恒空被掩盖：修复后 Message 应含 fixture 的 Invalid param）。
	if !strings.Contains(appErr.Message, "Invalid param") {
		t.Errorf("站方失败文案应透出（V-1905 双读根修锚）: %q", appErr.Message)
	}
	if result != nil {
		t.Error("expected nil result")
	}
}

func TestGazelle_GetTorrentInfoHash_OK(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		resp := map[string]interface{}{
			"status": "success",
			"response": map[string]interface{}{
				"torrent": map[string]interface{}{"infoHash": "aaBBccDDeeFF00112233445566778899aaBBccDD", "size": 100, "fileName": "f"},
				"group":   map[string]interface{}{"name": "T", "year": 2024},
			},
		}
		if err := json.NewEncoder(w).Encode(resp); err != nil {
			t.Errorf("encode: %v", err)
		}
	}))
	defer srv.Close()

	doer := &HTTPDoer{Client: srv.Client()}
	a := NewGazelleAdapter(doer, zap.NewNop())
	config := &model.SiteConfig{Domain: srv.URL, APIKey: "key"}

	hash, err := a.GetTorrentInfoHash(context.Background(), config, "1")
	if err != nil {
		t.Fatal(err)
	}
	if hash != "aabbccddeeff00112233445566778899aabbccdd" {
		t.Errorf("hash: %s", hash)
	}
}

func TestResolveBase(t *testing.T) {
	tests := []struct {
		domain string
		expect string
	}{
		{"example.com", "https://example.com"},
		{"https://example.com/", "https://example.com"},
		{"http://test.com", "http://test.com"},
	}

	for _, tt := range tests {
		got := resolveBaseURL(&model.SiteConfig{Domain: tt.domain})
		if got != tt.expect {
			t.Errorf("resolveBaseURL(%q) = %q, want %q", tt.domain, got, tt.expect)
		}
	}
}

func TestGazelle_GetTorrentDetail_APIFull(t *testing.T) {
	apiResp := map[string]interface{}{
		"status": "success",
		"response": map[string]interface{}{
			"torrent": map[string]interface{}{
				"size":       5368709120,
				"infoHash":   "11223344556677889900AABBCCDDEEFF00112233",
				"seeders":    50,
				"leechers":   15,
				"codec":      "H.265",
				"resolution": "2160p",
				"processing": "BD66",
				"mediainfos": []string{"General - Complete name: movie.mkv"},
				"fileName":   "movie.2024.bluray.mkv",
			},
			"group": map[string]interface{}{
				"name":         "Full API Movie",
				"subName":      "全字段影片",
				"year":         2024,
				"categoryName": "Movies",
				"imdbId":       "tt1234567",
				"doubanId":     "3592120",
				"conver":       "https://ptpimg.me/cover.jpg",
				"tags":         []string{"action", "drama"},
			},
		},
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if err := json.NewEncoder(w).Encode(apiResp); err != nil {
			t.Errorf("encode: %v", err)
		}
	}))
	defer srv.Close()

	doer := &HTTPDoer{Client: srv.Client()}
	a := NewGazelleAdapter(doer, zap.NewNop())
	config := &model.SiteConfig{Domain: srv.URL, APIKey: "test-key"}

	detail, err := a.GetTorrentDetail(context.Background(), config, "1")
	if err != nil {
		t.Fatal(err)
	}
	if detail.Title != "Full API Movie" {
		t.Errorf("title: %s", detail.Title)
	}
	if detail.Size != 5368709120 {
		t.Errorf("size: %d", detail.Size)
	}
	if detail.InfoHash != "11223344556677889900aabbccddeeff00112233" {
		t.Errorf("info_hash: %s", detail.InfoHash)
	}
	// §59.462 实测结构断言（双层全字段）
	if detail.Subtitle == "" || detail.IMDbID != "tt1234567" || detail.DoubanID != "3592120" {
		t.Errorf("双层字段: sub=%q imdb=%q douban=%q", detail.Subtitle, detail.IMDbID, detail.DoubanID)
	}
	if detail.Codec != "H.265" || detail.Resolution != "2160p" || detail.ReleaseGroup != "BD66" {
		t.Errorf("版本槽: codec=%q res=%q processing=%q", detail.Codec, detail.Resolution, detail.ReleaseGroup)
	}
	if detail.MediaInfo == "" || detail.PosterURL != "https://ptpimg.me/cover.jpg" {
		t.Errorf("mi/poster: %q %q", detail.MediaInfo[:min(20, len(detail.MediaInfo))], detail.PosterURL)
	}
}

func TestGazelle_VerifyExists_Found(t *testing.T) {
	// §59.462: SearchTorrents 改 browse AJAX——mock JSON 响应
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"status":"success","response":{"results":[{"groupId":1,"groupName":"Found Torrent","groupYear":2024,"torrents":[{"torrentId":42,"size":1073741824,"seeders":3,"leechers":0}]}]}}`))
	}))
	defer srv.Close()

	doer := &HTTPDoer{Client: srv.Client()}
	a := NewGazelleAdapter(doer, zap.NewNop())
	config := &model.SiteConfig{Domain: srv.URL, Cookie: "sid=test"}

	found, err := a.VerifyExists(context.Background(), config, "42")
	if err != nil {
		t.Fatal(err)
	}
	if !found {
		t.Error("expected found=true")
	}
}

func TestGazelle_VerifyExists_NotFound(t *testing.T) {
	// §59.462: 组命中但 tid 不匹配（展平后无 42）
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"status":"success","response":{"results":[{"groupId":1,"groupName":"Other","groupYear":2020,"torrents":[{"torrentId":99,"size":100,"seeders":1,"leechers":0}]}]}}`))
	}))
	defer srv.Close()

	doer := &HTTPDoer{Client: srv.Client()}
	a := NewGazelleAdapter(doer, zap.NewNop())
	config := &model.SiteConfig{Domain: srv.URL, Cookie: "sid=test"}

	found, err := a.VerifyExists(context.Background(), config, "42")
	if err != nil {
		t.Fatal(err)
	}
	if found {
		t.Error("expected found=false")
	}
}

func TestGazelle_DetectDiscount_Free(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`<html><body><span class="freeleech">Free</span></body></html>`))
	}))
	defer srv.Close()

	doer := &HTTPDoer{Client: srv.Client()}
	a := NewGazelleAdapter(doer, zap.NewNop())

	result, err := a.DetectDiscount(context.Background(), &model.SiteConfig{Domain: srv.URL, Cookie: "sid=test"}, "1")
	if err != nil {
		t.Fatal(err)
	}
	if result.Level != model.DiscountFree {
		t.Errorf("expected DiscountFree, got %v", result.Level)
	}
}

func TestGazelle_DetectDiscount_2xFree(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`<html><body>freeleech double upload zone</body></html>`))
	}))
	defer srv.Close()

	doer := &HTTPDoer{Client: srv.Client()}
	a := NewGazelleAdapter(doer, zap.NewNop())

	result, err := a.DetectDiscount(context.Background(), &model.SiteConfig{Domain: srv.URL, Cookie: "sid=test"}, "1")
	if err != nil {
		t.Fatal(err)
	}
	if result.Level != model.Discount2xFree {
		t.Errorf("expected Discount2xFree, got %v", result.Level)
	}
}

func TestGazelle_DetectDiscount_2xUp(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`<html><body>2x upload bonus</body></html>`))
	}))
	defer srv.Close()

	doer := &HTTPDoer{Client: srv.Client()}
	a := NewGazelleAdapter(doer, zap.NewNop())

	result, err := a.DetectDiscount(context.Background(), &model.SiteConfig{Domain: srv.URL, Cookie: "sid=test"}, "1")
	if err != nil {
		t.Fatal(err)
	}
	if result.Level != model.Discount2xUp {
		t.Errorf("expected Discount2xUp, got %v", result.Level)
	}
}

func TestGazelle_DetectDiscount_50Percent(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`<html><body>half download deal</body></html>`))
	}))
	defer srv.Close()

	doer := &HTTPDoer{Client: srv.Client()}
	a := NewGazelleAdapter(doer, zap.NewNop())

	result, err := a.DetectDiscount(context.Background(), &model.SiteConfig{Domain: srv.URL, Cookie: "sid=test"}, "1")
	if err != nil {
		t.Fatal(err)
	}
	if result.Level != model.DiscountPercent50 {
		t.Errorf("expected DiscountPercent50, got %v", result.Level)
	}
}

func TestGazelle_DetectDiscount_None(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`<html><body>normal torrent page</body></html>`))
	}))
	defer srv.Close()

	doer := &HTTPDoer{Client: srv.Client()}
	a := NewGazelleAdapter(doer, zap.NewNop())

	result, err := a.DetectDiscount(context.Background(), &model.SiteConfig{Domain: srv.URL, Cookie: "sid=test"}, "1")
	if err != nil {
		t.Fatal(err)
	}
	if result.Level != model.DiscountNone {
		t.Errorf("expected DiscountNone, got %v", result.Level)
	}
}

func TestGazelle_DetectHR_Found(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`<html><body><span class="hitandrun">H&R</span></body></html>`))
	}))
	defer srv.Close()

	doer := &HTTPDoer{Client: srv.Client()}
	a := NewGazelleAdapter(doer, zap.NewNop())

	result, err := a.DetectHR(context.Background(), &model.SiteConfig{Domain: srv.URL, Cookie: "sid=test"}, "1")
	if err != nil {
		t.Fatal(err)
	}
	if !result.HasHR {
		t.Error("expected HasHR=true")
	}
}

func TestGazelle_DetectHR_NotFound(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`<html><body>regular torrent</body></html>`))
	}))
	defer srv.Close()

	doer := &HTTPDoer{Client: srv.Client()}
	a := NewGazelleAdapter(doer, zap.NewNop())

	result, err := a.DetectHR(context.Background(), &model.SiteConfig{Domain: srv.URL, Cookie: "sid=test"}, "1")
	if err != nil {
		t.Fatal(err)
	}
	if result.HasHR {
		t.Error("expected HasHR=false")
	}
}

// §59.485: 海豚 torrentgroup 标记补采——detail（action=torrent）响应不含
// group.vanityHouse（原创族标记盲区）·补一次 action=torrentgroup 双标记
// 落 MusicMeta（R7 判定锚：VH∨scene→拦·双 false→转载可转）。
func TestGazelle_GetTorrentDetail_GroupFlags(t *testing.T) {
	detailResp := map[string]interface{}{
		"status": "success",
		"response": map[string]interface{}{
			"group": map[string]interface{}{
				"id":        151775,
				"name":      "Test Album",
				"year":      2024,
				"wikiImage": "https://pic.example/cover.jpg",
				"musicInfo": map[string]interface{}{
					"artists": []map[string]interface{}{{"id": 1, "name": "Artist"}},
				},
			},
			"torrent": map[string]interface{}{
				"infoHash": "AABBCCDDEEFF00112233445566778899aabbccdd",
				"size":     1073741824,
				"format":   "FLAC",
				"media":    "CD",
				"hasLog":   true,
				"logScore": 100,
				"hasCue":   true,
			},
		},
	}
	tgResp := map[string]interface{}{
		"status": "success",
		"response": map[string]interface{}{
			"group": map[string]interface{}{"vanityHouse": true},
			"torrents": []map[string]interface{}{
				{"id": 9100, "scene": false},
				{"id": 9101, "scene": true},
			},
		},
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.RawQuery, "action=torrentgroup") {
			_ = json.NewEncoder(w).Encode(tgResp)
			return
		}
		_ = json.NewEncoder(w).Encode(detailResp)
	}))
	defer srv.Close()

	doer := &HTTPDoer{Client: srv.Client()}
	a := NewGazelleAdapter(doer, zap.NewNop())
	config := &model.SiteConfig{Domain: srv.URL, Cookie: "c=1"}

	detail, err := a.GetTorrentDetail(context.Background(), config, "9100")
	if err != nil {
		t.Fatal(err)
	}
	if detail.GroupID != "151775" {
		t.Errorf("GroupID 透出: %q", detail.GroupID)
	}
	if detail.Music == nil {
		t.Fatal("music nil")
	}
	if !detail.Music.IsVanityHouse {
		t.Errorf("IsVanityHouse 应为 true（torrentgroup 组级）")
	}
	if detail.Music.IsScene {
		t.Errorf("IsScene 应为 false（tid=9100 的 torrents 行 scene=false）")
	}
	if detail.Music.ShareRule == "" || !strings.Contains(detail.Music.ShareRule, "Vanity House") {
		t.Errorf("ShareRule 语义化: %q", detail.Music.ShareRule)
	}
}

// §59.485: 双 false（转载种）——ShareRule=转载可转语义。
func TestGazelle_GetTorrentDetail_GroupFlagsTransfer(t *testing.T) {
	detailResp := map[string]interface{}{
		"status": "success",
		"response": map[string]interface{}{
			"group": map[string]interface{}{
				"id":        200,
				"name":      "Transfer Album",
				"musicInfo": map[string]interface{}{"artists": []map[string]interface{}{{"id": 1, "name": "A"}}},
			},
			"torrent": map[string]interface{}{"format": "FLAC"},
		},
	}
	tgResp := map[string]interface{}{
		"status": "success",
		"response": map[string]interface{}{
			"group":    map[string]interface{}{"vanityHouse": false},
			"torrents": []map[string]interface{}{{"id": 300, "scene": false}},
		},
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.RawQuery, "action=torrentgroup") {
			_ = json.NewEncoder(w).Encode(tgResp)
			return
		}
		_ = json.NewEncoder(w).Encode(detailResp)
	}))
	defer srv.Close()

	a := NewGazelleAdapter(&HTTPDoer{Client: srv.Client()}, zap.NewNop())
	detail, err := a.GetTorrentDetail(context.Background(), &model.SiteConfig{Domain: srv.URL, Cookie: "c=1"}, "300")
	if err != nil {
		t.Fatal(err)
	}
	if detail.Music.IsVanityHouse || detail.Music.IsScene {
		t.Errorf("转载种双 false: VH=%v scene=%v", detail.Music.IsVanityHouse, detail.Music.IsScene)
	}
	if !strings.Contains(detail.Music.ShareRule, "转载") {
		t.Errorf("ShareRule 转载语义: %q", detail.Music.ShareRule)
	}
}

// §59.703: JSON 提取容错——GazellePW API 错误响应=HTML+JSON 尾巴。
func TestGazelleJSONExtraction(t *testing.T) {
	// HTML 前缀+JSON 尾巴
	body := []byte("<!DOCTYPE html><html><head><title>错误</title></head><body><script>...</script>{\"status\":\"failure\",\"error\":\"internal error\"}")
	i := bytes.Index(body, []byte(`{"status"`))
	if i < 0 {
		t.Fatal("应找到 JSON 起点")
	}
	var result struct {
		Status interface{} `json:"status"`
		Error  string      `json:"error"`
	}
	if err := json.NewDecoder(bytes.NewReader(body[i:])).Decode(&result); err != nil {
		t.Fatalf("解码应成功: %v", err)
	}
	if result.Error != "internal error" {
		t.Errorf("应提取 error·got %q", result.Error)
	}
	if fmt.Sprintf("%v", result.Status) != "failure" {
		t.Errorf("status 应提取 failure·got %v", result.Status)
	}
	// CSS/JS 干扰形态——HTML 含 { } 的样式/脚本〔v1 教训〕
	body3 := []byte(`<!DOCTYPE html><html><head><style>body { background: #111; color: #aaa; }</style><script>var x = {a:1};</script></head><body>错误页</body></html>{"status":"failure","error":"specific error"}`)
	i3 := bytes.Index(body3, []byte(`{"status"`))
	if i3 < 0 {
		t.Fatal("CSS/JS 干扰形态应找到 JSON 起点")
	}
	var result3 struct {
		Status interface{} `json:"status"`
		Error  string      `json:"error"`
	}
	if err := json.NewDecoder(bytes.NewReader(body3[i3:])).Decode(&result3); err != nil {
		t.Fatalf("CSS/JS 干扰形态解码应成功: %v", err)
	}
	if result3.Error != "specific error" {
		t.Errorf("CSS/JS 干扰形态应提取 error·got %q", result3.Error)
	}

	// 纯 JSON〔正常路径不回归〕
	body2 := []byte(`{"status":200,"response":{"torrent_id":123}}`)
	i2 := bytes.Index(body2, []byte(`{"status"`))
	var result2 struct {
		Status   int `json:"status"`
		Response struct {
			TorrentID int `json:"torrent_id"`
		} `json:"response"`
	}
	if err := json.NewDecoder(bytes.NewReader(body2[i2:])).Decode(&result2); err != nil {
		t.Fatalf("纯 JSON 解码应成功: %v", err)
	}
	if result2.Response.TorrentID != 123 {
		t.Errorf("正常路径 torrent_id 应 123·got %d", result2.Response.TorrentID)
	}
}

// §59.704 刀A: container 值推导三级链锚——站方必填字段（Upload.php
// SetFields '1'）·const.php $Containers 权威值集形态。
func TestGazelleContainerOf(t *testing.T) {
	// ① FormFields 直读优先
	if v := gazelleContainerOf("MKV", "General\nFormat : Matroska", "Encode"); v != "MKV" {
		t.Errorf("FormFields 直读优先: %q", v)
	}
	// ② MI General Format 硬映射四主形
	cases := map[string]string{
		"General\nUnique ID : x\nFormat : Matroska\nFormat version : Version 4": "MKV",
		"General\nFormat : MPEG-4\nFormat profile : Base Media":                  "MP4",
		"General\nFormat : BDAV\nFormat profile : BDAV@1.23":                    "m2ts",
		"General\nFormat : AVI\nFormat info : Audio Video Interleave":           "AVI",
	}
	for mi, want := range cases {
		if v := gazelleContainerFromMI(mi); v != want {
			t.Errorf("MI %q → %q（want %q）", mi, v, want)
		}
	}
	// ③ MI miss → processing 语义兜底（原盘→ISO·Remux/Encode→MKV）
	if v := gazelleContainerOf("", "", "Untouched"); v != "ISO" {
		t.Errorf("原盘兜底 ISO: %q", v)
	}
	if v := gazelleContainerOf("", "", "DIY"); v != "ISO" {
		t.Errorf("DIY 兜底 ISO: %q", v)
	}
	if v := gazelleContainerOf("", "", "Remux"); v != "MKV" {
		t.Errorf("Remux 兜底 MKV: %q", v)
	}
	if v := gazelleContainerOf("", "", "Encode"); v != "MKV" {
		t.Errorf("Encode 兜底 MKV: %q", v)
	}
	// ④ 全兜底 Other（WEB/HDTV "---" 形态·MI 空）
	if v := gazelleContainerOf("", "", "---"); v != "Other" {
		t.Errorf("全兜底 Other: %q", v)
	}
	if v := gazelleContainerOf("", "", ""); v != "Other" {
		t.Errorf("空 processing 兜底 Other: %q", v)
	}
	// ⑤ MI 形态 miss（未知容器）→ 空串 → 走 processing 兜底链
	if v := gazelleContainerFromMI("General\nFormat : SomeFutureFormat"); v != "" {
		t.Errorf("未知 MI Format 应空: %q", v)
	}
	if v := gazelleContainerOf("", "General\nFormat : SomeFutureFormat", "Remux"); v != "MKV" {
		t.Errorf("MI miss 后 processing 兜底: %q", v)
	}
}

// §59.704 刀B: IMDb 提取三形态（URL/纯编号/双层源优先级）。
func TestGpwIMDbIDOf(t *testing.T) {
	req := &model.PublishRequest{
		IMDbLink:     "https://www.imdb.com/title/tt1135487/",
		ExtraFields: map[string]string{"gpw_imdb": "tt9999999"},
	}
	if v := gpwIMDbIDOf(req); v != "tt1135487" {
		t.Errorf("IMDbLink 优先: %q", v)
	}
	req2 := &model.PublishRequest{ExtraFields: map[string]string{"gpw_imdb": "tt1234567"}}
	if v := gpwIMDbIDOf(req2); v != "tt1234567" {
		t.Errorf("gpw_imdb 兜底: %q", v)
	}
	if v := gpwIMDbIDOf(&model.PublishRequest{}); v != "" {
		t.Errorf("双源缺=空: %q", v)
	}
}

// §59.704 刀B: 查组响应解析（双层包裹·实测形态 2026-12-14——
// {"status":200,"response":{"status":"success","message":{"Dupe":true,"GroupID":"50375"}}}）。
func TestGpwLookupGroup(t *testing.T) {
	// ① 组存在（Dupe=true）
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"status":200,"response":{"status":"success","message":{"Dupe":true,"GroupID":"50375"}}}`))
	}))
	defer srv.Close()
	a := NewGazelleAdapter(&HTTPDoer{Client: srv.Client()}, zap.NewNop())
	cfg := &model.SiteConfig{Domain: srv.URL, APIKey: "k1"}
	gid, _, err := a.gpwLookupGroup(context.Background(), cfg, srv.URL, "tt1135487")
	if err != nil || gid != "50375" {
		t.Errorf("组存在: gid=%q err=%v", gid, err)
	}

	// ② 组不存在（response 键形态——message 无 Dupe）
	srv2 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"status":200,"response":{"status":"success","response":{"Title":"Some Movie"}}}`))
	}))
	defer srv2.Close()
	a2 := NewGazelleAdapter(&HTTPDoer{Client: srv2.Client()}, zap.NewNop())
	gid2, _, err2 := a2.gpwLookupGroup(context.Background(), cfg, srv2.URL, "tt1")
	if err2 != nil || gid2 != "" {
		t.Errorf("组不存在应空串放行: gid=%q err=%v", gid2, err2)
	}

	// ③ HTML+JSON 尾巴容错（§59.703 同型——错误页前缀后接 JSON）
	srv3 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`<html>err page</html>{"status":200,"response":{"status":"success","message":{"Dupe":true,"GroupID":7}}}`))
	}))
	defer srv3.Close()
	a3 := NewGazelleAdapter(&HTTPDoer{Client: srv3.Client()}, zap.NewNop())
	gid3, _, err3 := a3.gpwLookupGroup(context.Background(), cfg, srv3.URL, "tt2")
	if err3 != nil || gid3 != "7" {
		t.Errorf("JSON 尾巴容错: gid=%q err=%v", gid3, err3)
	}

	// ④ 纯 HTML 无 JSON——放行建组（F5 兜底）
	srv4 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("<html>only html</html>"))
	}))
	defer srv4.Close()
	a4 := NewGazelleAdapter(&HTTPDoer{Client: srv4.Client()}, zap.NewNop())
	gid4, _, err4 := a4.gpwLookupGroup(context.Background(), cfg, srv4.URL, "tt3")
	if err4 != nil || gid4 != "" {
		t.Errorf("纯 HTML 放行: gid=%q err=%v", gid4, err4)
	}
}

// §59.704 刀B: 查格式 6 维集合比对（实测形态锚——50375 组四行·
// P4=a 口径+P5b 集合语义+F6 归一化+我方空维防误拦）。
func TestGpwFormatDuplicate(t *testing.T) {
	// 实测组内数据（2026-12-14 dump——组 50375 四颗）
	body := `{"status":200,"response":[
		{"ID":50375,"Source":"Blu-ray","Processing":"Encode","Resolution":"1080p","Codec":"x265","Container":"MKV","RemasterTitle":"with_commentary / hdr10 / dolby_vision"},
		{"ID":50375,"Source":"WEB","Processing":"","Resolution":"1080p","Codec":"x264","Container":"MKV","RemasterTitle":""},
		{"ID":50375,"Source":"Blu-ray","Processing":"DIY","Resolution":"2160p","Codec":"H.265","Container":"m2ts","RemasterTitle":"hdr10 / dolby_vision"},
		{"ID":50375,"Source":"Blu-ray","Processing":"Untouched","Resolution":"2160p","Codec":"x265","Container":"m2ts","RemasterTitle":""}
	]}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(body))
	}))
	defer srv.Close()
	a := NewGazelleAdapter(&HTTPDoer{Client: srv.Client()}, zap.NewNop())
	cfg := &model.SiteConfig{Domain: srv.URL, APIKey: "k1"}

	mkReq := func(src, proc, codec, res, mi, remaster string, extras map[string]string) *model.PublishRequest {
		if extras == nil {
			extras = map[string]string{}
		}
		if remaster != "" {
			extras["gpw_remaster_title"] = remaster
		}
		return &model.PublishRequest{
			FormFields:  map[string]string{"source": src, "processing": proc, "codec": codec, "resolution": res},
			MediaInfo:   mi,
			ExtraFields: extras,
		}
	}

	// ① 完全同格式同版本命中（Untouched 2160p x265 m2ts 无版本标签）
	dup, err := a.gpwFormatDuplicate(context.Background(), cfg, srv.URL, "tt1135487",
		mkReq("Blu-ray", "Untouched", "x265", "2160p", "General\nFormat : BDAV", "", nil))
	if err != nil || !dup {
		t.Errorf("全同应命中: dup=%v err=%v", dup, err)
	}
	// ② remaster 集合语义：站内 "with_commentary / hdr10 / dolby_vision" vs
	// 我方同格式+同三键集合（with_commentary 经 remaster_title 串·hdr10/
	// dolby_vision 经 checkbox——两通道合流·顺序无关）——命中
	dup2, err2 := a.gpwFormatDuplicate(context.Background(), cfg, srv.URL, "tt1135487",
		mkReq("Blu-ray", "Encode", "x265", "1080p", "General\nFormat : Matroska", "with_commentary", map[string]string{
			"gpw_hdr10": "1", "gpw_dolby_vision": "1"}))
	if err2 != nil || !dup2 {
		t.Errorf("集合语义应命中: dup=%v err=%v", dup2, err2)
	}
	// ③ 版本标签差一颗键——不命中（a 口径：同格式+同版本才拦）
	dup3, err3 := a.gpwFormatDuplicate(context.Background(), cfg, srv.URL, "tt1135487",
		mkReq("Blu-ray", "Encode", "x265", "1080p", "General\nFormat : Matroska", "", map[string]string{
			"gpw_hdr10": "1"})) // 我方仅 hdr10——站内三键
	if err3 != nil || dup3 {
		t.Errorf("版本集不同不应拦: dup=%v err=%v", dup3, err3)
	}
	// ④ 归一化：我方 "---" vs 站内空 Processing——同义命中（WEB 行）
	dup4, err4 := a.gpwFormatDuplicate(context.Background(), cfg, srv.URL, "tt1135487",
		mkReq("WEB", "---", "x264", "1080p", "General\nFormat : Matroska", "", nil))
	if err4 != nil || !dup4 {
		t.Errorf("归一化应命中: dup=%v err=%v", dup4, err4)
	}
	// ⑤ 格式不同（不同 codec）——不命中
	dup5, err5 := a.gpwFormatDuplicate(context.Background(), cfg, srv.URL, "tt1135487",
		mkReq("Blu-ray", "Untouched", "H.265", "2160p", "General\nFormat : BDAV", "", nil))
	if err5 != nil || dup5 {
		t.Errorf("codec 不同不应拦: dup=%v err=%v", dup5, err5)
	}
	// ⑥ 我方必填维空（source 翻译 miss）——防误拦跳过
	dup6, err6 := a.gpwFormatDuplicate(context.Background(), cfg, srv.URL, "tt1135487",
		mkReq("", "Untouched", "x265", "2160p", "General\nFormat : BDAV", "", nil))
	if err6 != nil || dup6 {
		t.Errorf("我方空维不拦: dup=%v err=%v", dup6, err6)
	}
	// ⑦ remaster 键顺序无关（我方 "dolby_vision / with_commentary / hdr10" 串形态）
	set := gpwRemasterSet("dolby_vision / with_commentary / hdr10")
	theirs := gpwRemasterSet("with_commentary / hdr10 / dolby_vision")
	if !gpwRemasterEqual(set, theirs) {
		t.Errorf("键集合顺序无关")
	}
	if !gpwRemasterEqual(map[string]bool{}, gpwRemasterSet("")) {
		t.Errorf("空集=空串")
	}
	if gpwNormalizeProcessing("---") != "" || gpwNormalizeProcessing(" Untouched ") != "Untouched" {
		t.Errorf("归一化形态")
	}
}

// §59.704 刀A+B 联合回归锚：建组 image 前置门三形态（方案 d' 全链——
// executor rehost 失败标记/数据双空/挂组豁免）。
func TestGazelle_UploadGroupImageGate(t *testing.T) {
	// §59.70X Web 通道：mock 含 auth GET 分支（image 门在 POST 前拦截——
	// ③ 挂组豁免场景走到 POST 需 302+组页）
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "GET" {
			if strings.Contains(r.URL.Path, "upload.php") {
				_, _ = w.Write([]byte(`<input type="hidden" name="auth" value="aaaabbbbccccddddeeeeffff00001111"/><form id="upload_table">x</form>`))
				return
			}
			_, _ = w.Write([]byte(`<tr id="torrent777">x</tr>`))
			return
		}
		w.Header().Set("Location", "/torrents.php?id=500")
		w.WriteHeader(http.StatusFound)
	}))
	defer srv.Close()
	a := NewGazelleAdapter(&HTTPDoer{Client: srv.Client()}, zap.NewNop())
	cfg := &model.SiteConfig{Domain: srv.URL, Cookie: "sid=k"}

	// ① 数据双空〔inject 三层兜底后仍缺〕→ 15001 海报缺失
	_, err := a.UploadTorrent(context.Background(), cfg, &model.PublishRequest{
		TorrentData: []byte("d4:infod...e"), Title: "T", Description: "D",
		ExtraFields: map[string]string{},
	})
	var appErr *model.AppError
	if !errors.As(err, &appErr) || appErr.Code != 15001 || !strings.Contains(appErr.Message, "海报缺失") {
		t.Fatalf("双空应报海报缺失: %v", err)
	}

	// ② rehost 失败标记〔executor 方案 d' 写入〕→ 15001 转存失败
	_, err2 := a.UploadTorrent(context.Background(), cfg, &model.PublishRequest{
		TorrentData: []byte("d4:infod...e"), Title: "T", Description: "D",
		ExtraFields: map[string]string{"gpw_image_failed": "1", "gpw_image": "https://img.example/p.jpg"},
	})
	var appErr2 *model.AppError
	if !errors.As(err2, &appErr2) || appErr2.Code != 15001 || !strings.Contains(appErr2.Message, "转存失败") {
		t.Fatalf("标记应报转存失败: %v", err2)
	}

	// ③ 挂组豁免〔groupID 在场——image 门只在建组分支〕→ 正常投递成功
	resp, err3 := a.UploadTorrent(context.Background(), cfg, &model.PublishRequest{
		TorrentData: []byte("d4:infod...e"), Title: "T", Description: "D",
		ExtraFields: map[string]string{"gpw_groupid": "500", "gpw_image_failed": "1"},
	})
	if err3 != nil || resp == nil || !resp.Success || resp.TorrentID != "777" {
		t.Fatalf("挂组豁免应成功: err=%v resp=%+v", err3, resp)
	}
}

// §59.70X Web 通道锚（fixture=2026-12-15 探路真实响应·脱敏）：
// auth 提取/两形态错误解析/302 Location 解析/组页 tid 反查。
func TestGpwWebChannelParsing(t *testing.T) {
	// ① auth token 提取（发布页 fixture）
	form, err := os.ReadFile("testdata/gpw_web_upload_form.html")
	if err != nil {
		t.Skipf("fixture 缺: %v", err)
	}
	m := reGPWAuthToken.FindStringSubmatch(string(form))
	if m == nil {
		t.Fatalf("auth token 提取失败")
	}
	if !strings.HasPrefix(m[1], "SANITIZED") {
		// 脱敏值形态校验（fixture 已消毒——非真实 token）
		t.Logf("auth 形态: %q", m[1][:12])
	}

	// ② 形态① error() 页（空表单 → Invalid param: codec）
	errPage, err := os.ReadFile("testdata/gpw_web_error_page.html")
	if err != nil {
		t.Skipf("fixture 缺: %v", err)
	}
	msg := gpwParseWebUploadError(string(errPage))
	if !strings.Contains(msg, "Invalid param: codec") {
		t.Errorf("error 页文案应含 'Invalid param: codec': %q", msg)
	}

	// ③ 形态② 表单页重渲染（完整表单+hash 已在 → exact same torrent）
	rejectPage, err := os.ReadFile("testdata/gpw_web_form_reject.html")
	if err != nil {
		t.Skipf("fixture 缺: %v", err)
	}
	msg2 := gpwParseWebUploadError(string(rejectPage))
	if !strings.Contains(msg2, "already exists on the site") {
		t.Errorf("表单页拒绝文案应含 'already exists': %q", msg2)
	}

	// ④ 302 Location 组 ID 解析
	if gid := gpwGroupIDFromLocation("torrents.php?id=50375"); gid != "50375" {
		t.Errorf("Location 组 ID: %q", gid)
	}
	if gid := gpwGroupIDFromLocation("requests.php?action=takefill"); gid != "" {
		t.Errorf("非 torrents Location 应空: %q", gid)
	}

	// ⑤ 组页 tid 锚（探路 123099 页形态——id="torrentN" 取最大）
	sample := `<tr id="torrent119022">..</tr><tr id="torrent123099">..</tr><tr id="torrent118836">..</tr>`
	maxID := 0
	for _, mm := range reGPWTorrentAnchor.FindAllStringSubmatch(sample, -1) {
		if n, _ := strconv.Atoi(mm[1]); n > maxID {
			maxID = n
		}
	}
	if maxID != 123099 {
		t.Errorf("组页最新 tid 应 123099: %d", maxID)
	}
}

// TestGpwWebUpload_Success302 §59.70X 锚：Web 通道 302 成功+tid 反查链
// （mock upload.php 返 302→组页返种锚——验证 PublishResponse 组装）。
func TestGpwWebUpload_Success302(t *testing.T) {
	var hitPath []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hitPath = append(hitPath, r.URL.Path)
		if strings.Contains(r.URL.Path, "upload.php") && r.Method == "POST" {
			w.Header().Set("Location", "https://example.invalid/torrents.php?id=50375")
			w.WriteHeader(http.StatusFound)
			return
		}
		// 组页（反查）
		w.Write([]byte(`<tr id="torrent123100">x</tr><tr id="turtle">y</tr><tr id="torrent119022">z</tr>`))
	}))
	defer srv.Close()

	a := NewGazelleAdapter(&HTTPDoer{Client: srv.Client()}, zap.NewNop())
	// 拦 upload.php GET（auth 预取）→ 返回带 auth 的页
	srv2 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "GET" {
			w.Write([]byte(`<html><body><input type="hidden" name="auth" value="cf3cedad117e9eae06da4d9fb21613c0"/><form id="upload_table">x</form></body></html>`))
			return
		}
		w.Header().Set("Location", "/torrents.php?id=50375")
		w.WriteHeader(http.StatusFound)
	}))
	defer srv2.Close()

	// 组装：UploadTorrent 全链（用 srv2 做 baseURL——302 相对 Location）
	resp, err := a.UploadTorrent(context.Background(), &model.SiteConfig{Domain: srv2.URL, Cookie: "sid=test"}, &model.PublishRequest{
		TorrentData: []byte("d4:infod...e"),
		Title:       "T",
		Description: "D",
		ExtraFields: map[string]string{
			"gpw_image": "https://img.example/p.jpg",
			"gpw_name":  "T",
			"gpw_year":  "2020",
			"gpw_tags":  "movie",
			"gpw_imdb":  "https://www.imdb.com/title/tt1234567/",
		},
	})
	if err != nil {
		t.Fatalf("302 成功链: %v", err)
	}
	if !resp.Success {
		t.Errorf("应成功")
	}
	_ = hitPath
}

// TestGpwLookupGroupFill §59.706 锚：fill 数据提取〔组不存在形态 B〕+
// FullCredits→ArtistsFill 映射 + 建组字段优先级注入。
func TestGpwLookupGroupFill(t *testing.T) {
	// fill 响应形态〔实测 tt0164524 数据精简〕
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"status":200,"response":{"status":"success","response":{
			"Title":"The Blade Spares None","SubTitle":"刀不留人",
			"Plot":"外号刀不留人的何丽君参加擂台比赛","MainPlot":"A young martial artist",
			"Year":1971,"Genre":["Action"," Adventure"],
			"Poster":"https://m.media-amazon.com/images/poster.jpg",
			"FullCredits":[
				{"role":"Director","name":"Teddy Yip Wing-Cho","imdbId":"nm0947319"},
				{"role":"Cast","name":"Nora Miao","imdbId":"nm0583963"},
				{"role":"Story","name":"Someone","imdbId":"nm0000011"}
			]
		}}}`))
	}))
	defer srv.Close()
	a := NewGazelleAdapter(&HTTPDoer{Client: srv.Client()}, zap.NewNop())
	cfg := &model.SiteConfig{Domain: srv.URL, APIKey: "k1"}

	gid, fill, err := a.gpwLookupGroup(context.Background(), cfg, srv.URL, "tt0164524")
	if err != nil || gid != "" {
		t.Fatalf("组不存在应返回空 gid: gid=%q err=%v", gid, err)
	}
	// fill 字段提取
	if fill.Title != "The Blade Spares None" || fill.SubTitle != "刀不留人" {
		t.Errorf("Title/SubTitle: %+v", fill)
	}
	if fill.Poster != "https://m.media-amazon.com/images/poster.jpg" {
		t.Errorf("Poster: %q", fill.Poster)
	}
	if fill.Year != "1971" || fill.Genre != "action,.adventure" {
		t.Errorf("Year/Genre: %q/%q", fill.Year, fill.Genre)
	}
	// ArtistsFill 映射：Director→1/Cast→6/Story→2
	expected := "nm0947319|1|Teddy Yip Wing-Cho;nm0583963|6|Nora Miao;nm0000011|2|Someone"
	if fill.ArtistsFill != expected {
		t.Errorf("ArtistsFill: %q\nexpect:  %q", fill.ArtistsFill, expected)
	}
}

// TestGpwLookupGroupDupe §59.706 锚：组存在形态〔Dupe=true——fill 为零值〕。
func TestGpwLookupGroupDupe(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"status":200,"response":{"status":"success","message":{"Dupe":true,"GroupID":"50375"}}}`))
	}))
	defer srv.Close()
	a := NewGazelleAdapter(&HTTPDoer{Client: srv.Client()}, zap.NewNop())
	gid, fill, err := a.gpwLookupGroup(context.Background(), &model.SiteConfig{Domain: srv.URL, APIKey: "k1"}, srv.URL, "tt1")
	if err != nil || gid != "50375" || fill.Title != "" {
		t.Fatalf("Dupe 形态: gid=%q fill=%+v err=%v", gid, fill, err)
	}
}

// TestGpwGenreToTags §59.707 锚：Genre→tags 形态〔Web 同款转换——
// bundle .Genre.join(",").toLowerCase().replace(/[\-\s]/gm, ".")〕。
func TestGpwGenreToTags(t *testing.T) {
	cases := []struct {
		in   []string
		want string
	}{
		{[]string{"Action", " Adventure"}, "action,.adventure"},
		{[]string{"Sci Fi", "Drama"}, "sci.fi,drama"},
		{[]string{"Film-Noir"}, "film.noir"},
	}
	for _, c := range cases {
		if got := gpwGenreToTags(c.in); got != c.want {
			t.Errorf("gpwGenreToTags(%v)=%q want %q", c.in, got, c.want)
		}
	}
}

// TestGpwWebUpload_NoticePage §59.708 锚：注意页形态成功〔公开种——
// HTTP 200+「种子已经上传成功」+页内 torrentid=Y 链接直取 tid〕。
func TestGpwWebUpload_NoticePage(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "GET" {
			if strings.Contains(r.URL.Path, "upload.php") {
				_, _ = w.Write([]byte(`<input type="hidden" name="auth" value="aaaabbbbccccddddeeeeffff00001111"/><form id="upload_table">x</form>`))
				return
			}
			_, _ = w.Write([]byte(`<tr id="torrent999">x</tr>`))
			return
		}
		// POST 成功→注意页形态〔公开种警告〕
		_, _ = w.Write([]byte(`<html><body><div class="LayoutBody"> 注意 你的种子已经上传成功；但你需要从<a href="torrents.php?id=50375&amp;torrentid=888">重新下载种子并开始做种</a>。</div></body></html>`))
	}))
	defer srv.Close()
	a := NewGazelleAdapter(&HTTPDoer{Client: srv.Client()}, zap.NewNop())
	resp, err := a.UploadTorrent(context.Background(), &model.SiteConfig{Domain: srv.URL, Cookie: "sid=t"}, &model.PublishRequest{
		TorrentData: []byte("d4:infod...e"),
		Title:       "T", Description: "D",
		ExtraFields: map[string]string{"gpw_image": "https://img.example/p.jpg", "gpw_groupid": "50375"},
	})
	if err != nil {
		t.Fatalf("注意页成功链: %v", err)
	}
	if !resp.Success || resp.TorrentID != "888" {
		t.Errorf("注意页应成功 tid=888: %+v", resp)
	}
}
