package download

// §59.814 刀1 锚：转移/孤儿恢复推种后目标端 DownloadTask 补建（幂等）。
// ensureTransferTask 三态：无记录→建 / 已有非删除→跳过 / 空 hash→跳过。

import (
	"context"
	"testing"

	"github.com/ranfish/pt-forward/internal/model"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func transferTaskTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(t.TempDir()+"/transfer.db"), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := db.AutoMigrate(&model.DownloadTask{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return db
}

// 锚①：无记录 → 建成功，source=transfer
func TestEnsureTransferTask_Creates(t *testing.T) {
	db := transferTaskTestDB(t)
	s := &Syncer{db: db}

	s.ensureTransferTask(context.Background(), 5, "abc123", "Test Torrent")

	var task model.DownloadTask
	if err := db.Where("client_uid = ? AND info_hash = ?", 5, "abc123").First(&task).Error; err != nil {
		t.Fatalf("expected task created: %v", err)
	}
	if task.Source != model.DownloadSourceTransfer {
		t.Errorf("source = %q, want %q", task.Source, model.DownloadSourceTransfer)
	}
	if task.Status != model.DownloadStatusCompleted {
		t.Errorf("status = %q, want %q", task.Status, model.DownloadStatusCompleted)
	}
}

// 锚②：已有非删除任务 → 幂等跳过（不建新行）
func TestEnsureTransferTask_Idempotent(t *testing.T) {
	db := transferTaskTestDB(t)
	s := &Syncer{db: db}

	// 预置一条（模拟 importTask 已导入）
	db.Create(&model.DownloadTask{
		Source: model.DownloadSourceImport, ClientUID: 5, InfoHash: "abc123",
		Status: model.DownloadStatusCompleted,
	})

	s.ensureTransferTask(context.Background(), 5, "abc123", "Test")

	var count int64
	db.Model(&model.DownloadTask{}).Where("client_uid = ? AND info_hash = ?", 5, "abc123").Count(&count)
	if count != 1 {
		t.Errorf("expected 1 task (idempotent), got %d", count)
	}

	// 验证未被覆盖（source 仍是 import）
	var task model.DownloadTask
	db.Where("client_uid = ? AND info_hash = ?", 5, "abc123").First(&task)
	if task.Source != model.DownloadSourceImport {
		t.Errorf("existing task source should not be overwritten, got %q", task.Source)
	}
}

// 锚③：空 hash → 跳过
func TestEnsureTransferTask_EmptyHash(t *testing.T) {
	db := transferTaskTestDB(t)
	s := &Syncer{db: db}

	s.ensureTransferTask(context.Background(), 5, "", "Test")

	var count int64
	db.Model(&model.DownloadTask{}).Count(&count)
	if count != 0 {
		t.Errorf("expected 0 tasks for empty hash, got %d", count)
	}
}

// 锚④：已删除任务 → 重新建（deleted 不算「已有」）
func TestEnsureTransferTask_DeletedNotBlocking(t *testing.T) {
	db := transferTaskTestDB(t)
	s := &Syncer{db: db}

	// 预置一条已删除的
	db.Create(&model.DownloadTask{
		Source: model.DownloadSourceImport, ClientUID: 5, InfoHash: "abc123",
		Status: model.DownloadStatusDeleted,
	})

	s.ensureTransferTask(context.Background(), 5, "abc123", "Test")

	var count int64
	db.Model(&model.DownloadTask{}).Where("client_uid = ? AND info_hash = ? AND source = ?",
		5, "abc123", model.DownloadSourceTransfer).Count(&count)
	if count != 1 {
		t.Errorf("expected 1 transfer task (deleted shouldn't block), got %d", count)
	}
}
