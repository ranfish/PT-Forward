package download

import (
	"context"
	"fmt"
	"testing"

	"github.com/ranfish/pt-forward/internal/model"

	"go.uber.org/zap"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"
)

// §59.657 锚：审计 65 篇 V-05——快照批量 upsert（CreateInBatches 批 50）
// 正确性：①跨批次全量落库 ②同 hash 二轮不重复（字段刷新）③消失
// 种子 hidden 化。另 ValidCron 方言锚（V-02 校验单点）。

func newSyncer65Env(t *testing.T) (*Syncer, *gorm.DB) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(t.TempDir()+"/sync65.db"), &gorm.Config{
		Logger: gormlogger.Discard,
	})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := db.AutoMigrate(&model.TorrentSnapshot{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	// syncSnapshots 只消费 s.db/s.logger/s.onHiddenReclassify——
	// clientMgr/runtimeCfg 零触碰（nil 安全）
	return &Syncer{db: db, logger: zap.NewNop()}, db
}

func mkTorrents(n int, progress float64) []*model.TorrentInfo {
	out := make([]*model.TorrentInfo, n)
	for i := range out {
		out[i] = &model.TorrentInfo{
			Hash:     fmt.Sprintf("hash%03d", i),
			Name:     fmt.Sprintf("name%03d", i),
			SavePath: "/data/PT6",
			State:    "downloading",
			Progress: progress,
		}
	}
	return out
}

func TestSyncSnapshots_BatchUpsert_V05(t *testing.T) {
	s, db := newSyncer65Env(t)

	// ① 150 条（跨批次·批 50）→ 150 行
	torrents := mkTorrents(150, 0.5)
	s.syncSnapshots(context.Background(), 1, torrents)
	var cnt int64
	db.Model(&model.TorrentSnapshot{}).Where("client_uid = ?", 1).Count(&cnt)
	if cnt != 150 {
		t.Fatalf("V-05 ①: 150 条应全落库（跨批），实 %d", cnt)
	}

	// ② 同 hash 二轮（改 progress）→ 行数不变·字段刷新
	for _, ti := range torrents {
		ti.Progress = 0.9
	}
	s.syncSnapshots(context.Background(), 1, torrents)
	db.Model(&model.TorrentSnapshot{}).Where("client_uid = ?", 1).Count(&cnt)
	if cnt != 150 {
		t.Fatalf("V-05 ②: upsert 不应重复建行，实 %d", cnt)
	}
	var snap model.TorrentSnapshot
	db.Where("client_uid = ? AND hash = ?", 1, "hash000").First(&snap)
	if snap.Progress < 0.8 {
		t.Errorf("V-05 ②: progress 应刷新到 ~0.9（快照存原始 0-1 值），实 %v", snap.Progress)
	}

	// ③ 下载器清空（0 种子——§59.144 空≠跳过）→ 全部 hidden
	s.syncSnapshots(context.Background(), 1, nil)
	var hidden int64
	db.Model(&model.TorrentSnapshot{}).Where("client_uid = ? AND is_hidden = ?", 1, true).Count(&hidden)
	if hidden != 150 {
		t.Fatalf("V-05 ③: 清空后应 150 行全 hidden，实 %d", hidden)
	}
}

// ValidCron：syncer 方言三形态可解析；标准 cron（"0 3 * * *"）/垃圾/
// 缺字段均不可——写入口据此拒（V-02 脚枪：无法解析静默落默认间隔）。
func TestValidCron_Dialect_V02(t *testing.T) {
	valid := []string{"*/20 * * * *", "0 */5 * * *", "0 0 */3 * * *"}
	for _, c := range valid {
		if !ValidCron(c) {
			t.Errorf("ValidCron: %q 应可解析", c)
		}
	}
	invalid := []string{"", "0 3 * * *", "daily", "*/30 * * *", "*/0 * * * *", "0 0 * * * * * *"}
	for _, c := range invalid {
		if ValidCron(c) {
			t.Errorf("ValidCron: %q 应不可解析", c)
		}
	}
}
