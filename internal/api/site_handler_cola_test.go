package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/ranfish/pt-forward/internal/model"
)

// §59.838 附: 可乐 API Key 探活锚——必须走 Domain（www 主机）的
// GET /api/v1/me/stats + X-API-Key，且按错误信封区分 Key 无效与 scope 不足。
func TestSiteTestAPIKeyAuth_ColaOpenAPI(t *testing.T) {
	cases := []struct {
		name       string
		status     int
		body       string
		retryAfter string
		wantOK     bool
		wantText   []string
	}{
		{
			name:   "200 成功",
			status: http.StatusOK,
			body:   `{"user":{"id":907,"username":"ranfish"},"seeding":217}`,
			wantOK: true, wantText: []string{"/api/v1/me/stats"},
		},
		{
			name:   "401 Key 无效",
			status: http.StatusUnauthorized,
			body:   `{"error":{"code":"invalid_credentials","message":"bad key"}}`,
			wantOK: false, wantText: []string{"401", "invalid_credentials", "bad key"},
		},
		{
			name:   "403 scope 不足",
			status: http.StatusForbidden,
			body:   `{"error":{"code":"api_key_scope_denied","message":"this API key lacks the read scope"}}`,
			wantOK: false, wantText: []string{"read scope", "api_key_scope_denied"},
		},
		{
			name:   "403 账号权限不足",
			status: http.StatusForbidden,
			body:   `{"error":{"code":"permission_denied","message":"member.basic required"}}`,
			wantOK: false, wantText: []string{"permission_denied", "权限不足"},
		},
		{
			name:       "429 限流",
			status:     http.StatusTooManyRequests,
			body:       `{"error":{"code":"rate_limited","message":"too many requests"}}`,
			retryAfter: "30",
			wantOK:     false, wantText: []string{"429", "Retry-After: 30"},
		},
		{
			name:   "503 服务不可用",
			status: http.StatusServiceUnavailable,
			body:   `{"error":{"code":"service_unavailable","message":"upstream down"}}`,
			wantOK: false, wantText: []string{"HTTP 503", "service_unavailable"},
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodGet {
					t.Errorf("method=%s want GET", r.Method)
				}
				if r.URL.Path != "/api/v1/me/stats" {
					t.Errorf("path=%s want /api/v1/me/stats", r.URL.Path)
				}
				if got := r.Header.Get("X-API-Key"); got != "rcapi_test" {
					t.Errorf("X-API-Key=%q", got)
				}
				for _, h := range []string{"Cookie", "Authorization", "Origin"} {
					if got := r.Header.Get(h); got != "" {
						t.Errorf("%s should be empty, got %q", h, got)
					}
				}
				if c.retryAfter != "" {
					w.Header().Set("Retry-After", c.retryAfter)
				}
				w.WriteHeader(c.status)
				_, _ = w.Write([]byte(c.body))
			}))
			defer srv.Close()

			h := &SiteHandler{}
			s := &model.Site{
				Domain:    srv.URL,
				BaseURL:   "http://api.colapt.invalid",
				Framework: "cola",
				AuthType:  "apikey",
				APIKey:    "rcapi_test",
			}
			ok, msg := h.testAPIKeyAuth(context.Background(), srv.Client(), s)
			if ok != c.wantOK {
				t.Fatalf("ok=%v want %v, msg=%s", ok, c.wantOK, msg)
			}
			for _, text := range c.wantText {
				if !strings.Contains(msg, text) {
					t.Errorf("msg=%q should contain %q", msg, text)
				}
			}
		})
	}
}

func TestSiteTestAPIKeyAuth_ColaAltDomainOverridesDomain(t *testing.T) {
	var hit bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hit = true
		if r.Header.Get("X-API-Key") != "rcapi_test" {
			t.Errorf("X-API-Key=%q", r.Header.Get("X-API-Key"))
		}
		_, _ = w.Write([]byte(`{"user":{"username":"ranfish"}}`))
	}))
	defer srv.Close()

	h := &SiteHandler{}
	s := &model.Site{
		Domain:    "https://www.colapt.invalid",
		BaseURL:   "http://api.colapt.invalid",
		Framework: "cola",
		AuthType:  "apikey",
		APIKey:    "rcapi_test",
	}
	ok, msg := h.testAPIKeyAuthWithBaseURL(context.Background(), srv.Client(), s, srv.URL)
	if !ok || !hit {
		t.Fatalf("ok=%v hit=%v msg=%s", ok, hit, msg)
	}
}
