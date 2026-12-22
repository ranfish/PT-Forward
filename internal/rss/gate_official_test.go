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

// ===== §59.760: 官种门块级兜底锚 =====

// groupFromBracketedTitle 表驱动——含用户 DryRun 实贴三条真实 title
// 〔243 朋友站勾选「类型+标题+副标题+大小」形态〕。
func TestGroupFromBracketedTitle(t *testing.T) {
	tests := []struct {
		name  string
		title string
		want  string
	}{
		// 用户 DryRun 实贴（英文块 [..] 包裹——主体提取被 §59.64 吞块）
		{"DryRun实贴1", "[电影] 【狂野之河/惊涛骇浪】DIY官译简繁字幕 [The River Wild 1994 UHD BluRay 2160p x265 10bit DV HDR mUHD-FRDS] [12.18 GiB]", "FRDS"},
		{"DryRun实贴2", "[电影] 【法律之上 / 热血高手 / 赤手威龙】10bit HEVC版本 英语 简繁英双语字幕 [Above the Law 1988 BluRay 1080p x265 10bit DDP5.1 MNHD-FRDS] [9.16 GiB]", "FRDS"},
		{"DryRun实贴3", "[电影] 【暗杀1932】10bit HEVC版本 国语 简繁英字幕 [Assassination1932 2025 BluRay 1080p x265 10bit DDP5.1 MNHD-FRDS] [6.51 GiB]", "FRDS"},
		// 类型块跳过〔中文提取空〕+体积块跳过〔非组词〕
		{"仅类型体积块", "[电影] 【无组名内容】[9.16 GiB]", ""},
		// 无块形态〔未勾副标题的朋友站/一般站〕→空
		{"无块", "[电影] 【中文】10bit HEVC版本 [9.16 GiB]", ""},
		// 主体直提形态〔一般站——不进兜底路径的形态验证〕
		{"块内£形态", "[电影] 【中文】 [X 2026 1080p ￡cXcY@FRDS] [1.5 GiB]", "FRDS"},
	}
	for _, tt := range tests {
		if got := groupFromBracketedTitle(tt.title); got != tt.want {
			t.Errorf("%s: groupFromBracketedTitle(%q) = %q, want %q", tt.name, tt.title, got, tt.want)
		}
	}
}

// officialRejection 兜底集成锚：块内组名→映射判定（match 放行/mismatch 拦）。
func TestOfficialRejection_BracketFallback(t *testing.T) {
	eng := &Engine{sourceDetector: &fakeDetector{mapping: map[string]string{
		"FRDS":  "朋友",
		"CMCTV": "瓷器",
	}}}
	ctx := context.Background()

	// 朋友站订阅 + 两块 title〔块内 FRDS〕→ 官组映射==朋友 → 放行
	ev := &model.RSSTorrentEvent{Title: "[电影] 【狂野之河/惊涛骇浪】DIY官译简繁字幕 [The River Wild 1994 UHD BluRay 2160p x265 10bit DV HDR mUHD-FRDS] [12.18 GiB]"}
	require.Equal(t, "", eng.officialRejection(ctx, ev, "朋友"))

	// 非本站官组：块内 FRDS 但订阅站=瓷器 → mismatch 拦〔零误放验证〕
	require.Equal(t, "official_only_mismatch", eng.officialRejection(ctx, ev, "瓷器"))

	// 块内无组名〔未勾副标题形态〕→ no_group〔兜底无从提取——配置级责任〕
	ev2 := &model.RSSTorrentEvent{Title: "[电影] 【法律之上】10bit HEVC版本 [9.16 GiB]"}
	require.Equal(t, "official_only_no_group", eng.officialRejection(ctx, ev2, "朋友"))
}
