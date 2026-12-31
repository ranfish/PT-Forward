package publish

// §59.855 接线锚：OxiPNG 条件两级链——双阈值/四锁参数/升级档/降级路径
// 源码字符串锚（CI 无 oxipng 走 fallback，行为锚由 TestQuantizePNG 覆盖
// 直通路径产物断言不变）。
import (
	"os"
	"strings"
	"testing"
)

func TestOxipngWired(t *testing.T) {
	data, err := os.ReadFile("artifact_generator.go")
	if err != nil {
		t.Fatalf("read artifact_generator.go: %v", err)
	}
	body := string(data)

	// ① 双阈值常量（字节绝对值·pixhost 实测校准：10MiB 官方线/10.2MB 判定线）
	if !strings.Contains(body, "pngCompressThreshold = 10_485_760") {
		t.Error("接线锚: 缺 pngCompressThreshold=10_485_760（§59.855 触发线·pixhost 官方 10MiB）")
	}
	if !strings.Contains(body, "pngUploadLimit       = 10_200_000") {
		t.Error("接线锚: 缺 pngUploadLimit=10_200_000（§59.855 判定线·真实线下 2.7% 缓冲）")
	}
	// 禁 MiB 小数形态（10.2MiB=10,695,315B 超真实线 2% 单位事故——防回涨）
	if strings.Contains(body, "10.2*1024*1024") || strings.Contains(body, "10_485_760*") {
		t.Error("接线锚: 阈值出现非字节常量形态（§59.855 单位纪律）")
	}

	// ② 四锁参数（color type/bit depth/palette/grayscale 禁变换——位深 24
	// 结构确定性·MANUAL.txt 准确缩写名）
	for _, lock := range []string{"\"--nc\"", "\"--nb\"", "\"--np\"", "\"--ng\""} {
		if !strings.Contains(body, lock) {
			t.Errorf("接线锚: 缺四锁参数 %s（§59.855 位深结构保护）", lock)
		}
	}

	// ③ -Z 升级档（zopfli·极端颗粒帧兜底）
	if !strings.Contains(body, `args = append(args, "-Z")`) {
		t.Error("接线锚: 缺 -Z 升级档（§59.855 第④级）")
	}

	// ④ ffmpeg 基线参数（pred=mixed + zlib-9）
	if !strings.Contains(body, `"\"-pred\", \"mixed\", \"-compression_level\", \"9\"`) &&
		!strings.Contains(body, "\"-pred\", \"mixed\", \"-compression_level\", \"9\"") {
		t.Error("接线锚: 缺 ffmpeg pred=mixed/level9 基线参数（§59.855 第①级）")
	}

	// ⑤ 直通门（≤触发线零开销——绝大多数盘）
	if !strings.Contains(body, "fi.Size() <= pngCompressThreshold") {
		t.Error("接线锚: 缺直通门（§59.855 第②级·触发线判定）")
	}

	// ⑥ 空态降级（oxipng 缺失 fallback + 日志可见）
	if !strings.Contains(body, "oxipng unavailable, fallback") {
		t.Error("接线锚: 缺空态降级日志（§59.855 空态三问·失败可见）")
	}
}
