package api

// §59.675 锚：审计 77 篇（业务链16-IYUU 集成与覆盖同步）——V-01 写链路 /
// V-02 审计〔token 脱敏口径〕/ V-03 限速独立错误码 / V-04 触发审计 /
// V-05 定性〔hash 批次只落规模不落值〕。双域名兼容（用户指令：普通
// 2025.iyuu.cn/VIP vip.iyuu.cn——校验层零域名假设）。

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

func newIY77Env(t *testing.T) (*gorm.DB, *httptest.Server, func()) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(t.TempDir()+"/iy77.db"), &gorm.Config{
		Logger: gormlogger.Discard,
	})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := model.AutoMigrate(db); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	h := NewIYUUHandler(db, zap.NewNop(), nil)
	srv := httptest.NewServer(http.HandlerFunc(h.ServeHTTP))
	al := audit.NewLogger(db, zap.NewNop())
	audit.SetDefault(al)
	actx, acancel := context.WithCancel(context.Background())
	al.Start(actx)
	flush := func() { acancel(); al.Stop(); srv.Close() }
	return db, srv, flush
}

// V-02 行为锚：配置变更审计落库（token 脱敏——明文/掩码分离·零凭据暴露）。
func TestIYUUAudit77_ConfigUpdate(t *testing.T) {
	db, srv, flush := newIY77Env(t)
	defer flush()

	// ① 创建配置（token 写入）→ 审计
	code, out := apiCall(t, srv, "PUT", "/api/v1/iyuu/config",
		map[string]any{"token": "abcdefgh12345678", "enabled": true})
	if code != 200 {
		t.Fatalf("① create config %d: %v", code, out)
	}

	// ② 更新（token 传掩码形态=不变更·enabled 切换）→ 审计
	code, _ = apiCall(t, srv, "PUT", "/api/v1/iyuu/config",
		map[string]any{"token": "****", "enabled": false})
	if code != 200 {
		t.Fatalf("② update config %d", code)
	}

	flush()

	// 审计断言：update_config 行存在 + detail 含 token_changed 标志与掩码 + 零明文
	var rows []model.OperationAuditLog
	db.Where("module = ? AND action = ?", "iyuu", "update_config").Find(&rows)
	if len(rows) < 2 {
		t.Fatalf("update_config 审计应≥2 行·实 %d", len(rows))
	}
	for _, r := range rows {
		if !strings.Contains(r.Detail, "token_changed=") || !strings.Contains(r.Detail, "****") {
			t.Errorf("审计 detail 应含 token 脱敏形态·实 %q", r.Detail)
		}
		if strings.Contains(r.Detail, "abcdefgh12345678") {
			t.Fatalf("【严重】审计 detail 泄漏 token 明文: %q", r.Detail)
		}
	}
	// ② 的 token_changed 应为 false（掩码形态不变更）
	last := rows[len(rows)-1]
	if !strings.Contains(last.Detail, "token_changed=false") {
		t.Errorf("掩码形态应 token_changed=false·实 %q", last.Detail)
	}
}

// 静态锚：V-01 路由形态 + V-02 四审计形态 + V-03 错误码族 + V-05 零 hash 值。
func TestIYUUAudit77_StaticAnchors(t *testing.T) {
	read := func(p string) string {
		b, err := os.ReadFile(p)
		if err != nil {
			t.Fatalf("read %s: %v", p, err)
		}
		return string(b)
	}

	router := read("../../internal/api/router.go")
	if !strings.Contains(router, "iyuuHandler := rt.chain(writeLimitMW") {
		t.Error("V-01: iyuuHandler 应挂 writeLimitMW（第八族）")
	}

	handler := read("../../internal/api/iyuu_handler.go")
	// V-02：四审计动作在位
	for _, action := range []string{`"update_config"`, `"sync_sites"`, `"test"`, `"coverage_run"`} {
		if !strings.Contains(handler, `auditLog(r, "iyuu", `+action) {
			t.Errorf("V-02: iyuu 审计缺 %s", action)
		}
	}
	// V-02：双域名零假设（校验层无域名白名单——ValidatePublicURL 是 scheme/IP 层）
	// 审计 detail 用 cfg.BaseURL 实际值（非硬编码）
	if strings.Count(handler, "maskToken(cfg.Token)") < 1 {
		t.Error("V-02: 审计 detail 应用 maskToken（脱敏）")
	}

	// V-03：错误码族（限速 41003+鉴权 41004+上游 41005——复审收紧）
	errorsSrc := read("../../internal/iyuu/errors.go")
	for _, want := range []string{"ErrIYUURateLimited = 41003", "ErrIYUUAuth = 41004", "ErrIYUUServer = 41005"} {
		if !strings.Contains(errorsSrc, want) {
			t.Errorf("V-03: 错误码缺失 %s", want)
		}
	}
	svcSrc := read("../../internal/iyuu/service.go")
	if !strings.Contains(svcSrc, "lastKind = errKindRateLimited") {
		t.Error("V-03: 429/400 分支应标记限速分类")
	}
	if !strings.Contains(svcSrc, "iyuuError(ErrIYUURateLimited, msg, nil)") {
		t.Error("V-03: 限速中止应返回 41003")
	}
	// V-03 收紧：HTTP 状态分类分流（四处状态分支不再裸 41002——
	// Ping/doPostForm/doPostJSON/GetSiteList GET 四路径）
	if strings.Count(svcSrc, "classifyHTTPError(resp.StatusCode") < 4 {
		t.Errorf("V-03: 四处 HTTP 状态分支应走 classifyHTTPError（实 %d）", strings.Count(svcSrc, "classifyHTTPError(resp.StatusCode"))
	}
	if !strings.Contains(svcSrc, "ErrIYUUAuth") || !strings.Contains(svcSrc, "ErrIYUUServer") {
		t.Error("V-03: classifyHTTPError 应含鉴权/上游分流")
	}

	// V-05：批次/条目日志 hash 全值禁用（应截断形态——stamp.go 先例）
	for _, ln := range strings.Split(svcSrc, "\n") {
		if strings.Contains(ln, `zap.String("hash"`) && !strings.Contains(ln, "min(10") {
			t.Errorf("V-05: hash 日志应截断（[:10] 形态）·实 %q", strings.TrimSpace(ln))
		}
	}
}
