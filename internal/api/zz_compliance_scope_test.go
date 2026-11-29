package api

// §59.606 专项锚（api 侧）: 写入门收窄+测试接口拒绝+share 罩辅种回归。
// handleCreate 对 scope=download 400（案 B 关门）·handleTest 对 download
// 显式拒绝（原落 default 被当 share 测试——语义误导）·CheckWithTask 的
// share 规则辅种拦截照旧（收窄不碰检查链的回归证明）。

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"

	"go.uber.org/zap"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/ranfish/pt-forward/internal/compliance"
	"github.com/ranfish/pt-forward/internal/model"
)

func scopeNarrowDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open("file::memory:"), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	if err := model.AutoMigrate(db); err != nil {
		t.Fatal(err)
	}
	return db
}

func doComplianceReq(t *testing.T, h *ComplianceHandler, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	var req *http.Request
	if body != "" {
		req = httptest.NewRequest(method, path, bytes.NewBufferString(body))
		req.Header.Set("Content-Type", "application/json")
	} else {
		req = httptest.NewRequest(method, path, nil)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	return w
}

// 锚3（端到端·关门）: handleCreate 对 download 400·对 share 200。
func TestComplianceCreate_DownloadRejected(t *testing.T) {
	db := scopeNarrowDB(t)
	h := NewComplianceHandler(db, zap.NewNop())

	// download 拒绝（案 B 关门）
	w := doComplianceReq(t, h, http.MethodPost, "/api/v1/compliance/rules",
		`{"rule_type":"adult","pattern":"测试词","scope":"download"}`)
	if w.Code != http.StatusBadRequest {
		t.Errorf("scope=download 应 400: got %d", w.Code)
	}

	// share 照常（对照）
	w = doComplianceReq(t, h, http.MethodPost, "/api/v1/compliance/rules",
		`{"rule_type":"adult","pattern":"测试词X","scope":"share"}`)
	if w.Code != http.StatusOK {
		t.Errorf("scope=share 应 200: got %d body=%s", w.Code, w.Body.String())
	}
	var count int64
	db.Model(&model.ComplianceRule{}).Where("pattern = ?", "测试词X").Count(&count)
	if count != 1 {
		t.Errorf("share 规则应入库: count=%d", count)
	}
}

// 锚4（测试接口诚实化）: handleTest 对 download 显式 400（原被当 share 测）。
func TestComplianceTest_DownloadRejected(t *testing.T) {
	db := scopeNarrowDB(t)
	checker := compliance.NewChecker(db, zap.NewNop())
	h := NewComplianceHandler(db, zap.NewNop())
	h.SetChecker(checker)

	w := doComplianceReq(t, h, http.MethodPost, "/api/v1/compliance/test",
		`{"title":"某标题","scope":"download"}`)
	if w.Code != http.StatusBadRequest {
		t.Errorf("test scope=download 应 400: got %d", w.Code)
	}
	// share 对照（default 分支照常）
	w = doComplianceReq(t, h, http.MethodPost, "/api/v1/compliance/test",
		`{"title":"某标题","scope":"share"}`)
	if w.Code != http.StatusOK {
		t.Errorf("test scope=share 应 200: got %d", w.Code)
	}
}

// 锚5（回归·收窄不碰检查链）: share 规则经 CheckWithTask 在辅种场景照常
// 拦截——31 条 builtin 全 share 的现状行为锁定（§59.606 明确「不动」项）。
func TestComplianceReseedGate_UnchangedAfterNarrow(t *testing.T) {
	db := scopeNarrowDB(t)
	if err := db.Create(&model.ComplianceRule{
		RuleType: model.RuleTypeAdult, Pattern: "雪月风花禁词锚", Scope: model.ScopeShare, Source: "user",
	}).Error; err != nil {
		t.Fatal(err)
	}
	checker := compliance.NewChecker(db, zap.NewNop())

	task := &model.ReseedTask{}
	r := checker.CheckWithTask(context.Background(), "含雪月风花禁词锚的标题", task)
	if r == nil || r.Passed {
		t.Errorf("share 规则在辅种场景应照常拦截: %+v", r)
	}
	// 干净标题对照
	r2 := checker.CheckWithTask(context.Background(), "干净标题", task)
	if r2 == nil || !r2.Passed {
		t.Errorf("干净标题应放行: %+v", r2)
	}
}

// 锚6（静态·白名单登记制）: handleCreate 源码不含 ScopeDownload case
// （防将来白名单悄悄加回而锚矩阵未同步——源码扫描形态·§59.546 先例）。
func TestComplianceCreate_WhitelistNoDownload(t *testing.T) {
	src, err := os.ReadFile("compliance_handler.go")
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if !bytes.Contains(src, []byte("invalid scope")) {
		t.Fatal("未找到 scope 校验段（文件结构变化·锚需更新）")
	}
	// scope case 行不允许出现 ScopeDownload
	for _, line := range bytes.Split(src, []byte("\n")) {
		l := bytes.TrimSpace(line)
		if bytes.Contains(l, []byte("case model.Scope")) && bytes.Contains(l, []byte("ScopeDownload")) {
			t.Fatalf("handleCreate/handleTest scope case 不应含 ScopeDownload: %s", l)
		}
	}
}
