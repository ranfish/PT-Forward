package reseed

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/ranfish/pt-forward/internal/mocks"
	"github.com/ranfish/pt-forward/internal/model"
	"go.uber.org/zap"
)

// §59.837: preloadPiecesHashCache 限流/批次失败的可见性与回退语义锚。
// 部分批次失败（如好学 10 次/分钟限流）时:
//   - 已成功批次的命中保留在 bySite（L0 仍可用）
//   - 不标记 queriedSites（未查批次的源种在 L0 miss 后仍走 L2，不被误跳过）
//   - feature log 记 partial（全失败 failed，全成功 success）
func TestPreloadPiecesHashCachePartialRateLimit(t *testing.T) {
	db := setupReseedDB(t)
	if err := db.AutoMigrate(&model.ReseedFeatureLog{}); err != nil {
		t.Fatalf("migrate feature log: %v", err)
	}
	e := NewEngine(db, zap.NewNop())

	const (
		siteName = "好学"
		taskID   = uint(7)
	)
	sources := make([]sourceTorrent, 0, 250)
	fc := &fpCache{byKey: make(map[string]*model.ContentFingerprint, 250)}
	for i := 0; i < 250; i++ {
		ih := fmt.Sprintf("%040x", i+1)
		ph := fmt.Sprintf("%040x", i+1001)
		sources = append(sources, sourceTorrent{InfoHash: ih, SiteName: "src", TorrentID: fmt.Sprint(i)})
		fc.byKey[ih+"|src"] = &model.ContentFingerprint{InfoHash: ih, SiteName: "src", PiecesHash: ph}
	}

	calls := 0
	adapter := &testPiecesHashAdapter{
		SiteAdapter: &mocks.SiteAdapter{SupportsSearchByPiecesHashVal: true, FrameworkVal: "hxpt"},
		searchByPiecesHashFn: func(_ context.Context, _ *model.SiteConfig, hashes []string) (map[string]int, error) {
			calls++
			if calls == 1 {
				return map[string]int{hashes[0]: 4321}, nil
			}
			return nil, errors.New("好学 crossseed/lookup rate limit 429: too many requests")
		},
	}
	ps := &preloadedSites{
		infos: []*model.SiteInfo{{Name: siteName}},
		configs: map[string]*model.SiteConfig{
			siteName: {Domain: "hxpt-rate-limit.test", APIKey: "tok", SupportsPiecesHashAPI: true},
		},
		adapters: map[string]model.SiteAdapter{siteName: adapter},
	}

	cache := e.preloadPiecesHashCache(context.Background(), sources, ps, fc, nil, 2, taskID)
	if cache == nil {
		t.Fatal("cache 不应为 nil")
	}
	if calls != 2 {
		t.Fatalf("限流后应中止剩余批次（calls=%d want 2）", calls)
	}
	if cache.wasQueried(siteName) {
		t.Fatal("部分批次失败不应标记该站已完整查询（否则 L2 回退被跳过）")
	}
	if len(cache.bySite[siteName]) != 1 {
		t.Fatalf("首批命中应保留在缓存: %v", cache.bySite[siteName])
	}

	var logs []model.ReseedFeatureLog
	if err := db.Where("task_id = ? AND site = ?", taskID, siteName).Find(&logs).Error; err != nil {
		t.Fatalf("query feature log: %v", err)
	}
	if len(logs) != 1 {
		t.Fatalf("应写 1 条 feature log（got=%d）", len(logs))
	}
	if logs[0].Status != "partial" {
		t.Fatalf("部分批次成功应记 status=partial（got=%q）", logs[0].Status)
	}
	if logs[0].Queried != 250 || logs[0].Matched != 1 {
		t.Fatalf("feature log 计数错: queried=%d matched=%d", logs[0].Queried, logs[0].Matched)
	}
}

// 首批即限流（0 批次成功）：不标记已查询，feature log 记 failed。
func TestPreloadPiecesHashCacheRateLimitFirstBatch(t *testing.T) {
	db := setupReseedDB(t)
	if err := db.AutoMigrate(&model.ReseedFeatureLog{}); err != nil {
		t.Fatalf("migrate feature log: %v", err)
	}
	e := NewEngine(db, zap.NewNop())

	const (
		siteName = "好学"
		taskID   = uint(8)
	)
	sources := make([]sourceTorrent, 0, 120)
	fc := &fpCache{byKey: make(map[string]*model.ContentFingerprint, 120)}
	for i := 0; i < 120; i++ {
		ih := fmt.Sprintf("a%039x", i+1)
		ph := fmt.Sprintf("b%039x", i+1001)
		sources = append(sources, sourceTorrent{InfoHash: ih, SiteName: "src"})
		fc.byKey[ih+"|src"] = &model.ContentFingerprint{InfoHash: ih, SiteName: "src", PiecesHash: ph}
	}

	adapter := &testPiecesHashAdapter{
		SiteAdapter: &mocks.SiteAdapter{SupportsSearchByPiecesHashVal: true, FrameworkVal: "hxpt"},
		searchByPiecesHashFn: func(_ context.Context, _ *model.SiteConfig, _ []string) (map[string]int, error) {
			return nil, errors.New("好学 crossseed/lookup rate limit 429")
		},
	}
	ps := &preloadedSites{
		infos: []*model.SiteInfo{{Name: siteName}},
		configs: map[string]*model.SiteConfig{
			siteName: {Domain: "hxpt-rate-limit-first.test", APIKey: "tok", SupportsPiecesHashAPI: true},
		},
		adapters: map[string]model.SiteAdapter{siteName: adapter},
	}

	cache := e.preloadPiecesHashCache(context.Background(), sources, ps, fc, nil, 2, taskID)
	if cache == nil {
		t.Fatal("cache 不应为 nil")
	}
	if cache.wasQueried(siteName) {
		t.Fatal("首批即限流不应标记已完整查询")
	}
	var logs []model.ReseedFeatureLog
	if err := db.Where("task_id = ? AND site = ?", taskID, siteName).Find(&logs).Error; err != nil {
		t.Fatalf("query feature log: %v", err)
	}
	if len(logs) != 1 || logs[0].Status != "failed" {
		t.Fatalf("首限流应记 status=failed（got=%v）", logs)
	}
}

// 全部批次成功：标记 queriedSites=true，feature log 记 success。
func TestPreloadPiecesHashCacheComplete(t *testing.T) {
	db := setupReseedDB(t)
	if err := db.AutoMigrate(&model.ReseedFeatureLog{}); err != nil {
		t.Fatalf("migrate feature log: %v", err)
	}
	e := NewEngine(db, zap.NewNop())

	const (
		siteName = "好学"
		taskID   = uint(9)
	)
	sources := make([]sourceTorrent, 0, 150)
	fc := &fpCache{byKey: make(map[string]*model.ContentFingerprint, 150)}
	for i := 0; i < 150; i++ {
		ih := fmt.Sprintf("c%039x", i+1)
		ph := fmt.Sprintf("d%039x", i+1001)
		sources = append(sources, sourceTorrent{InfoHash: ih, SiteName: "src"})
		fc.byKey[ih+"|src"] = &model.ContentFingerprint{InfoHash: ih, SiteName: "src", PiecesHash: ph}
	}

	calls := 0
	adapter := &testPiecesHashAdapter{
		SiteAdapter: &mocks.SiteAdapter{SupportsSearchByPiecesHashVal: true, FrameworkVal: "hxpt"},
		searchByPiecesHashFn: func(_ context.Context, _ *model.SiteConfig, hashes []string) (map[string]int, error) {
			calls++
			return map[string]int{hashes[0]: 9000 + calls}, nil
		},
	}
	ps := &preloadedSites{
		infos: []*model.SiteInfo{{Name: siteName}},
		configs: map[string]*model.SiteConfig{
			siteName: {Domain: "hxpt-complete.test", APIKey: "tok", SupportsPiecesHashAPI: true},
		},
		adapters: map[string]model.SiteAdapter{siteName: adapter},
	}

	cache := e.preloadPiecesHashCache(context.Background(), sources, ps, fc, nil, 2, taskID)
	if cache == nil {
		t.Fatal("cache 不应为 nil")
	}
	if calls != 2 {
		t.Fatalf("150 hash 应按 100/50 分 2 批（calls=%d）", calls)
	}
	if !cache.wasQueried(siteName) {
		t.Fatal("全部批次成功应标记该站已完整查询")
	}
	if len(cache.bySite[siteName]) != 2 {
		t.Fatalf("两批命中应合并保留（got=%d）", len(cache.bySite[siteName]))
	}
	var logs []model.ReseedFeatureLog
	if err := db.Where("task_id = ? AND site = ?", taskID, siteName).Find(&logs).Error; err != nil {
		t.Fatalf("query feature log: %v", err)
	}
	if len(logs) != 1 || logs[0].Status != "success" || logs[0].Matched != 2 {
		t.Fatalf("全成功 feature log 应为 success/matched=2（got=%v）", logs)
	}
}
