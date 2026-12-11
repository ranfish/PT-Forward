package api

// §59.674 锚：审计 76 篇（业务链15-CookieCloud）——V-01 内置端点公共限流 /
// V-02 管理写链路 / V-03 零暴露定性 / V-04 静默 DB 修复〔含复审漏检的 :62
// saveErr 误用〕 / V-05 SSRF 边界（复用 ValidatePublicURL）。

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

func newCC76Env(t *testing.T) (*gorm.DB, *httptest.Server, func()) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(t.TempDir()+"/cc76.db"), &gorm.Config{
		Logger: gormlogger.Discard,
	})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := model.AutoMigrate(db); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	h := NewCookieCloudHandler(db, zap.NewNop())
	srv := httptest.NewServer(http.HandlerFunc(h.ServeHTTP))
	al := audit.NewLogger(db, zap.NewNop())
	audit.SetDefault(al)
	actx, acancel := context.WithCancel(context.Background())
	al.Start(actx)
	flush := func() { acancel(); al.Stop(); srv.Close() }
	return db, srv, flush
}

// V-05 行为锚：SSRF 边界（localhost/私网拒绝·写入口拦截）。
func TestCookieCloudAudit76_SSRF(t *testing.T) {
	_, srv, flush := newCC76Env(t)
	defer flush()

	// ① localhost → 400
	code, out := apiCall(t, srv, "PUT", "/api/v1/cookiecloud/config",
		map[string]any{"mode": "remote", "serverUrl": "http://localhost:6789", "uuid": "u", "password": "p"})
	if code != 400 {
		t.Errorf("① localhost 应 400·got %d: %v", code, out)
	}
	// ② 私网 IP → 400
	code, _ = apiCall(t, srv, "PUT", "/api/v1/cookiecloud/config",
		map[string]any{"mode": "remote", "serverUrl": "http://192.168.1.1:6789", "uuid": "u", "password": "p"})
	if code != 400 {
		t.Errorf("② 私网 IP 应 400·got %d", code)
	}
	// ③ metadata 地址 → 400
	code, _ = apiCall(t, srv, "PUT", "/api/v1/cookiecloud/config",
		map[string]any{"mode": "remote", "serverUrl": "http://169.254.169.254/latest/meta-data", "uuid": "u", "password": "p"})
	if code != 400 {
		t.Errorf("③ metadata 应 400·got %d", code)
	}
	// ④ 非 http scheme → 400
	code, _ = apiCall(t, srv, "PUT", "/api/v1/cookiecloud/config",
		map[string]any{"mode": "remote", "serverUrl": "file:///etc/passwd", "uuid": "u", "password": "p"})
	if code != 400 {
		t.Errorf("④ file scheme 应 400·got %d", code)
	}
	// ⑤ builtin 模式无 URL → 不受 SSRF 拦（200——配置创建成功）
	code, out = apiCall(t, srv, "PUT", "/api/v1/cookiecloud/config",
		map[string]any{"mode": "builtin", "uuid": "u76", "password": "p"})
	if code != 200 {
		t.Errorf("⑤ builtin 应 200·got %d: %v", code, out)
	}
}

// 静态锚：V-01/V-02 路由形态 + V-04 静默修复形态 + V-05 校验接线。
func TestCookieCloudAudit76_StaticAnchors(t *testing.T) {
	read := func(p string) string {
		b, err := os.ReadFile(p)
		if err != nil {
			t.Fatalf("read %s: %v", p, err)
		}
		return string(b)
	}

	router := read("../../internal/api/router.go")
	// V-01：内置端点挂公共限流
	if !strings.Contains(router, `rt.publicRateLimitMW(rt.cookiecloudServer)`) {
		t.Error("V-01: /cookiecloud/* 内置端点应挂 publicRateLimitMW")
	}
	// V-02：管理接口挂 writeLimitMW
	if !strings.Contains(router, "cookiecloudHandler := rt.chain(writeLimitMW") {
		t.Error("V-02: cookiecloudHandler 应挂 writeLimitMW")
	}

	sync := read("../../internal/cookiecloud/sync.go")
	// V-04：saveErr 误用形态禁用（`; err != nil` 判错变量——复审漏检的 :62）
	if strings.Contains(sync, "saveErr := s.db.Save(history).Error; err != nil") ||
		strings.Contains(sync, "saveErr := s.db.Create(history).Error; err != nil") {
		t.Error("V-04: saveErr 变量误用形态存在（判 err 不判 saveErr）")
	}
	// V-04：裸 Save/Create 归零（行尾直接换行——无 .Error 接收）
	for _, pat := range []string{"\n\ts.db.Save(history)\n", "\n\ts.db.Create(history)\n"} {
		if strings.Contains(sync, pat) {
			t.Errorf("V-04: 裸 Save/Create 形态存在: %q", strings.TrimSpace(pat))
		}
	}

	server := read("../../internal/cookiecloud/server.go")
	if !strings.Contains(server, `Update("last_encrypted", req.Encrypted).Error; uerr != nil`) {
		t.Error("V-04: server.go last_encrypted Update 应带错误检查")
	}

	handler := read("../../internal/api/cookiecloud_handler.go")
	// V-05：skip 注释退役+双点接线（update 入口+test 兜底）
	if strings.Contains(handler, "skip SSRF validation") {
		t.Error("V-05: skip SSRF 注释应退役")
	}
	if strings.Count(handler, "middleware.ValidatePublicURL(") < 2 {
		t.Error("V-05: ValidatePublicURL 应双点接线（update 入口+test 兜底）")
	}
}
