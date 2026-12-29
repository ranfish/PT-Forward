package reseed

import (
	"context"
	"errors"
	"testing"

	"github.com/ranfish/pt-forward/internal/mocks"
	"github.com/ranfish/pt-forward/internal/model"
	"go.uber.org/zap"
)

// fakeCrossSeedAdapter §59.838: SiteAdapter 桩 + CrossSeedHashMatcher 扩展。
type fakeCrossSeedAdapter struct {
	*mocks.SiteAdapter
	crossSeedResults []*model.CrossSeedMatchResult
	crossSeedErr     error
}

func (f *fakeCrossSeedAdapter) BatchCrossSeedHashes(_ context.Context, _ *model.SiteConfig, _ []string) ([]*model.CrossSeedMatchResult, error) {
	return f.crossSeedResults, f.crossSeedErr
}

func newCrossSeedEngine() *Engine {
	return &Engine{logger: zap.NewNop()}
}

func TestPreloadCrossSeedForSite_Success(t *testing.T) {
	e := newCrossSeedEngine()
	siteInfo := &model.SiteInfo{Name: "可乐"}
	adapter := &fakeCrossSeedAdapter{
		SiteAdapter: &mocks.SiteAdapter{},
		crossSeedResults: []*model.CrossSeedMatchResult{
			{QueryHash: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", TargetInfoHash: "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb", TorrentID: "12325", Size: 100},
			{QueryHash: "cccccccccccccccccccccccccccccccccccccccc", TargetInfoHash: "dddddddddddddddddddddddddddddddddddddddd", TorrentID: "12326", Size: 200},
		},
	}
	mc := &matchConfig{
		ctx: context.Background(),
		ps: &preloadedSites{
			infos:    []*model.SiteInfo{siteInfo},
			configs:  map[string]*model.SiteConfig{"可乐": {Domain: "www.colapt.com", APIKey: "rcapi_test"}},
			adapters: map[string]model.SiteAdapter{"可乐": adapter},
		},
		task:             &model.ReseedTask{MatchMethods: "pieces_hash"},
		crossSeedResults: map[string]map[string][]*model.CrossSeedMatchResult{},
	}
	eligible := []sourceTorrent{
		{InfoHash: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", SiteName: "源站"},
		{InfoHash: "CCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCC", SiteName: "源站"},
	}
	e.preloadCrossSeedForSite(mc, context.Background(), siteInfo, eligible)

	mc.crossSeedMu.Lock()
	got := mc.crossSeedResults["可乐"]
	mc.crossSeedMu.Unlock()
	if len(got) != 2 {
		t.Fatalf("crossSeedResults keys=%d want 2", len(got))
	}
	if len(got["aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"]) != 1 {
		t.Fatalf("hash a 命中行数=%d want 1", len(got["aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"]))
	}

	c := e.matchLayer0CrossSeed(mc, sourceTorrent{InfoHash: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}, siteInfo)
	if c == nil {
		t.Fatal("命中 hash 应出 Candidate")
	}
	if c.TargetTorrentID != "12325" || c.TargetInfoHash != "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb" {
		t.Fatalf("candidate=%+v", c)
	}
	if c.MatchMethod != "crossseed_hash" {
		t.Errorf("MatchMethod=%q want crossseed_hash", c.MatchMethod)
	}
	if c2 := e.matchLayer0CrossSeed(mc, sourceTorrent{InfoHash: "eeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee"}, siteInfo); c2 != nil {
		t.Fatalf("miss hash 应 nil, got %+v", c2)
	}
}

func TestPreloadCrossSeedForSite_Failure(t *testing.T) {
	e := newCrossSeedEngine()
	siteInfo := &model.SiteInfo{Name: "可乐"}
	adapter := &fakeCrossSeedAdapter{
		SiteAdapter:  &mocks.SiteAdapter{},
		crossSeedErr: errors.New("api down"),
	}
	mc := &matchConfig{
		ctx: context.Background(),
		ps: &preloadedSites{
			infos:    []*model.SiteInfo{siteInfo},
			configs:  map[string]*model.SiteConfig{"可乐": {Domain: "www.colapt.com", APIKey: "rcapi_test"}},
			adapters: map[string]model.SiteAdapter{"可乐": adapter},
		},
		task:             &model.ReseedTask{MatchMethods: "pieces_hash"},
		crossSeedResults: map[string]map[string][]*model.CrossSeedMatchResult{},
	}
	eligible := []sourceTorrent{{InfoHash: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", SiteName: "源站"}}
	e.preloadCrossSeedForSite(mc, context.Background(), siteInfo, eligible)

	mc.crossSeedMu.Lock()
	_, ok := mc.crossSeedResults["可乐"]
	mc.crossSeedMu.Unlock()
	if ok {
		t.Fatal("失败时不应写入 crossSeedResults（回退 L2）")
	}
	if c := e.matchLayer0CrossSeed(mc, eligible[0], siteInfo); c != nil {
		t.Fatalf("失败后 matchLayer0CrossSeed 应 nil, got %+v", c)
	}
}

func TestPreloadCrossSeedForSite_NoAdapterOrNoCred(t *testing.T) {
	e := newCrossSeedEngine()
	siteInfo := &model.SiteInfo{Name: "可乐"}
	mc := &matchConfig{
		ctx: context.Background(),
		ps: &preloadedSites{
			infos:   []*model.SiteInfo{siteInfo},
			configs: map[string]*model.SiteConfig{"可乐": {}},
		},
		task:             &model.ReseedTask{MatchMethods: "pieces_hash"},
		crossSeedResults: map[string]map[string][]*model.CrossSeedMatchResult{},
	}
	e.preloadCrossSeedForSite(mc, context.Background(), siteInfo, []sourceTorrent{{InfoHash: "a"}})
	if len(mc.crossSeedResults) != 0 {
		t.Fatalf("无 adapter 不应写入 crossSeedResults: %v", mc.crossSeedResults)
	}

	mc.ps.adapters = map[string]model.SiteAdapter{"可乐": &fakeCrossSeedAdapter{SiteAdapter: &mocks.SiteAdapter{}}}
	e.preloadCrossSeedForSite(mc, context.Background(), siteInfo, []sourceTorrent{{InfoHash: "a"}})
	if len(mc.crossSeedResults) != 0 {
		t.Fatalf("无凭证不应写入 crossSeedResults: %v", mc.crossSeedResults)
	}
}
