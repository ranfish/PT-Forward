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
	// V-02：公共拆分校验单点（parseEndpointLine——queryEndpoint+englishname 双路径）
	if !strings.Contains(provider, "func parseEndpointLine(") {
		t.Error("V-02 附: parseEndpointLine 公共单点缺失（双消费路径复用）")
	}
	if !strings.Contains(provider, "middleware.ValidateSafeURL(endpoint)") {
		t.Error("V-02: parseEndpointLine 应校验 endpoint（拆分后）")
	}
	// V-02 附（复审泄漏①）：queryRemote 日志净化（clean 值——非原始行）
	if !strings.Contains(provider, `zap.String("endpoint", clean)`) {
		t.Error("V-02 附泄漏①: queryRemote 日志应记净化 endpoint（原 |key 全值）")
	}
	// V-02 附（复审泄漏②）：cspt 失败错误脱敏（底层错误——无 URL）
	if !strings.Contains(provider, "sanitizeURLError79(err)") {
		t.Error("V-02 附泄漏②: cspt 失败应 sanitizeURLError79（token-in-URL 脱敏）")
	}
	if !strings.Contains(provider, "return ue.Err") {
		t.Error("V-02 附泄漏②: sanitizeURLError79 应剥离 URL（url.Error.Err）")
	}
	// V-02 附（复审泄漏③）：45002 消息不回填 endpoint 全值
	if strings.Contains(provider, "endpoint %s 被安全策略拒绝") {
		t.Error("V-02 附泄漏③: 拒绝消息不应回填 endpoint 全值（userinfo 入日志）")
	}
	// V-02 附（复审 V-02 残留）：englishname 复用校验
	english := read("../../internal/ptgen/englishname.go")
	if !strings.Contains(english, "parseEndpointLine(endpointLine, p.apiKey)") {
		t.Error("V-02 附残留: QueryIMDbForEnglish 应复用 parseEndpointLine（第二条路径）")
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
