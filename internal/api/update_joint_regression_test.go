package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// ===== §59.759 联合回归锚（刀A-F 组合面） =====

// J1 锚：手动链防降级门——删 tag 回退后 API 直调 POST 旧版本被拒。
// 场景：current=v0.0.1985、latest（fake release）=v0.0.1980（回退）——
// §59.688 version 确认通过（确认==release）但 isNewer=false → 400 拒。
func TestHandleUpdate_RejectDowngrade(t *testing.T) {
	h, _ := newUpdateTestHandler(t)
	h.version = "v0.0.1985"

	// fake release：latest 回退到低于 current 的版本
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"tag_name":"v0.0.1980","prerelease":false,` +
			`"assets":[{"name":"pt-forward-linux-amd64","browser_download_url":"http://example.com/b"}]}`))
	}))
	defer srv.Close()
	orig := githubAPI
	githubAPI = srv.URL
	defer func() { githubAPI = orig }()

	// version 确认字段==release.TagName（§59.688 过），但降级（isNewer 不过）
	body := `{"version":"v0.0.1980"}`
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/system/update", strings.NewReader(body))
	h.handleUpdate(w, req)

	resp := w.Result()
	if resp.StatusCode != http.StatusBadRequest {
		t.Errorf("降级更新应 400 拒, got %d", resp.StatusCode)
	}
	if !strings.Contains(w.Body.String(), "不高于当前") {
		t.Errorf("应含防降级语义, body: %s", w.Body.String())
	}
}
