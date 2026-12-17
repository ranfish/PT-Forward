package rss

import (
	"testing"
	"time"

	"github.com/ranfish/pt-forward/internal/model"
	"github.com/stretchr/testify/require"
)

// §59.729 锚：detect 失败分类缓存——404 永久/网络 30min/403 1h 分级退避。

// TestClassifyDetectFailure §59.729: 失败错误→退避时长分类。
func TestClassifyDetectFailure(t *testing.T) {
	// AppError 形态〔adapter 的 notFound/network 家族〕
	require.Equal(t, detectFailPermanent, classifyDetectFailure(&model.AppError{Code: 31006, Message: "种子不存在或已被删除"}))
	require.Equal(t, detectFailBackoff30m, classifyDetectFailure(&model.AppError{Code: 31001, Message: "请求详情页失败"}))
	// 文本形态兜底
	require.Equal(t, detectFailPermanent, classifyDetectFailure(errOf("404 Not Found")))
	require.Equal(t, detectFailPermanent, classifyDetectFailure(errOf("种子不存在")))
	require.Equal(t, detectFailBackoff1h, classifyDetectFailure(errOf("403 Forbidden")))
	// 网络瞬态默认 30min
	require.Equal(t, detectFailBackoff30m, classifyDetectFailure(errOf("context deadline exceeded")))
	require.Equal(t, detectFailBackoff30m, classifyDetectFailure(errOf("connection refused")))
	require.Zero(t, classifyDetectFailure(nil))
}

func errOf(msg string) error { return &model.AppError{Code: 0, Message: msg} }

// TestStoreDetectFailure §59.729: 失败负缓存写入与退避判定〔Load 侧逻辑〕。
func TestStoreDetectFailure(t *testing.T) {
	e := &Engine{}
	key := "site:12345"
	e.storeDetectFailure(key, errOf("context deadline exceeded"))

	cached, ok := e.detectCache.Load(key)
	require.True(t, ok, "失败条目应写入")
	entry := cached.(*detectCacheEntry)
	require.True(t, entry.failedDetect)
	require.Equal(t, detectFailBackoff30m, entry.failBackoff)
	// 退避期内（刚写入）：Load 判定 false〔零重访〕
	require.True(t, time.Since(entry.cachedAt) < entry.failBackoff)

	// 永久负缓存：404 形态
	e.storeDetectFailure(key, &model.AppError{Code: 31006})
	cached2, ok2 := e.detectCache.Load(key)
	require.True(t, ok2)
	entry2 := cached2.(*detectCacheEntry)
	require.Equal(t, detectFailPermanent, entry2.failBackoff)
}

// TestDetectFailPermanentConstant §59.729: 分级常量编译锚。
func TestDetectFailPermanentConstant(t *testing.T) {
	require.Equal(t, 24*time.Hour, detectFailPermanent)
	require.Equal(t, 30*time.Minute, detectFailBackoff30m)
	require.Equal(t, time.Hour, detectFailBackoff1h)
}
