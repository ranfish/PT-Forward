package download

// §59.814 刀2 锚：loadManagedHashes 四表并集——「PT-Forward 推送」判据。
// 核心防线：source=imported 不进白名单（fnOS 3,937 颗外部种子不污染 managed）；
// source=import 的 DownloadTask 排除（importTask 导入的外部种子不在 managed）。

import (
	"context"
	"testing"

	"github.com/ranfish/pt-forward/internal/model"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func managedHashesTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(t.TempDir()+"/managed.db"), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := db.AutoMigrate(
		&model.DownloadTask{},
		&model.SeedingTorrentRecord{},
		&model.PublishResultRecord{},
		&model.ReseedMatch{},
	); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return db
}

func mkSyncer(db *gorm.DB) *Syncer {
	return &Syncer{db: db}
}

// 锚①：四表各有不同 hash → 并集正确
func TestLoadManagedHashes_FourTableUnion(t *testing.T) {
	db := managedHashesTestDB(t)
	s := mkSyncer(db)

	// 表① seeding：RSS 推送
	db.Create(&model.SeedingTorrentRecord{
		ClientUID: 1, InfoHash: "hash_rss", Source: "rss", Status: model.SeedingStatusSeeding,
	})
	// 表② publish：发布推种
	db.Create(&model.PublishResultRecord{
		DownloaderID: 1, Seeded: true, PushedInfoHash: "hash_publish", Status: "pushed",
	})
	// 表③ reseed：辅种注入
	db.Create(&model.ReseedMatch{
		ClientUID: 1, TargetInfoHash: "hash_reseed", Status: "injected",
	})
	// 表④ DownloadTask：手动添加
	db.Create(&model.DownloadTask{
		ClientUID: 1, InfoHash: "hash_manual", Source: model.DownloadSourceManual,
		Status: model.DownloadStatusCompleted,
	})

	got := s.loadManagedHashes(context.Background(), 1)

	for _, h := range []string{"hash_rss", "hash_publish", "hash_reseed", "hash_manual"} {
		if !got[h] {
			t.Errorf("expected %q in managed set (four-table union)", h)
		}
	}
	if len(got) != 4 {
		t.Errorf("expected 4 managed, got %d: %v", len(got), got)
	}
}

// 锚②：source=import 的 DownloadTask 排除（外部种子不进 managed）
func TestLoadManagedHashes_ImportExcluded(t *testing.T) {
	db := managedHashesTestDB(t)
	s := mkSyncer(db)

	// importTask 导入的外部种子
	db.Create(&model.DownloadTask{
		ClientUID: 1, InfoHash: "hash_external", Source: model.DownloadSourceImport,
		Status: model.DownloadStatusCompleted,
	})
	// 对照：手动添加的在 managed
	db.Create(&model.DownloadTask{
		ClientUID: 1, InfoHash: "hash_manual", Source: model.DownloadSourceManual,
		Status: model.DownloadStatusCompleted,
	})

	got := s.loadManagedHashes(context.Background(), 1)

	if got["hash_external"] {
		t.Error("source=import (external torrent) should NOT be in managed")
	}
	if !got["hash_manual"] {
		t.Error("source=manual should be in managed")
	}
}

// 锚③：source=imported 的 seeding 记录排除（syncUnmanaged 导入的外部种子不污染 managed）
func TestLoadManagedHashes_SeedingImportedExcluded(t *testing.T) {
	db := managedHashesTestDB(t)
	s := mkSyncer(db)

	// syncUnmanagedTorrents 导入的外部种子（fnOS 3,937 颗形态）
	db.Create(&model.SeedingTorrentRecord{
		ClientUID: 1, InfoHash: "hash_syncimport", Source: "imported", Status: model.SeedingStatusSeeding,
	})
	// 对照：RSS 推的在 managed
	db.Create(&model.SeedingTorrentRecord{
		ClientUID: 1, InfoHash: "hash_rss", Source: "rss", Status: model.SeedingStatusSeeding,
	})

	got := s.loadManagedHashes(context.Background(), 1)

	if got["hash_syncimport"] {
		t.Error("source=imported (syncUnmanaged) should NOT be in managed — fnOS 3,937 防线")
	}
	if !got["hash_rss"] {
		t.Error("source=rss should be in managed")
	}
}

// 锚④：seeding status=deleted / archived 排除（「当前凭证」语义）
func TestLoadManagedHashes_SeedingTerminalStatusExcluded(t *testing.T) {
	db := managedHashesTestDB(t)
	s := mkSyncer(db)

	db.Create(&model.SeedingTorrentRecord{
		ClientUID: 1, InfoHash: "hash_deleted", Source: "rss", Status: model.SeedingStatusDeleted,
	})
	db.Create(&model.SeedingTorrentRecord{
		ClientUID: 1, InfoHash: "hash_archived", Source: "rss", Status: model.SeedingStatusArchived,
	})

	got := s.loadManagedHashes(context.Background(), 1)

	if got["hash_deleted"] {
		t.Error("status=deleted should NOT be in managed (current credential)")
	}
	if got["hash_archived"] {
		t.Error("status=archived should NOT be in managed (current credential)")
	}
}

// 锚⑤：publish PushedInfoHash 空/Seeded=false 排除
func TestLoadManagedHashes_PublishEmptyHashExcluded(t *testing.T) {
	db := managedHashesTestDB(t)
	s := mkSyncer(db)

	// 历史发布记录（无 PushedInfoHash 列值）
	db.Create(&model.PublishResultRecord{
		DownloaderID: 1, Seeded: true, PushedInfoHash: "", Status: "pushed",
	})
	// 未加种
	db.Create(&model.PublishResultRecord{
		DownloaderID: 1, Seeded: false, PushedInfoHash: "hash_not_seeded", Status: "uploaded",
	})

	got := s.loadManagedHashes(context.Background(), 1)

	if len(got) != 0 {
		t.Errorf("empty PushedInfoHash and Seeded=false should be excluded, got %v", got)
	}
}

// 锚⑥：reseed 非 injected 状态排除
func TestLoadManagedHashes_ReseedNonInjectedExcluded(t *testing.T) {
	db := managedHashesTestDB(t)
	s := mkSyncer(db)

	db.Create(&model.ReseedMatch{
		ClientUID: 1, TargetInfoHash: "hash_matched", Status: "matched",
	})
	db.Create(&model.ReseedMatch{
		ClientUID: 1, TargetInfoHash: "hash_failed", Status: "failed",
	})

	got := s.loadManagedHashes(context.Background(), 1)

	if len(got) != 0 {
		t.Errorf("non-injected reseed matches should be excluded, got %v", got)
	}
}

// 锚⑦：hash 大小写归一（DB 存大写 → 匹配小写 context）
func TestLoadManagedHashes_CaseNormalization(t *testing.T) {
	db := managedHashesTestDB(t)
	s := mkSyncer(db)

	// 模拟 DB 中存了大写 hash（防御性场景——正常路径均小写）
	db.Create(&model.DownloadTask{
		ClientUID: 1, InfoHash: "ABC123", Source: model.DownloadSourceManual,
		Status: model.DownloadStatusCompleted,
	})

	got := s.loadManagedHashes(context.Background(), 1)

	if !got["abc123"] {
		t.Error("uppercase hash should be normalized to lowercase in managed set")
	}
}

// 锚⑧：per-client 隔离（client 1 的种子不在 client 2 的 managed 集合）
func TestLoadManagedHashes_PerClientIsolation(t *testing.T) {
	db := managedHashesTestDB(t)
	s := mkSyncer(db)

	db.Create(&model.DownloadTask{
		ClientUID: 1, InfoHash: "hash_client1", Source: model.DownloadSourceManual,
		Status: model.DownloadStatusCompleted,
	})
	db.Create(&model.DownloadTask{
		ClientUID: 2, InfoHash: "hash_client2", Source: model.DownloadSourceManual,
		Status: model.DownloadStatusCompleted,
	})

	got1 := s.loadManagedHashes(context.Background(), 1)
	got2 := s.loadManagedHashes(context.Background(), 2)

	if !got1["hash_client1"] || got1["hash_client2"] {
		t.Error("client 1 should only see its own torrents")
	}
	if !got2["hash_client2"] || got2["hash_client1"] {
		t.Error("client 2 should only see its own torrents")
	}
}

// 锚⑨：转移/孤儿/手动三种 source 均在 managed（刀1 建立的凭证）
func TestLoadManagedHashes_TransferOrphanManual(t *testing.T) {
	db := managedHashesTestDB(t)
	s := mkSyncer(db)

	db.Create(&model.DownloadTask{
		ClientUID: 1, InfoHash: "hash_transfer", Source: model.DownloadSourceTransfer,
		Status: model.DownloadStatusCompleted,
	})
	db.Create(&model.DownloadTask{
		ClientUID: 1, InfoHash: "hash_orphan", Source: model.DownloadSourceOrphan,
		Status: model.DownloadStatusCompleted,
	})

	got := s.loadManagedHashes(context.Background(), 1)

	if !got["hash_transfer"] {
		t.Error("source=transfer should be in managed (§59.814 刀1)")
	}
	if !got["hash_orphan"] {
		t.Error("source=orphan should be in managed (§59.814 刀1)")
	}
}

// 锚⑩：free_wait source 在白名单内
func TestLoadManagedHashes_FreeWaitIncluded(t *testing.T) {
	db := managedHashesTestDB(t)
	s := mkSyncer(db)

	db.Create(&model.SeedingTorrentRecord{
		ClientUID: 1, InfoHash: "hash_freewait", Source: "free_wait", Status: model.SeedingStatusSeeding,
	})

	got := s.loadManagedHashes(context.Background(), 1)

	if !got["hash_freewait"] {
		t.Error("source=free_wait should be in managed (whitelist)")
	}
}

// 锚⑪：DownloadTask status=deleted 排除
func TestLoadManagedHashes_DownloadTaskDeletedExcluded(t *testing.T) {
	db := managedHashesTestDB(t)
	s := mkSyncer(db)

	db.Create(&model.DownloadTask{
		ClientUID: 1, InfoHash: "hash_deleted_task", Source: model.DownloadSourceManual,
		Status: model.DownloadStatusDeleted,
	})

	got := s.loadManagedHashes(context.Background(), 1)

	if got["hash_deleted_task"] {
		t.Error("DownloadTask status=deleted should NOT be in managed")
	}
}
