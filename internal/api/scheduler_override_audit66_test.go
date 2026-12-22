package api

import (
	"context"
	"strings"
	"testing"

	"github.com/ranfish/pt-forward/internal/model"
	"github.com/ranfish/pt-forward/internal/scheduler"

	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"
)

// V-04：ApplySchedulerOverrides 错误分类——「任务不存在（历史残留）」
// 与「表达式非法」两种处置路径分清（原统一 Warn 排障不可辨）。
func TestApplySchedulerOverrides_Classification_V04(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(t.TempDir()+"/ov66.db"), &gorm.Config{
		Logger: gormlogger.Discard,
	})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := db.AutoMigrate(&model.SchedulerTaskOverride{}); err != nil {
		t.Fatalf("migrate override: %v", err)
	}
	// registry 挂 ping_task/ping_task2——ghost_task 留作历史残留形态
	reg := scheduler.NewRegistry(zap.NewNop())
	for _, n := range []string{"ping_task", "ping_task2"} {
		if err := reg.Register(n, "maintenance", "*/5 * * * *", func(ctx context.Context) error {
			return nil
		}); err != nil {
			t.Fatalf("register %s: %v", n, err)
		}
	}
	db.Create(&model.SchedulerTaskOverride{Name: "ghost_task", Schedule: "0 */5 * * * *"})
	db.Create(&model.SchedulerTaskOverride{Name: "ping_task", Schedule: "not-a-cron"})
	// §59.763: 合法 override 5 位化（原 6 位容错现在非法）
	db.Create(&model.SchedulerTaskOverride{Name: "ping_task2", Schedule: "*/7 * * * *"})

	core, logs := observer.New(zap.WarnLevel)
	ApplySchedulerOverrides(context.Background(), db, reg, zap.New(core))

	entries := logs.TakeAll()
	sawResidue, sawInvalid := false, false
	for _, e := range entries {
		reason, _ := e.ContextMap()["reason"].(string)
		name, _ := e.ContextMap()["name"].(string)
		if strings.Contains(reason, "历史残留") {
			sawResidue = true
			if name != "ghost_task" {
				t.Errorf("V-04: 残留分类应指向 ghost_task，实 %q", name)
			}
		}
		if strings.Contains(reason, "表达式非法") {
			sawInvalid = true
			if name != "ping_task" {
				t.Errorf("V-04: 非法分类应指向 ping_task，实 %q", name)
			}
		}
	}
	if !sawResidue {
		t.Error("V-04: 未捕获「历史残留」分类日志")
	}
	if !sawInvalid {
		t.Error("V-04: 未捕获「表达式非法」分类日志")
	}
	// 合法 override（ping_task2）生效——List 快照里 schedule 已切换
	// §59.759 附三【锚翻转】: display 5 位形态（原期望 normalize 6 位）
	entry, gerr := reg.Get("ping_task2")
	if gerr != nil || entry.Schedule != "*/7 * * * *" {
		t.Errorf("V-04: 合法 override 应生效，实 schedule=%q err=%v", entry.Schedule, gerr)
	}
}
