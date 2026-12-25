package seeding

import (
	"context"
	"testing"
	"time"

	"github.com/ranfish/pt-forward/internal/model"
	"go.uber.org/zap"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"
)

// newEnrichTestEnv §59.804: enrich 三态测试环境（prepareEvaluateContext
// 全链——provider/records/marks 真表驱动；query_failed 态由调用方 DropTable）。
func newEnrichTestEnv(t *testing.T) (*Engine, *gorm.DB, *mockDownloaderClient) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(t.TempDir()+"/enrich.db"), &gorm.Config{Logger: gormlogger.Discard})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := db.AutoMigrate(&model.SeedingTorrentRecord{}, &model.UnregisteredMark{}, &model.TorrentTraffic{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	mc := &mockDownloaderClient{seeds: []*model.TorrentInfo{{Hash: "h1", Name: "n", SavePath: "/p"}}}
	e := NewEngine(db, zap.NewNop())
	e.SetClientProvider(&mockDownloaderProvider{clients: map[uint]*mockDownloaderClient{1: mc}})
	return e, db, mc
}

func createEnrichRecord(t *testing.T, db *gorm.DB, unregistered bool, msg string) *model.SeedingTorrentRecord {
	t.Helper()
	rec := &model.SeedingTorrentRecord{
		ClientUID: 1, InfoHash: "h1", SiteName: "s", Status: model.SeedingStatusSeeding,
		Unregistered: unregistered, UnregisteredMsg: msg,
	}
	if err := db.Create(rec).Error; err != nil {
		t.Fatalf("create rec: %v", err)
	}
	return rec
}

// TestPrepareEvaluateContextEnrichTriState §59.804（V-2038-01 尾缺口行为锚 /
// V-2041-01b）：marks enrich 三态——①命中设真 ②无 mark 清零旧残留
// （旧 record true 不再流入规则）③marks 查询失败保守清零（fail-closed）。
func TestPrepareEvaluateContextEnrichTriState(t *testing.T) {
	ctx := context.Background()

	t.Run("hit_sets_true", func(t *testing.T) {
		e, db, _ := newEnrichTestEnv(t)
		createEnrichRecord(t, db, false, "")
		db.Create(&model.UnregisteredMark{ClientUID: 1, InfoHash: "h1", Msg: "torrent not found", MarkedAt: time.Now().Add(-time.Minute)})
		ec, err := e.prepareEvaluateContext(ctx, 1, nil)
		if err != nil {
			t.Fatalf("prepare: %v", err)
		}
		if len(ec.records) != 1 || !ec.records[0].Unregistered || ec.records[0].UnregisteredMsg != "torrent not found" {
			t.Fatalf("mark hit should enrich true, got %+v", ec.records[0])
		}
	})

	t.Run("miss_clears_stale_true", func(t *testing.T) {
		e, db, _ := newEnrichTestEnv(t)
		createEnrichRecord(t, db, true, "stale residue")
		ec, err := e.prepareEvaluateContext(ctx, 1, nil)
		if err != nil {
			t.Fatalf("prepare: %v", err)
		}
		if len(ec.records) != 1 || ec.records[0].Unregistered || ec.records[0].UnregisteredMsg != "" {
			t.Fatalf("no mark should clear stale unregistered, got %+v", ec.records[0])
		}
	})

	t.Run("query_failed_fails_closed", func(t *testing.T) {
		e, db, _ := newEnrichTestEnv(t)
		createEnrichRecord(t, db, true, "stale residue")
		if err := db.Migrator().DropTable(&model.UnregisteredMark{}); err != nil {
			t.Fatalf("drop marks table: %v", err)
		}
		ec, err := e.prepareEvaluateContext(ctx, 1, nil)
		if err != nil {
			t.Fatalf("prepare: %v", err)
		}
		if len(ec.records) != 1 || ec.records[0].Unregistered || ec.records[0].UnregisteredMsg != "" {
			t.Fatalf("marks query failure should conservatively clear (fail-closed), got %+v", ec.records[0])
		}
	})
}
