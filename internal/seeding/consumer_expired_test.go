package seeding

import (
	"context"
	"errors"
	"testing"

	"github.com/ranfish/pt-forward/internal/model"
	"github.com/ranfish/pt-forward/internal/pusher"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"
)

// §59.752/V-1934-01: markExpiredIfTorrentGone 真实函数路径锚
// （原测试复写 SQL 形状——改坏 consumer 条件测试仍绿）。
// 覆盖：① blocked/seen→expired ② pushed 不变 ③ 空 SubID 不更新
// ④ 非 404 不更新 ⑤ 已 expired 幂等。

func newExpiredMarkTestDB(t *testing.T) (*gorm.DB, *Engine) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(t.TempDir()+"/exp.db"), &gorm.Config{
		Logger: gormlogger.Discard,
	})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&model.RSSTorrentSeen{}))
	e := &Engine{db: db, logger: zap.NewNop()}
	return db, e
}

func seedSeen(t *testing.T, db *gorm.DB, subID, site, tid, status string) {
	t.Helper()
	require.NoError(t, db.Create(&model.RSSTorrentSeen{
		SiteName: site, TorrentID: tid, SubscriptionID: subID, Status: status,
	}).Error)
}

func seenStatus(t *testing.T, db *gorm.DB, subID, site, tid string) string {
	t.Helper()
	var s model.RSSTorrentSeen
	require.NoError(t, db.Where("subscription_id = ? AND site_name = ? AND torrent_id = ?",
		subID, site, tid).First(&s).Error)
	return s.Status
}

func notFoundResult() *pusher.PushResult {
	return &pusher.PushResult{Error: errors.New("download torrent: 31006 种子不存在")}
}

func networkResult() *pusher.PushResult {
	return &pusher.PushResult{Error: errors.New("dial tcp: i/o timeout")}
}

func TestMarkExpiredIfTorrentGone(t *testing.T) {
	db, e := newExpiredMarkTestDB(t)
	ctx := context.Background()

	// ① blocked/seen → expired。
	seedSeen(t, db, "1", "s", "100", "blocked")
	seedSeen(t, db, "1", "s", "101", "seen")
	e.markExpiredIfTorrentGone(ctx, &pusher.PushedEvent{SubscriptionID: "1", SiteName: "s", TorrentID: "100"}, notFoundResult())
	e.markExpiredIfTorrentGone(ctx, &pusher.PushedEvent{SubscriptionID: "1", SiteName: "s", TorrentID: "101"}, notFoundResult())
	require.Equal(t, "expired", seenStatus(t, db, "1", "s", "100"))
	require.Equal(t, "expired", seenStatus(t, db, "1", "s", "101"))

	// ② pushed 终态不动。
	seedSeen(t, db, "1", "s", "102", "pushed")
	e.markExpiredIfTorrentGone(ctx, &pusher.PushedEvent{SubscriptionID: "1", SiteName: "s", TorrentID: "102"}, notFoundResult())
	require.Equal(t, "pushed", seenStatus(t, db, "1", "s", "102"))

	// ③ 空 SubscriptionID 不更新。
	seedSeen(t, db, "", "s", "103", "blocked")
	e.markExpiredIfTorrentGone(ctx, &pusher.PushedEvent{SiteName: "s", TorrentID: "103"}, notFoundResult())
	require.Equal(t, "blocked", seenStatus(t, db, "", "s", "103"))

	// ④ 非 404 错误不更新。
	seedSeen(t, db, "1", "s", "104", "blocked")
	e.markExpiredIfTorrentGone(ctx, &pusher.PushedEvent{SubscriptionID: "1", SiteName: "s", TorrentID: "104"}, networkResult())
	require.Equal(t, "blocked", seenStatus(t, db, "1", "s", "104"))

	// ⑤ 已 expired 幂等（二次调用零操作不报错）。
	e.markExpiredIfTorrentGone(ctx, &pusher.PushedEvent{SubscriptionID: "1", SiteName: "s", TorrentID: "100"}, notFoundResult())
	require.Equal(t, "expired", seenStatus(t, db, "1", "s", "100"))
}
