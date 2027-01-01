package publish

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"go.uber.org/zap"
)

// §59.867: 2109 观察闭环锚——BDInfo publish 层 progressCB 透传直测
// （bdinfo.go Scan 的 OnProgress 闭包→progressCB 链路——此前仅 scanner 层
// 〔internal/bdinfo/bdinfo_test.go〕有 OnProgress 直测·publish 层包装
// 〔百分比计算+中文阶段文案〕零直测）。
// 空 BDMV 骨架目录驱动：bdinfo.Run 首行即发 StageStarting（零网络·确定性）。
func TestBDInfoScanProgressPassthrough(t *testing.T) {
	root := t.TempDir()
	for _, dir := range []string{"BDMV/PLAYLIST", "BDMV/CLIPINF"} {
		if err := os.MkdirAll(filepath.Join(root, dir), 0o755); err != nil {
			t.Fatal(err)
		}
	}

	var got []struct{ percent int; text string }
	sc := NewBDInfoScanner(zap.NewNop())
	// 空 BDMV 无 playlist 可扫——Run 可能报错；但发现阶段的进度事件
	// （StageStarting 等）已在闭包链上发出（Run :251 首行 emit）——本锚
	// 只测透传不测扫描结果。
	_, _ = sc.Scan(context.Background(), root, func(percent int, text string) {
		got = append(got, struct{ percent int; text string }{percent, text})
	})

	if len(got) == 0 {
		t.Fatal("progressCB 应收到透传事件（OnProgress→progressCB 链路断——2109 观察项回涨）")
	}
	for _, e := range got {
		if !strings.HasPrefix(e.text, "BDInfo: ") {
			t.Errorf("透传文案应为 publish 层格式（BDInfo: 前缀）: %q", e.text)
		}
		if e.percent < 0 || e.percent > 100 {
			t.Errorf("百分比越界: %d", e.percent)
		}
	}
	if !strings.Contains(got[0].text, "正在启动") {
		t.Errorf("首事件应为 StageStarting 中文文案: %q", got[0].text)
	}
}
