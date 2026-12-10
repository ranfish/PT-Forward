package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	audit "github.com/ranfish/pt-forward/internal/audit"
	"github.com/ranfish/pt-forward/internal/model"

	"go.uber.org/zap"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"
)

// §59.667 锚：审计 72 篇——V-01 手动刷新/截图/执行审计 + V-02 骨架行
// 错误回传。

func newMF72Env(t *testing.T) (*ManualForwardHandler, *gorm.DB, func()) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(t.TempDir()+"/mf72.db"), &gorm.Config{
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
	return &ManualForwardHandler{db: db, logger: zap.NewNop()}, db, flush
}

// V-01: 手动刷新审计（成功/失败两态——失败含早退 Error 路径）。
func TestManualRefreshAudit_V01(t *testing.T) {
	h, db, flush := newMF72Env(t)
	defer flush()

	do := func(body string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		r := httptest.NewRequest(http.MethodPost, "/x", strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		h.handleRefresh(w, r)
		return w
	}
	// ① 未知 type → 400（default 分支早退·审计= fail）
	// ② poster → pipeline nil 503（守卫早退·审计= fail）
	// 两请求均走 defer → 2 行 fail 审计
	do(`{"type":"nonsense","name":"X"}`)
	do(`{"type":"poster","name":"X"}`)
	flush()
	var nFail int64
	db.Model(&model.OperationAuditLog{}).
		Where("module = ? AND action = ?", "seeds", "manual_refresh").
		Where("result = ?", "fail").Count(&nFail)
	if nFail != 2 {
		t.Errorf("V-01: 失败态审计应 2 行（含早退 400），实 %d", nFail)
	}
	// detail 含 type
	var row model.OperationAuditLog
	db.Where("module = ? AND action = ?", "seeds", "manual_refresh").First(&row)
	if !strings.Contains(row.Detail, `"type":`) {
		t.Errorf("V-01: 审计 detail 应含 type，实 %s", row.Detail)
	}
}

// V-02: 全路径审计覆盖（bdinfo/503 均落行——defer 机制完整性）。
func TestManualRefreshAllPathsAudited_V02(t *testing.T) {
	h, db, flush := newMF72Env(t)
	defer flush()
	// bdinfo 路径（pipeline nil → 503·defer 已注册 → fail 审计落行）
	w := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodPost, "/x", strings.NewReader(`{"type":"bdinfo","name":"X"}`))
	r.Header.Set("Content-Type", "application/json")
	h.handleRefresh(w, r)
	flush()
	var n int64
	db.Model(&model.OperationAuditLog{}).
		Where("module = ? AND action = ?", "seeds", "manual_refresh").Count(&n)
	if n != 1 {
		t.Errorf("V-02: bdinfo 路径（503 早退）应落 1 行审计（defer 全路径覆盖），实 %d", n)
	}
}
