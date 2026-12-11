package api

// §59.677 锚：审计 79 篇（业务链18-PTGen 元数据增强）——V-01 writeLimitMW+
// 审计 / V-02 endpoint scheme 校验〔76 定案 A·行内 key 拆分后校验〕 /
// V-03 retainDays 护栏 / V-04 查询词截断 / V-05 定性〔独立 key 兜底基建核查〕。

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	audit "github.com/ranfish/pt-forward/internal/audit"
	"github.com/ranfish/pt-forward/internal/model"

	"go.uber.org/zap"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"
)

func newPG79Env(t *testing.T) (*gorm.DB, *httptest.Server, func()) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(t.TempDir()+"/pg79.db"), &gorm.Config{
		Logger: gormlogger.Discard,
	})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := model.AutoMigrate(db); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	// Provider 带一个不可达端点（查询走 fail 路径——审计成败分流验证）。
	// settingsRepo 用 nil：handler 内部自建 Provider（provider 字段私有）——
	// 端点经 DB settings 注入（queryRemote 兜底链）。
	h := NewPTGenHandler(db, zap.NewNop(), nil)
	db.Exec("INSERT OR REPLACE INTO system_settings (key, value) VALUES ('ptgen_endpoints', 'http://203.0.113.1:1')")
	srv := httptest.NewServer(http.HandlerFunc(h.ServeHTTP))
	al := audit.NewLogger(db, zap.NewNop())
	audit.SetDefault(al)
	actx, acancel := context.WithCancel(context.Background())
	al.Start(actx)
	flush := func() { acancel(); al.Stop(); srv.Close() }
	return db, srv, flush
}

// V-01/V-03 行为锚：查询审计〔成败分流〕+retainDays 护栏+清理审计。
func TestPTGenAudit79_QueryAndCache(t *testing.T) {
	db, srv, flush := newPG79Env(t)
	defer flush()

	// ① 查询（不可达端点→fail 审计）
	code, _ := apiCall(t, srv, "POST", "/api/v1/ptgen/query", map[string]any{"query": "tt1234567"})
	if code != 502 {
		t.Logf("① 查询 fail 路径 got %d（502 预期——不可达端点）", code)
	}
	// ② retainDays 超限 → 400
	code, _ = apiCall(t, srv, "DELETE", "/api/v1/ptgen/cache?retainDays=999", nil)
	if code != 400 {
		t.Errorf("② retainDays=999 应 400·got %d", code)
	}
	// ③ 合法清理 → 200+审计
	code, _ = apiCall(t, srv, "DELETE", "/api/v1/ptgen/cache?retainDays=30", nil)
	if code != 200 {
		t.Fatalf("③ 清理 %d", code)
	}

	flush()

	modActions := map[string]string{} // action → result
	var rows []model.OperationAuditLog
	db.Where("module = ?", "ptgen").Find(&rows)
	for _, r := range rows {
		modActions[r.Action] = r.Result
	}
	if modActions["query"] != "fail" {
		t.Errorf("① 查询失败审计应 result=fail·实 %v（78 残留同型——成败分流）", modActions)
	}
	if modActions["clean_cache"] != "success" {
		t.Errorf("③ 清理审计应 success·实 %v", modActions)
	}
	// 查询审计 detail 截断形态（32+...）
	for _, r := range rows {
		if r.Action == "query" && !strings.Contains(r.Detail, "tt1234567") {
			t.Errorf("query 审计应含查询词·实 %q", r.Detail)
		}
	}
}

// 静态锚：V-01 路由+审计形态+V-02 校验+V-03 护栏+V-05 基建。
func TestPTGenAudit79_StaticAnchors(t *testing.T) {
	read := func(p string) string {
		b, err := os.ReadFile(p)
		if err != nil {
			t.Fatalf("read %s: %v", p, err)
		}
		return string(b)
	}
	router := read("../../internal/api/router.go")
	if !strings.Contains(router, "ptgenHandler := rt.chain(writeLimitMW") {
		t.Error("V-01: ptgenHandler 应挂 writeLimitMW（第十族）")
	}

	handler := read("../../internal/api/ptgen_handler.go")
	for _, want := range []string{`auditLog(r, "ptgen", "query"`, `auditLog(r, "ptgen", "clean_cache"`, `queryResult = "fail"`, "retainDays 超出范围"} {
		if !strings.Contains(handler, want) {
			t.Errorf("锚缺失 %q", want)
		}
	}

	provider := read("../../internal/ptgen/provider.go")
	// V-02：queryEndpoint 消费点校验（拆分后纯 endpoint——行内 key 剥离）
	if !strings.Contains(provider, "middleware.ValidateSafeURL(endpoint)") {
		t.Error("V-02: queryEndpoint 应校验 endpoint（拆分后）")
	}
	// V-05：独立 key 兜底基建（ptgen_api_key 兜底 + 行内优先兼容形态）
	if !strings.Contains(provider, "'ptgen_api_key'") {
		t.Error("V-05: 独立 key 兜底基建缺失")
	}
	// V-05：key 不入日志（错误消息只含 endpoint——| 拆分后 key 已剥离）
	if strings.Contains(provider, `zap.String("key"`) || strings.Contains(provider, `zap.String("api_key"`) {
		t.Error("V-05: key 不应入日志字段")
	}

	errorsSrc := read("../../internal/ptgen/errors.go")
	if !strings.Contains(errorsSrc, "ErrPTGenEndpoint = 45002") {
		t.Error("V-02: endpoint 拒绝独立错误码 45002 缺失")
	}
}
