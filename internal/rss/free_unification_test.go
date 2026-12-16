package rss

// §59.718 锚：IsFree 收紧〔2x50 排除〕+free 条件跳过〔免费语义归一 scrapeFree〕。
import (
	"context"
	"fmt"
	"testing"

	"github.com/ranfish/pt-forward/internal/mocks"
	"github.com/ranfish/pt-forward/internal/model"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
)

// TestIsFreeExcludes2x50 §59.718: 探测 2x50→IsFree=false〔半价≠免费〕。
// 旧形态〔§55.19〕IsFree 含 2x50——收紧后 {FREE, 2xFree}。
func TestIsFreeExcludes2x50(t *testing.T) {
	// 2x50 探测结果
	ev := &model.RSSTorrentEvent{TorrentID: "900", Title: "X 2026-CMCTV"}
	_ = ev
	// 直接验证收紧逻辑：模型层无独立函数——走 detect 锚
	eng, db := newEngineWithDB(t)
	makeSite(db, t, "testsit", "testsit.com")
	srv := serveRssWithItems(t, rssItem(
		"HalfPrice Torrent",
		"https://testsit.com/download.php?id=900",
		"900",
		"abc123def456abc123def456abc123def456ab900",
		"4700000000",
	))
	sub := makeSub(db, t, "2x50-sub", "testsit", []string{srv.URL})
	require.NoError(t, db.Model(sub).Update("scrape_free", true).Error)
	eng.fetcher = NewFetcherWithClient(srv.Client(), zap.NewNop())

	// mock 探测：2x50
	eng.SetSiteProvider(provider2x50("2X50"))

	result, err := eng.DryRun(context.Background(), sub)
	require.NoError(t, err)
	// 2x50 → IsFree=false → ScrapeFree 拒 not_free
	require.Len(t, result.Items, 1)
	require.Equal(t, "not_free", result.Items[0].FreeState, "2x50 应 not_free〔收紧〕")
	require.Equal(t, "rejected", result.Items[0].Status)
}

// TestIsFreeIncludesFreeFamily §59.718: FREE/2xFree 仍 IsFree=true〔对照锚〕。
func TestIsFreeIncludesFreeFamily(t *testing.T) {
	for _, level := range []string{"FREE", "2XFREE"} {
		eng, db := newEngineWithDB(t)
		makeSite(db, t, "testsit", "testsit.com")
		srv := serveRssWithItems(t, rssItem(
			fmt.Sprintf("Free Torrent %s", level),
			"https://testsit.com/download.php?id=901",
			"901",
			"abc123def456abc123def456abc123def456ab901",
			"4700000000",
		))
		sub := makeSub(db, t, "free-sub", "testsit", []string{srv.URL})
		require.NoError(t, db.Model(sub).Update("scrape_free", true).Error)
		eng.fetcher = NewFetcherWithClient(srv.Client(), zap.NewNop())
		eng.SetSiteProvider(provider2x50(level))

		result, err := eng.DryRun(context.Background(), sub)
		require.NoError(t, err)
		require.Len(t, result.Items, 1)
		require.Equal(t, "free", result.Items[0].FreeState, fmt.Sprintf("%s 应 free", level))
	}
}

// TestFreeConditionSkipped §59.718: free 条件跳过〔免费语义归一 scrapeFree——
// 门关+free=true 条件=不再拒〔条件被跳过〕〕。
func TestFreeConditionSkipped(t *testing.T) {
	eng, db := newEngineWithDB(t)
	makeSite(db, t, "testsit", "testsit.com")
	srv := serveRssWithItems(t, rssItem(
		"Cond Torrent",
		"https://testsit.com/download.php?id=902",
		"902",
		"abc123def456abc123def456abc123def456ab902",
		"4700000000",
	))
	sub := makeSub(db, t, "cond-sub", "testsit", []string{srv.URL})
	// ScrapeFree 关 + free=true 条件〔存量未迁移形态〕——语义归一后条件跳过→种子不被 free 条件拒
	require.NoError(t, db.Model(sub).Update("scrape_free", false).Error)
	require.NoError(t, db.Model(sub).Update("conditions", `[{"key":"free","compare_type":"equals","value":"true"}]`).Error)
	eng.fetcher = NewFetcherWithClient(srv.Client(), zap.NewNop())
	eng.SetSiteProvider(provider2x50("NONE"))

	result, err := eng.DryRun(context.Background(), sub)
	require.NoError(t, err)
	require.Len(t, result.Items, 1)
	// free 条件跳过〔§59.718〕——不免费种子不被拒〔ScrapeFree 关=全收语义〕
	require.NotEqual(t, "condition_not_matched", result.Items[0].Reason,
		"free 条件应跳过——免费语义归一 scrapeFree")
}

// provider2x50 探测 mock：按 level 返回〔mocks.SiteInfoProvider Fn 模式〕。
func provider2x50(level string) *mocks.SiteInfoProvider {
	return &mocks.SiteInfoProvider{
		GetSiteConfigFn: func(ctx context.Context, domain string) (*model.SiteConfig, error) {
			return &model.SiteConfig{}, nil
		},
		GetAdapterFn: func(ctx context.Context, domain string) (model.SiteAdapter, error) {
			return &mocks.SiteAdapter{
				DetectDiscountFn: func(ctx context.Context, config *model.SiteConfig, torrentID string) (*model.DiscountResult, error) {
					return &model.DiscountResult{Level: model.DiscountLevel(level)}, nil
				},
				DetectHRFn: func(ctx context.Context, config *model.SiteConfig, torrentID string) (*model.HRResult, error) {
					return &model.HRResult{HasHR: false}, nil
				},
			}, nil
		},
	}
}
