package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/ranfish/pt-forward/internal/adapter"
	"github.com/ranfish/pt-forward/internal/model"
	"github.com/ranfish/pt-forward/internal/site"
	"go.uber.org/zap"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

// §59.867: O-2074/2075 闭环锚——后端 stats 同步降级 HTTP 三态行为
// （site_handler_crud.go handleSyncSiteStats）：
//   ① statsSync 未注入 → 503；
//   ② 同步失败+站点行在 → **200+syncWarning 降级**（部分同步失败不拦响应——
//      站点数据仍返回·warning 携带原因）；
//   ③ 同步失败+站点行不在 → 502。
// 全 sqlite+httptest 驱动·零外网（BaseURL 空 → 本地「unsupported protocol
// scheme」即时失败——不拨号）。
func TestHandleSyncSiteStats_DegradedHTTP(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.AutoMigrate(&model.Site{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	siteRepo := site.NewRepository(db)

	// 站点行：BaseURL 空 → GenericAdapter FetchUserStats 的
	// pageURL=""+"/index.php" → Client.Do 本地 scheme 错（不拨号·确定性失败）
	if err := db.Create(&model.Site{ID: 1, Name: "测试站", Domain: "t.example.com",
		BaseURL: "", Framework: "nexusphp", Enabled: true}).Error; err != nil {
		t.Fatalf("seed site: %v", err)
	}

	doPost := func(h *SiteHandler) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/sites/1/stats", nil)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		return w
	}

	// ① statsSync 未注入 → 503（服务未初始化防御）
	h1 := NewSiteHandler(siteRepo, zap.NewNop(), db)
	w := doPost(h1)
	if w.Code != http.StatusServiceUnavailable {
		t.Errorf("① statsSync nil 应 503，实际 %d: %s", w.Code, w.Body.String())
	}

	// ② 同步失败+站点行在 → 200+syncWarning（降级——本锚核心）
	h2 := NewSiteHandler(siteRepo, zap.NewNop(), db)
	factory := adapter.NewFactory(zap.NewNop(), nil)
	h2.SetStatsSync(site.NewStatsSyncService(context.Background(), db, factory, zap.NewNop()))
	w = doPost(h2)
	if w.Code != http.StatusOK {
		t.Errorf("② 部分同步失败应 200 降级，实际 %d: %s", w.Code, w.Body.String())
	}
	body := w.Body.String()
	if !strings.Contains(body, "syncWarning") {
		t.Errorf("② 降级响应应含 syncWarning 键: %s", body)
	}
	if !strings.Contains(body, "测试站") {
		t.Errorf("② 降级响应应仍返回站点数据: %s", body)
	}

	// ③ 同步失败+站点行不在（id=999）→ 502
	req := httptest.NewRequest(http.MethodPost, "/api/v1/sites/999/stats", nil)
	w = httptest.NewRecorder()
	h2.ServeHTTP(w, req)
	if w.Code != http.StatusBadGateway {
		t.Errorf("③ 站点行不在应 502，实际 %d: %s", w.Code, w.Body.String())
	}
}

// §59.867: 正常态锚——同步成功路径（httptest 假 stats 端点）→ 200 无
// syncWarning 键。与 ② 对偶（降级 vs 正常的键存在性分界）。
func TestHandleSyncSiteStats_NormalNoWarning(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.AutoMigrate(&model.Site{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	siteRepo := site.NewRepository(db)

	// httptest 假站点服务端（nexusphp userdetails 形态最小页）
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`<html>userdetails.php?id=1  Uploaded 1.00 TB  Downloaded 100.00 GB  Ratio 10.00</html>`))
	}))
	defer srv.Close()

	if err := db.Create(&model.Site{ID: 2, Name: "正常站", Domain: "n.example.com",
		BaseURL: srv.URL, Framework: "nexusphp", Enabled: true}).Error; err != nil {
		t.Fatalf("seed site: %v", err)
	}

	h := NewSiteHandler(siteRepo, zap.NewNop(), db)
	factory := adapter.NewFactory(zap.NewNop(), nil)
	h.SetStatsSync(site.NewStatsSyncService(context.Background(), db, factory, zap.NewNop()))

	req := httptest.NewRequest(http.MethodPost, "/api/v1/sites/2/stats", nil)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("正常同步应 200，实际 %d: %s", w.Code, w.Body.String())
	}
	if strings.Contains(w.Body.String(), "syncWarning") {
		t.Errorf("正常响应不得含 syncWarning 键: %s", w.Body.String())
	}
}
