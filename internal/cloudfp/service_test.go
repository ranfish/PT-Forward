package cloudfp

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/ranfish/pt-forward/internal/model"
	"go.uber.org/zap"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// 审计 51 锚：doRequest 读上限截断+残余排空（连接复用语义）+上限常量。
// （51 篇三发现精读核验：V-01/V-03/V-02 Close/重放子项销案——本锚只锁
// 新发现「读满上限未排空」的修复形态。）

func newTestService(t *testing.T, srv *httptest.Server) *Service {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(t.TempDir()+"/cloudfp-test.db"), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	if err := db.AutoMigrate(&model.CloudFPConfig{}, &model.CloudFPMatch{}, &model.CloudFPDeleteReport{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	// 配置 BaseURL（doRequest 从 getBaseURL 起步——First(&cfg, 1) 单行配置）
	if err := db.Create(&model.CloudFPConfig{ID: 1, BaseURL: srv.URL}).Error; err != nil {
		t.Fatalf("seed config: %v", err)
	}
	svc := NewService(db, zap.NewNop())
	svc.client = srv.Client()
	return svc
}

// B1：读上限截断——2 MiB 响应读 1 MiB 封顶（上限语义保留）+完整流程不挂
// （排空让服务端写完不阻塞——不排空形态下 Close 前服务端 write 阻塞）。
func TestAudit51_B1_RespBodyCapAndDrain(t *testing.T) {
	big := bytes.Repeat([]byte("x"), 2*1024*1024) // 2 MiB > 1 MiB 上限

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(big)
	}))
	defer srv.Close()

	svc := newTestService(t, srv)

	start := time.Now()
	respBody, err := svc.doRequest(context.Background(), http.MethodGet, "/api/echo", nil)
	elapsed := time.Since(start)

	if err != nil {
		t.Fatalf("B1: 大响应应成功读取: %v", err)
	}
	if len(respBody) != maxRespBodySize {
		t.Errorf("B1: 响应应截断到上限 %d·got %d", maxRespBodySize, len(respBody))
	}
	if elapsed > 10*time.Second {
		t.Errorf("B1: 排空后流程应顺畅完成·挂起形态 %v", elapsed)
	}
}

// B2：小响应不受影响（正常路径回归——<上限零排空分支）。
func TestAudit51_B2_SmallResp(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer srv.Close()

	svc := newTestService(t, srv)
	respBody, err := svc.doRequest(context.Background(), http.MethodGet, "/api/echo", nil)
	if err != nil {
		t.Fatalf("B2: %v", err)
	}
	if string(respBody) != `{"ok":true}` {
		t.Errorf("B2: 小响应应原样返回·got %s", respBody)
	}
}

// B3：5xx retry 重放复核（51 篇 V-02 子项核验正确——锚固化防回退：
// POST body 在重试时重置·第二轮成功）。
func TestAudit51_B3_RetryBodyReplay(t *testing.T) {
	var calls int
	var lastBody string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		body, _ := io.ReadAll(r.Body)
		lastBody = string(body)
		if calls == 1 {
			w.WriteHeader(500) // 首轮 500 → 触发 retry
			return
		}
		w.WriteHeader(200)
	}))
	defer srv.Close()

	svc := newTestService(t, srv)
	payload := []byte(`{"fingerprint":"abc"}`)
	_, err := svc.doRequest(context.Background(), http.MethodPost, "/api/fp", payload)

	if err != nil {
		t.Fatalf("B3: 第二轮应成功: %v", err)
	}
	if calls != 2 {
		t.Fatalf("B3: 应恰好 2 次调用（1+1 retry）·got %d", calls)
	}
	if lastBody != string(payload) {
		t.Errorf("B3: retry 时 body 应重放原值·got %q", lastBody)
	}
}
