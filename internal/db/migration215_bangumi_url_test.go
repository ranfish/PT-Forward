package db

import (
	"testing"

	"github.com/ranfish/pt-forward/internal/model"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// §59.806 锚：migration215 torrent_metadata 加 bangumi_url 列——
// ①列添加+ORM 读写贯通 ②幂等（重复跑容忍 duplicate column）。
func TestMigration215_BangumiURLColumn(t *testing.T) {
	gormDB, err := gorm.Open(sqlite.Open("file:mig215_test?mode=memory&cache=shared"), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer gormDB.Exec("DROP TABLE IF EXISTS torrent_metadata")
	// 构造旧形态表（无 bangumi_url 列——migration 前存量形态）
	if err := gormDB.Exec(`CREATE TABLE torrent_metadata (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		info_hash TEXT, site_name TEXT, title TEXT, category TEXT)`).Error; err != nil {
		t.Fatalf("create table: %v", err)
	}
	if err := gormDB.Exec(`INSERT INTO torrent_metadata (info_hash, site_name, title, category)
		VALUES ('h1', '源站', 'T', 'category.animation')`).Error; err != nil {
		t.Fatalf("seed: %v", err)
	}

	if err := runMigration(gormDB, 215); err != nil {
		t.Fatalf("mig215: %v", err)
	}
	// ① 列在场+可读写
	if err := gormDB.Exec(`UPDATE torrent_metadata SET bangumi_url = 'https://bgm.tv/subject/160209' WHERE info_hash = 'h1'`).Error; err != nil {
		t.Fatalf("update: %v", err)
	}
	var m model.TorrentMetadata
	if err := gormDB.Raw(`SELECT bangumi_url FROM torrent_metadata WHERE info_hash = 'h1'`).Scan(&m.BangumiURL).Error; err != nil {
		t.Fatalf("read: %v", err)
	}
	if m.BangumiURL != "https://bgm.tv/subject/160209" {
		t.Fatalf("bangumi_url=%q", m.BangumiURL)
	}
	// ② 幂等（列已存在重复跑）
	if err := runMigration(gormDB, 215); err != nil {
		t.Fatalf("mig215 idempotent rerun: %v", err)
	}
}
