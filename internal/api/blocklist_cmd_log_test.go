package api

import (
	"os"
	"strings"
	"testing"
)

// TestBlocklistPutLogAnchors §59.795 锚: PUT 指令链日志可观测性——
// 失败 Warn/成功 Info〔原静默——TR 繁忙超时不可观测的缺口〕。
func TestBlocklistPutLogAnchors(t *testing.T) {
	src, err := os.ReadFile("client_handler.go")
	if err != nil {
		t.Fatalf("read source: %v", err)
	}
	code := string(src)
	for _, seg := range []string{
		`"blocklist: PUT update failed"`,
		`"blocklist: PUT session-set failed"`,
		`"blocklist: PUT disable failed"`,
		`"blocklist: enabled via PUT"`,
		`"blocklist: disabled via PUT"`,
	} {
		if !strings.Contains(code, seg) {
			t.Errorf("PUT 指令链缺日志锚 %q——静默缺口回归", seg)
		}
	}
}

// TestBlocklistAutoURLAnchor §59.795: settings GET 自动推导值与运行环境一致。
func TestBlocklistAutoURLAnchor(t *testing.T) {
	t.Setenv("PTF_HOST", "10.0.0.29")
	t.Setenv("PTF_PORT", "8765")
	if got := blocklistAutoURL(); got != "http://10.0.0.29:8765/api/v1/public/blocklist.gz" {
		t.Fatalf("blocklist auto URL = %q", got)
	}
}
