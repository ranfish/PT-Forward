package qbittorrent

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ranfish/pt-forward/internal/model"
	"go.uber.org/zap"
)


// TestQBExportTorrentWithTracker §59.710 锚：混合双级——
// 单 tracker 文件直读+announce 前缀回填〔字节级正确性——qB API 本质=
// 同款拼装·20/20 实测复现〕+多 tracker API fallback+文件缺失 fallback。
func TestQBExportTorrentWithTracker(t *testing.T) {
	// mock 文件+API 双通道
	// 期望值程序化构造〔fmt.Sprintf 算长度——禁手数字数——本测试首版
	// 曾手数 26 vs 实际 27 一位差返工——方法论：手数长度=自造 bug〕
	const annURL = "https://tracker.example/ann"
	apiBody := fmt.Sprintf("d8:announce%d:%s5:helloi1ee", len(annURL), annURL)
	var fileContent []byte
	var apiCalled bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "/torrents/export") {
			apiCalled = true
			// API 版 = 回填产物〔含 announce〕
			_, _ = w.Write([]byte(apiBody))
			return
		}
		// 登录等
		_, _ = w.Write([]byte("Ok."))
	}))
	defer srv.Close()

	dir := t.TempDir()
	// 文件版: 无 announce〔qB BT_backup 剥离形态〕
	fileContent = []byte("d5:helloi1ee")
	hash := "aabbccdd00112233445566778899aabbccddeeff"
	_ = os.WriteFile(filepath.Join(dir, hash+".torrent"), fileContent, 0o644)

	cfg := fmt.Sprintf(`{"torrent_dir":"%s"}`, dir)
	c := newTestQBWithConfig(t, srv.URL, cfg)

	// ① 单 tracker + 文件在 → 文件直读+回填
	data, err := c.ExportTorrentWithTracker(context.Background(), hash, "https://tracker.example/ann", 1)
	if err != nil {
		t.Fatalf("单 tracker 文件链: %v", err)
	}
	wantPrefix := fmt.Sprintf("d8:announce%d:%s", len(annURL), annURL)
	want := append([]byte(wantPrefix), fileContent[1:]...)
	if !bytes.Equal(data, want) {
		t.Errorf("回填产物不符:\n got: %q\nwant: %q", data, want)
	}
	if apiCalled {
		t.Error("单 tracker 文件在不应走 API")
	}

	// ② 多 tracker → 直接 API〔announce-list 保真〕
	apiCalled = false
	data2, err := c.ExportTorrentWithTracker(context.Background(), hash, "https://tracker.example/ann", 2)
	if err != nil {
		t.Fatalf("多 tracker API 链: %v", err)
	}
	if !apiCalled {
		t.Error("多 tracker 应走 API")
	}
	if string(data2) != apiBody {
		t.Errorf("API fallback 产物: %q", data2)
	}

	// ③ 文件缺失 → API fallback
	apiCalled = false
	missingHash := "ffffffff00112233445566778899aabbccddeeff"
	_, err = c.ExportTorrentWithTracker(context.Background(), missingHash, "https://tracker.example/ann", 1)
	if err != nil {
		t.Fatalf("文件缺失 fallback: %v", err)
	}
	if !apiCalled {
		t.Error("文件缺失应走 API")
	}

	// ④ 文件已含 announce → 直用（防御形态）〔24=实际长度·程序化构造〕
	const otherURL = "https://other.example/xx"
	existing := []byte(fmt.Sprintf("d8:announce%d:%s5:helloi1ee", len(otherURL), otherURL))
	_ = os.WriteFile(filepath.Join(dir, "bbccddee.torrent"), existing, 0o644)
	data4, err := c.ExportTorrentWithTracker(context.Background(), "bbccddee", "https://tracker.example/ann", 1)
	if err != nil {
		t.Fatalf("防御形态: %v", err)
	}
	if !bytes.Equal(data4, existing) {
		t.Error("已含 announce 应直用文件")
	}

	// ⑤ 超小文件〔<32 字节·probe 边界——data[:32] 裸切片依 cap panic/越界〕
	tiny := []byte("d3:xiei1ee") // 10 字节
	_ = os.WriteFile(filepath.Join(dir, "ccddeeff.torrent"), tiny, 0o644)
	data5, err := c.ExportTorrentWithTracker(context.Background(), "ccddeeff", "https://tracker.example/ann", 1)
	if err != nil {
		t.Fatalf("超小文件: %v", err)
	}
	want5 := append([]byte(wantPrefix), tiny[1:]...)
	if !bytes.Equal(data5, want5) {
		t.Errorf("超小文件回填: got %q want %q", data5, want5)
	}
}

// newTestQBWithConfig 辅助构造〔config JSON——client/Jar/logger 同 client_test.go 惯例〕。
func newTestQBWithConfig(t *testing.T, baseURL, cfg string) *QBClient {
	t.Helper()
	jar, _ := cookiejar.New(nil)
	return &QBClient{
		cfg:     &model.ClientConfig{Config: cfg},
		client:  &http.Client{Jar: jar, Timeout: 10 * time.Second},
		baseURL: baseURL,
		logger:  zap.NewNop(),
	}
}
