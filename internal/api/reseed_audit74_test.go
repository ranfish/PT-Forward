package api

// §59.672 锚：审计 74 篇（业务链13-辅种）——V-01 写链路+审计 / V-02 触发
// actor+run 审计 / V-03 删除 404+数值护栏 / V-04 受理语义 / V-05 触发→结果关联。

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	audit "github.com/ranfish/pt-forward/internal/audit"
	"github.com/ranfish/pt-forward/internal/model"
	"github.com/ranfish/pt-forward/internal/reseed"

	"go.uber.org/zap"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"
)

func newRS74Env(t *testing.T) (*ReseedHandler, *gorm.DB, *httptest.Server, func()) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(t.TempDir()+"/rs74.db"), &gorm.Config{
		Logger: gormlogger.Discard,
	})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := model.AutoMigrate(db); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	engine := reseed.NewEngine(db, zap.NewNop())
	// 辅种任务要求 download/master_reseed 角色下载器（ValidateClientRoles）
	db.Create(&model.ClientConfig{ID: 7, Name: "c74", Type: "qb", URL: "http://x", Role: "download"})
	h := NewReseedHandler(engine, zap.NewNop())
	srv := httptest.NewServer(http.HandlerFunc(h.ServeHTTP))
	al := audit.NewLogger(db, zap.NewNop())
	audit.SetDefault(al)
	actx, acancel := context.WithCancel(context.Background())
	al.Start(actx)
	flush := func() { acancel(); al.Stop(); srv.Close() }
	return h, db, srv, flush
}

// V-01/V-02/V-03 行为锚：五主操作审计 + 删除 404 + 数值护栏 + 触发审计。
func TestReseedAudit74_WriteOps(t *testing.T) {
	_, db, srv, flush := newRS74Env(t)
	defer flush()
	do := apiCall

	// ① create → 200 + 审计
	code, out := do(t, srv, "POST", "/api/v1/reseed/tasks", map[string]any{
		"name": "RS74", "enabled": false, "clientIds": "7",
		"sourceSiteIds": "", "targetSiteIds": "", "engineMode": "seed_feature",
	})
	if code != 200 {
		t.Fatalf("① create %d: %v", code, out)
	}
	taskID := out["data"].(map[string]any)["id"].(float64)
	path := "/api/v1/reseed/tasks/" + apItoa(uint(taskID))

	// ② create 数值护栏：scanConcurrency=999 → 400
	code, _ = do(t, srv, "POST", "/api/v1/reseed/tasks", map[string]any{
		"name": "RS74-bad", "scanConcurrency": 999, "engineMode": "seed_feature",
	})
	if code != 400 {
		t.Errorf("② scanConcurrency=999 应 400·got %d", code)
	}

	// ③ update 数值护栏：maxRetries=-1 → 400
	code, _ = do(t, srv, "PUT", path, map[string]any{"maxRetries": -1})
	if code != 400 {
		t.Errorf("③ maxRetries=-1 应 400·got %d", code)
	}

	// ④ update 正常（数值合法）→ 200 + 审计
	code, _ = do(t, srv, "PUT", path, map[string]any{"maxRetries": 5, "scanConcurrency": 8})
	if code != 200 {
		t.Fatalf("④ update %d", code)
	}

	// ⑤ trigger（非 running·enabled=false）→ 200 + trigger 审计
	code, _ = do(t, srv, "POST", path+"/trigger", nil)
	if code != 200 {
		t.Fatalf("⑤ trigger %d", code)
	}

	// ⑥ cancel → 200 + cancel 审计
	code, _ = do(t, srv, "POST", path+"/cancel", nil)
	if code != 200 {
		t.Fatalf("⑥ cancel %d", code)
	}

	// ⑦ delete 不存在 → 404（V-03：原裸 Delete 静默成功）
	code, _ = do(t, srv, "DELETE", "/api/v1/reseed/tasks/99999", nil)
	if code != 404 {
		t.Errorf("⑦ 不存在删除应 404·got %d", code)
	}

	// ⑧ delete 存在 → 200 + 审计
	code, _ = do(t, srv, "DELETE", path, nil)
	if code != 200 {
		t.Fatalf("⑧ delete %d", code)
	}

	flush()

	// 审计断言：create/update/trigger/cancel/delete 五动作落库
	actions := map[string]bool{}
	var rows []model.OperationAuditLog
	db.Where("module = ?", "reseed").Find(&rows)
	for _, r := range rows {
		actions[r.Action] = true
	}
	for _, want := range []string{"create", "update", "trigger", "cancel", "delete"} {
		if !actions[want] {
			t.Errorf("审计缺 %s 行（实得 %v）", want, actions)
		}
	}
}

// 静态锚：V-01 路由形态 + V-02 actor 捕获与 run 审计 + V-04 受理语义文案。
func TestReseedAudit74_StaticAnchors(t *testing.T) {
	read := func(p string) string {
		b, err := os.ReadFile(p)
		if err != nil {
			t.Fatalf("read %s: %v", p, err)
		}
		return string(b)
	}

	router := read("../../internal/api/router.go")
	if !strings.Contains(router, "reseedHandler := rt.chain(writeLimitMW") {
		t.Error("V-01: reseedHandler 应挂 writeLimitMW（写链路）")
	}

	handler := read("../../internal/api/reseed_handler.go")
	// V-02：actor 在 goroutine 前捕获（跨 goroutine 用字符串值）
	if !strings.Contains(handler, "actor := actorFromRequest(r)") {
		t.Error("V-02: 触发应在 goroutine 前捕获操作者")
	}
	// V-02/V-05：run 审计（成功+失败两态·goroutine 内 audit.Log）
	if !strings.Contains(handler, `audit.Log(actor, "reseed", "run", "task"`) {
		t.Error("V-02/V-05: goroutine 内应有 run 审计（操作者+结果摘要）")
	}
	// V-04：受理语义（非立即终态）
	if !strings.Contains(handler, "取消已受理") {
		t.Error("V-04: cancel 应为「已受理」语义文案")
	}
	// V-03：数值护栏双侧接线
	n := strings.Count(handler, "validateReseedNumeric(")
	if n < 3 { // 定义 + create + update
		t.Errorf("V-03: validateReseedNumeric 应双侧接线（定义+2 调用）·实得 %d 处", n)
	}
}
