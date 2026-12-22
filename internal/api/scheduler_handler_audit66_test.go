package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	auditpkg "github.com/ranfish/pt-forward/internal/audit"
	"github.com/ranfish/pt-forward/internal/model"
	"github.com/ranfish/pt-forward/internal/scheduler"

	"go.uber.org/zap"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"
)

// §59.658 锚：审计 66 篇——V-01 调度管理操作审计 / V-03 生效值回显 /
// V-04 override 应用错误分类。

func newSchedulerAudit66Env(t *testing.T) (*SchedulerHandler, *gorm.DB, *scheduler.Registry, func()) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(t.TempDir()+"/sched66.db"), &gorm.Config{
		Logger: gormlogger.Discard,
	})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := model.AutoMigrate(db); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	// 接线 audit 异步通道（§59.656 刀4 归一后的唯一写入口径）
	al := auditpkg.NewLogger(db, zap.NewNop())
	auditpkg.SetDefault(al)
	actx, acancel := context.WithCancel(context.Background())
	al.Start(actx)
	// flushNow: 确定性排空（cancel→flushLoop ctx.Done 分支清 channel
	// 后 flush→Stop wg.Wait 等完成——随后断言 DB 行必在）
	flushNow := func() {
		acancel()
		al.Stop()
	}
	reg := scheduler.NewRegistry(zap.NewNop())
	if err := reg.Register("ping_task", "maintenance", "*/5 * * * *", func(ctx context.Context) error {
		return nil
	}); err != nil {
		t.Fatalf("register: %v", err)
	}
	h := NewSchedulerHandler(reg, db, zap.NewNop())
	return h, db, reg, flushNow
}

func audit66Rows(t *testing.T, db *gorm.DB, action string) int64 {
	t.Helper()
	var n int64
	db.Model(&model.OperationAuditLog{}).
		Where("module = ? AND action = ?", "scheduler", action).Count(&n)
	return n
}

// V-01：pause/resume/trigger/reschedule 四操作均落 operation_audit_logs。
func TestSchedulerOpsAudit_V01(t *testing.T) {
	h, db, _, flushNow := newSchedulerAudit66Env(t)
	do := func(method, path string, body string) {
		w := httptest.NewRecorder()
		var r *http.Request
		if body == "" {
			r = httptest.NewRequest(method, path, nil)
		} else {
			r = httptest.NewRequest(method, path, strings.NewReader(body))
			r.Header.Set("Content-Type", "application/json")
		}
		h.ServeHTTP(w, r)
	}
	do(http.MethodPost, "/api/v1/scheduler/tasks/ping_task/pause", "")
	do(http.MethodPost, "/api/v1/scheduler/tasks/ping_task/resume", "")
	do(http.MethodPost, "/api/v1/scheduler/tasks/ping_task/trigger", "")
	// §59.763: 6 位→5 位（5 位唯一——原 6 位容错输入现在 400 拒不落审计）
	do(http.MethodPut, "/api/v1/scheduler/tasks/ping_task/schedule", `{"schedule":"*/5 * * * *"}`)
	flushNow()
	// 断言四行（trigger 的 detail 含 cost_ms·reschedule 含
	// old/new/effective——审计可追溯操作者与前后状态）
	for _, action := range []string{"task_pause", "task_resume", "task_trigger", "task_reschedule"} {
		if n := audit66Rows(t, db, action); n != 1 {
			t.Errorf("V-01: %s 应落 1 行审计，实 %d", action, n)
		}
	}
	var row model.OperationAuditLog
	db.Where("module = ? AND action = ?", "scheduler", "task_reschedule").First(&row)
	if !strings.Contains(row.Detail, `"old"`) || !strings.Contains(row.Detail, `"effective"`) {
		t.Errorf("V-01/V-04: reschedule 审计应含 old/new/effective，实: %s", row.Detail)
	}
}

// V-03：reschedule 响应回显 normalize 后的实际生效 schedule（原回显
// 用户原始输入——宽松补全改写不可见）。
func TestRescheduleEchoesEffective_V03(t *testing.T) {
	h, db, _, flushNow := newSchedulerAudit66Env(t)
	w := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodPut, "/api/v1/scheduler/tasks/ping_task/schedule",
		strings.NewReader(`{"schedule":"*/5 * * * *"}`))
	r.Header.Set("Content-Type", "application/json")
	h.ServeHTTP(w, r)
	flushNow()
	if w.Code != http.StatusOK {
		t.Fatalf("V-03: 合法改期应 200，实 %d: %s", w.Code, w.Body.String())
	}
	// §59.759 附三【锚翻转】: 响应回显 display 5 位形态（原期望 normalize
	// 6 位——用户定案 cron 统一 5 位；输入 5 位→回显同形自证）
	if !strings.Contains(w.Body.String(), `"schedule":"*/5 * * * *"`) {
		t.Errorf("V-03: 响应应回显生效值 \"*/5 * * * *\"，实: %s", w.Body.String())
	}
	// §59.759 附三【语义翻转】: override 行存 display 5 位形态（原存原始
	// 输入——统一 5 位后 override/registry/回显三者同形；启动恢复读回
	// 走 normalize 兼容）
	var ov model.SchedulerTaskOverride
	db.Where("name = ?", "ping_task").First(&ov)
	if ov.Schedule != "*/5 * * * *" {
		t.Errorf("V-03: override 应存 display 形态，实 %q", ov.Schedule)
	}
}
