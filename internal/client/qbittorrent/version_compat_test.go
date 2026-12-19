package qbittorrent

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/ranfish/pt-forward/internal/model"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
)

// §59.750/§59.751 锚：qb 版本感知全套——httptest 真路径版
// （V-1957-06：原版复写生产逻辑/闭包复刻——全部重写为调真实实现）。

// newVersionTestClient httptest 服务器构造（真实 NewQBClient+处理函数）。
func newVersionTestClient(t *testing.T, password string, handler http.HandlerFunc) *QBClient {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	c, err := NewQBClient(&model.ClientConfig{
		Name: "test", URL: server.URL, Username: "u", Password: password,
	}, nil, zap.NewNop())
	require.NoError(t, err)
	return c
}

// TestAPIKeyModeDetection V-1957-06: 用真实 NewQBClient 验前缀识别。
func TestAPIKeyModeDetection(t *testing.T) {
	c := newVersionTestClient(t, "qbt_abc123", func(w http.ResponseWriter, r *http.Request) {})
	require.True(t, c.apiKeyMode, "qbt_ 前缀应识别 API Key 模式")

	c2 := newVersionTestClient(t, "  qbt_abc", func(w http.ResponseWriter, r *http.Request) {})
	require.True(t, c2.apiKeyMode, "带空格前缀也应识别（TrimSpace）")

	c3 := newVersionTestClient(t, "normalPassword", func(w http.ResponseWriter, r *http.Request) {})
	require.False(t, c3.apiKeyMode)

	c4 := newVersionTestClient(t, "qbt_", func(w http.ResponseWriter, r *http.Request) {})
	require.True(t, c4.apiKeyMode, "纯前缀（长度恰 4）也识别——与生产 HasPrefix 等价")
}

// TestWebapiAtLeast webapiVersion ≥ major.minor 判定。
func TestWebapiAtLeast(t *testing.T) {
	c := newVersionTestClient(t, "pass", func(w http.ResponseWriter, r *http.Request) {})
	c.apiVersion = "2.11.4"
	require.True(t, c.webapiAtLeast(2, 11))
	require.False(t, c.webapiAtLeast(2, 16))
	require.True(t, c.webapiAtLeast(2, 8))
	require.False(t, c.webapiAtLeast(3, 0))

	c.apiVersion = "2.16.0"
	require.True(t, c.webapiAtLeast(2, 16))

	c.apiVersion = ""
	require.False(t, c.webapiAtLeast(2, 0))
	c.apiVersion = "garbage"
	require.False(t, c.webapiAtLeast(2, 0))
}

// TestPauseEndpointByVersion pause/resume 端点按 isV5 分叉。
func TestPauseEndpointByVersion(t *testing.T) {
	c := newVersionTestClient(t, "pass", func(w http.ResponseWriter, r *http.Request) {})
	c.version = "5.1.4"
	c.isV5 = true
	require.Equal(t, "/api/v2/torrents/stop", c.pauseEndpoint(context.Background()))
	require.Equal(t, "/api/v2/torrents/start", c.resumeEndpoint(context.Background()))
	c.isV5 = false
	require.Equal(t, "/api/v2/torrents/pause", c.pauseEndpoint(context.Background()))
	require.Equal(t, "/api/v2/torrents/resume", c.resumeEndpoint(context.Background()))
}

// TestLogin204AndSIDCookie V-1957-02/观察项: login 204+QBT_SID cookie 提取
// （真实 login 路径——原闭包复刻删除）。
func TestLogin204AndSIDCookie(t *testing.T) {
	c := newVersionTestClient(t, "pass", func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/auth/login") {
			http.SetCookie(w, &http.Cookie{Name: "QBT_SID_9091", Value: "testsid"})
			w.WriteHeader(http.StatusNoContent)
			return
		}
		w.WriteHeader(http.StatusOK)
		fmt.Fprint(w, "5.2.2")
	})
	require.NoError(t, c.Connect(context.Background()))
	require.NotEmpty(t, c.sid, "QBT_SID_<port> cookie 应被提取")
	require.Equal(t, "5.2.2", c.version)
	require.True(t, c.isV5)
}

// TestLoginNoCookie V-1957 观察项: 200+Ok. 但无 cookie——报错。
func TestLoginNoCookie(t *testing.T) {
	c := newVersionTestClient(t, "pass", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, "Ok.")
	})
	err := c.login(context.Background())
	require.Error(t, err, "无 SID cookie 应报错")
}

// TestDetectVersionBadTextNotPolluted V-1957-02: 401 错误文本不污染 version。
func TestDetectVersionBadTextNotPolluted(t *testing.T) {
	c := newVersionTestClient(t, "pass", func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "/app/") {
			w.WriteHeader(http.StatusUnauthorized)
			fmt.Fprint(w, "Fails.")
			return
		}
		http.SetCookie(w, &http.Cookie{Name: "SID", Value: "sid", Path: "/"})
		fmt.Fprint(w, "Ok.")
	})
	// login 成功（mock login 分支），detectVersion 收 401。
	require.NoError(t, c.login(context.Background()))
	ok := c.detectVersion(context.Background())
	require.False(t, ok)
	require.Empty(t, c.version, "401 错误文本不得写入 version")
	require.Empty(t, c.apiVersion)
}

// TestConnectAPIKeyFallback V-1957-05: API Key 探测失败回退 cookie login
// （真实密码 qbt_ 开头误判场景）。
func TestConnectAPIKeyFallback(t *testing.T) {
	c := newVersionTestClient(t, "qbt_realpassword", func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/auth/login"):
			http.SetCookie(w, &http.Cookie{Name: "SID", Value: "sid", Path: "/"})
			fmt.Fprint(w, "Ok.")
		case strings.HasSuffix(r.URL.Path, "/app/version") || strings.HasSuffix(r.URL.Path, "/app/webapiVersion"):
			// key 失效期（无 cookie）两探测均 401；login 后 cookie 生效返回版本。
			if len(r.Cookies()) == 0 {
				w.WriteHeader(http.StatusUnauthorized)
				fmt.Fprint(w, "Fails.")
				return
			}
			if strings.HasSuffix(r.URL.Path, "/app/webapiVersion") {
				fmt.Fprint(w, "2.11.4")
				return
			}
			fmt.Fprint(w, "4.6.0")
		default:
			w.WriteHeader(http.StatusOK)
		}
	})
	require.NoError(t, c.Connect(context.Background()))
	require.False(t, c.apiKeyMode, "探测失败后应回退 cookie 模式")
	require.Equal(t, "4.6.0", c.version)
}

// TestAddPausedParamFork add paused→stopped/seedMode 参数分叉（真实
// buildMultipartBody+版本预填——V-1957-01 场景）。
func TestAddPausedParamFork(t *testing.T) {
	c := newVersionTestClient(t, "pass", func(w http.ResponseWriter, r *http.Request) {})
	c.version = "5.1.4"
	c.apiVersion = "2.16.0"
	c.isV5 = true
	buf, _, err := c.buildMultipartBody(context.Background(), []byte("dummy-torrent-data"), model.AddTorrentOptions{
		SavePath: "/tmp", Paused: true, SkipChecking: true,
	})
	require.NoError(t, err)
	body := buf.String()
	require.Contains(t, body, `name="stopped"`, "qb5 应投 stopped")
	require.Contains(t, body, `name="seedMode"`, "webapi≥2.16 应投 seedMode")

	c2 := newVersionTestClient(t, "pass", func(w http.ResponseWriter, r *http.Request) {})
	c2.version = "4.6.0"
	c2.apiVersion = "2.11.4"
	c2.isV5 = false
	buf2, _, err := c2.buildMultipartBody(context.Background(), []byte("dummy-torrent-data"), model.AddTorrentOptions{
		SavePath: "/tmp", Paused: true, SkipChecking: true,
	})
	require.NoError(t, err)
	body2 := buf2.String()
	require.Contains(t, body2, `name="paused"`, "qb4 应投 paused")
	require.Contains(t, body2, `name="skip_checking"`, "webapi<2.16 应投 skip_checking")
	require.NotContains(t, body2, `name="stopped"`)
}

// TestFlipV5RollbackOnSecond404 V-1957-04: 翻转重试仍 404 → 回滚+报错。
func TestFlipV5RollbackOnSecond404(t *testing.T) {
	c := newVersionTestClient(t, "pass", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	})
	c.version = "5.1.4"
	c.isV5 = false
	_, err := c.flipV5AndRetry(context.Background(), nil, "pause", false)
	require.Error(t, err, "双侧 404 应回滚报错")
	require.False(t, c.isV5, "翻转应回滚到原值 false")
	require.True(t, c.v5Flipped, "翻转标志保持（防并发抖动）")
}

// TestPauseTorrentSuccessByVersion V-1957-04: PauseTorrent 全路径
// 〔isV5=true→stop 200→checkActionResponse 通过〕。
func TestPauseTorrentSuccessByVersion(t *testing.T) {
	c := newVersionTestClient(t, "pass", func(w http.ResponseWriter, r *http.Request) {
		http.SetCookie(w, &http.Cookie{Name: "SID", Value: "sid", Path: "/"})
		fmt.Fprint(w, "Ok.")
	})
	c.version = "5.1.4"
	c.apiVersion = "2.11.4"
	c.isV5 = true
	require.NoError(t, c.login(context.Background()))
	require.NoError(t, c.PauseTorrent(context.Background(), "aaabbbccc"))
}

// TestPauseTorrentNon200Error V-1957-04: 动作 500 → 报错（原吞）。
func TestPauseTorrentNon200Error(t *testing.T) {
	c := newVersionTestClient(t, "pass", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	})
	c.version = "5.1.4"
	c.isV5 = true
	err := c.PauseTorrent(context.Background(), "aaabbbccc")
	require.Error(t, err)
	require.Contains(t, err.Error(), "500")
}

// TestAddFromFileAPIKeyBearer §59.752/V-1962-01 锚：API Key 模式 AddFromFile
// 带 Authorization Bearer（原漏——探针实证 addHits=1 Authorization=""）。
func TestAddFromFileAPIKeyBearer(t *testing.T) {
	var addAuth string
	var addHits int32
	c := newVersionTestClient(t, "qbt_testkey123", func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/auth/login"):
			// API Key 模式不走 login——如被调用则失败。
			w.WriteHeader(http.StatusUnauthorized)
		case strings.HasSuffix(r.URL.Path, "/torrents/add"):
			atomic.AddInt32(&addHits, 1)
			addAuth = r.Header.Get("Authorization")
			w.WriteHeader(http.StatusOK)
			fmt.Fprint(w, `{"added_torrent_ids":["abc"],"failure_count":0}`)
		case strings.HasSuffix(r.URL.Path, "/app/version"):
			fmt.Fprint(w, "5.2.2")
		case strings.HasSuffix(r.URL.Path, "/app/webapiVersion"):
			fmt.Fprint(w, "2.15.1")
		default:
			w.WriteHeader(http.StatusOK)
		}
	})
	// 构造合法种子数据（bencode 最小形态）。
	torrentData := []byte("d4:infod6:lengthi1eee")
	_, err := c.AddFromFile(context.Background(), torrentData, model.AddTorrentOptions{SavePath: "/tmp"})
	if err != nil {
		t.Fatalf("AddFromFile 应成功: %v", err)
	}
	if atomic.LoadInt32(&addHits) == 0 {
		t.Fatal("add 端点未被调用")
	}
	if addAuth != "Bearer qbt_testkey123" {
		t.Errorf("API Key 模式 add 应带 Bearer（V-1962-01）: got %q", addAuth)
	}
}

// TestFlipV5Families §59.752/V-1959-02/V-1965-05 锚：四向表驱动
// （action × wasV5——pause/resume 族×v4/v5 两向——原写死 pause/stop
// 恢复被投成暂停）。
func TestFlipV5Families(t *testing.T) {
	cases := []struct {
		action   string
		wasV5    bool
		wantPath string
	}{
		{"pause", false, "/api/v2/torrents/stop"},   // v4 pause 404 → 翻 v5 → stop
		{"pause", true, "/api/v2/torrents/pause"},   // v5 stop 404 → 翻 v4 → pause
		{"resume", false, "/api/v2/torrents/start"}, // v4 resume 404 → 翻 v5 → start
		{"resume", true, "/api/v2/torrents/resume"}, // v5 start 404 → 翻 v4 → resume
	}
	for _, tc := range cases {
		var hitPath string
		c := newVersionTestClient(t, "pass", func(w http.ResponseWriter, r *http.Request) {
			hitPath = r.URL.Path
			w.WriteHeader(http.StatusOK)
		})
		c.version = "4.6.0"
		_, err := c.flipV5AndRetry(context.Background(), nil, tc.action, tc.wasV5)
		if err != nil {
			t.Fatalf("flipV5AndRetry(%s,%v): %v", tc.action, tc.wasV5, err)
		}
		if hitPath != tc.wantPath {
			t.Errorf("flipV5(%s,%v) 应重试 %s: got %q", tc.action, tc.wasV5, tc.wantPath, hitPath)
		}
	}
}
