package api

// §59.671 锚：审计 73 篇（业务链12-自动发布）——V-01 写链路+审计 /
// V-02 marshal 显式+删除 404+重试审计 / V-03 reason code / V-04 错误闭环 /
// V-05 FinishedAt 时序。

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	audit "github.com/ranfish/pt-forward/internal/audit"
	"github.com/ranfish/pt-forward/internal/model"

	"go.uber.org/zap"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"
)

func newAP73Env(t *testing.T) (*AutoPublishHandler, *gorm.DB, *httptest.Server, func()) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(t.TempDir()+"/ap73.db"), &gorm.Config{
		Logger: gormlogger.Discard,
	})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := model.AutoMigrate(db); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	db.Create(&model.ClientConfig{ID: 7, Name: "c7", Type: "qb", URL: "http://x"})
	h := NewAutoPublishHandler(db, zap.NewNop())
	srv := httptest.NewServer(http.HandlerFunc(h.ServeHTTP))
	al := audit.NewLogger(db, zap.NewNop())
	audit.SetDefault(al)
	actx, acancel := context.WithCancel(context.Background())
	al.Start(actx)
	flush := func() { acancel(); al.Stop(); srv.Close() }
	return h, db, srv, flush
}

// V-01/V-02 行为锚：四写操作审计落库 + 删除 404 语义。
func TestAutoPublishAudit73_WriteOpsAudit(t *testing.T) {
	_, db, srv, flush := newAP73Env(t)
	defer flush()

	do := apiCall73

	// ① create → 200 + 审计 create 行
	code, out := do(t, srv, "POST", "/api/v1/publish/auto-publish/tasks",
		map[string]any{"name": "A73", "enabled": true, "client_uid": 7,
			"save_path": "/PT73", "target_sites": []string{"站A"}})
	if code != 200 {
		t.Fatalf("① create %d: %v", code, out)
	}
	taskID := out["data"].(map[string]any)["id"].(float64)
	path := "/api/v1/publish/auto-publish/tasks/" + apItoa(uint(taskID))

	// ② update（走 target_sites marshal 显式检查路径）→ 200 + 审计 update 行
	code, _ = do(t, srv, "PUT", path, map[string]any{"target_sites": []string{"站B"}, "rule_ids": []int{1, 2}})
	if code != 200 {
		t.Fatalf("② update %d", code)
	}

	// ③ delete 不存在 ID → 404（V-02：原裸 Delete 静默成功）
	code, _ = do(t, srv, "DELETE", "/api/v1/publish/auto-publish/tasks/99999", nil)
	if code != 404 {
		t.Errorf("③ 不存在删除应 404·got %d", code)
	}

	// ④ retry：先造记录（done 态可重试）→ 重试 → 审计 retry 行（detail 含旧状态）
	rec := &model.AutoPublishRecord{TaskID: uint(taskID), ClientUID: 7, SavePath: "/PT73",
		Name: "簇73", InfoHash: "ih73", Status: "done"}
	db.Create(rec)
	code, _ = do(t, srv, "POST", "/api/v1/publish/auto-publish/records/"+apItoa(rec.ID)+"/retry", nil)
	if code != 200 {
		t.Fatalf("④ retry %d", code)
	}

	// ⑤ delete 存在 → 200 + 审计 delete 行
	code, _ = do(t, srv, "DELETE", path, nil)
	if code != 200 {
		t.Fatalf("⑤ delete %d", code)
	}

	flush()

	// 审计断言：create/update/delete/retry 四行（module=auto_publish）
	actions := map[string]bool{}
	var rows []model.OperationAuditLog
	db.Where("module = ?", "auto_publish").Find(&rows)
	for _, r := range rows {
		actions[r.Action] = true
	}
	for _, want := range []string{"create", "update", "delete", "retry"} {
		if !actions[want] {
			t.Errorf("审计缺 %s 行（实得 actions=%v）", want, actions)
		}
	}
	// retry detail 含旧状态（可追溯）
	for _, r := range rows {
		if r.Action == "retry" && !strings.Contains(r.Detail, "done") {
			t.Errorf("retry 审计 detail 应含旧状态 done·实 %q", r.Detail)
		}
	}
}

// V-05 行为锚：recordSiteDetail 每站时序戳（finished_at 非零+序列化入 detail）。
func TestAutoPublishAudit73_SiteDetailFinishedAt(t *testing.T) {
	_, db, _, flush := newAP73Env(t)
	defer flush()

	rec := &model.AutoPublishRecord{TaskID: 1, ClientUID: 7, SavePath: "/p", Name: "x",
		InfoHash: "ih", Status: "publishing"}
	db.Create(rec)

	recordSiteDetail(db, rec, autoPublishSiteDetail{Site: "站A", Status: "pushed", Reason: "ok"}, zap.NewNop())
	recordSiteDetail(db, rec, autoPublishSiteDetail{Site: "站B", Status: "failed", Reason: "err"}, zap.NewNop())

	var after model.AutoPublishRecord
	db.First(&after, rec.ID)
	if !strings.Contains(after.Detail, "finished_at") {
		t.Fatalf("detail 应含 finished_at·实 %q", after.Detail)
	}
	if strings.Contains(after.Detail, `"finished_at":"0001-01-01"`) {
		t.Errorf("finished_at 不应为零值（时序戳防御失效）: %q", after.Detail)
	}
}

// V-03/V-01/V-02/V-04 静态锚：源码形态锁定（TestNoBarePublishStatusList 先例——
// 防回归退化：管道静默丢弃/裸 Updates/前缀漂移）。
func TestAutoPublishAudit73_StaticAnchors(t *testing.T) {
	read := func(p string) string {
		b, err := os.ReadFile(p)
		if err != nil {
			t.Fatalf("read %s: %v", p, err)
		}
		return string(b)
	}

	// V-01：路由挂 writeLimitMW（不回退 rateLimitMW）
	router := read("../../internal/api/router.go")
	if !strings.Contains(router, "autoPublishAPI := rt.chain(writeLimitMW") {
		t.Error("V-01: autoPublishAPI 应挂 writeLimitMW（写链路）")
	}

	// V-02：marshal 静默丢弃形态禁用（`b, _ := json.Marshal` 零出现）
	handler := read("../../internal/api/auto_publish_handler.go")
	if strings.Contains(handler, "b, _ := json.Marshal") {
		t.Error("V-02: marshal 静默丢弃形态复活（b, _ := json.Marshal）")
	}

	// V-03：reason code 前缀在位（busy_deferred/transient_fetch/missing_async）
	worker := read("../../internal/api/auto_publish_worker.go")
	for _, prefix := range []string{"busy_deferred:", "transient_fetch:", "missing_async:"} {
		if !strings.Contains(worker, prefix) {
			t.Errorf("V-03: reason code 前缀缺失 %q", prefix)
		}
	}
	// 旧文案形态退役（防双轨并存）
	if strings.Contains(worker, `"missing async: "`) || strings.Contains(worker, `"transient: "`) {
		t.Error("V-03: 旧文案形态未退役（missing async:/transient:）")
	}

	// V-04：updateStatus/recordSiteDetail 的 Updates 带错误接收（形态锚——
	// `Updates(...)` 后无 `.Error` 接收即裸调用）。
	// §59.832 刀B：重试收敛为 dbpkg.RetryOnce 闭包形态——`.Error` 在闭包
	// return 行接收、经 RetryOnce 返回值检查（断言字面量随形态后继）。
	if !strings.Contains(worker, `Updates(updates).Error`) {
		t.Error("V-04: updateStatus 的 Updates 应带 .Error 检查（§59.832 刀B 闭包形态）")
	}
	stamp := read("../../internal/api/auto_publish_stamp.go")
	if !strings.Contains(stamp, `"detail": rec.Detail, "updated_at": time.Now()}).Error`) {
		t.Error("V-04: recordSiteDetail 的 Updates 应带 .Error 检查（§59.832 刀B 闭包形态）")
	}
}

func apiCall73(t *testing.T, srv *httptest.Server, method, path string, body any) (int, map[string]any) {
	t.Helper()
	return apiCall(t, srv, method, path, body)
}

var _ = time.Now // 保留 time import（静态锚场景备用）
