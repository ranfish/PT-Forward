package api

import (
	"os"
	"strings"
	"testing"
)

// TestClientUpdateMapColumns §59.792 附锚: Updates map 字段清单
// 完整性〔§59.650 skip_checking 同型教训两次发生——PUT 响应 true
// 而 DB 恒 false——新 per-下载器列必须入 map〕。
func TestClientUpdateMapColumns(t *testing.T) {
	src, err := os.ReadFile("client_handler.go")
	if err != nil {
		t.Fatalf("read source: %v", err)
	}
	code := string(src)
	for _, col := range []string{
		`"skip_checking": client.SkipChecking,`,
		`"tr_blocklist_enabled": client.TRBlocklistEnabled,`,
	} {
		if !strings.Contains(code, col) {
			t.Errorf("Updates map 缺列 %q——map Updates 不读 struct〔§59.650/§59.792 同型〕", col)
		}
	}
}
