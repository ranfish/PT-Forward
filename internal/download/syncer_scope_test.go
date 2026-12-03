package download

import (
	"context"
	"testing"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/ranfish/pt-forward/internal/model"
)

func scopeTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(t.TempDir()+"/scope.db"), &gorm.Config{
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

// B1（刀5·缺口③）：scope=managed 过滤——在管（DownloadTask 非 deleted）留下·
// 野生（无任务行/deleted）剔除·scope=all 全留
func TestFilterManagedTorrents(t *testing.T) {
	db := scopeTestDB(t)
	s := &Syncer{db: db}

	mk := func(h string) *model.TorrentInfo { return &model.TorrentInfo{Hash: h} }
	torrents := []*model.TorrentInfo{mk("managed1"), mk("managed2"), mk("wild1"), mk("deleted1")}

	// 在管：managed1（active 任务）/managed2（completed 任务）
	db.Create(&model.DownloadTask{Source: "rss", ClientUID: 1, InfoHash: "managed1", Status: model.DownloadStatusDownloading})
	db.Create(&model.DownloadTask{Source: "rss", ClientUID: 1, InfoHash: "managed2", Status: model.DownloadStatusCompleted})
	// deleted：任务行存在但已删（剔除）
	db.Create(&model.DownloadTask{Source: "rss", ClientUID: 1, InfoHash: "deleted1", Status: model.DownloadStatusDeleted})

	got := s.filterManagedTorrents(context.Background(), torrents)
	gotSet := map[string]bool{}
	for _, ti := range got {
		gotSet[ti.Hash] = true
	}
	if !gotSet["managed1"] || !gotSet["managed2"] {
		t.Error("B1: 在管种被误剔（managed1/managed2 应留）")
	}
	if gotSet["wild1"] {
		t.Error("B1: 野生种未剔（无任务行应过滤——scope 语义未生效）")
	}
	if gotSet["deleted1"] {
		t.Error("B1: deleted 任务种未剔（已删任务不在管）")
	}
}
