package api

import (
	"context"
	"net/http"
	"net/http/httptest"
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

// §59.662 锚：审计 70 篇——V-01 复检后物化重算 / V-02 审计 /
// V-03 事务保存 / V-04 pattern 上限 / V-05 频控。

func newAudit70DB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(t.TempDir()+"/a70.db"), &gorm.Config{
		Logger: gormlogger.Discard,
	})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := model.AutoMigrate(db); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return db
}

func wire70Audit(t *testing.T, db *gorm.DB) func() {
	t.Helper()
	al := audit.NewLogger(db, zap.NewNop())
	audit.SetDefault(al)
	actx, acancel := context.WithCancel(context.Background())
	al.Start(actx)
	return func() { acancel(); al.Stop() }
}

// V-01：复检实态变化（cleared）→ 物化重算（快照状态不再残留
// forbidden——原依赖 Sweep 24h 兜底）。
func TestNoTransferReapplyReclassifies_V01(t *testing.T) {
	db := newAudit70DB(t)
	h := &PublishTorrentsHandler{db: db, logger: zap.NewNop()}

	db.Create(&model.TorrentSnapshot{Hash: "h70", ClientUID: 1, Name: "n70", SavePath: "/p70",
		Size: 1, State: "seeding", Progress: 1, IsHidden: false, Status: "forbidden"})
	meta := model.TorrentMetadata{InfoHash: "h70", SiteName: "s70", Title: "T70", Flags: `["禁转"]`}
	db.Create(&meta)

	// 站方标记消失→cleared→flags 清空+重算
	action := h.applyNoTransferResult(context.Background(), &meta, nil, nil)
	if action != "cleared" {
		t.Fatalf("V-01: 应 cleared，实 %q", action)
	}
	var m model.TorrentMetadata
	db.Where("info_hash = ?", "h70").First(&m)
	if m.Flags != "[]" {
		t.Errorf("V-01: flags 应清空，实 %q", m.Flags)
	}
	var snap model.TorrentSnapshot
	db.Where("hash = ?", "h70").First(&snap)
	if snap.Status == "forbidden" {
		t.Error("V-01: 复检 cleared 后快照状态不得残留 forbidden（原 24h 兜底滞后）")
	}
}

// V-02/V-04：合规规则审计+pattern 上限。
func TestComplianceAuditAndPatternCap_V02V04(t *testing.T) {
	db := newAudit70DB(t)
	flush := wire70Audit(t, db)
	h := &ComplianceHandler{db: db, logger: zap.NewNop()}

	// ① pattern 超长 → 400（V-04）
	{
		w := httptest.NewRecorder()
		r := httptest.NewRequest(http.MethodPost, "/api/v1/compliance/rules",
			strings.NewReader(`{"rule_type":"forbidden_keyword","pattern":"`+strings.Repeat("x", 201)+`","scope":"share"}`))
		r.Header.Set("Content-Type", "application/json")
		h.handleCreate(w, r)
		if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "pattern 过长") {
			t.Errorf("V-04: 超长 pattern 应 400，实 %d: %s", w.Code, w.Body.String())
		}
	}
	// ② 创建 → 审计（V-02）
	{
		w := httptest.NewRecorder()
		r := httptest.NewRequest(http.MethodPost, "/api/v1/compliance/rules",
			strings.NewReader(`{"rule_type":"forbidden_keyword","pattern":"禁转词","scope":"share"}`))
		r.Header.Set("Content-Type", "application/json")
		h.handleCreate(w, r)
		if w.Code != http.StatusOK {
			t.Fatalf("V-02: 创建应 200，实 %d: %s", w.Code, w.Body.String())
		}
	}
	// ③ 删除 → 审计（V-02）
	{
		var rule model.ComplianceRule
		db.Where("pattern = ?", "禁转词").First(&rule)
		w := httptest.NewRecorder()
		r := httptest.NewRequest(http.MethodDelete, "/api/v1/compliance/rules/1", nil)
		h.handleDelete(w, r)
		if w.Code != http.StatusOK {
			t.Fatalf("V-02: 删除应 200，实 %d: %s", w.Code, w.Body.String())
		}
	}
	flush()
	for _, action := range []string{"rule_create", "rule_delete"} {
		var n int64
		db.Model(&model.OperationAuditLog{}).
			Where("module = ? AND action = ?", "compliance", action).Count(&n)
		if n != 1 {
			t.Errorf("V-02: compliance/%s 应落 1 行审计，实 %d", action, n)
		}
	}
}

// V-03/V-02：复检配置事务保存（两键齐落）+审计。
func TestNoTransferRecheckConfigSave_V03(t *testing.T) {
	db := newAudit70DB(t)
	flush := wire70Audit(t, db)
	h := &PublishTorrentsHandler{db: db, logger: zap.NewNop()}

	w := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodPut, "/x",
		strings.NewReader(`{"enabled":true,"schedule":"0 5 * * *"}`))
	r.Header.Set("Content-Type", "application/json")
	h.handleNoTransferRecheckConfigSave(w, r)
	flush()
	if w.Code != http.StatusOK {
		t.Fatalf("V-03: 保存应 200，实 %d: %s", w.Code, w.Body.String())
	}
	// 两键齐落（事务原子性的事后可观测面）
	for _, k := range []string{"no_transfer_recheck_enabled", "no_transfer_recheck_schedule"} {
		var n int64
		db.Model(&model.PublishSetting{}).Where("key = ?", k).Count(&n)
		if n != 1 {
			t.Errorf("V-03: 键 %s 应在（原逐键非事务可半落），实 %d", k, n)
		}
	}
	var n2 int64
	db.Model(&model.OperationAuditLog{}).
		Where("module = ? AND action = ?", "seeds", "no_transfer_recheck_config").Count(&n2)
	if n2 != 1 {
		t.Errorf("V-02: 配置保存应落审计，实 %d", n2)
	}
}

// V-05：手动触发 60s 频控。
func TestNoTransferRecheckCooldown_V05(t *testing.T) {
	db := newAudit70DB(t)
	h := &PublishTorrentsHandler{db: db, logger: zap.NewNop()}
	h.noTransferRecheck.mu.Lock()
	h.noTransferRecheck.lastRunAt = time.Now()
	h.noTransferRecheck.mu.Unlock()

	w := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodPost, "/x", nil)
	h.handleNoTransferRecheckRun(w, r)
	if w.Code != http.StatusTooManyRequests {
		t.Errorf("V-05: 冷却窗口内应 429，实 %d: %s", w.Code, w.Body.String())
	}
}
