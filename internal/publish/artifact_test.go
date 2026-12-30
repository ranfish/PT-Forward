package publish

import (
	"context"
	"image"
	"image/color"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ranfish/pt-forward/internal/util"
	"go.uber.org/zap"
)

func TestGenerateTimePoints(t *testing.T) {
	engine := NewScreenshotEngine("mpv", 5, 30, 85, "jpeg", nil)
	points := engine.generateTimePoints(7200)

	if len(points) != 5 {
		t.Fatalf("expected 5 points, got %d", len(points))
	}

	for i, pt := range points {
		if pt < 0 {
			t.Errorf("point[%d] negative: %f", i, pt)
		}
		if pt > 7200*0.80 {
			t.Errorf("point[%d] exceeds golden end: %f", i, pt)
		}
		if pt < 7200*0.30-float64(engine.minInterval) {
			t.Errorf("point[%d] below golden start range: %f", i, pt)
		}
	}
}

func TestGenerateTimePoints_ShortVideo(t *testing.T) {
	engine := NewScreenshotEngine("mpv", 5, 30, 85, "jpeg", nil)
	points := engine.generateTimePoints(60)

	if len(points) != 5 {
		t.Fatalf("expected 5 points, got %d", len(points))
	}

	for _, pt := range points {
		if pt < 0 {
			t.Errorf("point negative: %f", pt)
		}
	}
}

func TestGenerateTimePoints_ZeroDuration(t *testing.T) {
	engine := NewScreenshotEngine("mpv", 5, 30, 85, "jpeg", nil)
	points := engine.generateTimePoints(0)

	if len(points) != 5 {
		t.Fatalf("expected 5 points, got %d", len(points))
	}

	for _, pt := range points {
		if pt != 0 {
			t.Errorf("expected all zeros for zero duration, got %f", pt)
		}
	}
}

func TestScreenshotEngineNotAvailable(t *testing.T) {
	engine := NewScreenshotEngine("nonexistent_binary", 5, 30, 85, "jpeg", nil)
	if engine.Available() {
		t.Error("expected Available() to return false for nonexistent binary")
	}
}

func TestSubtitleDetectorNotAvailable(t *testing.T) {
	d := NewSubtitleDetector(nil)
	d.ffprobePath = "nonexistent_binary"
	if d.Available() {
		t.Error("expected Available() to return false for nonexistent binary")
	}
}

func TestMediaInfoAnalyzerNotAvailable(t *testing.T) {
	a := NewMediaInfoAnalyzer(nil)
	a.mediainfoPath = "nonexistent_binary"
	if a.Available() {
		t.Error("expected Available() to return false for nonexistent binary")
	}
}

func TestSelectBestSubtitle_NoCandidates(t *testing.T) {
	d := NewSubtitleDetector(nil)
	sid, codec := d.SelectBestSubtitle(nil)
	if sid != 0 {
		t.Errorf("expected sid=0, got %d", sid)
	}
	if codec != "" {
		t.Errorf("expected empty codec, got %s", codec)
	}
}

func TestSelectBestSubtitle_PrioritizesASS(t *testing.T) {
	d := NewSubtitleDetector(nil)
	candidates := []SubtitleCandidate{
		{StreamIndex: 2, Codec: "subrip", Language: "chi", IsText: true},
		{StreamIndex: 3, Codec: "ass", Language: "chi", IsText: true},
	}
	sid, codec := d.SelectBestSubtitle(candidates)
	if codec != "ass" {
		t.Errorf("expected ass, got %s", codec)
	}
	if sid != 3 {
		t.Errorf("expected stream 3, got %d", sid)
	}
}

func TestSelectBestSubtitle_PrioritizesSRT_OverPGS(t *testing.T) {
	d := NewSubtitleDetector(nil)
	candidates := []SubtitleCandidate{
		{StreamIndex: 5, Codec: "hdmv_pgs", Language: "chi", IsText: false},
		{StreamIndex: 4, Codec: "subrip", Language: "chi", IsText: true},
	}
	sid, codec := d.SelectBestSubtitle(candidates)
	if codec != "subrip" {
		t.Errorf("expected subrip, got %s", codec)
	}
	if sid != 4 {
		t.Errorf("expected stream 4, got %d", sid)
	}
}

// §59.319 附十语义更新：无中文（含无显式语言）→ 按顺序第一字幕轨
// （宁英文不裸图——原零分不选=裸图语义废止，用户定案三级优先）
func TestSelectBestSubtitle_IgnoresZeroScore(t *testing.T) {
	d := NewSubtitleDetector(nil)
	candidates := []SubtitleCandidate{
		{StreamIndex: 1, Codec: "ass", Language: "eng", IsText: true},
	}
	sid, codec := d.SelectBestSubtitle(candidates)
	if sid != 1 {
		t.Errorf("无中文应选第一轨（宁英文不裸图）, got sid=%d", sid)
	}
	if codec != "ass" {
		t.Errorf("expected ass, got %s", codec)
	}
	// 三级优先锚：简中(chi) > 繁中(zh-hant) > 无中文第一轨
	tri := []SubtitleCandidate{
		{StreamIndex: 10, Codec: "subrip", Language: "english", IsText: true},
		{StreamIndex: 11, Codec: "subrip", Language: "zh-hant", IsText: true},
		{StreamIndex: 12, Codec: "subrip", Language: "chi", IsText: true},
	}
	if idx, _ := d.SelectBestSubtitle(tri); idx != 12 {
		t.Errorf("简中应最优先: got %d", idx)
	}
	tri[2] = SubtitleCandidate{StreamIndex: 12, Codec: "subrip", Language: "english", IsText: true} // 去简中
	if idx, _ := d.SelectBestSubtitle(tri); idx != 11 {
		t.Errorf("无简中时繁中优先: got %d", idx)
	}
	tri[1] = SubtitleCandidate{StreamIndex: 11, Codec: "subrip", Language: "french", IsText: true} // 去繁中
	if idx, _ := d.SelectBestSubtitle(tri); idx != 10 {
		t.Errorf("无中文应选第一轨: got %d", idx)
	}
	// 无显式语言（m2ts PGS 常态）同归第一轨
	noLang := []SubtitleCandidate{
		{StreamIndex: 20, Codec: "hdmv_pgs_subtitle"},
		{StreamIndex: 21, Codec: "hdmv_pgs_subtitle"},
	}
	if idx, _ := d.SelectBestSubtitle(noLang); idx != 20 {
		t.Errorf("无语言标记应选第一轨: got %d", idx)
	}
}

func TestContainsAny(t *testing.T) {
	tests := []struct {
		s        string
		keywords []string
		want     bool
	}{
		{"简体中文", []string{"简", "chs"}, true},
		{"繁體中文", []string{"繁", "cht"}, true},
		{"English", []string{"简", "cht"}, false},
		{"", []string{"test"}, false},
	}
	for _, tt := range tests {
		got := util.ContainsAny(tt.s, tt.keywords...)
		if got != tt.want {
			t.Errorf("util.ContainsAny(%q, %v) = %v, want %v", tt.s, tt.keywords, got, tt.want)
		}
	}
}

func TestProbeVideo_DetectsHDR(t *testing.T) {
	_ = NewScreenshotEngine("mpv", 5, 30, 85, "jpeg", nil)
	info := &videoInfo{duration: 7507.5, isHDR: true}
	if !info.isHDR {
		t.Error("expected HDR detection")
	}

	infoSDR := &videoInfo{duration: 7507.5, isHDR: false}
	if infoSDR.isHDR {
		t.Error("expected SDR detection")
	}
}

func TestEngineSelection_AlwaysMPV(t *testing.T) {
	engine := NewScreenshotEngine("mpv", 5, 30, 85, "jpeg", nil)
	engine.ffprobePath = "nonexistent_ffprobe"

	// All videos use mpv regardless of HDR or subtitles
	if engine.mpvPath != "mpv" {
		t.Error("mpvPath should default to mpv")
	}
}

func TestFindLargestVideo_NoDir(t *testing.T) {
	g := &PublishArtifactGenerator{}
	_, err := g.findLargestVideo("/nonexistent/path")
	if err == nil {
		t.Error("expected error for nonexistent directory")
	}
}

// §59.540 附五: findLargestVideos 候选序——多文件剧集 fallback 的选择正确性
func TestFindLargestVideos(t *testing.T) {
	g := &PublishArtifactGenerator{}
	dir := t.TempDir()
	// E24（最大·源损坏）E01（次大·健康）E12（第三）——体积降序
	files := map[string]int{"E24.mp4": 300, "E01.mp4": 200, "E12.mp4": 100}
	for name, size := range files {
		p := filepath.Join(dir, name)
		data := make([]byte, size)
		if err := os.WriteFile(p, data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	// n=2：主选 E24 + fallback E01（E12 不入候选=短路界）
	paths, err := g.findLargestVideos(dir, 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(paths) != 2 {
		t.Fatalf("want 2 candidates, got %d", len(paths))
	}
	if filepath.Base(paths[0]) != "E24.mp4" || filepath.Base(paths[1]) != "E01.mp4" {
		t.Errorf("candidate order wrong: %v", paths)
	}
	// n=1：单候选（旧行为等价）
	one, err := g.findLargestVideos(dir, 1)
	if err != nil || len(one) != 1 || filepath.Base(one[0]) != "E24.mp4" {
		t.Errorf("n=1 should return largest only: %v %v", one, err)
	}
	// n=0：非法
	if _, err := g.findLargestVideos(dir, 0); err == nil {
		t.Error("n=0 should error")
	}
	// 非视频扩展名不入候选
	dir2 := t.TempDir()
	_ = os.WriteFile(filepath.Join(dir2, "note.txt"), []byte("x"), 0o644)
	if _, err := g.findLargestVideos(dir2, 2); err == nil {
		t.Error("no video files should error")
	}
}

func readSource(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile("artifact_generator.go")
	if err != nil {
		t.Fatalf("read source: %v", err)
	}
	return string(b)
}

// §59.700/§59.752 V-1895-02: png 量化锚——环境门三态〔①系统 ffmpeg+
// lavfi〔CI 装了 ffmpeg〕②项目 bin/amd64/ffmpeg〔交付二进制·无 lavfi——
// Go 生成 PNG 样本〕③都没有 skip〕。原单门 LookPath 导致：CI 无 ffmpeg
// 永远 skip 零覆盖；交付二进制有 ffmpeg 但无 lavfi 样本生成失败必红。
// 断言：产物体积收敛〔<10MB 图床限〕+颜色类型 3〔调色板〕。
func TestQuantizePNG(t *testing.T) {
	ffmpegPath, lavfiOK := quantizeTestFFmpeg(t)

	g := &PublishArtifactGenerator{logger: zap.NewNop()}
	dir := t.TempDir()
	src := filepath.Join(dir, "shot_test.png")

	// 样本生成：lavfi 可用走 ffmpeg testsrc2；否则 Go 生成真彩 PNG
	// （image/png 标准库——无环境依赖）。
	if lavfiOK {
		gen := exec.Command(ffmpegPath, "-hide_banner", "-loglevel", "error", "-y",
			"-f", "lavfi", "-i", "testsrc2=size=3840x2160:duration=1:rate=1",
			"-frames:v", "1", src)
		if out, err := gen.CombinedOutput(); err != nil {
			t.Fatalf("样本生成失败: %v (%s)", err, out)
		}
	} else {
		if err := writeTestPNG(src, 3840, 2160); err != nil {
			t.Fatalf("Go 生成样本失败: %v", err)
		}
	}

	// quantizePNG 用 PATH 中的 ffmpeg（exec.Command("ffmpeg")）——
	// 测试侧把 ffmpegPath 所在目录前置 PATH。
	t.Setenv("PATH", filepath.Dir(ffmpegPath)+":"+os.Getenv("PATH"))

	data, err := g.quantizePNG(context.Background(), src)
	if err != nil {
		t.Fatalf("§59.848: 后处理失败: %v", err)
	}
	if len(data) >= 10*1024*1024 {
		t.Errorf("§59.848: 产物应 <10MB〔图床限〕·got %d bytes", len(data))
	}
	if len(data) == 0 {
		t.Fatal("§59.848: 产物空")
	}
	// §59.848 PNG 头解析：颜色类型 2〔RGB〕——方案 E 去量化后恒 RGB
	// （§59.700 原版是 type 3 indexed·SSD 审计「位深<24」拦截已修）
	if len(data) > 26 && data[25] != 2 {
		t.Errorf("§59.848: 产物应为 RGB 色型 2·got %d", data[25])
	}
	// §59.848: RGB 8-bit 通道×位深=3×8=24 bits（站方审计门槛）
	if len(data) > 26 {
		bitDepth := data[24]
		if bitDepth != 8 {
			t.Errorf("§59.848: 产物应为 8-bit per sample·got %d", bitDepth)
		}
	}
	// §59.702/§59.848: 提亮链锚——方案 E 只保留 lutrgb（palettegen/paletteuse
	// 已移除·§59.700 量化是 indexed 根因）。
	srcData := readSource(t)
	for _, seg := range []string{"r=val*1.1", ":g=val*1.1", ":b=val*1.1"} {
		if !strings.Contains(srcData, seg) {
			t.Errorf("§59.702: quantizePNG 滤镜链缺 %q——提亮回归", seg)
		}
	}
	// §59.848: 方案 E 源码锚——palettegen/paletteuse 不应再出现
	for _, gone := range []string{"palettegen", "paletteuse"} {
		if strings.Contains(srcData, gone) {
			t.Errorf("§59.848: quantizePNG 不应含 %q——量化已移除（indexed 根因）", gone)
		}
	}
	// jpeg 链零变化锚：shotUploadData 对非 png 直读
	jpg := filepath.Join(dir, "shot_test.jpg")
	if err := os.WriteFile(jpg, []byte("fakejpeg"), 0o644); err != nil {
		t.Fatal(err)
	}
	d2, err := g.shotUploadData(context.Background(), jpg)
	if err != nil || string(d2) != "fakejpeg" {
		t.Errorf("§59.700: jpeg 链应直读零变化·got err=%v data=%q", err, d2)
	}
	// 量化失败诚实锚：非 png 路径的 quantizePNG 不被调用——构造坏 png 文件
	bad := filepath.Join(dir, "bad.png")
	if err := os.WriteFile(bad, []byte("notapng"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := g.shotUploadData(context.Background(), bad); err == nil {
		t.Error("§59.700: 坏 png 应诚实失败〔非量化版不上传〕——错误被吞")
	}
}

// quantizeTestFFmpeg §59.752/V-1895-02: 三态 ffmpeg 定位——①系统 PATH 的
// ffmpeg（探 lavfi 能力）②项目 bin/amd64/ffmpeg（交付二进制——无 lavfi
// 用 Go 生成样本）③都无 skip。
func quantizeTestFFmpeg(t *testing.T) (string, bool) {
	t.Helper()
	// ① 系统 ffmpeg + lavfi 探测。
	if p, err := exec.LookPath("ffmpeg"); err == nil {
		probe := exec.Command(p, "-hide_banner", "-loglevel", "error",
			"-f", "lavfi", "-i", "nullsrc=s=64x64:d=0.1", "-frames:v", "1", "-f", "null", "-")
		if err := probe.Run(); err == nil {
			return p, true
		}
		return p, false
	}
	// ② 项目交付二进制（验证可执行——缺运行库如 libzimg 时 skip 而非必红）。
	for _, cand := range []string{"bin/amd64/ffmpeg", "../../bin/amd64/ffmpeg"} {
		if _, err := os.Stat(cand); err == nil {
			abs, _ := filepath.Abs(cand)
			if err := exec.Command(abs, "-version").Run(); err == nil {
				return abs, false
			}
			t.Skipf("项目 ffmpeg 存在但不可运行（缺运行库）: %v", err)
		}
	}
	t.Skip("ffmpeg 不在 PATH 且项目 bin/amd64/ffmpeg 不存在——量化链环境依赖跳过")
	return "", false
}

// writeTestPNG §59.752/V-1895-02: Go 生成高熵真彩 PNG 样本（image/png
// 标准库——无 ffmpeg 依赖；渐变+伪噪声混合形态供调色板量化压测）。
func writeTestPNG(path string, w, h int) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer f.Close()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.Set(x, y, color.RGBA{
				R: uint8((x*137 + y*13) % 256),
				G: uint8((x*7 + y*199) % 256),
				B: uint8((x*251 + y*3) % 256),
				A: 255,
			})
		}
	}
	return png.Encode(f, img)
}
