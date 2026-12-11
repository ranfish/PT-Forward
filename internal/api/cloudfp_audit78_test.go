package api

// §59.676 锚：审计 78 篇（业务链17-CloudFP 与指纹绕过）——V-01/V-04 写链路+
// 审计 / V-02 token 脱敏口径 / V-03 BaseURL scheme 校验〔76 定案 A 口径·
// PT-IDX 自托管兼容〕/ V-05 缓存清理审计+影响行数。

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

func newCF78Env(t *testing.T) (*gorm.DB, *httptest.Server, *httptest.Server, func()) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(t.TempDir()+"/cf78.db"), &gorm.Config{
		Logger: gormlogger.Discard,
	})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := model.AutoMigrate(db); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	ch := NewCloudFPHandler(db, zap.NewNop())
	fh := NewFingerprintHandler(db, zap.NewNop())
	cSrv := httptest.NewServer(http.HandlerFunc(ch.ServeHTTP))
	fSrv := httptest.NewServer(http.HandlerFunc(fh.ServeHTTP))
	al := audit.NewLogger(db, zap.NewNop())
	audit.SetDefault(al)
	actx, acancel := context.WithCancel(context.Background())
	al.Start(actx)
	flush := func() { acancel(); al.Stop(); cSrv.Close(); fSrv.Close() }
	return db, cSrv, fSrv, flush
}

// V-01/V-02/V-03 行为锚：配置更新审计（token 脱敏）+scheme 拦截。
func TestCloudFPAudit78_Config(t *testing.T) {
	db, cSrv, _, flush := newCF78Env(t)
	defer flush()

	// ① 创建配置（token 写入·BaseURL=file → 400 scheme 拦截）
	code, _ := apiCall(t, cSrv, "PUT", "/api/v1/cloud-fp/config",
		map[string]any{"base_url": "file:///etc/passwd", "api_token": "cfpw-abcdef1234567890", "enabled": false})
	if code != 400 {
		t.Errorf("① file scheme 应 400·got %d", code)
	}
	// ①b userinfo 内嵌凭据 → 400（78 复审观察①——审计 detail 凭据面收口）
	code, _ = apiCall(t, cSrv, "PUT", "/api/v1/cloud-fp/config",
		map[string]any{"base_url": "http://user:secret@10.0.0.249:8766", "api_token": "x", "enabled": false})
	if code != 400 {
		t.Errorf("①b userinfo 应 400·got %d", code)
	}
	// ② 合法创建（http+私网=PT-IDX 自托管形态放行）→ 200+审计
	code, out := apiCall(t, cSrv, "PUT", "/api/v1/cloud-fp/config",
		map[string]any{"base_url": "http://10.0.0.249:8766", "api_token": "cfpw-abcdef1234567890", "enabled": false})
	if code != 200 {
		t.Fatalf("② 私网自托管形态应放行·got %d: %v", code, out)
	}
	// ③ 更新（token=*** 保留语义）→ 200+审计
	code, _ = apiCall(t, cSrv, "PUT", "/api/v1/cloud-fp/config",
		map[string]any{"api_token": "***", "enabled": false})
	if code != 200 {
		t.Fatalf("③ 更新 %d", code)
	}

	flush()

	var rows []model.OperationAuditLog
	db.Where("module = ? AND action = ?", "cloud_fp", "update_config").Find(&rows)
	if len(rows) < 2 {
		t.Fatalf("update_config 审计应≥2 行·实 %d", len(rows))
	}
	for _, r := range rows {
		if strings.Contains(r.Detail, "cfpw-abcdef1234567890") {
			t.Fatalf("【严重】审计 detail 泄漏 token 明文: %q", r.Detail)
		}
		if !strings.Contains(r.Detail, "token_changed=") {
			t.Errorf("审计 detail 应含 token_changed 标志·实 %q", r.Detail)
		}
	}
	// ③ 的 token_changed=false（*** 保留语义）
	last := rows[len(rows)-1]
	if !strings.Contains(last.Detail, "token_changed=false") {
		t.Errorf("*** 保留形态应 token_changed=false·实 %q", last.Detail)
	}
}

// V-04/V-05 行为锚：指纹删除 404+审计+缓存清理审计。
func TestFingerprintAudit78_DeleteCache(t *testing.T) {
	db, _, fSrv, flush := newCF78Env(t)
	defer flush()

	// ① 删除不存在 → 404（原裸 Delete 静默成功）
	code, _ := apiCall(t, fSrv, "DELETE", "/api/v1/fingerprints/99999", nil)
	if code != 404 {
		t.Errorf("① 不存在删除应 404·got %d", code)
	}
	// ② 造指纹→删除 → 200+审计（对象摘要）
	db.Create(&model.ContentFingerprint{InfoHash: "aabb00112233445566778899aabb", SiteName: "s78"})
	var fp model.ContentFingerprint
	db.First(&fp, "info_hash = ?", "aabb00112233445566778899aabb")
	code, _ = apiCall(t, fSrv, "DELETE", "/api/v1/fingerprints/"+apItoa(fp.ID), nil)
	if code != 200 {
		t.Fatalf("② 删除存在 %d", code)
	}
	// ③ 缓存清理 → 200+审计
	code, _ = apiCall(t, fSrv, "DELETE", "/api/v1/fingerprints/cache", nil)
	if code != 200 {
		t.Fatalf("③ 清缓存 %d", code)
	}

	flush()

	modActions := map[string]bool{}
	var rows []model.OperationAuditLog
	db.Where("module = ?", "fingerprint").Find(&rows)
	for _, r := range rows {
		modActions[r.Action] = true
	}
	for _, want := range []string{"delete", "clear_cache"} {
		if !modActions[want] {
			t.Errorf("审计缺 %s（实得 %v）", want, modActions)
		}
	}
	// 删除审计对象摘要（站点+hash 截断）
	for _, r := range rows {
		if r.Action == "delete" {
			if !strings.Contains(r.Detail, "s78") || !strings.Contains(r.Detail, "aabb0011") {
				t.Errorf("delete 审计应含对象摘要·实 %q", r.Detail)
			}
			if strings.Contains(r.Detail, "aabb00112233445566778899aabb") {
				t.Errorf("delete 审计 hash 应截断·实 %q", r.Detail)
			}
		}
	}
}

// 静态锚：V-01/V-04 双路由+V-03 三接线+审计形态。
func TestCloudFPAudit78_StaticAnchors(t *testing.T) {
	read := func(p string) string {
		b, err := os.ReadFile(p)
		if err != nil {
			t.Fatalf("read %s: %v", p, err)
		}
		return string(b)
	}
	router := read("../../internal/api/router.go")
	if !strings.Contains(router, "cloudFPHandler := rt.chain(writeLimitMW") {
		t.Error("V-01: cloudFPHandler 应挂 writeLimitMW")
	}
	if !strings.Contains(router, "fingerprintHandler := rt.chain(writeLimitMW") {
		t.Error("V-04: fingerprintHandler 应挂 writeLimitMW")
	}

	handler := read("../../internal/api/cloud_fp_handler.go")
	// V-02：token 脱敏审计
	if !strings.Contains(handler, `auditLog(r, "cloud_fp", "update_config"`) {
		t.Error("V-01/V-02: update_config 审计缺失")
	}
	if !strings.Contains(handler, `auditLog(r, "cloud_fp", "test"`) {
		t.Error("V-01: test 审计缺失")
	}
	// §59.676 附（复审 V-01 残留）：test 审计结果判定后记账（defer 形态+
	// 失败分流——原固定 success）
	if !strings.Contains(handler, `testResult = "fail"`) {
		t.Error("V-01 附: test 失败路径应置 fail（审计结果准确性）")
	}
	// V-03：双点接线（update+test）
	if strings.Count(handler, "middleware.ValidateSafeURL(") < 2 {
		t.Error("V-03: ValidateSafeURL 应双点接线（update+test）")
	}

	svc := read("../../internal/cloudfp/service.go")
	if !strings.Contains(svc, "middleware.ValidateSafeURL(baseURL)") {
		t.Error("V-03: doRequest 消费点应校验（76 教训第三接线点）")
	}

	fh := read("../../internal/api/fingerprint_handler.go")
	for _, action := range []string{`"delete"`, `"clear_cache"`} {
		if !strings.Contains(fh, `auditLog(r, "fingerprint", `+action) {
			t.Errorf("V-04: fingerprint 审计缺 %s", action)
		}
	}
}
