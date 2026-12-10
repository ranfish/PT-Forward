package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	audit "github.com/ranfish/pt-forward/internal/audit"
	"github.com/ranfish/pt-forward/internal/model"
	"github.com/ranfish/pt-forward/internal/publish"
	"github.com/ranfish/pt-forward/internal/setting"

	"go.uber.org/zap"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"
)

// §59.666 锚：审计 71 篇——V-01 背压接线（PUT 驱动/等待式取槽）/
// V-02 阈值配置模型 / V-03/V-04 校验+错误回传。

func newLifecycle71Env(t *testing.T) (*LifecycleHandler, *gorm.DB, func()) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(t.TempDir()+"/lc71.db"), &gorm.Config{
		Logger: gormlogger.Discard,
	})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := model.AutoMigrate(db); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	al := audit.NewLogger(db, zap.NewNop())
	audit.SetDefault(al)
	actx, acancel := context.WithCancel(context.Background())
	al.Start(actx)
	flush := func() { acancel(); al.Stop() }
	return &LifecycleHandler{db: db, logger: zap.NewNop()}, db, flush
}

func put71(t *testing.T, h *LifecycleHandler, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	w := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodPut, path, strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	h.ServeHTTP(w, r)
	return w
}

// V-01: PUT backpressure → 保存 + 驱动运行中控制器（UpdateConfig 即时生效）。
func TestBackpressurePUTDrivesController_V01(t *testing.T) {
	h, db, flush := newLifecycle71Env(t)
	ctrl := publish.NewBackpressureController(db, publish.DefaultBackpressureConfig(), zap.NewNop())
	h.SetBackpressureController(ctrl)
	defer flush()

	w := put71(t, h, "/api/v1/lifecycle/backpressure", `{"max_concurrent":32,"pause_on_pressure":true}`)
	if w.Code != http.StatusOK {
		t.Fatalf("V-01: PUT 应 200，实 %d: %s", w.Code, w.Body.String())
	}
	// 控制器运行态即时更新（原只写 settings——从未进运行态）
	if got := ctrl.GetConfig().MaxConcurrent; got != 32 {
		t.Errorf("V-01: 控制器 MaxConcurrent 应即时 32，实 %d", got)
	}
	if !ctrl.GetConfig().PauseOnPressure {
		t.Error("V-01: PauseOnPressure 应即时 true")
	}
	// 落库回读
	var s setting.Setting
	db.Where("`key` = ?", "lifecycle_backpressure").First(&s)
	if !strings.Contains(s.Value, `"max_concurrent":32`) {
		t.Errorf("V-01: setting 应落 32，实 %s", s.Value)
	}
	// 审计行（flush 排空后断言——异步通道）
	flush()
	var n int64
	db.Model(&model.OperationAuditLog{}).
		Where("module = ? AND action = ?", "lifecycle", "backpressure_update").Count(&n)
	if n != 1 {
		t.Errorf("V-01: 审计应 1 行，实 %d", n)
	}
}

// V-01: GET backpressure → 控制器真状态（活跃计数真实非 DB 推导）。
func TestBackpressureGETRealStatus_V01(t *testing.T) {
	h, _, _ := newLifecycle71Env(t)
	ctrl := publish.NewBackpressureController(nil, publish.DefaultBackpressureConfig(), zap.NewNop())
	h.SetBackpressureController(ctrl)

	w := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodGet, "/api/v1/lifecycle/backpressure", nil)
	h.ServeHTTP(w, r)
	if w.Code != http.StatusOK {
		t.Fatalf("V-01: GET 应 200，实 %d", w.Code)
	}
	// 默认基线 128（保真——非幻象 5/256 拼装）
	if !strings.Contains(w.Body.String(), `"maxConcurrentPublishes":128`) {
		t.Errorf("V-01: GET 应回真控制器状态（128 基线），实: %s", w.Body.String()[:200])
	}
}

// V-02/V-04: 配置阈值模型（int·0=不启用）+ 边界校验 + 死字段摘除。
func TestLifecycleConfigThresholdModel_V02(t *testing.T) {
	h, db, flush := newLifecycle71Env(t)
	defer flush()

	// ① 阈值写入（原 bool 形态「true」→引擎 parse=0 恒忽略）
	w := put71(t, h, "/api/v1/lifecycle/config", `{"pauseSeeders":8,"deleteSeeders":3,"deleteSeedHours":720}`)
	if w.Code != http.StatusOK {
		t.Fatalf("V-02: 阈值保存应 200，实 %d: %s", w.Code, w.Body.String())
	}
	var s setting.Setting
	db.Where("`key` = ?", "lifecycle.pause_seeders").First(&s)
	if s.Value != "8" {
		t.Errorf("V-02: pause_seeders 应存阈值 8（引擎 parse>0 生效），实 %q", s.Value)
	}

	// ② 边界校验拒
	if w := put71(t, h, "/api/v1/lifecycle/config", `{"pauseSeeders":-1}`); w.Code != http.StatusBadRequest {
		t.Errorf("V-04: 负值应 400，实 %d", w.Code)
	}
	if w := put71(t, h, "/api/v1/lifecycle/config", `{"deleteSeedHours":999999}`); w.Code != http.StatusBadRequest {
		t.Errorf("V-04: 超界应 400，实 %d", w.Code)
	}

	// ③ 死字段（checkInterval/maxConcurrentChecks）——请求含也不再写库
	put71(t, h, "/api/v1/lifecycle/config", `{"checkInterval":"5m","maxConcurrentChecks":10}`)
	var cnt int64
	db.Model(&setting.Setting{}).Where("`key` IN ?", []string{"lifecycle.check_interval", "lifecycle.max_concurrent_checks"}).Count(&cnt)
	if cnt != 0 {
		t.Errorf("V-02: 死字段不应落库，实 %d", cnt)
	}

	// ④ GET 回读阈值 int
	w2 := httptest.NewRecorder()
	r2 := httptest.NewRequest(http.MethodGet, "/api/v1/lifecycle/config", nil)
	h.ServeHTTP(w2, r2)
	if !strings.Contains(w2.Body.String(), `"pauseSeeders":8`) {
		t.Errorf("V-02: GET 应回读阈值 8，实: %s", w2.Body.String())
	}
}

// V-01: 等待式取槽——并发满等待（波次）·站点冷却拒发。
func TestAcquireBackpressureSlotWaves_V01(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(t.TempDir()+"/bp71.db"), &gorm.Config{
		Logger: gormlogger.Discard,
	})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := model.AutoMigrate(db); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	cfg := publish.DefaultBackpressureConfig()
	cfg.MaxConcurrent = 2
	cfg.PauseOnPressure = false
	ctrl := publish.NewBackpressureController(db, cfg, zap.NewNop())
	h := &PublishTorrentsHandler{db: db, logger: zap.NewNop()}
	h.SetBackpressureController(ctrl)

	ctx := context.Background()
	// ① 未满——立即取槽成功
	r1 := h.acquireBackpressureSlot(ctx, "站A")
	if r1 == nil {
		t.Fatal("V-01 ①: 空槽应立即可取")
	}
	r2 := h.acquireBackpressureSlot(ctx, "站B")
	if r2 == nil {
		t.Fatal("V-01 ①: 第二槽应可取（Max=2）")
	}
	// ② 第三站：等待式——异步等槽（另一 goroutine 释放后可取）
	acquired := make(chan func(bool), 1)
	go func() {
		if rel := h.acquireBackpressureSlot(ctx, "站C"); rel != nil {
			acquired <- rel
		} else {
			close(acquired)
		}
	}()
	time.Sleep(150 * time.Millisecond) // 等待方进入等槽循环
	select {
	case <-acquired:
		t.Fatal("V-01 ②: 满槽时不应立即取得（应等待）")
	default:
	}
	r1(true) // 释放一槽
	select {
	case rel, ok := <-acquired:
		if !ok {
			t.Fatal("V-01 ②: 释放后应取到槽（波次语义）")
		}
		rel(true)
	case <-time.After(2 * time.Second):
		t.Fatal("V-01 ②: 释放后 2s 内应取到槽")
	}

	// ③ 站点冷却（连续失败熔断）→ 拒发
	for i := 0; i < 3; i++ {
		ctrl.ReleaseSlot("熔断站", false)
	}
	if rel := h.acquireBackpressureSlot(ctx, "熔断站"); rel != nil {
		t.Error("V-01 ③: 冷却站点应拒发（nil）")
	}

	// ④ nil 控制器零动作（未接线形态）
	h2 := &PublishTorrentsHandler{db: db, logger: zap.NewNop()}
	if rel := h2.acquireBackpressureSlot(ctx, "任意站"); rel == nil {
		t.Error("V-01 ④: 未接线应零动作直通（release 非 nil）")
	}
}
