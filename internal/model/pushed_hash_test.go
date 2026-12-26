package model

// §59.814 刀1 锚：PublishResultRecord.PushedInfoHash 列存在性 + DownloadTask source 常量。

import (
	"sync"
	"testing"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
	"gorm.io/gorm/schema"
)

// 锚①：PushedInfoHash 列在 schema 中（AutoMigrate 后可写）
func TestPublishResultRecordPushedInfoHashColumn(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(t.TempDir()+"/pushed_hash.db"), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := db.AutoMigrate(&PublishResultRecord{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	rec := &PublishResultRecord{
		TargetSite:     "test",
		SourceInfoHash: "aaa",
		PushedInfoHash: "bbb", // §59.814: 实际推入下载器的 hash
		Status:         "pushed",
		Seeded:         true,
	}
	if err := db.Create(rec).Error; err != nil {
		t.Fatalf("create: %v", err)
	}

	var loaded PublishResultRecord
	if err := db.Where("id = ?", rec.ID).First(&loaded).Error; err != nil {
		t.Fatalf("load: %v", err)
	}
	if loaded.PushedInfoHash != "bbb" {
		t.Errorf("PushedInfoHash = %q, want %q", loaded.PushedInfoHash, "bbb")
	}
}

// 锚②：DownloadTask source 常量值正确
func TestDownloadSourceConstants(t *testing.T) {
	if DownloadSourceOrphan != "orphan" {
		t.Errorf("DownloadSourceOrphan = %q, want %q", DownloadSourceOrphan, "orphan")
	}
	if DownloadSourceTransfer != "transfer" {
		t.Errorf("DownloadSourceTransfer = %q, want %q", DownloadSourceTransfer, "transfer")
	}
	if DownloadSourceImport != "import" {
		t.Errorf("DownloadSourceImport = %q, want %q", DownloadSourceImport, "import")
	}
}

// 锚③：PublishResultRecord DownloaderID 有索引（loadManagedHashes 查询性能）
func TestPublishResultRecordDownloaderIDIndexed(t *testing.T) {
	s, err := schema.Parse(&PublishResultRecord{}, &sync.Map{}, schema.NamingStrategy{})
	if err != nil {
		t.Fatalf("parse schema: %v", err)
	}
	field, ok := s.FieldsByDBName["downloader_id"]
	if !ok {
		t.Fatal("downloader_id field not found")
	}
	if len(field.TagSettings["INDEX"]) == 0 {
		t.Error("downloader_id should have index tag")
	}
}
