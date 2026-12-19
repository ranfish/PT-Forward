package rss

// §59.713 锚：时效门〔时门/关/跳过/截断〕+官种门+pubDate 解析+双表清理。
import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/ranfish/pt-forward/internal/model"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
)

// fakeDetector 官种判定 mock：组名→站名映射。
type fakeDetector struct {
	mapping map[string]string
}

func (f *fakeDetector) LookupGroup(ctx context.Context, groupName string) string {
	return f.mapping[groupName]
}

// TestEffectivePublishGate §59.713 锚：min 截断语义〔G=0 关/C=0 全额/G>C 截〕。
func TestEffectivePublishGate(t *testing.T) {
	// G=0 → 关
	e, tr := effectivePublishGate(0, 7)
	require.Equal(t, 0, e)
	require.False(t, tr)
	// G<C → G 全额
	e, tr = effectivePublishGate(3, 7)
	require.Equal(t, 3, e)
	require.False(t, tr)
	// G>C → C 截断〔truncated〕
	e, tr = effectivePublishGate(30, 7)
	require.Equal(t, 7, e)
	require.True(t, tr)
	// C=0〔不清理〕→ G 全额
	e, tr = effectivePublishGate(30, 0)
	require.Equal(t, 30, e)
	require.False(t, tr)
}

// TestGateRejection §59.713 锚：时效门四态〔门内放/超门拒/超清理拒/PublishedAt 空跳过〕。
func TestGateRejection(t *testing.T) {
	old := time.Now().AddDate(0, 0, -5)      // 5 天前
	veryOld := time.Now().AddDate(0, 0, -10) // 10 天前
	recent := time.Now().AddDate(0, 0, -1)   // 1 天前
	nilAt := (*time.Time)(nil)

	evOld := &model.RSSTorrentEvent{PublishedAt: &old}
	evVeryOld := &model.RSSTorrentEvent{PublishedAt: &veryOld}
	evRecent := &model.RSSTorrentEvent{PublishedAt: &recent}
	evNil := &model.RSSTorrentEvent{PublishedAt: nilAt}

	// 门内放行
	require.Equal(t, "", gateRejection(evRecent, 3, false))
	// 超门拒
	require.Equal(t, "published_too_old", gateRejection(evOld, 3, false))
	// 超清理时限〔C 截断文案——G=30 截到 7·10 天前超 7〕
	require.Equal(t, "exceeded_cleanup_bound", gateRejection(evVeryOld, 7, true))
	// PublishedAt nil=跳门不误杀
	require.Equal(t, "", gateRejection(evNil, 3, false))
	// 门关
	require.Equal(t, "", gateRejection(evOld, 0, false))
}

// TestOfficialRejection §59.713 锚：官种门〔命中放/未命中拒/无组名拒/无 detector 拒〕。
func TestOfficialRejection(t *testing.T) {
	eng := &Engine{sourceDetector: &fakeDetector{mapping: map[string]string{
		"FRDS":  "朋友",
		"CMCTV": "瓷器",
	}}}
	ctx := context.Background()

	// 命中〔CMCTV 的官组站=瓷器——瓷器站订阅〕
	ev := &model.RSSTorrentEvent{Title: "X 2026 1080p-CMCTV"}
	require.Equal(t, "", eng.officialRejection(ctx, ev, "瓷器"))
	// 未命中〔FRDS 的种在瓷器站——非本站官种〕
	ev2 := &model.RSSTorrentEvent{Title: "X 2026 1080p-FRDS"}
	require.Equal(t, "official_only_mismatch", eng.officialRejection(ctx, ev2, "瓷器"))
	// 无组名
	ev3 := &model.RSSTorrentEvent{Title: "X 2026 1080p WEB-DL"}
	require.Equal(t, "official_only_no_group", eng.officialRejection(ctx, ev3, "瓷器"))
	// 无映射组
	ev4 := &model.RSSTorrentEvent{Title: "X 2026 1080p-UnknownGRP"}
	require.Equal(t, "official_only_mismatch", eng.officialRejection(ctx, ev4, "瓷器"))
}

// TestParseRSSPubDate §59.713 锚：双格式解析+空/坏形态 nil。
func TestParseRSSPubDate(t *testing.T) {
	// RFC1123Z〔三站实测形态〕
	t1 := parseRSSPubDate("Wed, 16 Dec 2026 12:25:48 +0800")
	require.NotNil(t, t1)
	require.Equal(t, 2026, t1.Year())
	// RFC1123 兜底
	t2 := parseRSSPubDate("Wed, 16 Dec 2026 12:25:48 GMT")
	require.NotNil(t, t2)
	// 空
	require.Nil(t, parseRSSPubDate(""))
	// 坏形态
	require.Nil(t, parseRSSPubDate("not-a-date"))
}

// TestDryRunGates §59.713 锚：DryRun 双门对齐〔§59.712 双管线原则〕。
func TestDryRunGates(t *testing.T) {
	eng, db := newEngineWithDB(t)
	makeSite(db, t, "testsit", "testsit.com")
	// 无 detector——官种门走 no_detector 拒因

	// 超龄种〔pubDate 5 天前〕——时门 3 拒
	srv := serveRssWithItems(t, fmt.Sprintf(`<item>
<title>Old Torrent</title>
<link>https://testsit.com/download.php?id=800</link>
<guid>800</guid>
<pubDate>%s</pubDate>
<enclosure url="https://testsit.com/download.php?id=800" length="4700000000" type="application/x-bittorrent"/>
<hash>%s</hash>
<size>4700000000</size>
</item>`, time.Now().AddDate(0, 0, -5).Format(time.RFC1123Z),
		"abc123def456abc123def456abc123def456ab800"))
	sub := makeSub(db, t, "gate-sub", "testsit", []string{srv.URL})
	require.NoError(t, db.Model(sub).Update("published_within_days", 3).Error)
	eng.fetcher = NewFetcherWithClient(srv.Client(), zap.NewNop())

	result, err := eng.DryRun(context.Background(), sub)
	require.NoError(t, err)
	require.Len(t, result.Items, 1)
	require.Equal(t, "rejected", result.Items[0].Status)
	require.Equal(t, "published_too_old", result.Items[0].Reason)
	require.NotNil(t, result.Items[0].PublishedAt)
}

// TestDryRunOfficialGate §59.713 锚：DryRun 官种门。
func TestDryRunOfficialGate(t *testing.T) {
	eng, db := newEngineWithDB(t)
	makeSite(db, t, "testsit", "testsit.com")
	eng.SetSourceDetector(&fakeDetector{mapping: map[string]string{"CMCTV": "瓷器"}})

	srv := serveRssWithItems(t, rssItem(
		"X 2026 1080p-FRDS",
		"https://testsit.com/download.php?id=801",
		"801",
		"abc123def456abc123def456abc123def456ab801",
		"4700000000",
	))
	sub := makeSub(db, t, "official-sub", "testsit", []string{srv.URL})
	require.NoError(t, db.Model(sub).Update("official_only", true).Error)
	eng.fetcher = NewFetcherWithClient(srv.Client(), zap.NewNop())

	result, err := eng.DryRun(context.Background(), sub)
	require.NoError(t, err)
	require.Len(t, result.Items, 1)
	// testsit 站+FRDS 组〔官组站=朋友≠testsit〕——非本站官种拒
	require.Equal(t, "rejected", result.Items[0].Status)
	require.Equal(t, "official_only_mismatch", result.Items[0].Reason)
}

// TestCleanupOldDataDual §59.713 锚：双表清理〔seen+fetch_logs 同步·按
// created_at·blocked 不豁免·0=不清〕。
func TestCleanupOldDataDual(t *testing.T) {
	eng, db := newEngineWithDB(t)
	repo := eng.repo

	// seen：8 天前的 blocked 行+今天的行
	oldSeen := &model.RSSTorrentSeen{
		SiteName: "s", TorrentID: "t1", SubscriptionID: "1",
		Status: "blocked", UpdatedAt: time.Now().AddDate(0, 0, -8),
	}
	newSeen := &model.RSSTorrentSeen{
		SiteName: "s", TorrentID: "t2", SubscriptionID: "1",
		Status: "seen", UpdatedAt: time.Now(),
	}
	require.NoError(t, db.Create(oldSeen).Error)
	require.NoError(t, db.Create(newSeen).Error)

	// fetch_logs：8 天前+今天
	require.NoError(t, db.Create(&model.RSSFetchLog{
		SubscriptionID: "1", Status: "ok", Total: 10, NewCount: 1, Dispatched: 1,
		CreatedAt: time.Now().AddDate(0, 0, -8),
	}).Error)
	require.NoError(t, db.Create(&model.RSSFetchLog{
		SubscriptionID: "1", Status: "ok", Total: 10, NewCount: 1, Dispatched: 1,
		CreatedAt: time.Now(),
	}).Error)

	// 清理〔rss_cleanup_days 无 setting 行——default 7〕
	cleaned, err := repo.CleanupOldSeen(context.Background(), 7)
	require.NoError(t, err)
	require.Equal(t, int64(1), cleaned) // 老 blocked 行〔不豁免〕
	logCleaned, err := repo.CleanupOldFetchLogs(context.Background(), 7)
	require.NoError(t, err)
	require.Equal(t, int64(1), cleaned)
	require.Equal(t, int64(1), logCleaned)

	// 今天的行保留
	var seenCount, logCount int64
	require.NoError(t, db.Model(&model.RSSTorrentSeen{}).Count(&seenCount).Error)
	require.NoError(t, db.Model(&model.RSSFetchLog{}).Count(&logCount).Error)
	require.Equal(t, int64(1), seenCount)
	require.Equal(t, int64(1), logCount)

	// 0=不清
	require.NoError(t, db.Create(&model.RSSTorrentSeen{
		SiteName: "s", TorrentID: "t3", SubscriptionID: "1",
		Status: "seen", UpdatedAt: time.Now().AddDate(0, 0, -10),
	}).Error)
	cleaned, err = repo.CleanupOldSeen(context.Background(), 0)
	require.NoError(t, err)
	require.Equal(t, int64(0), cleaned)
}
