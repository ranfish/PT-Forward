package api

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os/exec"
	"regexp"
	"runtime"
	"strings"
	"time"

	"github.com/ranfish/pt-forward/internal/model"
)

// ===== §59.759 刀C: 检查链核（HTTP 壳与 auto_update handler 共享） =====

// UpdateCheckResult §59.759 刀C: checkUpdateCore 输出——手动 HTTP 响应与
// 自动更新 handler 消费的共同结构。Error 非 nil 时其余字段语义为「降级态」
// 〔对齐现有 has_update=false+error 的降级响应——网络抖动不是失败态〕。
type UpdateCheckResult struct {
	HasUpdate      bool
	CurrentVersion string
	LatestVersion  string
	ReleaseNotes   string
	DownloadURL    string
	// ToolsOK §59.759: 镜像依赖判定——false = 本地工具版本落后于新版本
	// 要求（stale：OTA 会导致相关功能异常，应先重拉镜像/升级工具）。
	ToolsOK bool
	// ImageLayerStale §59.759: stale 明细〔tool: 需 X 实际 Y〕。
	ImageLayerStale []string
	// ToolsKnown §59.759: 工具版本是否已知〔exec/解析失败=未知——fail-open
	// 语义：未知≠stale，ToolsOK 按 true 处理；弹窗显示「未知」〕。
	ToolsKnown bool
	// RolledBack §59.759 刀F: latest ∈ 本地回滚黑名单——弹窗警示态。
	RolledBack bool
	Err        error
}

// checkUpdateCacheEntry §59.354 缓存形态核化：原 map[string]interface{}
// 直存响应——核化后缓存结构体（新字段 tools_ok 等随缓存走，10min 过期
// 语义不变；fresh=1 跳过并回写——§59.386）。
type checkUpdateCacheEntry struct {
	respMap map[string]interface{}
}

// checkUpdateCore §59.759 刀C: 检查更新核心逻辑（拉 release→版本比较→
// 工具层比对）。缓存语义：10min 内重复调用直接复用；fresh=true 绕过
// 并回写〔§59.354/§59.386——原 HTTP handler 内联逻辑核化，行为不变〕。
func (h *SystemHandler) checkUpdateCore(ctx context.Context, fresh bool) *UpdateCheckResult {
	h.checkCacheMu.Lock()
	if !fresh && h.checkCache != nil && time.Since(h.checkCacheAt) < 10*time.Minute {
		cached := h.checkCache
		h.checkCacheMu.Unlock()
		// 缓存命中——从缓存 respMap 还原结果（Error 字段丢失可接受：
		// 缓存只存终态成功响应——§59.354 原语义）
		return resultFromCache(cached, h.version)
	}
	h.checkCacheMu.Unlock()

	req, err := h.newGitHubAPIRequest(ctx)
	if err != nil {
		return &UpdateCheckResult{CurrentVersion: h.version, Err: fmt.Errorf("构造请求失败: %w", err)}
	}

	resp, err := h.newHTTPClientWithProxy(15 * time.Second).Do(req)
	if err != nil {
		return &UpdateCheckResult{CurrentVersion: h.version, Err: fmt.Errorf("无法连接 GitHub API: %w", err)}
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != 200 {
		// §59.282: 报错携带状态码+响应体摘要（403 限流/5xx 等自明——
		// fnos 代理出口 IP 被限流案 30 秒定位，不再"非 200"盲猜）
		bodySnip := ""
		if b, rErr := io.ReadAll(io.LimitReader(resp.Body, 256)); rErr == nil {
			bodySnip = strings.TrimSpace(string(b))
		}
		detail := fmt.Sprintf("GitHub API HTTP %d", resp.StatusCode)
		if bodySnip != "" {
			detail += ": " + bodySnip
		}
		return &UpdateCheckResult{CurrentVersion: h.version, Err: fmt.Errorf("%s", detail)}
	}

	var release githubRelease
	if err := json.NewDecoder(resp.Body).Decode(&release); err != nil {
		return &UpdateCheckResult{CurrentVersion: h.version, Err: fmt.Errorf("解析 Release 信息失败: %w", err)}
	}

	assetName := fmt.Sprintf("pt-forward-linux-%s", runtime.GOARCH)
	var downloadURL string
	var manifestURL string
	for _, a := range release.Assets {
		if a.Name == assetName || a.Name == "pt-forward" {
			downloadURL = a.BrowserDownloadURL
		}
		if a.Name == toolsManifestAssetName {
			manifestURL = a.BrowserDownloadURL
		}
	}

	if downloadURL == "" {
		return &UpdateCheckResult{
			CurrentVersion: h.version, LatestVersion: release.TagName,
			Err: fmt.Errorf("未找到适配的二进制文件（release assets）"),
		}
	}

	// §59.759: hasUpdate 语义比较——isNewerVersion 防 tag 回退降级
	// 〔删 tag=全环境紧急停更安全阀〕。手动链沿用「!=」行为会误降级，
	// 核化后统一语义比较（用户看版本号自判的手动语义保留在响应字段级）。
	hasUpdate := isNewerVersion(h.version, release.TagName)

	// §59.759: 工具层比对〔stale 判定源=新版本 manifest；缺失/拉取失败
	// →当前版本常量兜底 fail-open（D3/第七轮：未知≠stale）〕
	result := &UpdateCheckResult{
		HasUpdate:      hasUpdate,
		CurrentVersion: h.version,
		LatestVersion:  release.TagName,
		ReleaseNotes:   release.Body,
		DownloadURL:    downloadURL,
		ToolsOK:        true,
		ToolsKnown:     true,
		// RolledBack §59.759 刀F: latest ∈ 本地黑名单（曾在本环境启动失败
		// 已自动回滚）——弹窗警示态数据源（手动重试允许+警示——D1 第五轮）。
		RolledBack: hasUpdate && containsVersion(loadOTABlacklist(), release.TagName),
	}
	if manifestURL != "" {
		if manifest, merr := h.fetchToolsManifest(ctx, manifestURL); merr == nil && manifest != nil {
			result.ImageLayerStale, result.ToolsKnown = compareToolVersions(manifest.Tools)
		} else {
			// §59.764〔V-1982-02 整改〕: 拉取/解析失败→ToolsKnown=false（诚实
			// 未知——原静默保持初值 true 伪装已知；fail-open 语义不变
			// 〔ToolsOK=true 放行〕与 D3/第七轮「未知≠stale」哲学对齐）
			result.ToolsKnown = false
		}
		// manifest 拉取失败/解析失败→fallback 兜底（不阻塞更新——D3）
	} else {
		// manifest 缺失（功能上线前存量 release）→当前版本常量兜底
		result.ImageLayerStale, result.ToolsKnown = compareToolVersions(model.RequiredToolVersions)
	}
	if !result.ToolsKnown {
		// fail-open：未知按无障碍（stale 判定只在「确定落后」时成立）
		result.ToolsOK = true
	} else {
		result.ToolsOK = len(result.ImageLayerStale) == 0
	}

	// §59.354: 终态成功响应写缓存（10min 内重复检查直接复用）
	h.checkCacheMu.Lock()
	h.checkCache, h.checkCacheAt = resultToCache(result), time.Now()
	h.checkCacheMu.Unlock()
	return result
}

// resultToCache/resultFromCache §59.354 核化形态：缓存载体与 HTTP 响应
// 共用同一 respMap（手动链响应即缓存内容——字段演进单点）。
func resultToCache(r *UpdateCheckResult) *checkUpdateCacheEntry {
	m := map[string]interface{}{
		"has_update":      r.HasUpdate,
		"current_version": r.CurrentVersion,
		"latest_version":  r.LatestVersion,
		"release_notes":   r.ReleaseNotes,
		"download_url":    r.DownloadURL,
		"tools_ok":        r.ToolsOK,
		"tools_known":     r.ToolsKnown,
		"rolled_back":     r.RolledBack,
	}
	if len(r.ImageLayerStale) > 0 {
		m["image_layer_stale"] = r.ImageLayerStale
	}
	return &checkUpdateCacheEntry{respMap: m}
}

func resultFromCache(c *checkUpdateCacheEntry, currentVersion string) *UpdateCheckResult {
	if c == nil {
		return nil
	}
	r := &UpdateCheckResult{CurrentVersion: currentVersion}
	if v, ok := c.respMap["has_update"].(bool); ok {
		r.HasUpdate = v
	}
	if v, ok := c.respMap["latest_version"].(string); ok {
		r.LatestVersion = v
	}
	if v, ok := c.respMap["release_notes"].(string); ok {
		r.ReleaseNotes = v
	}
	if v, ok := c.respMap["download_url"].(string); ok {
		r.DownloadURL = v
	}
	if v, ok := c.respMap["tools_ok"].(bool); ok {
		r.ToolsOK = v
	}
	if v, ok := c.respMap["tools_known"].(bool); ok {
		r.ToolsKnown = v
	}
	if v, ok := c.respMap["rolled_back"].(bool); ok {
		r.RolledBack = v
	}
	if v, ok := c.respMap["image_layer_stale"].([]string); ok {
		r.ImageLayerStale = v
	}
	return r
}

const toolsManifestAssetName = "tools-manifest.json"

// fetchToolsManifest §59.759 刀C: 拉 release 附带 manifest（独立小请求
// ——6h 级频率无配额压力）。
func (h *SystemHandler) fetchToolsManifest(ctx context.Context, manifestURL string) (*model.ToolsManifest, error) {
	cctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(cctx, http.MethodGet, manifestURL, nil)
	if err != nil {
		return nil, err
	}
	resp, err := h.newHTTPClientWithProxy(10 * time.Second).Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	// §59.764〔V-1982-02 整改〕: 状态码检查（原不查——HTTP 500 非 JSON
	// 体走 Unmarshal 失败虽也 err，但 5xx 语义应显式且 2xx 非 200 同拦）
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("manifest HTTP %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 64*1024))
	if err != nil {
		return nil, err
	}
	var m model.ToolsManifest
	if err := json.Unmarshal(body, &m); err != nil {
		return nil, err
	}
	if len(m.Tools) == 0 {
		return nil, fmt.Errorf("manifest tools 为空")
	}
	return &m, nil
}

// ===== §59.759 刀C: 版本比较 =====

// isNewerVersion tag 语义比较（三段数字）：latest > current 才算有更新。
// 相等/回退（删 tag 后 latest 落回旧版）均 false——防降级更新〔§59.759
// 删 tag 紧急停更安全阀的语义基础〕。
func isNewerVersion(current, latest string) bool {
	c, l := parseVersionParts(current), parseVersionParts(latest)
	for i := 0; i < 3; i++ {
		if l[i] != c[i] {
			return l[i] > c[i]
		}
	}
	return false
}

// parseVersionParts "v0.0.1981" → [0,0,1981]（非数字段按 0——容错前缀）。
func parseVersionParts(v string) [3]int {
	var out [3]int
	s := strings.TrimPrefix(strings.TrimSpace(v), "v")
	// 循环上界用常量 3（=out 数组长度）——gosec G602 可证组合
	parts := strings.SplitN(s, ".", 3)
	for i := 0; i < 3; i++ {
		if i >= len(parts) {
			break
		}
		// 段内取前导数字（容错 "1981-dirty" 等后缀）
		n := 0
		for _, ch := range parts[i] {
			if ch < '0' || ch > '9' {
				break
			}
			n = n*10 + int(ch-'0')
		}
		// #nosec 理由：i<3 恒界内（[3]int 常量上界——gosec G602 对该形态不可证的已知保守）
		out[i] = n // #nosec G602
	}
	return out
}

// ===== §59.759 刀C: 本地工具版本检测 =====

// compareToolVersions 比对本地实际工具版本 vs 要求清单。
// 返回（stale 明细, 是否已知）——exec/解析失败的工具不进 stale（fail-open
// 第七轮定案：未知≠stale），但 ToolsKnown=false 提示「未知」。
func compareToolVersions(required map[string]string) (stale []string, known bool) {
	return compareToolVersionsWith(required, detectToolVersion)
}

// detectToolVersion §59.759 刀E 测试注入点：包级函数变量——单测替换为
// 环境无关 fake（真实 exec 在 29 开发机 PATH 无三工具——结果环境依赖）。
var detectToolVersion = detectToolVersionExec

// compareToolVersionsWith §59.759 刀C: 检测函数可注入——单测锚定语义
// 不依赖宿主环境工具（29 开发机 PATH 无三工具——真实 exec 结果环境
// 依赖，测试用 fake detect 稳定锚定 stale/known/fail-open 三态）。
func compareToolVersionsWith(required map[string]string, detect func(string) (string, bool)) (stale []string, known bool) {
	known = true
	for tool, req := range required {
		actual, detected := detect(tool)
		if !detected {
			known = false
			continue
		}
		// §59.762: FFmpeg git master 构建形态 "N-129419-..."（§59.628 自编
		// 镜像实际形态——N=master 语义恒新于任何 release）。原解析截 "-" 产
		// "N" → 数字比较 0<9.1 → 243 stale 误判〔tools 全实满足却被暂缓〕。
		// master 形态=已知且恒满足——不进 stale。
		if tool == "ffmpeg" && strings.HasPrefix(actual, "N") {
			continue
		}
		if compareNumericParts(actual, req) < 0 {
			stale = append(stale, fmt.Sprintf("%s: 需 %s, 实际 %s", tool, req, actual))
		}
	}
	return stale, known
}

// compareNumericParts 分段数字比较："26.12" vs "25.04" → 1；"9.1" vs "10" → -1。
func compareNumericParts(a, b string) int {
	pa, pb := parseVersionParts(a), parseVersionParts(b)
	for i := 0; i < 3; i++ {
		if pa[i] != pb[i] {
			if pa[i] < pb[i] {
				return -1
			}
			return 1
		}
	}
	return 0
}

var mediainfoVersionRe = regexp.MustCompile(`MediaInfoLib - v([0-9.]+)`)

// detectToolVersion exec 单工具 --version 并解析。
// 路径解析与生产消费同构（C3 决议——检测位置=运行位置）：三工具生产
// 均为 PATH 查找（screenshot 引擎 mpv 缺省 "mpv"/mediainfo 缺省 "mediainfo"/
// artifact_generator 裸 "ffmpeg"），settings 自定义路径属用户显式配置
// 场景（mpv），此处取 PATH 缺省口径〔检测与主流消费面一致〕。
func detectToolVersionExec(tool string) (string, bool) {
	var cmd *exec.Cmd
	switch tool {
	case "ffmpeg":
		cmd = exec.Command(tool, "-version") //nolint:gosec // 固定工具名非用户输入
	default:
		cmd = exec.Command(tool, "--version") //nolint:gosec // 固定工具名非用户输入
	}
	out, err := cmd.Output()
	if err != nil {
		return "", false
	}
	return parseToolVersionOutput(tool, string(out)), true
}

// parseToolVersionOutput 按各工具实际输出格式解析（真实输出实测锚定：
// mediainfo 第二行 "MediaInfoLib - v26.12" / mpv 首行 "mpv 0.41.0 ..." /
// ffmpeg 首行 "ffmpeg version 9.1-..."）。
func parseToolVersionOutput(tool, out string) string {
	switch tool {
	case "mediainfo":
		if m := mediainfoVersionRe.FindStringSubmatch(out); len(m) > 1 {
			return m[1]
		}
		return ""
	case "mpv":
		// 首行第二 token
		if line := firstLine(out); line != "" {
			fields := strings.Fields(line)
			if len(fields) >= 2 {
				return fields[1]
			}
		}
		return ""
	case "ffmpeg":
		// "ffmpeg version X.Y-..." → 第三 token 截 '-' 前
		if line := firstLine(out); line != "" {
			fields := strings.Fields(line)
			if len(fields) >= 3 {
				return strings.SplitN(fields[2], "-", 2)[0]
			}
		}
		return ""
	}
	return ""
}

func firstLine(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i]
	}
	return s
}
