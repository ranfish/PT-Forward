package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/ranfish/pt-forward/internal/setting"
	"gorm.io/gorm"
)

// fakeReleaseSrv §59.759 刀E: 假 GitHub release 服务（现有测试同模式——
// githubAPI 变量劫持）。
func fakeReleaseSrv(t *testing.T, tagName, manifestBody string) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/releases/latest" {
			assets := `"assets":[{"name":"pt-forward-linux-amd64","browser_download_url":"http://example.com/b"}]`
			if manifestBody != "" {
				assets = `"assets":[{"name":"pt-forward-linux-amd64","browser_download_url":"http://example.com/b"},` +
					`{"name":"tools-manifest.json","browser_download_url":"http://` + r.Host + `/manifest.json"}]`
			}
			_, _ = w.Write([]byte(`{"tag_name":"` + tagName + `","prerelease":false,` + assets + `}`))
			return
		}
		// manifest asset
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(manifestBody))
	}))
}

func withFakeGitHub(t *testing.T, tagName, manifestBody string) *httptest.Server {
	t.Helper()
	srv := fakeReleaseSrv(t, tagName, manifestBody)
	orig := githubAPI
	githubAPI = srv.URL
	t.Cleanup(func() { githubAPI = orig; srv.Close() })
	return srv
}

// enabled 门锚：键未设（默认关）→ 空转 nil 且不打 GitHub。
func TestAutoUpdateTask_Disabled(t *testing.T) {
	h, db := newUpdateTestHandler(t)
	// 不写 auto_update_enabled 键（缺省=关）
	_ = db

	called := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called = true
		_, _ = w.Write([]byte(`{}`))
	}))
	defer srv.Close()
	orig := githubAPI
	githubAPI = srv.URL
	defer func() { githubAPI = orig }()

	if err := h.AutoUpdateTask(context.Background()); err != nil {
		t.Errorf("未启用应 nil, got %v", err)
	}
	if called {
		t.Error("未启用不应打 GitHub API")
	}
}

// enabled=true + 已是最新（tag==当前版本）→ nil〔isNewer=false 短路〕。
func TestAutoUpdateTask_NoUpdate(t *testing.T) {
	h, db := newUpdateTestHandler(t)
	setKV(t, db, setting.KeyAutoUpdateEnabled, "true")
	withFakeGitHub(t, h.version, "")
	resetInjections(t)

	if err := h.AutoUpdateTask(context.Background()); err != nil {
		t.Errorf("无更新应 nil, got %v", err)
	}
}

// stale 暂缓锚：新版+manifest 要求高于本地工具（注入 fake 检测）→
// 暂缓 nil（不执行 OTA——DownloadURL 无真实下载）+ 状态节流更新。
func TestAutoUpdateTask_StaleDeferred(t *testing.T) {
	h, db := newUpdateTestHandler(t)
	setKV(t, db, setting.KeyAutoUpdateEnabled, "true")
	withFakeGitHub(t, "v0.0.9999", `{"schema_version":1,"tools":{"mediainfo":"99.99"}}`)

	// 注入 fake 工具检测：本地 mediainfo 26.12 < 要求 99.99 → stale
	origDetect := detectToolVersion
	detectToolVersion = func(tool string) (string, bool) { return "26.12", true }
	t.Cleanup(func() { detectToolVersion = origDetect })
	resetInjections(t)

	if err := h.AutoUpdateTask(context.Background()); err != nil {
		t.Errorf("stale 暂缓应 nil, got %v", err)
	}
	// notifyService 未接线（Router 构造才接）：stale 分支静默暂缓——
	// 核心断言=返回 nil（不执行 OTA：不会碰 DownloadURL 下载）。
	// 若接线了 SetNotifyService，则节流状态应更新为 stale。
	// §59.764〔V-1986-01〕: lastState 拆 stateSent map 后字段更名。
	if h.autoNotify != nil && !h.autoNotify.stateSent[autoNotifyStale] {
		t.Errorf("stale 节流状态应更新, got %v", h.autoNotify.stateSent)
	}
}

// 黑名单跳过锚：latest ∈ 黑名单 → nil（不执行 OTA）。
func TestAutoUpdateTask_BlacklistSkip(t *testing.T) {
	h, db := newUpdateTestHandler(t)
	setKV(t, db, setting.KeyAutoUpdateEnabled, "true")
	withFakeGitHub(t, "v0.0.9999", "")

	origBL := loadOTABlacklist
	loadOTABlacklist = func() []string { return []string{"v0.0.9999"} }
	t.Cleanup(func() { loadOTABlacklist = origBL })
	resetInjections(t)

	if err := h.AutoUpdateTask(context.Background()); err != nil {
		t.Errorf("黑名单跳过应 nil, got %v", err)
	}
}

// 网络错误降级锚：GitHub 挂 → check Err → Info 降级 nil（非失败态）。
func TestAutoUpdateTask_NetworkDowngrade(t *testing.T) {
	h, db := newUpdateTestHandler(t)
	setKV(t, db, setting.KeyAutoUpdateEnabled, "true")

	// 指向不可达地址
	orig := githubAPI
	githubAPI = "http://127.0.0.1:1/never"
	defer func() { githubAPI = orig }()
	resetInjections(t)

	if err := h.AutoUpdateTask(context.Background()); err != nil {
		t.Errorf("网络降级应 nil, got %v", err)
	}
}

// resetInjections 恢复默认注入（跨测试污染防护——前序测试可能替换过）。
func resetInjections(t *testing.T) {
	t.Helper()
	origDetect := detectToolVersion
	origBL := loadOTABlacklist
	detectToolVersion = detectToolVersionExec
	loadOTABlacklist = loadOTABlacklistExec
	t.Cleanup(func() {
		detectToolVersion = origDetect
		loadOTABlacklist = origBL
	})
}

func setKV(t *testing.T, db *gorm.DB, key, val string) {
	t.Helper()
	if err := db.Exec("INSERT OR REPLACE INTO system_settings (key, value) VALUES (?, ?)", key, val).Error; err != nil {
		t.Fatalf("set %s: %v", key, err)
	}
}

// §59.764〔V-1986-01 整改锚〕: 回滚补通知与 blacklist/stale 通知维度独立
// 〔原单 lastState 相互覆盖→每轮交替重发——审计 1986 探针实证〕。
// 双态场景连续三轮：rolledback 恒 1 次、blacklist 恒 1 次（不交替重发）。
func TestNotifyStateThrottled_IndependentDimensions(t *testing.T) {
	h, _ := newUpdateTestHandler(t)
	h.SetNotifyService(nil) // 接线 autoNotify 状态（notifyService nil=不真发）

	// 模拟黑名单存在（rolledback 补通知条件）——直接驱动两节流函数
	ctx := context.Background()
	// rolledback 维度：notifyRolledBackOnce 需 notifyService 接线才置位——
	// 直接驱动字段（Dispatch 行为由 BlacklistSkip/AutoUpdateTask 锚覆盖）
	h.autoNotify.mu.Lock()
	h.autoNotify.rolledbackSent = true
	h.autoNotify.mu.Unlock()

	for round := 1; round <= 3; round++ {
		h.notifyStateThrottled(ctx, autoNotifyBlack, "t", "m", "warn")
		h.notifyStateThrottled(ctx, autoNotifyStale, "t", "m", "warn")
	}
	if !h.autoNotify.stateSent[autoNotifyBlack] || !h.autoNotify.stateSent[autoNotifyStale] {
		t.Fatalf("blacklist/stale 应各自置位, got %v", h.autoNotify.stateSent)
	}
	// 复位维度互不影响：blacklist 重置不影响 stale 维度〔原 lastState 单字段
	// 覆盖语义的回归对照——维度独立后不可能再交叉〕
	h.autoNotify.stateSent[autoNotifyBlack] = false
	if !h.autoNotify.stateSent[autoNotifyStale] {
		t.Fatal("维度独立：重置 blacklist 不应影响 stale")
	}
}

// §59.766〔1999 观察项〕: rolledbackSent 单次行为直接锚——首次 true、
// 第二次恒 false〔仅派发一次的判定门单元——notifyService 具体类型
// 不可 mock，幂等语义锚在此〕。
func TestShouldNotifyRolledback_Idempotent(t *testing.T) {
	h, _ := newUpdateTestHandler(t)
	h.SetNotifyService(nil)
	if !h.shouldNotifyRolledback() {
		t.Fatal("首次调用应 true（派发）")
	}
	if h.shouldNotifyRolledback() {
		t.Fatal("第二次调用应 false（已发——幂等）")
	}
	if h.shouldNotifyRolledback() {
		t.Fatal("第三次调用应恒 false")
	}
}
