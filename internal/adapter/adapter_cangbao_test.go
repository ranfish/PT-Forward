package adapter

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/ranfish/pt-forward/internal/model"
	"go.uber.org/zap"
)

// §59.868: 藏宝阁专用 adapter——上传 multipart meta 组装+Bearer 认证+
// JSON 响应三态判定+factory 分派。
func TestCangbaoUploadMultipartMeta(t *testing.T) {
	// httptest 假站方（验证 multipart 组装与认证头）
	var gotAuth, gotContentType string
	var gotMeta map[string]interface{}
	var gotFile bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		gotContentType = r.Header.Get("Content-Type")
		_ = gotContentType
		// 解析 multipart
		if err := r.ParseMultipartForm(10 << 20); err == nil {
			if f, _, err := r.FormFile("file"); err == nil {
				f.Close()
				gotFile = true
			}
			if m := r.FormValue("meta"); m != "" {
				_ = json.Unmarshal([]byte(m), &gotMeta)
			}
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true,"data":{"id":12345,"status":"approved"}}`))
	}))
	defer srv.Close()

	doer := &HTTPDoer{Client: srv.Client()}
	a := NewCangbaoAdapter(doer, zap.NewNop())
	config := &model.SiteConfig{
		Domain: srv.URL,
		APIKey: "cbg_test_token",
	}
	req := &model.PublishRequest{
		TorrentData: []byte("d4:infod6:lengthi1024e4:name8:test.bin12:piece lengthi16384e6:pieces0:ee"),
		Title:       "Test Movie 2026 1080p WEB-DL x264-AAC",
		Subtitle:    "测试电影",
		Description: "简介文本",
		FormFields: map[string]string{
			"type":       "movie",
			"medium":     "WEB-DL",
			"codec":      "AVC",
			"audiocodec": "AAC",
			"standard":   "1080p",
			"team":       "NONE",
		},
	}

	resp, err := a.UploadTorrent(context.Background(), config, req)
	if err != nil {
		t.Fatalf("上传应成功: %v", err)
	}
	if !resp.Success || resp.TorrentID != "12345" {
		t.Errorf("resp=%+v", resp)
	}
	if resp.IDSource != "api" {
		t.Errorf("IDSource 应为 api: %q", resp.IDSource)
	}
	// Bearer token
	if gotAuth != "Bearer cbg_test_token" {
		t.Errorf("Authorization=%q want Bearer cbg_test_token", gotAuth)
	}
	// multipart 两字段
	if !gotFile {
		t.Error("multipart 应含 file 字段")
	}
	if gotMeta == nil {
		t.Fatal("multipart 应含 meta 字段（JSON）")
	}
	// meta 内容
	if gotMeta["title"] != "Test Movie 2026 1080p WEB-DL x264-AAC" {
		t.Errorf("meta title=%v", gotMeta["title"])
	}
	if gotMeta["category"] != "movie" {
		t.Errorf("meta category=%v", gotMeta["category"])
	}
	if gotMeta["medium"] != "WEB-DL" {
		t.Errorf("meta medium=%v", gotMeta["medium"])
	}
	if gotMeta["resolution"] != "1080p" {
		t.Errorf("meta resolution=%v", gotMeta["resolution"])
	}
}

func TestCangbaoUploadResponse(t *testing.T) {
	// 三态：approved/pending/error
	cases := []struct {
		name     string
		body     string
		wantErr  bool
		wantID   string
	}{
		{"approved", `{"ok":true,"data":{"id":100,"status":"approved"}}`, false, "100"},
		{"pending", `{"ok":true,"data":{"id":101,"status":"pending"}}`, false, "101"},
		{"error", `{"ok":false,"error":"重复种子","code":"duplicate"}`, true, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(c.body))
			}))
			defer srv.Close()

			doer := &HTTPDoer{Client: srv.Client()}
			a := NewCangbaoAdapter(doer, zap.NewNop())
			config := &model.SiteConfig{Domain: srv.URL}
			req := &model.PublishRequest{
				TorrentData: []byte("test"),
				Title:       "T",
				FormFields:  map[string]string{},
			}
			resp, err := a.UploadTorrent(context.Background(), config, req)
			if c.wantErr {
				if err == nil {
					t.Fatalf("应失败: %+v", resp)
				}
			} else {
				if err != nil {
					t.Fatalf("应成功: %v", err)
				}
				if resp.TorrentID != c.wantID {
					t.Errorf("ID=%q want %q", resp.TorrentID, c.wantID)
				}
			}
		})
	}
}

func TestCangbaoFactoryDispatch(t *testing.T) {
	f := NewFactory(zap.NewNop(), nil)
	a := f.Create("cangbao", &HTTPDoer{Client: &http.Client{}})
	if a == nil {
		t.Fatal("factory 应创建 cangbao adapter")
	}
	if a.Framework() != "cangbao" {
		t.Errorf("framework=%q want cangbao", a.Framework())
	}
	// 具体类型断言
	if _, ok := a.(*CangbaoAdapter); !ok {
		t.Errorf("factory 应返回 *CangbaoAdapter，实际 %T", a)
	}
}

func TestCangbaoCategory(t *testing.T) {
	cases := []struct{ in, want string }{
		{"movie", "movie"},
		{"tv", "tv"},
		{"anime", "anime"},
		{"音乐", "music"},
		{"纪录", "docu"},
		{"custom", "custom"}, // 未匹配直传
	}
	for _, c := range cases {
		if got := cangbaoCategory(c.in); got != c.want {
			t.Errorf("cangbaoCategory(%q)=%q want %q", c.in, got, c.want)
		}
	}
}
