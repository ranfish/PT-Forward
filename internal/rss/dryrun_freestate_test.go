package rss

// §59.712 锚：试运行免费态三源〔feed 证据/seen 缓存/有界探测〕+
// ScrapeFree/HR 门对齐真实链〔试运行不再把首见免费种误判收费〕。
import (
	"context"
	"fmt"
	"testing"

	"github.com/ranfish/pt-forward/internal/mocks"
	"github.com/ranfish/pt-forward/internal/model"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
)

// rssItemWithDesc 自定义 item（带 description——feed 优惠证据通道）。
func rssItemWithDesc(title, link, guid, hash, size, desc string) string {
	return fmt.Sprintf(`<item>
<title>%s</title>
<link>%s</link>
<guid>%s</guid>
<description>%s</description>
<enclosure url="%s" length="%s" type="application/x-bittorrent"/>
<hash>%s</hash>
<size>%s</size>
</item>`, title, link, guid, desc, link, size, hash, size)
}

// detectAdapterMock 探测 mock：单独 DetectDiscount/DetectHR 接口形态
// 〔mocks.SiteAdapter 的 Fn 字段配置〕。
func detectAdapterMock(free bool, hasHR bool) *mocks.SiteAdapter {
	level := model.DiscountNone
	if free {
		level = model.DiscountFree
	}
	return &mocks.SiteAdapter{
		DetectDiscountFn: func(ctx context.Context, config *model.SiteConfig, torrentID string) (*model.DiscountResult, error) {
			return &model.DiscountResult{Level: level}, nil
		},
		DetectHRFn: func(ctx context.Context, config *model.SiteConfig, torrentID string) (*model.HRResult, error) {
			return &model.HRResult{HasHR: hasHR, SeedTimeH: 72}, nil
		},
	}
}

// TestDryRunFreeStateOf §59.712 锚：三态判定按 source 分派〔纯函数〕。
func TestDryRunFreeStateOf(t *testing.T) {
	freeEv := &model.RSSTorrentEvent{IsFree: true}
	require.Equal(t, "free", freeStateOf(freeEv, "feed"))
	require.Equal(t, "free", freeStateOf(freeEv, "probed"))

	// feed 有证据行——非 free 类=确定 not_free〔含 NONE〕
	noneEv := &model.RSSTorrentEvent{DiscountLevel: model.DiscountNone}
	require.Equal(t, "not_free", freeStateOf(noneEv, "feed"))

	// probed 成功——NONE 也是确定
	probedEv := &model.RSSTorrentEvent{}
	require.Equal(t, "not_free", freeStateOf(probedEv, "probed"))

	// cached 无级别+IsFree=false——诚实 unknown〔探测失败默认 false 同形〕
	cachedEv := &model.RSSTorrentEvent{}
	require.Equal(t, "unknown", freeStateOf(cachedEv, "cached"))
	// cached 有非 free 级别——not_free
	cachedLv := &model.RSSTorrentEvent{DiscountLevel: model.DiscountNone}
	require.Equal(t, "not_free", freeStateOf(cachedLv, "cached"))

	// 失败/超界——unknown
	require.Equal(t, "unknown", freeStateOf(cachedEv, "probe_failed"))
	require.Equal(t, "unknown", freeStateOf(cachedEv, "unprobed"))
}

// TestDryRunFeedEvidenceSource §59.712 锚：feed 优惠证据短路〔零网络〕。
func TestDryRunFeedEvidenceSource(t *testing.T) {
	eng, db := newEngineWithDB(t)
	makeSite(db, t, "testsit", "testsit.com")

	// description 带「优惠：免费」行——肉丝系 feed 证据形态
	srv := serveRssWithItems(t, rssItemWithDesc(
		"Feed Free Torrent",
		"https://testsit.com/download.php?id=200",
		"200",
		"abc123def456abc123def456abc123def456ab200",
		"4700000000",
		"优惠：免费（至 2030-01-01）",
	))
	sub := makeSub(db, t, "feed-sub", "testsit", []string{srv.URL})
	eng.fetcher = NewFetcherWithClient(srv.Client(), zap.NewNop())

	// 无 siteProvider——feed 证据应短路不触发探测（provider nil 时探测
	// 分支会失败——feed 优先级更高不触及）
	result, err := eng.DryRun(context.Background(), sub)
	require.NoError(t, err)
	require.Len(t, result.Items, 1)
	require.Equal(t, "free", result.Items[0].FreeState)
	require.Equal(t, "feed", result.Items[0].FreeSource)
	require.Equal(t, "matched", result.Items[0].Status)
}

// TestDryRunSeenCacheSource §59.712 锚：seen 缓存恢复〔持久层——跨订阅〕。
func TestDryRunSeenCacheSource(t *testing.T) {
	eng, db := newEngineWithDB(t)
	makeSite(db, t, "testsit", "testsit.com")

	srv := serveRssWithItems(t, rssItem(
		"Cache Free Torrent",
		"https://testsit.com/download.php?id=300",
		"300",
		"abc123def456abc123def456abc123def456ab300",
		"4700000000",
	))
	sub := makeSub(db, t, "cache-sub", "testsit", []string{srv.URL})
	eng.fetcher = NewFetcherWithClient(srv.Client(), zap.NewNop())

	// 预插 seen 行〔其它订阅见过的免费记录〕
	otherSeen := &model.RSSTorrentSeen{
		SiteName: "testsit", TorrentID: "300", SubscriptionID: "999",
		InfoHash: "abc", IsFree: true, Discount: model.DiscountFree,
		Status: "seen",
	}
	require.NoError(t, db.Create(otherSeen).Error)

	result, err := eng.DryRun(context.Background(), sub)
	require.NoError(t, err)
	require.Len(t, result.Items, 1)
	require.Equal(t, "free", result.Items[0].FreeState)
	require.Equal(t, "cached", result.Items[0].FreeSource)
}

// TestDryRunProbedSourceAndLimit §59.712 锚：有界探测〔前 10 颗真查·
// 第 11 颗 unprobed unknown〕+探测结果驱动 ScrapeFree 门。
func TestDryRunProbedSourceAndLimit(t *testing.T) {
	eng, db := newEngineWithDB(t)
	makeSite(db, t, "testsit", "testsit.com")

	// 11 颗首见种子
	items := ""
	for i := 0; i < 11; i++ {
		tid := fmt.Sprintf("%d", 400+i)
		items += rssItem(
			fmt.Sprintf("Probed Torrent %d", i),
			fmt.Sprintf("https://testsit.com/download.php?id=%s", tid),
			tid,
			fmt.Sprintf("abc123def456abc123def456abc123def456ab%03d", i),
			"4700000000",
		)
	}
	srv := serveRssWithItems(t, items)
	// ScrapeFree 订阅——探测免费→不拒；unprobed→not_free 拒
	sub := makeSub(db, t, "probe-sub", "testsit", []string{srv.URL})
	require.NoError(t, db.Model(sub).Update("scrape_free", true).Error)
	eng.fetcher = NewFetcherWithClient(srv.Client(), zap.NewNop())

	// mock 探测：全部返回免费
	eng.SetSiteProvider(&mocks.SiteInfoProvider{
		GetSiteConfigFn: func(ctx context.Context, domain string) (*model.SiteConfig, error) {
			return &model.SiteConfig{}, nil
		},
		GetAdapterFn: func(ctx context.Context, domain string) (model.SiteAdapter, error) {
			return detectAdapterMock(true, false), nil
		},
	})

	result, err := eng.DryRun(context.Background(), sub)
	require.NoError(t, err)
	require.Len(t, result.Items, 11)

	probedN, unprobedN := 0, 0
	for _, it := range result.Items {
		switch it.FreeSource {
		case "probed":
			probedN++
			require.Equal(t, "free", it.FreeState)
			require.Equal(t, "matched", it.Status, "探测免费+ScrapeFree 不拒")
		case "unprobed":
			unprobedN++
			require.Equal(t, "unknown", it.FreeState)
			require.Equal(t, "rejected", it.Status)
			require.Equal(t, "not_free", it.Reason, "超界 unknown+ScrapeFree 拒（诚实呈现）")
		}
	}
	require.Equal(t, 10, probedN, "有界上限 10")
	require.Equal(t, 1, unprobedN, "第 11 颗超界")
}

// TestDryRunScrapeFreeNotFreeRejected §59.712 锚：探测确认不免费+
// ScrapeFree → rejected not_free〔试跑预览能力〕。
func TestDryRunScrapeFreeNotFreeRejected(t *testing.T) {
	eng, db := newEngineWithDB(t)
	makeSite(db, t, "testsit", "testsit.com")

	srv := serveRssWithItems(t, rssItem(
		"Paid Torrent",
		"https://testsit.com/download.php?id=500",
		"500",
		"abc123def456abc123def456abc123def456ab500",
		"4700000000",
	))
	sub := makeSub(db, t, "paid-sub", "testsit", []string{srv.URL})
	require.NoError(t, db.Model(sub).Update("scrape_free", true).Error)
	eng.fetcher = NewFetcherWithClient(srv.Client(), zap.NewNop())

	// mock 探测：不免费（NONE）
	eng.SetSiteProvider(&mocks.SiteInfoProvider{
		GetSiteConfigFn: func(ctx context.Context, domain string) (*model.SiteConfig, error) {
			return &model.SiteConfig{}, nil
		},
		GetAdapterFn: func(ctx context.Context, domain string) (model.SiteAdapter, error) {
			return detectAdapterMock(false, false), nil
		},
	})

	result, err := eng.DryRun(context.Background(), sub)
	require.NoError(t, err)
	require.Len(t, result.Items, 1)
	require.Equal(t, "not_free", result.Items[0].FreeState)
	require.Equal(t, "probed", result.Items[0].FreeSource)
	require.Equal(t, "rejected", result.Items[0].Status)
	require.Equal(t, "not_free", result.Items[0].Reason)
	require.Equal(t, 1, result.Rejected)
}

// TestDryRunHRSkipGate §59.712 锚：HR 门对齐真实链〔siteHRStrategy=skip〕。
func TestDryRunHRSkipGate(t *testing.T) {
	eng, db := newEngineWithDB(t)
	makeSite(db, t, "testsit", "testsit.com")

	srv := serveRssWithItems(t, rssItem(
		"HR Torrent",
		"https://testsit.com/download.php?id=600",
		"600",
		"abc123def456abc123def456abc123def456ab600",
		"4700000000",
	))
	sub := makeSub(db, t, "hr-sub", "testsit", []string{srv.URL})
	eng.fetcher = NewFetcherWithClient(srv.Client(), zap.NewNop())

	// mock 探测：HR 种+站点策略 skip
	eng.SetSiteProvider(&mocks.SiteInfoProvider{
		GetSiteConfigFn: func(ctx context.Context, domain string) (*model.SiteConfig, error) {
			return &model.SiteConfig{HRStrategy: "skip"}, nil
		},
		GetAdapterFn: func(ctx context.Context, domain string) (model.SiteAdapter, error) {
			return detectAdapterMock(true, true), nil
		},
	})

	result, err := eng.DryRun(context.Background(), sub)
	require.NoError(t, err)
	require.Len(t, result.Items, 1)
	require.Equal(t, "rejected", result.Items[0].Status)
	require.Equal(t, "hr_skip", result.Items[0].Reason)
}

// TestDryRunConditionsUseProbedFreeState §59.712 锚：探测填充的免费态
// 驱动 conditions 匹配〔试运行与真实链输入对齐〕。
func TestDryRunConditionsUseProbedFreeState(t *testing.T) {
	eng, db := newEngineWithDB(t)
	makeSite(db, t, "testsit", "testsit.com")

	srv := serveRssWithItems(t, rssItem(
		"Condition Match Torrent",
		"https://testsit.com/download.php?id=700",
		"700",
		"abc123def456abc123def456abc123def456ab700",
		"4700000000",
	))
	sub := makeSub(db, t, "cond-sub", "testsit", []string{srv.URL})
	// condition: 免费=是
	require.NoError(t, db.Model(sub).Update("conditions", `[{"field":"discount","operator":"eq","value":"FREE"}]`).Error)
	eng.fetcher = NewFetcherWithClient(srv.Client(), zap.NewNop())

	// mock 探测：免费
	eng.SetSiteProvider(&mocks.SiteInfoProvider{
		GetSiteConfigFn: func(ctx context.Context, domain string) (*model.SiteConfig, error) {
			return &model.SiteConfig{}, nil
		},
		GetAdapterFn: func(ctx context.Context, domain string) (model.SiteAdapter, error) {
			return detectAdapterMock(true, false), nil
		},
	})

	result, err := eng.DryRun(context.Background(), sub)
	require.NoError(t, err)
	require.Len(t, result.Items, 1)
	// 探测免费→discount 条件命中→matched〔修复前：IsFree=false→
	// condition_not_matched 假拒〕
	require.Equal(t, "matched", result.Items[0].Status)
	require.Equal(t, 1, result.Matched)
}
