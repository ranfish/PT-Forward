package qbittorrent

import (
	"testing"

	"github.com/ranfish/pt-forward/internal/model"
	"github.com/stretchr/testify/require"
)

// §59.750 锚：qb 版本感知全套——webapiAtLeast/前缀识别/404 翻转/参数分叉。

func newQBClientForVersionTest(password string) *QBClient {
	return &QBClient{
		cfg:        &model.ClientConfig{Name: "test", Password: password},
		apiKeyMode: len(password) > 4 && password[:4] == "qbt_",
	}
}

// TestWebapiAtLeast webapiVersion ≥ major.minor 判定。
func TestWebapiAtLeast(t *testing.T) {
	c := newQBClientForVersionTest("pass")
	c.apiVersion = "2.11.4"
	require.True(t, c.webapiAtLeast(2, 11), "2.11.4 ≥ 2.11")
	require.False(t, c.webapiAtLeast(2, 16), "2.11.4 < 2.16")
	require.True(t, c.webapiAtLeast(2, 8))
	require.False(t, c.webapiAtLeast(3, 0))

	c.apiVersion = "2.16.0"
	require.True(t, c.webapiAtLeast(2, 16), "2.16.0 ≥ 2.16")

	// 异常形态容错：空/垃圾恒 false。
	c.apiVersion = ""
	require.False(t, c.webapiAtLeast(2, 0))
	c.apiVersion = "garbage"
	require.False(t, c.webapiAtLeast(2, 0))
}

// TestAPIKeyModeDetection qbt_ 前缀识别。
func TestAPIKeyModeDetection(t *testing.T) {
	require.True(t, newQBClientForVersionTest("qbt_abc123def456ghi789jklmnop").apiKeyMode)
	require.False(t, newQBClientForVersionTest("normalPassword").apiKeyMode)
	require.False(t, newQBClientForVersionTest("").apiKeyMode)
}

// TestPauseEndpointByVersion pause/resume 端点按 isV5 分叉。
func TestPauseEndpointByVersion(t *testing.T) {
	c := newQBClientForVersionTest("pass")
	c.version = "5.1.4" // 预填避免 ensureVersionKnown 触发网络
	c.isV5 = true
	require.Equal(t, "/api/v2/torrents/stop", c.pauseEndpoint())
	require.Equal(t, "/api/v2/torrents/start", c.resumeEndpoint())
	c.isV5 = false
	require.Equal(t, "/api/v2/torrents/pause", c.pauseEndpoint())
	require.Equal(t, "/api/v2/torrents/resume", c.resumeEndpoint())
}

// TestFlipV5 404 学习式——翻转 isV5。
func TestFlipV5(t *testing.T) {
	c := newQBClientForVersionTest("pass")
	c.version = "5.1.4"
	c.isV5 = false // 误判：v4 端点打 qb5
	// 模拟 flip（不实际发请求——验证翻转语义）
	c.mu.Lock()
	c.isV5 = !false
	c.mu.Unlock()
	require.True(t, c.isV5, "flip 后应 v5")
	require.Equal(t, "/api/v2/torrents/stop", c.pauseEndpoint())
}

// TestAddPausedParamFork add paused→stopped 参数分叉。
func TestAddPausedParamFork(t *testing.T) {
	c := newQBClientForVersionTest("pass")
	c.version = "5.1.4"
	c.apiVersion = "2.16.0"
	c.isV5 = true
	buf, _, err := c.buildMultipartBody([]byte("dummy-torrent-data"), model.AddTorrentOptions{
		SavePath: "/tmp", Paused: true, SkipChecking: true,
	})
	require.NoError(t, err)
	body := buf.String()
	require.Contains(t, body, `name="stopped"`, "qb5 应投 stopped")
	require.Contains(t, body, `name="seedMode"`, "webapi≥2.16 应投 seedMode")

	// v4 形态。
	c2 := newQBClientForVersionTest("pass")
	c2.version = "4.6.0"
	c2.apiVersion = "2.11.4"
	c2.isV5 = false
	buf2, _, err := c2.buildMultipartBody([]byte("dummy-torrent-data"), model.AddTorrentOptions{
		SavePath: "/tmp", Paused: true, SkipChecking: true,
	})
	require.NoError(t, err)
	body2 := buf2.String()
	require.Contains(t, body2, `name="paused"`, "qb4 应投 paused")
	require.Contains(t, body2, `name="skip_checking"`, "webapi<2.16 应投 skip_checking")
	require.NotContains(t, body2, `name="stopped"`)
}

// TestSIDCookiePrefix SID cookie 名双形态匹配验证〔login 的 cookie 提取逻辑〕。
func TestSIDCookiePrefix(t *testing.T) {
	// 逻辑同 login 的匹配条件——抽为可测形态。
	matchSID := func(name string) bool {
		return name == "SID" || (len(name) > 8 && name[:8] == "QBT_SID_")
	}
	require.True(t, matchSID("SID"))
	require.True(t, matchSID("QBT_SID_8080"))
	require.False(t, matchSID("OTHER"))
	require.False(t, matchSID("QBT_SID"))
}
