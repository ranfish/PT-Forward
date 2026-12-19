package api

// §59.678 锚：审计 80 篇（业务链19-图床与截图资产）——V-01 writeLimitMW+
// 审计 / V-02 凭据标志+err 收敛 / V-03 downloadURL scheme 校验〔76 定案 A〕/
// V-04 健康 unhealthy 标记+test 审计 / V-05 applied 语义。

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	audit "github.com/ranfish/pt-forward/internal/audit"
	"github.com/ranfish/pt-forward/internal/imagehost"
	"github.com/ranfish/pt-forward/internal/model"
	"github.com/ranfish/pt-forward/internal/setting"

	"go.uber.org/zap"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"
)

func newIH80Env(t *testing.T) (*gorm.DB, *httptest.Server, func()) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(t.TempDir()+"/ih80.db"), &gorm.Config{
		Logger: gormlogger.Discard,
	})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := db.AutoMigrate(&setting.Setting{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	if err := db.AutoMigrate(&model.OperationAuditLog{}); err != nil {
		t.Fatalf("migrate audit: %v", err)
	}
	settingsRepo := setting.NewRepository(db)
	mgr := imagehost.NewManager(zap.NewNop())
	h := NewImageHostHandler(mgr, settingsRepo, zap.NewNop())
	srv := httptest.NewServer(http.HandlerFunc(h.ServeHTTP))
	al := audit.NewLogger(db, zap.NewNop())
	audit.SetDefault(al)
	actx, acancel := context.WithCancel(context.Background())
	al.Start(actx)
	flush := func() { acancel(); al.Stop(); srv.Close() }
	return db, srv, flush
}

// V-01/V-02/V-05 行为锚：PUT 审计〔凭据零明文〕+applied 语义+test 收敛。
func TestImageHostAudit80_PutAudit(t *testing.T) {
	db, srv, flush := newIH80Env(t)
	defer flush()

	// ① PUT 凭据+默认（fresh manager 无 pixhost 注册——applied=false
	// pending 语义：期望值落库+重启/凭证后生效〔§59.167 终案语义〕）
	code, out := apiCall(t, srv, "PUT", "/api/v1/settings/image-host",
		map[string]any{"default": "pixhost", "agsvpt_email": "u80@x.com", "agsvpt_password": "pw80-secret"})
	if code != 200 {
		t.Fatalf("① PUT %d: %v", code, out)
	}
	data := out["data"].(map[string]any)
	if data["default_applied"] != false {
		t.Errorf("① fresh manager 无注册应 applied=false（pending 语义·V-05）·实 %v", data["default_applied"])
	}

	// ② PUT 默认未注册 host（agsvpt 无凭证→GetHost 失败→applied=false）
	code, out = apiCall(t, srv, "PUT", "/api/v1/settings/image-host",
		map[string]any{"default": "nonexistent"})
	if code != 200 {
		t.Fatalf("② PUT %d", code)
	}
	data = out["data"].(map[string]any)
	if data["default_applied"] != false {
		t.Errorf("② 未注册应 applied=false（pending 语义·V-05）·实 %v", data["default_applied"])
	}

	// ③ test 未配置 host → 400 收敛文案（无 err.Error() 透传）
	code, out = apiCall(t, srv, "POST", "/api/v1/settings/image-host/test",
		map[string]any{"host": "nonexistent"})
	if code != 400 {
		t.Fatalf("③ test %d", code)
	}
	if msg, _ := out["message"].(string); strings.Contains(msg, "nonexistent") || strings.Contains(msg, "err") {
		t.Errorf("③ 错误响应不应透传 err 细节·实 %q（V-02/V-04 收敛）", msg)
	}

	flush()

	// 审计断言：update_config 落库+凭据零明文
	var rows []model80
	db.Raw("SELECT action, detail, result FROM operation_audit_logs WHERE module = ?", "image_host").Scan(&rows)
	if len(rows) < 1 {
		t.Fatalf("update_config 审计应落库·实 0")
	}
	credRowFound := false
	for _, r := range rows {
		if r.Action != "update_config" {
			continue
		}
		if strings.Contains(r.Detail, "pw80-secret") || strings.Contains(r.Detail, "u80@x.com") {
			t.Fatalf("【严重】审计 detail 泄漏凭据: %q", r.Detail)
		}
		// ① 凭据行的标志断言（② 只传 default——区分）
		if strings.Contains(r.Detail, "agsvpt_password_set=true") {
			credRowFound = true
		}
	}
	if !credRowFound {
		t.Errorf("① 凭据 PUT 审计应含 password_set=true·实得 %d 行（查第一条）", len(rows))
		if len(rows) > 0 {
			t.Logf("首行 detail: %q", rows[0].Detail)
		}
	}
}

type model80 struct {
	Action string
	Detail string
	Result string
}

// V-02 残留行为锚：agsvpt_password 经敏感键登记后——通用设置 GET/列表
// 均不回显明文（80 复审探针实证收口）。
func TestImageHostAudit80_SensitiveKeyGuard(t *testing.T) {
	db, srv, flush := newIH80Env(t)
	defer flush()

	// 先经图床 PUT 写入密码（合法路径）
	_, _ = apiCall(t, srv, "PUT", "/api/v1/settings/image-host",
		map[string]any{"agsvpt_password": "SECRET_PW_80"})

	// 直接读 DB 确认已落库（设置确实存在）
	var val string
	db.Raw("SELECT value FROM system_settings WHERE key = 'agsvpt_password'").Scan(&val)
	if val != "SECRET_PW_80" {
		t.Fatalf("密码应已落库·实 %q", val)
	}

	// 通用设置 handler 验证（同一 DB 的 settings handler）
	sh := NewSettingsHandler(setting.NewRepository(db), zap.NewNop())
	shSrv := httptest.NewServer(http.HandlerFunc(sh.ServeHTTP))
	defer shSrv.Close()
	_ = shSrv

	// 单键 GET → 403/掩码（敏感键禁读）
	code, out := apiCall(t, shSrv, "GET", "/api/v1/settings/agsvpt_password", nil)
	_ = code
	// 敏感键可能 403 禁读或 200 但值被掩码——检查任一形态不泄漏
	if d, ok := out["data"].(map[string]any); ok {
		if v, _ := d["value"].(string); v == "SECRET_PW_80" {
			t.Fatalf("【严重】单键 GET 回显密码明文（V-02 残留——敏感键登记失效）")
		}
	}

	// 列表 → 不含明文密码
	code, out = apiCall(t, shSrv, "GET", "/api/v1/settings", nil)
	_ = code
	if out2, err := json.Marshal(out); err == nil {
		if strings.Contains(string(out2), "SECRET_PW_80") {
			t.Fatalf("【严重】设置列表回显密码明文")
		}
	}
}

// 静态锚：V-01 路由+审计形态+V-03 校验+V-04 收敛+V-05 语义。
func TestImageHostAudit80_StaticAnchors(t *testing.T) {
	read := func(p string) string {
		b, err := os.ReadFile(p)
		if err != nil {
			t.Fatalf("read %s: %v", p, err)
		}
		return string(b)
	}
	router := read("../../internal/api/router.go")
	if !strings.Contains(router, "imageHostHandler := rt.chain(writeLimitMW") {
		t.Error("V-01: imageHostHandler 应挂 writeLimitMW（第十一族）")
	}

	handler := read("../../internal/api/image_host_handler.go")
	for _, want := range []string{
		`auditLog(r, "image_host", "update_config"`,
		`auditLog(r, "image_host", "test"`,
		`testResult = "fail"`,
		"default_applied",               // V-05
		"请查看服务端日志",                      // V-02/V-04 err 收敛
		`healthMap[name] = "unhealthy"`, // V-04
	} {
		if !strings.Contains(handler, want) {
			t.Errorf("锚缺失 %q", want)
		}
	}
	// V-02：err.Error() 拼接形态禁用（Error(w, ..., "...: "+err.Error())——
	// 注释中的「原 +err.Error() 透传」是修复说明不算——按行首判定代码形态）
	for _, ln := range strings.Split(handler, "\n") {
		trimmed := strings.TrimSpace(ln)
		if strings.HasPrefix(trimmed, "//") {
			continue
		}
		if strings.Contains(ln, `+err.Error()`) {
			t.Errorf("V-02/V-04: err.Error() 透传代码形态: %q", trimmed)
		}
	}

	host := read("../../internal/imagehost/host.go")
	if !strings.Contains(host, "middleware.ValidateSafeURL(url)") {
		t.Error("V-03: downloadURL 应校验 url（scheme 面）")
	}
}

// §59.752/V-1894-03 锚：pixhost_domain 非法值——400+审计 fail+detail 含
// 被拒取值+零写入（校验前移 V-1894-02：default/strategy 不落库）。
func TestImageHostAudit1894_InvalidPixhostDomain(t *testing.T) {
	db, srv, flush := newIH80Env(t)

	// 预置既有值（校验前移后应零写入——原值不变）。
	preCtx := context.Background()
	if err := db.Where("key = ?", "image_host_strategy").Delete(&setting.Setting{}).Error; err != nil {
		t.Fatalf("clean: %v", err)
	}

	// 非法 pixhost_domain + 合法 default/strategy——整体 400。
	code, out := apiCall(t, srv, "PUT", "/api/v1/settings/image-host",
		map[string]any{"default": "pixhost", "strategy": "screenshot", "pixhost_domain": "bogus"})
	if code != 400 {
		t.Fatalf("非法值应 400, got %d: %v", code, out)
	}

	// V-1894-02: 零写入——strategy 不得落库（校验在写之前）。
	var cnt int64
	db.Model(&setting.Setting{}).Where("key = ?", "image_host_strategy").Count(&cnt)
	if cnt != 0 {
		t.Errorf("校验失败应零写入: image_host_strategy 已落库（校验顺序缺陷）")
	}
	_ = preCtx

	// V-1894-01: 审计 fail + detail 含被拒取值（flush 同款：Stop 后落库）。
	flush()
	var logs []model.OperationAuditLog
	db.Where("module = ? AND action = ?", "image_host", "update_config").Find(&logs)
	if len(logs) == 0 {
		t.Fatalf("应有审计记录")
	}
	last := logs[len(logs)-1]
	if last.Result != "fail" {
		t.Errorf("非法值审计应 fail, got %q（V-1894-01：原恒 success）", last.Result)
	}
	if !strings.Contains(last.Detail, "pixhost_domain=bogus") {
		t.Errorf("审计 detail 应含被拒取值: %q", last.Detail)
	}
}

// §59.752/V-1894-03 锚：合法 pixhost_domain——200+落库+审计 success+detail。
func TestImageHostAudit1894_ValidPixhostDomain(t *testing.T) {
	db, srv, flush := newIH80Env(t)

	code, out := apiCall(t, srv, "PUT", "/api/v1/settings/image-host",
		map[string]any{"pixhost_domain": "to-only"})
	if code != 200 {
		t.Fatalf("合法值应 200, got %d: %v", code, out)
	}

	var s setting.Setting
	if err := db.Where("key = ?", "image_host_pixhost_domain").First(&s).Error; err != nil {
		t.Fatalf("应落库: %v", err)
	}
	if s.Value != "to-only" {
		t.Errorf("落库值: got %q", s.Value)
	}

	flush()
	var logs []model.OperationAuditLog
	db.Where("module = ? AND action = ?", "image_host", "update_config").Find(&logs)
	if len(logs) == 0 {
		t.Fatalf("应有审计记录")
	}
	last := logs[len(logs)-1]
	if last.Result != "success" {
		t.Errorf("合法值审计应 success, got %q", last.Result)
	}
	if !strings.Contains(last.Detail, "pixhost_domain=to-only") {
		t.Errorf("审计 detail 应含取值: %q", last.Detail)
	}
}
