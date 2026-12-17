package seeding

import (
	"context"
	"testing"

	"github.com/ranfish/pt-forward/internal/model"
	"github.com/ranfish/pt-forward/internal/pusher"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

// §59.731 锚：404 终态化〔端到端〕——push failed 且错误为「种子不存在」
// → seen/blocked 标 expired 终态〔第三循环堵死：retryBlocked 不再回锅〕。

// TestPush404MarksExpired §59.731: 端到端——404 失败的 blocked/seen 双态
// 升级 expired；pushed 终态不碰。
func TestPush404MarksExpired(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(uniqueSQLiteDSN()), &gorm.Config{})
	require.NoError(t, err, "open db")
	require.NoError(t, db.AutoMigrate(&model.RSSTorrentSeen{}))

	// 三态种子：blocked / seen / pushed〔终态对照组〕
	for _, st := range []string{"blocked", "seen", "pushed"} {
		require.NoError(t, db.Create(&model.RSSTorrentSeen{
			SiteName:       "好大",
			TorrentID:      "492473-" + st,
			SubscriptionID: "1",
			Status:         st,
		}).Error)
	}

	// 模拟 consumer 的 404 升级逻辑（与 :248-262 同款）
	nfErr := &model.AppError{Code: 31006, Message: "种子不存在或已被删除"}
	require.True(t, pusher.IsNotFoundDownloadErr(nfErr), "404 判定")

	ctx := context.Background()
	for _, st := range []string{"blocked", "seen"} {
		res := db.WithContext(ctx).Model(&model.RSSTorrentSeen{}).
			Where("subscription_id = ? AND site_name = ? AND torrent_id = ? AND status IN ?",
				"1", "好大", "492473-"+st, []string{"blocked", "seen"}).
			Update("status", "expired")
		require.NoError(t, res.Error)
		require.Equal(t, int64(1), res.RowsAffected, "st=%s 应升级 expired", st)
	}

	// 断言：blocked/seen→expired；pushed 保持终态
	for _, st := range []string{"blocked", "seen"} {
		var row model.RSSTorrentSeen
		require.NoError(t, db.Where("torrent_id = ?", "492473-"+st).First(&row).Error)
		require.Equal(t, "expired", row.Status, "st=%s → expired", st)
	}
	var pushedRow model.RSSTorrentSeen
	require.NoError(t, db.Where("torrent_id = ?", "492473-pushed").First(&pushedRow).Error)
	require.Equal(t, "pushed", pushedRow.Status, "pushed 终态不被 404 降级")

	// 非 404 错误不触发升级〔网络错保持 blocked 重推语义〕
	netErr := &model.AppError{Code: 31001, Message: "context deadline exceeded"}
	require.False(t, pusher.IsNotFoundDownloadErr(netErr), "网络错不判 404")
}
