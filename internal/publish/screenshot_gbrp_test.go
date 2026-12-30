package publish

// §59.848 接线锚：screenshot.go format=gbrp 必须：①仅 PNG 格式追加
// ②在 tonemap 之后 ③不能是 rgb24（10-bit 源自动升 16-bit）。
import (
	"os"
	"strings"
	"testing"
)

func TestScreenshotGbrpWired(t *testing.T) {
	data, err := os.ReadFile("screenshot.go")
	if err != nil {
		t.Fatalf("read screenshot.go: %v", err)
	}
	body := string(data)

	// ① gbrp 必须存在
	if !strings.Contains(body, "format=gbrp") {
		t.Error("接线锚: screenshot.go 缺 format=gbrp（§59.848 PNG RGB 输出被删？）")
	}

	// ② 必须门控在 PNG 格式内（e.format == "png"）
	gbrpIdx := strings.Index(body, "format=gbrp")
	pngGateIdx := strings.Index(body, `e.format == "png"`)
	if gbrpIdx >= 0 && pngGateIdx >= 0 && gbrpIdx < pngGateIdx {
		t.Error("接线锚: format=gbrp 应在 e.format==\"png\" 门控内（JPEG 不加）")
	}

	// ③ 不能用 rgb24（mpv 对 10-bit 源自动升 16-bit——实测 48bits/25.9MB）
	if strings.Contains(body, "format=rgb24") {
		t.Error("接线锚: screenshot.go 不应含 format=rgb24（§59.848 实测 10-bit 源升 16-bit·应用 gbrp）")
	}
}
