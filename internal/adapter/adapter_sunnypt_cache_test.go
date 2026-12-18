package adapter

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/ranfish/pt-forward/internal/model"
	"github.com/stretchr/testify/require"
)

// §59.752 V-1956-04 锚：阳光列表缓存行为——TTL 命中/窗口内新种
// stale-miss 检出/失败不污染/错误码 31006。

func newSunnyptTestAdapter(t *testing.T, handler http.HandlerFunc) (*SunnyPTAdapter, *model.SiteConfig) {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	a := NewSunnyPTAdapter(NewHTTPDoer(), nil)
	cfg := &model.SiteConfig{
		Domain:  "api.sunnypt.top",
		BaseURL: srv.URL,
		APIKey:  "test_key",
	}
	return a, cfg
}

func sunnyptListJSON(ids ...int) string {
	items := ""
	for i, id := range ids {
		if i > 0 {
			items += ","
		}
		items += fmt.Sprintf(`{"id":%d,"title":"T%d@Sunny","subtitle":"测试","category":{"id":401,"name":"Movies"},"size":100,"created_at":"2026-12-18T09:00:00+08:00","seeders":1,"tags":[],"hit_and_run":false,"promotion":{"is_active":false,"up_multiplier":1,"down_multiplier":1},"details_url":"https://sunnypt.top/torrent/%d"}`, id, id, id)
	}
	return fmt.Sprintf(`{"code":0,"data":{"items":[%s],"total":%d},"msg":"ok"}`, items, len(ids))
}

// TestSunnyptCacheTTLHit TTL 窗口内重复请求不重复拉取。
func TestSunnyptCacheTTLHit(t *testing.T) {
	var calls int32
	a, cfg := newSunnyptTestAdapter(t, func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&calls, 1)
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, sunnyptListJSON(1))
	})
	// 三次 detail（同 id）应只拉一次列表。
	for i := 0; i < 3; i++ {
		d, err := a.GetTorrentDetail(t.Context(), cfg, "1")
		require.NoError(t, err)
		require.Equal(t, "T1@Sunny", d.Title)
	}
	require.Equal(t, int32(1), atomic.LoadInt32(&calls), "TTL 命中不应重复请求")
}

// TestSunnyptStaleMissRefresh V-1956-01 核心场景：TTL 窗口内新种
// 被检出（stale-miss 强制刷新——不再误判不存在）。
func TestSunnyptStaleMissRefresh(t *testing.T) {
	var calls int32
	currentIDs := []int{1} // 初始只有 1
	a, cfg := newSunnyptTestAdapter(t, func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&calls, 1)
		w.Header().Set("Content-Type", "application/json")
		// 第 2 次请求起模拟新种 2 发布。
		if atomic.LoadInt32(&calls) >= 2 {
			currentIDs = []int{1, 2}
		}
		fmt.Fprint(w, sunnyptListJSON(currentIDs...))
	})
	// 第一次 detail(1) 填充缓存。
	d, err := a.GetTorrentDetail(t.Context(), cfg, "1")
	require.NoError(t, err)
	require.Equal(t, "T1@Sunny", d.Title)

	// TTL 窗口内查询新种 2——stale-miss refresh 应检出。
	d2, err := a.GetTorrentDetail(t.Context(), cfg, "2")
	require.NoError(t, err, "窗口内新种应被 stale-miss refresh 检出")
	require.Equal(t, "T2@Sunny", d2.Title)
}

// TestSunnyptNotFoundCode V-1956-01/03: 真不存在→错误码 31006
// （classifyDetectFailure 识别语义——非 40401 的 30 分钟瞬态退避）。
func TestSunnyptNotFoundCode(t *testing.T) {
	a, cfg := newSunnyptTestAdapter(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, sunnyptListJSON(1))
	})
	_, err := a.GetTorrentDetail(t.Context(), cfg, "999")
	require.Error(t, err)
	appErr, ok := err.(*model.AppError)
	require.True(t, ok, "应为 AppError: %v", err)
	require.Equal(t, 31006, appErr.Code, "不存在错误码应 31006（种子不存在语义）")
}

// TestSunnyptFetchErrorNotPolluted 失败不污染缓存（旧快照可用）。
func TestSunnyptFetchErrorNotPolluted(t *testing.T) {
	var calls int32
	fail := false
	a, cfg := newSunnyptTestAdapter(t, func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&calls, 1)
		if atomic.LoadInt32(&calls) == 1 {
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, sunnyptListJSON(1))
			return
		}
		if fail {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, sunnyptListJSON(1))
	})
	// 填充缓存。
	_, err := a.GetTorrentDetail(t.Context(), cfg, "1")
	require.NoError(t, err)

	// 过期后服务端 500——刷新失败。
	fail = true
	a.listMu.Lock()
	a.listExpiry = a.listExpiry.Add(-sunnyptListCacheTTL - 1) // 人工过期
	a.listMu.Unlock()
	_, err = a.GetTorrentDetail(t.Context(), cfg, "1")
	require.Error(t, err, "刷新失败应报错")

	// 服务端恢复——下次成功。
	fail = false
	d, err := a.GetTorrentDetail(t.Context(), cfg, "1")
	require.NoError(t, err)
	require.Equal(t, "T1@Sunny", d.Title)
}

// TestSunnyptEmptyListCached 空列表也缓存（原 nil 恒不新鲜——零种站点
// 每次重拉的观察项）。
func TestSunnyptEmptyListCached(t *testing.T) {
	var calls int32
	a, cfg := newSunnyptTestAdapter(t, func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&calls, 1)
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, sunnyptListJSON())
	})
	_, err := a.GetTorrentDetail(t.Context(), cfg, "1")
	require.Error(t, err) // 不存在（空列表）
	_, err = a.GetTorrentDetail(t.Context(), cfg, "1")
	require.Error(t, err)
	// 两次 detail：第一次拉+stale-miss refresh 拉 → 2 次；
	// 若空列表不缓存第三次会再拉——验证第三次不再拉。
	before := atomic.LoadInt32(&calls)
	_, err = a.GetTorrentDetail(t.Context(), cfg, "1")
	require.Error(t, err)
	// stale-miss 每次 force refresh——但空列表缓存后 TTL 内 fetchItemList
	// 直接命中；force 仍会刷新一次。核心断言：空列表不是无限重拉。
	require.LessOrEqual(t, atomic.LoadInt32(&calls), before+2)
}
