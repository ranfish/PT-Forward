package reseed

import (
	"context"
	"strings"
	"time"

	"github.com/ranfish/pt-forward/internal/model"
	"go.uber.org/zap"
)

// preloadCrossSeedForSite §59.838: cross-seed 独立 L0 子通道——站级批量
// 预查一次查完该站全部源 hash（adapter 内部 500/批自动切批）。结果按
// QueryHash 归组写入 mc.crossSeedResults[site]；nil map=该站未预查
// （matchAtSite 回退 L2 搜索）。失败静默跳过（Info 日志）——crossseed
// 是独立信息源，miss 不抑制 L2，非负缓存。
func (e *Engine) preloadCrossSeedForSite(mc *matchConfig, ctx context.Context, siteInfo *model.SiteInfo, eligible []sourceTorrent) {
	if mc == nil || mc.task == nil || !hasMatchMethod(mc.task.MatchMethods, "pieces_hash") {
		return
	}
	if mc.ps == nil {
		return
	}
	adapter := mc.ps.adapters[siteInfo.Name]
	config := mc.ps.configs[siteInfo.Name]
	if adapter == nil || config == nil {
		return
	}
	m, ok := adapter.(model.CrossSeedHashMatcher)
	if !ok {
		return
	}
	if config.APIKey == "" && config.Cookie == "" && config.Passkey == "" {
		return
	}

	seen := map[string]bool{}
	hashes := make([]string, 0, len(eligible))
	for _, src := range eligible {
		h := strings.ToLower(src.InfoHash)
		if h != "" && !seen[h] {
			seen[h] = true
			hashes = append(hashes, h)
		}
	}
	if len(hashes) == 0 {
		return
	}

	start := time.Now()
	results, err := m.BatchCrossSeedHashes(ctx, config, hashes)
	if err != nil {
		if e.logger != nil {
			e.logger.Info("L0 cross-seed 预查失败（回退 L2 搜索）",
				zap.String("site", siteInfo.Name),
				zap.Int("hashes", len(hashes)),
				zap.Duration("elapsed", time.Since(start)),
				zap.Error(err))
		}
		return
	}

	cache := make(map[string][]*model.CrossSeedMatchResult, len(results))
	for _, r := range results {
		if r == nil || r.QueryHash == "" {
			continue
		}
		key := strings.ToLower(r.QueryHash)
		cache[key] = append(cache[key], r)
	}

	mc.crossSeedMu.Lock()
	if mc.crossSeedResults == nil {
		mc.crossSeedResults = map[string]map[string][]*model.CrossSeedMatchResult{}
	}
	mc.crossSeedResults[siteInfo.Name] = cache
	mc.crossSeedMu.Unlock()

	if e.logger != nil {
		e.logger.Info("L0 cross-seed 预查完成",
			zap.String("site", siteInfo.Name),
			zap.Int("queried", len(hashes)),
			zap.Int("hits", len(results)),
			zap.Duration("elapsed", time.Since(start)))
	}
}

// matchLayer0CrossSeed §59.838: cross-seed 独立 L0 子通道——预查缓存命中
// 即出 Candidate（MatchMethod=crossseed_hash）。同一 QueryHash 多行时取
// 第一条非空 TorrentID（引擎单 Candidate 形态）。miss 返回 nil（不抑制
// L2——独立信息源）。
func (e *Engine) matchLayer0CrossSeed(mc *matchConfig, src sourceTorrent, siteInfo *model.SiteInfo) *model.Candidate {
	if mc == nil || mc.crossSeedResults == nil {
		return nil
	}
	mc.crossSeedMu.Lock()
	siteCache := mc.crossSeedResults[siteInfo.Name]
	rs := siteCache[strings.ToLower(src.InfoHash)]
	mc.crossSeedMu.Unlock()
	if len(rs) == 0 {
		return nil
	}
	for _, r := range rs {
		if r == nil || r.TorrentID == "" {
			continue
		}
		return &model.Candidate{
			TargetSite:      siteInfo.Name,
			TargetTorrentID: r.TorrentID,
			TargetInfoHash:  r.TargetInfoHash,
			Confidence:      1.0,
			MatchMethod:     "crossseed_hash",
		}
	}
	return nil
}
