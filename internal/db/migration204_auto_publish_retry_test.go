package db

import (
	"testing"

	"github.com/ranfish/pt-forward/internal/model"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// §59.689 锚：migration204 三列（重试计数持久化根基）+幂等+默认 0
// （=存量回填 A：老失败不自动重试·只有新失败走自动重试）。
func TestMigration204_AutoPublishRetryColumns(t *testing.T) {
	gormDB, err := gorm.Open(sqlite.Open("file:m204_test?mode=memory&cache=shared"), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := gormDB.AutoMigrate(&model.AutoPublishRecord{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	// 迁移前列不存在——补一个存量行（回填 A 验证：默认 0）
	if err := gormDB.Exec(
		`INSERT INTO auto_publish_records (task_id, client_uid, save_path, name, status, created_at, updated_at)
		 VALUES (1, 1, '/p', '存量簇', 'failed', datetime('now'), datetime('now'))`).Error; err != nil {
		t.Fatalf("seed: %v", err)
	}

	// ① 跑 204：三列加上+存量默认 0（注册表直调）
	var m204 *Migration
	for i := range registeredMigrations {
		if registeredMigrations[i].Version == 204 {
			m204 = &registeredMigrations[i]
			break
		}
	}
	if m204 == nil {
		t.Fatal("migration204 未注册")
	}
	if err := m204.Up(gormDB); err != nil {
		t.Fatalf("run 204: %v", err)
	}
	var cnt int64
	gormDB.Raw(`SELECT COUNT(*) FROM pragma_table_info('auto_publish_records')
		WHERE name IN ('retry_count','waiting_rounds','retryable')`).Scan(&cnt)
	if cnt != 3 {
		t.Fatalf("expected 3 columns, got %d", cnt)
	}
	var legacy model.AutoPublishRecord
	if err := gormDB.Where("name = ?", "存量簇").First(&legacy).Error; err != nil {
		t.Fatalf("load legacy: %v", err)
	}
	if legacy.Retryable != 0 || legacy.RetryCount != 0 || legacy.WaitingRounds != 0 {
		t.Errorf("存量回填 A：默认 0（老失败不自动重试），got retryable=%d retry=%d rounds=%d",
			legacy.Retryable, legacy.RetryCount, legacy.WaitingRounds)
	}

	// ② 幂等重跑
	if err := m204.Up(gormDB); err != nil {
		t.Fatalf("rerun 204: %v", err)
	}
}
