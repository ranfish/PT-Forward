package rule

import (
	"context"
	"testing"
	"time"

	"go.uber.org/zap"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/ranfish/pt-forward/internal/model"
)

// §59.656 刀3 锚：recordExecution 节流行为。
// 覆盖：①同日同键→repeat_count+1〔不 INSERT 新行〕
//
//	②不同日→INSERT 新行 ③不同键→INSERT 新行
//	④插入的行 repeat_count=1
func TestRecordExecutionThrottle(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(t.TempDir()+"/throttle.db"), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := db.AutoMigrate(&model.RuleExecution{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	executor := NewActionExecutor(db, zap.NewNop())
	input := ActionInput{
		ClientUID: 1,
		InfoHash:  "hash-throttle-test",
		Name:      "test",
		Rule: &model.DeleteRule{
			ID: 1, Alias: "R1", Action: "pause",
		},
		TaskID:   5,
		TaskName: "T1",
	}

	// ① 第一次执行 → INSERT（repeat_count=1）
	executor.recordExecution(context.Background(), input, ActionResultOK, "")
	var count int64
	db.Model(&model.RuleExecution{}).Where("info_hash = ?", "hash-throttle-test").Count(&count)
	if count != 1 {
		t.Fatalf("①首次应 1 行: %d", count)
	}
	var first model.RuleExecution
	db.Where("info_hash = ?", "hash-throttle-test").First(&first)
	if first.RepeatCount != 1 {
		t.Errorf("①首次 repeat_count=1: %d", first.RepeatCount)
	}

	// ② 同日同键再执行 → repeat_count+1（不 INSERT）
	executor.recordExecution(context.Background(), input, ActionResultOK, "")
	db.Model(&model.RuleExecution{}).Where("info_hash = ?", "hash-throttle-test").Count(&count)
	if count != 1 {
		t.Errorf("②同日同键应仍 1 行: %d", count)
	}
	db.Where("info_hash = ?", "hash-throttle-test").First(&first)
	if first.RepeatCount != 2 {
		t.Errorf("②repeat_count 应 2: %d", first.RepeatCount)
	}

	// ③ 同日但不同键（不同 rule_id）→ INSERT 新行
	input2 := input
	input2.Rule = &model.DeleteRule{ID: 2, Alias: "R2", Action: "pause"}
	executor.recordExecution(context.Background(), input2, ActionResultOK, "")
	db.Model(&model.RuleExecution{}).Where("info_hash = ?", "hash-throttle-test").Count(&count)
	if count != 2 {
		t.Errorf("③不同键应 2 行: %d", count)
	}

	// ④ 不同日（手动把已有行时间拨到昨天）→ INSERT 新行
	db.Model(&model.RuleExecution{}).Where("info_hash = ?", "hash-throttle-test").
		Update("created_at", time.Now().AddDate(0, 0, -1))
	executor.recordExecution(context.Background(), input, ActionResultOK, "")
	db.Model(&model.RuleExecution{}).Where("info_hash = ?", "hash-throttle-test").Count(&count)
	if count != 3 {
		t.Errorf("④不同日应 3 行: %d", count)
	}
}
