package adapter

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/ranfish/pt-forward/internal/model"
	"go.uber.org/zap"
)

// §59.871: rousi 签到——幂等行为四态（首次成功/已签到 400 幂等/网络错误/非签到 400）。
func TestRousiCheckIn(t *testing.T) {
	cases := []struct {
		name    string
		status  int
		body    string
		wantErr bool
	}{
		{"首次签到成功", http.StatusOK, `{"code":0,"data":{"bonus":100,"streak":3}}`, false},
		{"已签到 400 幂等", http.StatusBadRequest, `{"code":1,"message":"今日已签到"}`, false},
		{"API key 失效", http.StatusUnauthorized, `{"code":401,"message":"API Key 无效或已撤销"}`, true},
		{"非签到错误", http.StatusBadRequest, `{"code":2,"message":"参数错误"}`, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/api/points/attendance" {
					t.Errorf("path=%s want /api/points/attendance", r.URL.Path)
				}
				if r.Method != "POST" {
					t.Errorf("method=%s want POST", r.Method)
				}
				if got := r.Header.Get("Authorization"); got == "" {
					t.Error("Authorization 缺失")
				}
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(c.status)
				_, _ = w.Write([]byte(c.body))
			}))
			defer srv.Close()

			doer := &HTTPDoer{Client: srv.Client()}
			a := NewRousiAdapter(doer, zap.NewNop())
			config := &model.SiteConfig{Domain: srv.URL, Passkey: "pgk_test"}
			err := a.CheckIn(context.Background(), config)
			if c.wantErr && err == nil {
				t.Fatal("应返回错误")
			}
			if !c.wantErr && err != nil {
				t.Fatalf("应成功（幂等）: %v", err)
			}
		})
	}
}

// TestRousiCheckInCapable: RousiAdapter 实现 CheckInCapable 接口。
func TestRousiCheckInCapable(t *testing.T) {
	a := NewRousiAdapter(nil, zap.NewNop())
	if _, ok := interface{}(a).(model.CheckInCapable); !ok {
		t.Error("RousiAdapter 应实现 CheckInCapable 接口")
	}
}
