package download

// §59.832 刀D 锚：snapshot 增量同步五态——diff 零写（last_seen 停走断言）/
// 变化行刷/hidden 复活/心跳时间窗/基线重建轮。nowFunc 时钟注入（§59.759
// 先例）。audit65 三 case 已天然覆盖首轮全量/变化行/空轮全 hidden。

import (
	"context"
	"testing"
	"time"

	"github.com/ranfish/pt-forward/internal/model"
	"go.uber.org/zap"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func incrementalSyncerEnv(t *testing.T) (*Syncer, *gorm.DB, *time.Time) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(t.TempDir()+"/incr.db"), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := db.AutoMigrate(&model.TorrentSnapshot{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	clock := time.Date(2026, 12, 29, 10, 0, 0, 0, time.Local)
	s := &Syncer{db: db, logger: zap.NewNop(), nowFunc: func() time.Time { return clock }}
	return s, db, &clock
}

func incrTorrents(n int, up int64) []*model.TorrentInfo {
	out := make([]*model.TorrentInfo, n)
	for i := range out {
		out[i] = &model.TorrentInfo{
			Hash:     fmtHash(i), Name: "name" + fmtHash(i)[4:],
			SavePath: "/data/PT6", State: "uploading", Progress: 1.0, Uploaded: up,
		}
	}
	return out
}

func fmtHash(i int) string {
	return "hash" + string(rune('0'+i/10)) + string(rune('0'+i%10))
}

func lastSeenOf(t *testing.T, db *gorm.DB, clientUID uint, hash string) time.Time {
	t.Helper()
	var row model.TorrentSnapshot
	if err := db.Where("client_uid = ? AND hash = ?", clientUID, hash).First(&row).Error; err != nil {
		t.Fatalf("row %s: %v", hash, err)
	}
	return row.LastSeen
}

func TestSyncSnapshotsIncremental_DiffZeroWrite(t *testing.T) {
	s, db, clock := incrementalSyncerEnv(t)
	torrents := incrTorrents(3, 100)

	// ① 首轮（t0）全量：3 行落库，last_seen=t0
	s.syncSnapshots(context.Background(), 1, torrents)
	var cnt int64
	db.Model(&model.TorrentSnapshot{}).Where("client_uid = ?", 1).Count(&cnt)
	if cnt != 3 {
		t.Fatalf("① 全量应 3 行，实 %d", cnt)
	}
	ls0 := lastSeenOf(t, db, 1, "hash00")

	// ② 同值二轮（t0+1min·未到心跳窗）：diff 零写——last_seen 停走
	*clock = ls0.Add(1 * time.Minute)
	s.syncSnapshots(context.Background(), 1, torrents)
	if got := lastSeenOf(t, db, 1, "hash00"); !got.Equal(ls0) {
		t.Fatalf("② 同值二轮 last_seen 应停走（零写实证），实 %v → %v", ls0, got)
	}

	// ③ 变化行（t0+2min）：一颗 uploaded 变化 → 只刷该行
	*clock = ls0.Add(2 * time.Minute)
	torrents[1].Uploaded = 200
	s.syncSnapshots(context.Background(), 1, torrents)
	if got := lastSeenOf(t, db, 1, "hash01"); !got.Equal(ls0.Add(2 * time.Minute)) {
		t.Fatalf("③ 变化行应刷，实 %v", got)
	}
	if got := lastSeenOf(t, db, 1, "hash00"); !got.Equal(ls0) {
		t.Fatalf("③ 未变化行应保持，实 %v", got)
	}
}

func TestSyncSnapshotsIncremental_ReviveAndHeartbeat(t *testing.T) {
	s, db, clock := incrementalSyncerEnv(t)
	torrents := incrTorrents(2, 100)
	s.syncSnapshots(context.Background(), 1, torrents)
	ls0 := lastSeenOf(t, db, 1, "hash00")

	// ① 消失（空轮）→ 全 hidden
	*clock = ls0.Add(1 * time.Minute)
	s.syncSnapshots(context.Background(), 1, nil)
	var hidden int64
	db.Model(&model.TorrentSnapshot{}).Where("client_uid = ? AND is_hidden = ?", 1, true).Count(&hidden)
	if hidden != 2 {
		t.Fatalf("① 空轮应 2 行 hidden，实 %d", hidden)
	}

	// ② 复活（同值回归——缓存 isHidden=true → 强制写 → is_hidden=false）
	*clock = ls0.Add(2 * time.Minute)
	s.syncSnapshots(context.Background(), 1, torrents)
	var row model.TorrentSnapshot
	db.Where("client_uid = ? AND hash = ?", 1, "hash00").First(&row)
	if row.IsHidden {
		t.Fatal("② 复活行 is_hidden 应复位 false")
	}
	if !row.LastSeen.Equal(ls0.Add(2 * time.Minute)) {
		t.Fatalf("② 复活行 last_seen 应刷，实 %v", row.LastSeen)
	}

	// ③ 心跳窗（+7h 同值轮）：未变化行盖章
	*clock = ls0.Add(7 * time.Hour)
	s.syncSnapshots(context.Background(), 1, torrents)
	if got := lastSeenOf(t, db, 1, "hash00"); !got.Equal(ls0.Add(7 * time.Hour)) {
		t.Fatalf("③ 心跳轮 last_seen 应盖章，实 %v", got)
	}

	// ④ 基线重建窗（+25h 同值轮）：全量轮（last_full_sync 刷新）
	*clock = ls0.Add(25 * time.Hour)
	s.syncSnapshots(context.Background(), 1, torrents)
	if got := lastSeenOf(t, db, 1, "hash01"); !got.Equal(ls0.Add(25 * time.Hour)) {
		t.Fatalf("④ 重建轮全量刷，实 %v", got)
	}
}

func TestFindTaskRowsByClientHashes(t *testing.T) {
	// §59.832 刀D D2 锚：批量取（块过滤+deleted 排除+map 形态）
	db, err := gorm.Open(sqlite.Open(t.TempDir()+"/d2.db"), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := db.AutoMigrate(&model.DownloadTask{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	repo := NewRepository(db)
	seed := []model.DownloadTask{
		{ClientUID: 1, InfoHash: "h1", Status: model.DownloadStatusDownloading, Progress: 0.5, UploadSpeed: 10},
		{ClientUID: 1, InfoHash: "h2", Status: model.DownloadStatusDeleted, Progress: 1.0},
		{ClientUID: 1, InfoHash: "h3", Status: model.DownloadStatusCompleted, Progress: 1.0},
		{ClientUID: 2, InfoHash: "h1", Status: model.DownloadStatusDownloading, Progress: 0.9},
	}
	for i := range seed {
		if err := db.Create(&seed[i]).Error; err != nil {
			t.Fatalf("seed: %v", err)
		}
	}
	out, err := repo.FindTaskRowsByClientHashes(context.Background(), 1, []string{"h1", "h2", "h3"})
	if err != nil {
		t.Fatalf("batch fetch: %v", err)
	}
	if len(out) != 2 || out["h1"] == nil || out["h3"] == nil {
		t.Fatalf("① 应 2 行（deleted 排除·client 隔离），实 %v", out)
	}
	if out["h1"].Progress != 0.5 {
		t.Fatalf("① client1 的 h1 progress 应 0.5（跨 client 不混），实 %v", out["h1"].Progress)
	}
	// ② 空集零查询
	out2, err := repo.FindTaskRowsByClientHashes(context.Background(), 1, nil)
	if err != nil || len(out2) != 0 {
		t.Fatalf("② 空集应零行，实 %v err=%v", out2, err)
	}
}
