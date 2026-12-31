package publish

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/ranfish/pt-forward/internal/imagehost"
	"github.com/ranfish/pt-forward/internal/screenshot"
	"github.com/ranfish/pt-forward/internal/setting"
	"go.uber.org/zap"
)

type PublishArtifactGenerator struct {
	screenshotEngine  *ScreenshotEngine
	subtitleDetector  *SubtitleDetector
	mediaInfoAnalyzer *MediaInfoAnalyzer
	imageHostMgr      *imagehost.Manager // §56.17 决策 2: 统一图床管理
	logger            *zap.Logger
	// §59.255: 截图引擎参数运行时动态读（改配置即生效免重启——MpvPath/Count/
	// MinInterval/Quality/Enabled 全五项；RuntimeConfig TTL 30s+PUT 立即失效）
	runtimeCfg    *setting.RuntimeConfig
	startupConfig *screenshot.Config // settings 未注入时回落（测试形态）
	engineMu      sync.RWMutex
	engineSig     string // 参数指纹（变更才重建 engine）
}

func NewPublishArtifactGenerator(cfg *screenshot.Config, logger *zap.Logger) *PublishArtifactGenerator {
	g := &PublishArtifactGenerator{logger: logger, startupConfig: cfg}
	g.rebuildEngine(cfg)
	g.subtitleDetector = NewSubtitleDetector(logger)
	g.mediaInfoAnalyzer = NewMediaInfoAnalyzer(logger)
	return g
}

// SetRuntimeConfig §59.255: 注入 RuntimeConfig——截图五参数运行时化
func (g *PublishArtifactGenerator) SetRuntimeConfig(rc *setting.RuntimeConfig) {
	g.runtimeCfg = rc
}

func (g *PublishArtifactGenerator) currentScreenshotConfig() *screenshot.Config {
	if g.runtimeCfg == nil {
		return g.startupConfig
	}
	ctx := context.Background()
	cfg := &screenshot.Config{}
	if !g.runtimeCfg.GetBool(ctx, setting.KeyScreenshotEnabled) {
		return cfg // Enabled=false → MpvPath 空 → 不建引擎（MediaInfo 仍提取）
	}
	cfg.MpvPath = g.runtimeCfg.GetString(ctx, setting.KeyScreenshotMpvPath)
	cfg.Count = g.runtimeCfg.GetInt(ctx, setting.KeyScreenshotCount)
	cfg.MinInterval = g.runtimeCfg.GetInt(ctx, setting.KeyScreenshotMinInterval)
	cfg.JPEGQuality = g.runtimeCfg.GetInt(ctx, setting.KeyScreenshotJPEGQuality)
	cfg.Format = g.runtimeCfg.GetString(ctx, setting.KeyScreenshotFormat)
	if cfg.MpvPath == "" {
		cfg.MpvPath = "mpv"
	}
	if cfg.Count == 0 {
		cfg.Count = 6
	}
	return cfg
}

// screenshotEngineNow 参数指纹变更时重建（幂等）
func (g *PublishArtifactGenerator) screenshotEngineNow() *ScreenshotEngine {
	cfg := g.currentScreenshotConfig()
	sig := fmt.Sprintf("%s|%d|%d|%d|%s", cfg.MpvPath, cfg.Count, cfg.MinInterval, cfg.JPEGQuality, cfg.Format)
	g.engineMu.RLock()
	if g.engineSig == sig {
		e := g.screenshotEngine
		g.engineMu.RUnlock()
		return e
	}
	g.engineMu.RUnlock()
	g.engineMu.Lock()
	defer g.engineMu.Unlock()
	if g.engineSig == sig {
		return g.screenshotEngine
	}
	var engine *ScreenshotEngine
	if cfg.MpvPath != "" {
		engine = NewScreenshotEngine(cfg.MpvPath, cfg.Count, cfg.MinInterval, cfg.JPEGQuality, cfg.Format, g.logger)
	}
	g.screenshotEngine = engine
	g.engineSig = sig
	return engine
}

func (g *PublishArtifactGenerator) rebuildEngine(cfg *screenshot.Config) {
	g.engineMu.Lock()
	defer g.engineMu.Unlock()
	if cfg != nil && cfg.MpvPath != "" {
		g.screenshotEngine = NewScreenshotEngine(cfg.MpvPath, cfg.Count, cfg.MinInterval, cfg.JPEGQuality, cfg.Format, g.logger)
		g.engineSig = fmt.Sprintf("%s|%d|%d|%d|%s", cfg.MpvPath, cfg.Count, cfg.MinInterval, cfg.JPEGQuality, cfg.Format)
	} else {
		g.screenshotEngine = nil
		g.engineSig = ""
	}
}

// SetImageHostManager §56.17 决策 2: 注入统一图床管理器。
// 注入后 rehostScreenshots 会调用 Manager.Rehost 转存截图；
// 未注入时保留原始 URL（向后兼容）。
func (g *PublishArtifactGenerator) SetImageHostManager(mgr *imagehost.Manager) {
	g.imageHostMgr = mgr
}

type ArtifactResult struct {
	ScreenshotURLs []string
	MediaInfoText  string
	SubtitleSID    int
}

func (g *PublishArtifactGenerator) Generate(ctx context.Context, torrentDir string, sourceMediaInfo string, sourceScreenshots []string) (*ArtifactResult, error) {
	return g.GenerateWithStrategy(ctx, torrentDir, sourceMediaInfo, sourceScreenshots, "auto")
}

func (g *PublishArtifactGenerator) GenerateWithStrategy(ctx context.Context, torrentDir string, sourceMediaInfo string, sourceScreenshots []string, strategy string, forcedSid ...int) (*ArtifactResult, error) {
	forcedSubSid := 0
	if len(forcedSid) > 0 {
		forcedSubSid = forcedSid[0]
	}
	result := &ArtifactResult{}

	// 如果 torrentDir 是文件路径（非目录），直接分析该文件（精确匹配模式）
	var videoPath string
	var fallbackVideos []string // §59.540 附五: 截图 fallback 候选（目录模式次大文件）
	if info, statErr := os.Stat(torrentDir); statErr == nil && !info.IsDir() {
		videoPath = torrentDir
	} else {
		candidates, err := g.findLargestVideos(torrentDir, 2) // 主选+次选（短路界）
		if err != nil {
			g.logger.Warn("no video file found, using source artifacts",
				zap.String("dir", torrentDir),
				zap.Error(err))
			result.MediaInfoText = sourceMediaInfo
			result.ScreenshotURLs = sourceScreenshots
			return result, nil
		}
		videoPath = candidates[0]
		if len(candidates) > 1 {
			fallbackVideos = candidates[1:]
		}
	}

	// MediaInfo analysis 与截图并行（V: 产物并行生成）
	type miResult struct {
		text string
		err  error
	}
	miCh := make(chan miResult, 1)
	if g.mediaInfoAnalyzer.Available() {
		go func() {
			mi, err := g.mediaInfoAnalyzer.Analyze(ctx, videoPath)
			text := ""
			if err == nil && mi != nil {
				text = mi.RawOutput
			}
			miCh <- miResult{text: text, err: err}
		}()
	} else {
		miCh <- miResult{}
	}

	switch strategy {
	case "source_direct":
		result.ScreenshotURLs = sourceScreenshots
	case "source_rehost":
		result.ScreenshotURLs = g.rehostScreenshots(ctx, sourceScreenshots)
	case "local_upload":
		result.ScreenshotURLs = g.captureLocalScreenshots(ctx, videoPath, fallbackVideos, forcedSubSid)
		if len(result.ScreenshotURLs) == 0 {
			result.ScreenshotURLs = sourceScreenshots
		}
	default:
		// §59.53 auto 重构（探活归位 §59.49——调用方传入列表已探活，此处不再 validate）：
		//   白名单逐张保留 / 非白名单逐张转存（无 ≥3 阈值）
		//   不足 MinScreenshots → mpv 差额补足（补足者不竞争）
		//   0 张 → mpv 全量（按 Count 配置）
		//   mpv 失败/不可用 → 有几张算几张（<3 由审核门槛挡，§59.53 第7点）
		// §59.53 补丁: 上限 MinScreenshots+5=8 张（疯狂动物城2 129 张案例——
		// 发布者异常全贴图集，全量转存慢且发布简介无用；库值保留全量可手动加回）
		autoSource := sourceScreenshots
		if len(autoSource) > MinScreenshots+5 {
			autoSource = autoSource[:MinScreenshots+5]
			g.logger.Info("screenshot auto capped",
				zap.Int("source_total", len(sourceScreenshots)),
				zap.Int("capped_to", MinScreenshots+5))
		}
		result.ScreenshotURLs = g.processScreenshotsAuto(ctx, autoSource)
		if len(result.ScreenshotURLs) < MinScreenshots {
			need := MinScreenshots - len(result.ScreenshotURLs)
			var localShots []string
			if len(result.ScreenshotURLs) == 0 {
				localShots = g.captureLocalScreenshots(ctx, videoPath, fallbackVideos, forcedSubSid) // 全量（按 Count）
			} else {
				localShots = g.captureLocalScreenshotsCount(ctx, videoPath, fallbackVideos, need) // 差额
			}
			result.ScreenshotURLs = append(result.ScreenshotURLs, localShots...) // 源站在前补足在后
		}
	}

	if len(result.ScreenshotURLs) == 0 {
		result.ScreenshotURLs = sourceScreenshots
	}

	// 等待 MediaInfo 完成
	miRes := <-miCh
	if miRes.err != nil {
		g.logger.Warn("local mediainfo failed", zap.Error(miRes.err))
	}
	result.MediaInfoText = miRes.text
	if result.MediaInfoText == "" {
		result.MediaInfoText = sourceMediaInfo
	}

	return result, nil
}

// uploadWithRetry §59.61 附3 层1+2: 单张上传重试（指数退避）+ 独立每张超时。
// 4005 批次实锤: pixhost 限流时 4min strategyCtx 尾部被排前的张占完, 后续全
// context deadline exceeded（"丢尾部"模式, 370 行 2 张截图根因）——上传预算与
// 捕获 ctx 解耦: 每张独立 60s, 重试 2 次（共 3 次尝试, 退避 2s/8s）。
func uploadWithRetry(parent context.Context,
	upload func(ctx context.Context, data []byte, name string) (string, error),
	data []byte, name string, attempts int) (string, error) {

	var lastErr error
	for i := 0; i < attempts; i++ {
		if i > 0 {
			// 退避: 2s, 8s（parent 取消则提前退出）
			backoff := time.Duration(1<<uint(2*i-1)) * time.Second //nolint:gosec // i 上界 2（重试轮数） // i=1:2s, i=2:8s
			select {
			case <-parent.Done():
				return "", parent.Err()
			case <-time.After(backoff):
			}
		}
		ctx, cancel := context.WithTimeout(context.WithoutCancel(parent), 60*time.Second)
		u, err := upload(ctx, data, name)
		cancel()
		if err == nil && u != "" {
			return u, nil
		}
		lastErr = err
	}
	return "", lastErr
}

// captureLocalScreenshots 本地截图+上传。§59.540 附五: fallbackVideos——
// 多文件剧集主选文件解码零帧（源损坏·E24 案）时逐个换次大候选重试；候选
// 耗尽仍失败=短路返回 nil（诚实无图→审核拦截不可发布·删种由用户决定）。
// sid 每候选独立探测（换文件后轨号语义不延续）；forced 人工轨跨候选保持
// （用户显式动作优先·轨缺失时 mpv 自然降级）。
func (g *PublishArtifactGenerator) captureLocalScreenshots(ctx context.Context, videoPath string, fallbackVideos []string, forcedSid ...int) []string {
	engineProbe := g.screenshotEngineNow()
	if engineProbe == nil || !engineProbe.Available() {
		return nil
	}
	forcedSubSid := 0
	if len(forcedSid) > 0 && forcedSid[0] > 0 {
		forcedSubSid = forcedSid[0]
	}
	candidates := append([]string{videoPath}, fallbackVideos...)
	for i, candidate := range candidates {
		localShots, tmpDir := g.captureOneCandidate(ctx, engineProbe, candidate, forcedSubSid)
		if localShots == nil {
			if i+1 < len(candidates) {
				g.logger.Warn("screenshot capture failed on video, falling back to next",
					zap.String("video", filepath.Base(candidate)),
					zap.String("next", filepath.Base(candidates[i+1])))
				continue
			}
			g.logger.Warn("screenshot capture failed on all candidates, honest no-screenshots",
				zap.Int("candidates", len(candidates)),
				zap.String("last_video", filepath.Base(candidate)))
			return nil // 候选耗尽·短路失败（现状语义）
		}
		return g.uploadCapturedShots(ctx, localShots, tmpDir)
	}
	return nil
}

// captureOneCandidate 单候选截图尝试（sid 探测+可观测日志+Capture）。
// 失败返回 (nil, "")（tmpDir 已清理）；成功返回 (本地截图路径, tmpDir)。
func (g *PublishArtifactGenerator) captureOneCandidate(ctx context.Context, engine *ScreenshotEngine, videoPath string, forcedSubSid int) ([]string, string) {
	subtitleSID := 0
	subtitleSource := "none"
	if forcedSubSid > 0 {
		subtitleSID = forcedSubSid // §59.298 C: 人工指定轨（tab3 下拉）——跳过自动选择
		subtitleSource = "forced"
	} else if g.subtitleDetector.Available() {
		if sid, err := g.subtitleDetector.FindSubtitleStreamID(ctx, videoPath); err == nil && sid > 0 {
			subtitleSID = sid
			subtitleSource = "auto"
		}
	}
	// §59.319 附十九: sid 可观测——附十五三轮排查全靠手写探针二分（check-sid
	// 三版），根因是链上零日志（mpv 实际收到什么 sid、走了哪条路径均不可见）
	g.logger.Info("screenshot subtitle selection",
		zap.Int("sid", subtitleSID),
		zap.String("source", subtitleSource),
		zap.String("video", filepath.Base(videoPath)))
	localShots, tmpDir, err := engine.Capture(ctx, videoPath, subtitleSID)
	if err != nil || len(localShots) == 0 {
		if tmpDir != "" {
			removeTmpDir(g.logger, tmpDir) // 审计 53 刀1（V-02）：清理失败 Warn——磁盘异常早期信号（附录A §2.6 副作用不静默）
		}
		g.logger.Warn("local screenshot capture failed", zap.Int("shots", len(localShots)), zap.Error(err))
		return nil, ""
	}
	g.logger.Info("local screenshots captured", zap.Int("count", len(localShots)), zap.String("tmpDir", tmpDir))
	return localShots, tmpDir
}

// uploadCapturedShots 截图上传（原 captureLocalScreenshots 上传段·行为零变化）。
func (g *PublishArtifactGenerator) uploadCapturedShots(ctx context.Context, localShots []string, tmpDir string) []string {
	if g.imageHostMgr == nil {
		if tmpDir != "" {
			removeTmpDir(g.logger, tmpDir) // 审计 53 刀1（V-02）
		}
		g.logger.Warn("imageHostMgr not configured, skipping upload")
		return nil
	}
	uploaded, failedPaths := g.uploadShotsWithRetry(ctx, localShots)
	if tmpDir != "" {
		if len(uploaded) >= MinScreenshots || len(failedPaths) == 0 {
			removeTmpDir(g.logger, tmpDir) // 审计 53 刀1（V-02）
		}
		// §59.61 附3 层3: 不足 Min 且有失败张——tmpDir 保留给二次补传（defer 兜底清理）
		defer func() { removeTmpDir(g.logger, tmpDir) }()
	}
	if len(uploaded) == 0 {
		g.logger.Warn("screenshot upload all failed", zap.Int("captured", len(localShots)))
		return uploaded
	}
	if len(failedPaths) > 0 {
		g.logger.Warn("screenshot upload partial failure",
			zap.Int("captured", len(localShots)),
			zap.Int("uploaded", len(uploaded)),
			zap.Int("failed", len(failedPaths)))
	}
	g.logger.Info("uploaded local screenshots", zap.Int("count", len(uploaded)))
	return uploaded
}

// §59.855 双阈值（字节常量·禁 MiB 小数——10.2MiB=10,695,315B 超真实线 2%
// 的单位事故）。实测依据：pixhost 官方 API 文档 "maximum file size is 10 MB"
// + z1.png（10,192,259B=10.19MB 十进制）上传 200 + shot_000（10,997,315B=
// 10.48MiB）413 → 限制=10MiB 二进制口径钉死。判定线为真实线下 2.7% 缓冲
// （宁慢勿错：无人值守链一次 413 烧分钟级三域轮转预算，远贵于预防压缩）。
const (
	pngCompressThreshold = 10_485_760 // 触发线（pixhost 官方 10MiB·产物超此才压缩）
	pngUploadLimit       = 10_200_000 // 判定线（内部上传上限·真实线下缓冲）
)

// quantizePNG §59.848 方案 E: PNG 后处理〔lutrgb 提亮·保留 RGB 格式〕。
// §59.700 原版两步量化（172 色调色板+Bayer 抖动——海豹 PNG 体积冲突解）
// 产出 indexed PNG（color type 3·1×8=8 bits），SSD 种审「PNG 位深<24」
// 拦截（实测 Spider-Man 4K 报错「实际为8」）。方案 E 拆分：保留 lutrgb
// 提亮（§59.702 HDR tonemap 后观感偏暗），去掉调色板量化（mpv 侧
// format=gbrp 保证输入恒 RGB 8-bit→ffmpeg PNG encoder 输出 color type 2·
// 3×8=24 bits 恒过审）。体积影响：4K 从 2-3MB 涨到 5-8MB（pixhost 10MB
// 上限内·用户已接受）。四链实测（12 环境）：SDR/HDR10/DoVi P7-P8/
// DoVi P5 全 PASS。
//
// §59.855: 4K 体积治理条件两级链——真实 DoVi UHD 盘颗粒帧 mixed 后
// 10.5-11.3MB 恒超 pixhost 线（22 Uprising 案三域轮转 413）。链路：
// ①ffmpeg pred=mixed+level9 基线（实测 -5~10%）→ ②产物≤触发线直通
// （绝大多数盘零开销）→ ③超线 OxiPNG 快档（12s/4K·rayon 多线程）→
// ④快档后仍超判定线升 -Z（zopfli 128s 极端颗粒兜底）→ ⑤仍超诚实跳过
// （现状语义·上传层 413 兜底）。SHOT1 最差帧数值走查：10,695,183→
// 10,209,697→10,181,420 全链恰好过。oxipng 缺失（CI/旧环境）降级直返
// ffmpeg 产物——撤二进制即回滚现状行为（分刀不必要）。
func (g *PublishArtifactGenerator) quantizePNG(ctx context.Context, shotPath string) ([]byte, error) {
	qPath := shotPath + ".q.png"
	// §59.752/V-1895-01: 临时文件清理前置——命令执行前注册 defer。
	defer func() { _ = os.Remove(qPath) }() //nolint:gosec // 截图临时目录内部路径
	// §59.702: 提亮 10%（用户画质定案——HDR tonemap 后观感偏暗·lutrgb
	// 非 GPL）。val*1.1 乘法形式（无逗号/冒号——ffmpeg filter chain 语法
	// 兼容。乘法非加法——低值少提/高值多提〔1.1x 比例缩放〕）。
	// §59.855: pred=mixed（filter 逐行自适应·实测最优）+ zlib-9。
	cmd := exec.CommandContext(ctx, "ffmpeg", "-hide_banner", "-loglevel", "error", //nolint:gosec // G204: shotPath 截图临时目录内部路径
		"-y", "-i", shotPath, "-vf", "lutrgb=r=val*1.1:g=val*1.1:b=val*1.1",
		"-pred", "mixed", "-compression_level", "9", qPath)
	if out, err := cmd.CombinedOutput(); err != nil {
		return nil, fmt.Errorf("lutrgb: %w (%s)", err, strings.TrimSpace(string(out)))
	}
	// §59.855 ②直通：产物 ≤触发线（pixhost 10MiB）——绝大多数盘零开销
	if fi, err := os.Stat(qPath); err == nil && fi.Size() <= pngCompressThreshold {
		return os.ReadFile(qPath) //nolint:gosec // 截图临时目录内部路径
	}
	// §59.855 ③快档：--nc/--nb/--np/--ng 四锁（color type/bit depth/palette/
	// grayscale 全禁变换——位深 24 结构确定性·MANUAL.txt 准确缩写名）。
	if err := g.oxipngOptimize(ctx, qPath, false); err != nil {
		// 空态降级（oxipng 缺失=CI/旧环境）——失败可见
		g.logger.Info("oxipng unavailable, fallback to ffmpeg output", zap.Error(err))
		return os.ReadFile(qPath) //nolint:gosec // 截图临时目录内部路径
	}
	g.logger.Info("oxipng fast pass applied", zap.String("shot", filepath.Base(shotPath)))
	// §59.855 ④升级：快档后仍超判定线 → -Z（zopfli 128s 极端颗粒兜底）
	if fi, err := os.Stat(qPath); err == nil && fi.Size() > pngUploadLimit {
		if zerr := g.oxipngOptimize(ctx, qPath, true); zerr != nil {
			g.logger.Warn("oxipng zopfli escalation failed", zap.Error(zerr))
		} else {
			g.logger.Info("oxipng zopfli escalation applied", zap.String("shot", filepath.Base(shotPath)))
		}
		// §59.855 ⑤终检预告：仍超判定线（上传将 413——诚实跳过前的可见）
		if fi2, err2 := os.Stat(qPath); err2 == nil && fi2.Size() > pngUploadLimit {
			g.logger.Warn("png exceeds upload limit after optimization, expect upload skip",
				zap.Int64("size", fi2.Size()))
		}
	}
	return os.ReadFile(qPath) //nolint:gosec // 截图临时目录内部路径
}

// oxipngOptimize §59.855: OxiPNG 原地优化（快档/升级档共用）。
// -o max=最高预设（filter 试探+压缩）·--strip safe=剥非关键 chunk（保
// gAMA/cHRM 颜色标记）·四锁参数保位深/色型结构。失败（缺失/执行错误）
// 返回 error 由调用方降级（空态三问：失败可见不静默）。
func (g *PublishArtifactGenerator) oxipngOptimize(ctx context.Context, path string, zopfli bool) error {
	args := []string{"-o", "max", "--strip", "safe", "--nc", "--nb", "--np", "--ng"}
	if zopfli {
		args = append(args, "-Z")
	}
	args = append(args, path)
	cmd := exec.CommandContext(ctx, "oxipng", args...) //nolint:gosec // G204: 截图临时目录内部路径
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("oxipng: %w (%s)", err, strings.TrimSpace(string(out)))
	}
	return nil
}

// shotUploadData §59.700: 产物上传数据〔png→量化/jpeg→直读〕——主循环与
// 层3 二次补传共用单点（量化只走一次语义：补传重读=重量化——确定性幂等）。
func (g *PublishArtifactGenerator) shotUploadData(ctx context.Context, shotPath string) ([]byte, error) {
	if strings.EqualFold(filepath.Ext(shotPath), ".png") {
		return g.quantizePNG(ctx, shotPath)
	}
	return os.ReadFile(shotPath) //nolint:gosec // 截图临时目录内部路径
}

// uploadShotsWithRetry §59.61 附3: 批量上传 + 重试 + 层3 不足 Min 二次补传。
// 返回 (成功URL列表, 失败文件路径列表——供补传)。
func (g *PublishArtifactGenerator) uploadShotsWithRetry(ctx context.Context, localShots []string) ([]string, []string) {
	if g.imageHostMgr == nil {
		g.logger.Warn("imageHostMgr not configured, skipping upload")
		return nil, nil
	}
	uploader := func(ctx context.Context, data []byte, name string) (string, error) {
		result, err := g.imageHostMgr.Upload(ctx, data, name)
		if err != nil {
			return "", err
		}
		if result == nil || result.URL == "" {
			return "", errors.New("empty upload result")
		}
		return result.URL, nil
	}
	var uploaded []string
	var failedPaths []string
	for i, shotPath := range localShots {
		data, readErr := g.shotUploadData(ctx, shotPath)
		if readErr != nil {
			// §59.700: png 量化失败也走此分支（诚实失败——非量化版不上传）
			g.logger.Warn("screenshot read/quantize failed, honest skip shot",
				zap.Int("idx", i), zap.String("path", shotPath), zap.Error(readErr))
			failedPaths = append(failedPaths, shotPath)
			continue
		}
		u, err := uploadWithRetry(ctx, uploader, data, filepath.Base(shotPath), 3)
		if err != nil {
			g.logger.Warn("screenshot upload skipped after retries",
				zap.Int("idx", i), zap.String("path", shotPath),
				zap.Int("size", len(data)),
				zap.NamedError("upload_err", err))
			failedPaths = append(failedPaths, shotPath)
			continue
		}
		uploaded = append(uploaded, u)
	}
	// 层3: 达标不足 MinScreenshots 且有失败张 → 失败张二次补传（退避后再试一轮）
	if len(uploaded) < MinScreenshots && len(failedPaths) > 0 {
		g.logger.Info("screenshot upload below minimum, retrying failed",
			zap.Int("uploaded", len(uploaded)), zap.Int("failed", len(failedPaths)))
		select {
		case <-ctx.Done():
		case <-time.After(10 * time.Second):
		}
		var still []string
		for _, shotPath := range failedPaths {
			// §59.700: 补传重读走 shotUploadData 单点（png 重量化——确定性幂等）
			data, readErr := g.shotUploadData(ctx, shotPath)
			if readErr != nil {
				continue
			}
			u, err := uploadWithRetry(ctx, uploader, data, filepath.Base(shotPath), 3)
			if err != nil {
				still = append(still, shotPath)
				continue
			}
			uploaded = append(uploaded, u)
		}
		failedPaths = still
	}
	return uploaded, failedPaths
}

// rehostScreenshots §56.17 决策 2: 截图转存（补全空实现）。
// 调用 imageHostMgr.Rehost 逐张转存，失败时 fallback 原始 URL。
// 未配置 imageHostMgr 时保留原始 URL（向后兼容）。
func (g *PublishArtifactGenerator) rehostScreenshots(ctx context.Context, urls []string) []string {
	if len(urls) == 0 {
		return urls
	}
	if g.imageHostMgr == nil {
		return urls
	}

	rehosted := make([]string, 0, len(urls))
	for _, url := range urls {
		result, err := g.imageHostMgr.Rehost(ctx, url)
		if err != nil || result == nil || result.URL == "" {
			g.logger.Warn("screenshot rehost failed, using source url",
				zap.String("url", url),
				zap.Error(err))
			rehosted = append(rehosted, url)
			continue
		}
		rehosted = append(rehosted, result.URL)
	}
	return rehosted
}

// findLargestVideo 体积最大单候选（单文件形态语义保留）。
func (g *PublishArtifactGenerator) findLargestVideo(dir string) (string, error) {
	paths, err := g.findLargestVideos(dir, 1)
	if err != nil {
		return "", err
	}
	return paths[0], nil
}

// findLargestVideos §59.540 附五: 体积降序前 n 个视频候选——多文件剧集
// 截图 fallback 用（最大文件源损坏（E24 案·h264 码流层坏但容器/BT 校验层
// 完好）→ 次大文件重试）。n 上界即短路界：候选耗尽=诚实无图。
func (g *PublishArtifactGenerator) findLargestVideos(dir string, n int) ([]string, error) {
	if n <= 0 {
		return nil, fmt.Errorf("invalid candidate count %d", n)
	}
	videoExts := map[string]bool{
		".mkv": true, ".mp4": true, ".avi": true, ".ts": true,
		".m2ts": true, ".wmv": true, ".flv": true, ".mov": true,
		".webm": true, ".mpg": true, ".mpeg": true, ".vob": true,
		".iso": true, // §59.319 附二十: ISO 原盘（mpv bd:// 协议直读）
	}

	var candidates []string
	err := filepath.Walk(dir, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return nil
		}
		if info.IsDir() {
			return nil
		}
		ext := strings.ToLower(filepath.Ext(path))
		if videoExts[ext] {
			candidates = append(candidates, path)
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("walk directory: %w", err)
	}

	if len(candidates) == 0 {
		return nil, fmt.Errorf("no video files found in %s", dir)
	}

	sort.Slice(candidates, func(i, j int) bool {
		si, errI := os.Stat(candidates[i])
		sj, errJ := os.Stat(candidates[j])
		if errI != nil || errJ != nil {
			return errI == nil
		}
		return si.Size() > sj.Size()
	})

	if len(candidates) > n {
		candidates = candidates[:n]
	}
	return candidates, nil
}

// processScreenshotsAuto §59.53: 源站截图逐张处置——白名单（pixhost 家族/
// doubaninfo）保留原样，非白名单转存到系统图床。转存失败保留源 URL（活链有价值，
// §59.53 第3点：转存失败≠死链）。
func (g *PublishArtifactGenerator) processScreenshotsAuto(ctx context.Context, urls []string) []string {
	if len(urls) == 0 {
		return nil
	}
	out := make([]string, 0, len(urls))
	for _, u := range urls {
		if IsTrustedImageSource(u) {
			out = append(out, u) // 白名单保留
			continue
		}
		if g.imageHostMgr == nil {
			out = append(out, u) // 无图床配置保留原样
			continue
		}
		if r, err := g.imageHostMgr.Rehost(ctx, u); err == nil && r != nil && r.URL != "" {
			out = append(out, r.URL)
		} else {
			g.logger.Warn("screenshot rehost failed, keeping source",
				zap.String("url", u[:min(60, len(u))]), zap.Error(err))
			out = append(out, u)
		}
	}
	return out
}

// captureLocalScreenshotsCount §59.53: mpv 截指定张数（差额补足）。
// 内部复用全量截图后取前 n 张（时间点均布，前 n 张即为按序补足）。
// §59.540 附五: fallback 候选透传（主文件坏时差额补拍同样换次大文件）。
func (g *PublishArtifactGenerator) captureLocalScreenshotsCount(ctx context.Context, videoPath string, fallbackVideos []string, n int) []string {
	if n <= 0 {
		return nil
	}
	all := g.captureLocalScreenshots(ctx, videoPath, fallbackVideos)
	if len(all) <= n {
		return all
	}
	return all[:n]
}

// ProcessScreenshotsRemote §59.53 第6点: 远程下载器策略——只逐张处置（白名单保留/
// 非白名单转存），不截图。0 张返回 nil（留空，审核挡）。
func (g *PublishArtifactGenerator) ProcessScreenshotsRemote(urls []string) []string {
	if len(urls) == 0 {
		return nil
	}
	// 无 ctx 需求时用 context.Background（Rehost 内部有自身超时）
	return g.processScreenshotsAuto(context.Background(), urls)
}

// removeTmpDir 审计 53 刀1（V-02）：临时目录清理——错误 Warn 可见（磁盘
// 异常早期信号——243 有磁盘问题史）·原 `_ = os.RemoveAll` 吞没。tmp 语
// 境不升级 error（主流程错误优先·清理失败只观测）。
func removeTmpDir(logger *zap.Logger, dir string) {
	if err := os.RemoveAll(dir); err != nil {
		if logger != nil {
			logger.Warn("tmp dir cleanup failed", zap.String("dir", dir), zap.Error(err))
		}
	}
}
