package adapter

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/ranfish/pt-forward/internal/model"
	"go.uber.org/zap"
)

// §59.870: FetchUserStats 字段名映射锚（防笔误再犯——seed_count/bonus
// 对齐 API 实测键名）+ CheckIn 幂等行为三态。
func TestCangbaoFetchUserStatsFieldMapping(t *testing.T) {
	// API 实测响应形态（/api/me 真实键名）
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true,"data":{"user":{"username":"ranfish","uploaded":91326383963735,"downloaded":571154776,"ratio":159897.786,"seed_count":1906,"bonus":92016059.61,"level":"元老用户"}}}`))
	}))
	defer srv.Close()

	doer := &HTTPDoer{Client: srv.Client()}
	a := NewCangbaoAdapter(doer, zap.NewNop())
	config := &model.SiteConfig{Domain: srv.URL, APIKey: "cbg_test"}
	stats, err := a.FetchUserStats(context.Background(), config)
	if err != nil {
		t.Fatalf("FetchUserStats: %v", err)
	}
	// §59.870: 六断言——字段名映射（防 seeding/bonus 笔误再犯）
	if stats.Username != "ranfish" {
		t.Errorf("Username=%q", stats.Username)
	}
	if stats.UploadBytes != 91326383963735 {
		t.Errorf("UploadBytes=%d", stats.UploadBytes)
	}
	if stats.SeedingCount != 1906 {
		t.Errorf("SeedingCount=%d（seed_count 键名映射——API 键非 seeding）", stats.SeedingCount)
	}
	if stats.BonusPoints != 92016059.61 {
		t.Errorf("BonusPoints=%f（bonus 键名映射）", stats.BonusPoints)
	}
	if stats.UserClass != "元老用户" {
		t.Errorf("UserClass=%q", stats.UserClass)
	}
	if stats.Ratio != 159897.786 {
		t.Errorf("Ratio=%f", stats.Ratio)
	}
}

func TestCangbaoCheckIn(t *testing.T) {
	cases := []struct {
		name     string
		body     string
		wantErr  bool
	}{
		{"首次签到", `{"ok":true,"data":{"bonus":50,"streak":7}}`, false},
		{"已签到幂等", `{"ok":false,"error":"今天已经签到过了"}`, true},
		{"网络错误", ``, true}, // 空响应→解析失败
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/api/checkin" {
					t.Errorf("path=%s want /api/checkin", r.URL.Path)
				}
				if r.Method != "POST" {
					t.Errorf("method=%s want POST", r.Method)
				}
				if got := r.Header.Get("Authorization"); got != "Bearer cbg_test" {
					t.Errorf("Authorization=%q", got)
				}
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(c.body))
			}))
			defer srv.Close()

			doer := &HTTPDoer{Client: srv.Client()}
			a := NewCangbaoAdapter(doer, zap.NewNop())
			config := &model.SiteConfig{Domain: srv.URL, APIKey: "cbg_test"}
			err := a.CheckIn(context.Background(), config)
			if c.wantErr && err == nil {
				t.Fatal("应返回错误")
			}
			if !c.wantErr && err != nil {
				t.Fatalf("应成功: %v", err)
			}
		})
	}
}

// TestCangbaoCheckInCapable: CangbaoAdapter 实现 CheckInCapable 接口。
func TestCangbaoCheckInCapable(t *testing.T) {
	a := NewCangbaoAdapter(nil, zap.NewNop())
	if _, ok := interface{}(a).(model.CheckInCapable); !ok {
		t.Error("CangbaoAdapter 应实现 CheckInCapable 接口")
	}
}
