package rss

import (
	"testing"
	"time"

	"github.com/ranfish/pt-forward/internal/model"
	"github.com/stretchr/testify/require"
)

// §59.733 锚：detectCache 全局淘汰——孤儿条目周期回收。

// TestExpireDetectCache_OrphanReclaim §59.733: 三形态条目的清扫矩阵。
// -成功条目 TTL 过期→删
// -成功条目 TTL 内→留
// -失败条目退避期满→删〔feed 消失种的孤儿回收核心场景〕
// -失败条目退避期内→留
// -404 失败 24h 内→留〔负缓存语义保持〕
func TestExpireDetectCache_OrphanReclaim(t *testing.T) {
	e := &Engine{}
	now := time.Now()

	// 成功条目：TTL 过期〔>5min〕
	e.detectCache.Store("s1:100", &detectCacheEntry{cachedAt: now.Add(-10 * time.Minute)})
	// 成功条目：TTL 内
	e.detectCache.Store("s2:200", &detectCacheEntry{cachedAt: now})
	// 失败条目：退避期满〔网络错 30min·35min 前〕
	e.detectCache.Store("s3:300", &detectCacheEntry{
		failedDetect: true, failBackoff: detectFailBackoff30m,
		cachedAt: now.Add(-35 * time.Minute),
	})
	// 失败条目：退避期内〔网络错 30min·5min 前〕
	e.detectCache.Store("s4:400", &detectCacheEntry{
		failedDetect: true, failBackoff: detectFailBackoff30m,
		cachedAt: now.Add(-5 * time.Minute),
	})
	// 404 失败：24h 内
	e.detectCache.Store("s5:500", &detectCacheEntry{
		failedDetect: true, failBackoff: detectFailPermanent,
		cachedAt: now.Add(-time.Hour),
	})

	removed := e.ExpireDetectCache()
	require.Equal(t, 2, removed, "过期成功 1+期满失败 1=2 删")
	// 断言留删
	for _, k := range []string{"s1:100", "s3:300"} {
		_, ok := e.detectCache.Load(k)
		require.False(t, ok, "k=%s 应删", k)
	}
	for _, k := range []string{"s2:200", "s4:400", "s5:500"} {
		_, ok := e.detectCache.Load(k)
		require.True(t, ok, "k=%s 应留", k)
	}
}

// TestExpireDetectCache_404DayReclaim §59.733: 404 条目 24h 期满回收
// 〔期满后 feed 再现允许重试一次——语义与 Load 路径一致〕。
func TestExpireDetectCache_404DayReclaim(t *testing.T) {
	e := &Engine{}
	e.storeDetectFailure("s:999", &model.AppError{Code: 31006})
	// cachedAt 未来 25h——已超 24h permanent
	cached, ok0 := e.detectCache.Load("s:999")
	require.True(t, ok0)
	entry := cached.(*detectCacheEntry)
	entry.cachedAt = time.Now().Add(-25 * time.Hour)

	removed := e.ExpireDetectCache()
	require.Equal(t, 1, removed)
	_, ok := e.detectCache.Load("s:999")
	require.False(t, ok, "404 24h 期满应回收")
}
