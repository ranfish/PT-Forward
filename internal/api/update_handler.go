package api

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/ranfish/pt-forward/internal/audit"
	"github.com/ranfish/pt-forward/internal/ota"
	"github.com/ranfish/pt-forward/internal/setting"
	"go.uber.org/zap"
)

// var 而非 const：测试注入 httptest 假 GitHub（§59.386 fresh 缓存锚）。
// 注意 owner=ranfish 是运行时必需的真实 GitHub 身份（§仓库安全-19 公开
// 身份定案可保留）——历史重写 KEEP 规则只覆盖 github.com/ranfish 前缀，
// api.github.com 域漏保护致此 URL 曾被误洗为占位符（§仓库安全-26 教训）。
var githubAPI = "https://api.github.com/repos/ranfish/PT-Forward/releases/latest"

func (h *SystemHandler) getProxyFromSettings() string {
	repo := setting.NewRepository(h.db)
	val, err := repo.Get(context.Background(), "httpProxy")
	if err != nil || val == "" {
		return ""
	}
	return val
}

// otaProxyEnabled §59.280: OTA 更新启用代理开关（settings otaUseProxy，
// 默认 false）。ON=httpProxy 已配置时 OTA 检查+下载强制走代理——直连在部分
// 网络（fnos 案）对 GitHub 是挂起不报错，"直连优先失败回退"永不触发；
// OFF=维持直连优先回退行为。
func (h *SystemHandler) otaProxyEnabled() bool {
	repo := setting.NewRepository(h.db)
	val, err := repo.Get(context.Background(), "otaUseProxy")
	if err != nil {
		return false
	}
	return val == "true"
}

func (h *SystemHandler) newHTTPClientWithProxy(timeout time.Duration) *http.Client {
	tr := &http.Transport{}
	// §59.280: otaUseProxy 总开关——OFF 时 OTA 全直连（httpProxy 是站点采集
	// 等全局代理配置，OTA 不隐性搭车）；ON 且已配置才走代理
	if h.otaProxyEnabled() {
		if proxyStr := h.getProxyFromSettings(); proxyStr != "" {
			if u, err := url.Parse(proxyStr); err == nil {
				tr.Proxy = http.ProxyURL(u)
				h.logger.Info("OTA: using proxy", zap.String("proxy", proxyStr))
			}
		}
	}
	return &http.Client{Timeout: timeout, Transport: tr}
}

type githubRelease struct {
	TagName string `json:"tag_name"`
	Name    string `json:"name"`
	Body    string `json:"body"`
	Assets  []struct {
		Name               string `json:"name"`
		BrowserDownloadURL string `json:"browser_download_url"`
		Size               int64  `json:"size"`
	} `json:"assets"`
}

// newGitHubAPIRequest §59.367 附四: GitHub API 请求构造单点——URL+Accept+
// 用户自配置 token（settings github_token，默认空——系统零内置；认证请求
// 按 Token 计 5000 次/h 与源 IP 无关，代理出口未认证配额 60 次/h 耗尽不
// 影响认证请求）。§59.354 曾在 handleCheckUpdate 单点注入、handleUpdate
// 副本漏注（"修一漏一"双副本漂移）——收敛单点后凭证注入物理上只有一份。
func (h *SystemHandler) newGitHubAPIRequest(ctx context.Context) (*http.Request, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", githubAPI, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	if tok, err := setting.NewRepository(h.db).Get(ctx, "github_token"); err == nil && tok != "" {
		req.Header.Set("Authorization", "Bearer "+tok)
	}
	return req, nil
}

func (h *SystemHandler) handleCheckUpdate(w http.ResponseWriter, r *http.Request) {
	// §59.759 刀C: 壳化——逻辑核在 checkUpdateCore（auto_update handler
	// 共享）。缓存/降级/§59.282 状态码报错/§59.386 fresh 语义全部核化保持
	// 〔§59.354/§59.282/§59.367 行为不变——测试锚验证〕。
	fresh := r.URL.Query().Get("fresh") == "1"

	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()

	result := h.checkUpdateCore(ctx, fresh)
	if result.Err != nil {
		// 降级响应（网络抖动非失败态——原语义保持；错误不进缓存即时重试）
		h.logger.Warn("check update: core error", zap.Error(result.Err))
		resp := map[string]interface{}{
			"has_update":      false,
			"current_version": h.version,
			"error":           result.Err.Error(),
		}
		if result.LatestVersion != "" {
			resp["latest_version"] = result.LatestVersion
		}
		Success(w, resp)
		return
	}
	// 成功态：缓存 respMap 即响应内容（§59.354 单点）
	h.checkCacheMu.Lock()
	cached := h.checkCache
	h.checkCacheMu.Unlock()
	if cached != nil {
		Success(w, cached.respMap)
		return
	}
	// 理论不可达（core 成功必写缓存）——防御兜底
	Success(w, resultToCache(result).respMap)
}

func (h *SystemHandler) handleUpdate(w http.ResponseWriter, r *http.Request) {
	// §59.688 审计85 V-03：目标版本显式确认（原裸 POST 即触发——防误触/
	// 降级：请求必须携带确认的目标版本·与 release 不匹配即拒）。
	var confirmReq struct {
		Version string `json:"version"`
	}
	if r.ContentLength > 0 {
		if !decodeJSONBody(w, r, &confirmReq) {
			return
		}
	}
	if confirmReq.Version == "" {
		Error(w, http.StatusBadRequest, 40001, "需要 version 字段确认目标版本（先 check-update 获取）")
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()

	// Step 1: Fetch latest release info（§59.367 附四: 请求构造走单点
	// newGitHubAPIRequest——token 注入物理上一份，双副本漂移根治）
	req, err := h.newGitHubAPIRequest(ctx)
	if err != nil {
		Error(w, http.StatusInternalServerError, 50002, "构造请求失败")
		return
	}

	// §59.280: 同 check——开关统一走 newHTTPClientWithProxy
	resp, err := h.newHTTPClientWithProxy(10 * time.Second).Do(req)
	if err != nil {
		Error(w, http.StatusServiceUnavailable, 50001, "无法连接 GitHub API")
		return
	}
	// §59.282: 非 200 显式报错（含状态码+摘要）——原缺检查：403 限流体会被
	// decode 成空 release 误报"未找到适配的二进制文件"
	if resp.StatusCode != 200 {
		bodySnip := ""
		if b, rErr := io.ReadAll(io.LimitReader(resp.Body, 256)); rErr == nil {
			bodySnip = strings.TrimSpace(string(b))
		}
		_ = resp.Body.Close()
		detail := fmt.Sprintf("GitHub API HTTP %d", resp.StatusCode)
		if bodySnip != "" {
			detail += ": " + bodySnip
		}
		Error(w, http.StatusServiceUnavailable, 50001, detail)
		return
	}

	var release githubRelease
	if err := json.NewDecoder(resp.Body).Decode(&release); err != nil {
		_ = resp.Body.Close()
		Error(w, http.StatusInternalServerError, 50002, "解析 Release 失败")
		return
	}
	_ = resp.Body.Close()

	assetName := fmt.Sprintf("pt-forward-linux-%s", runtime.GOARCH)
	var downloadURL string
	for _, a := range release.Assets {
		if a.Name == assetName || a.Name == "pt-forward" {
			downloadURL = a.BrowserDownloadURL
			break
		}
	}
	if downloadURL == "" {
		Error(w, http.StatusNotFound, 40401, "Release 中未找到二进制文件")
		return
	}
	// §59.688 审计85 V-03：确认版本与实际 release 比对（不匹配=版本漂移
	// 或误触——明确拒绝）
	if confirmReq.Version != release.TagName {
		Error(w, http.StatusBadRequest, 40001,
			fmt.Sprintf("目标版本不匹配：确认 %s vs 最新 %s——请先 check-update 核对", confirmReq.Version, release.TagName))
		return
	}

	// §59.759 联合回归 J1: 手动链防降级门〔checkUpdateCore 的 isNewer 判定
	// 同步到触发门——§59.688 只防「确认≠release」，不防「release 回退」。
	// 删 tag 后 latest 落回旧版：API 直调 POST 旧版本号=降级通道；黑名单
	// 重试场景〔current=回滚后旧版, latest=黑名单版〕恒满足 isNewer 不冲突〕
	if !isNewerVersion(h.version, release.TagName) {
		Error(w, http.StatusBadRequest, 40002,
			fmt.Sprintf("目标版本 %s 不高于当前 %s（防降级：release 已回退？请先 check-update 核对）",
				release.TagName, h.version))
		return
	}

	// §59.688 审计85 V-03：OTA 触发入审计（触发者+当前→目标版本——
	// 后台下载替换结果的审计在 goroutine 终态补〔actor 快照〕）
	otaActor := actorFromRequest(r)
	auditLog(r, "system", "update", "binary", release.TagName,
		fmt.Sprintf("%s→%s", h.version, release.TagName), "success")

	// Step 2: Send response before starting download
	Success(w, map[string]interface{}{
		"status":          "downloading",
		"latest_version":  release.TagName,
		"current_version": h.version,
	})

	// Step 3: Download and replace in background
	// §59.759 刀D1: 抽核委托——performOTAUpdate(manual)〔HTTP 壳薄化；
	// 两阶段/abort 策略/ctx select 语义统一见核函数注释〕
	go func() {
		if err := h.performOTAUpdate(context.Background(), otaModeManual,
			downloadURL, release.TagName, otaActor); err != nil {
			h.logger.Error("OTA update failed", zap.String("version", release.TagName), zap.Error(err))
		}
	}()
}

// otaExecMode §59.759 刀D1: 执行策略——手动/自动两链同核异策。
type otaExecMode int

const (
	// otaModeManual: force-on-timeout——busy 等待 10min 耗尽后仍强制 SIGTERM
	// 〔现状语义：用户明确点了更新〕。ctx=Background（脱离 HTTP 生命周期）。
	otaModeManual otaExecMode = iota
	// otaModeAuto: abort-on-timeout——busy 等待超时放弃本轮（返回，不重启）
	// 〔无人值守永不强杀——§59.759 H1〕。ctx=调用方传入（runTask 根 ctx——
	// 停机可中断）。
	otaModeAuto
)

// ErrOTABusyTimeout §59.759 刀D1: auto 模式 busy 等待超时〔弃权本轮——
// 非 error 语义失败：auto_update handler 转「本轮弃权」记录〕。
var ErrOTABusyTimeout = errors.New("OTA busy wait timeout, deferred to next cycle")

// performOTAUpdate §59.759 刀D1: OTA 执行核（两阶段）。
//
// 阶段①: downloadAndReplace（下载/SHA256/--version 验证/备份/原子替换）
// 阶段②: busy 等待 + SIGTERM 重启
//   - busy 循环 ctx select 化〔30s×20 轮；ctx.Done 即返——停机可中断〕
//   - manual: 超时耗尽仍 SIGTERM〔force-on-timeout 现状〕
//   - auto: 超时返回 ErrOTABusyTimeout〔abort-on-timeout——弃权不重启〕
//   - 兜底 90s 强退拆独立 goroutine〔SIGTERM 后主流程即返——auto 同步
//     调用方（runTask）不被兜底 sleep 阻塞〕
//
// 返回: 阶段①失败=下载链错误〔含 ErrOTAInProgress 单飞拒〕；阶段②失败=
// ErrOTABusyTimeout〔auto 超时〕/ ctx.Err〔停机中断〕。
func (h *SystemHandler) performOTAUpdate(ctx context.Context, mode otaExecMode,
	downloadURL, targetVersion, otaActor string) error {
	if err := h.downloadAndReplace(downloadURL, targetVersion); err != nil {
		// §59.688: 失败终态入审计（actor 快照——触发可追溯）
		audit.Log(otaActor, "system", "ota_result", "binary", targetVersion,
			fmt.Sprintf("%s→%s 下载/校验/替换失败", h.version, targetVersion), "fail")
		return err
	}
	h.logger.Info("OTA update complete, exiting for restart",
		zap.String("old_version", h.version),
		zap.String("new_version", targetVersion))
	// §59.688: 成功终态入审计（触发者+版本迁移——OTA 动作全链闭环）
	audit.Log(otaActor, "system", "ota_result", "binary", targetVersion,
		fmt.Sprintf("%s→%s 校验+替换完成·等待重启", h.version, targetVersion), "success")

	// §59.759 刀D1: busy 等待抽 waitIdleOrTimeout〔可测单元——ctx 中断/
	// 超时 abort/空闲三态单测锚；原内嵌循环不可测=「现在写不出的测试」〕
	if err := h.waitIdleOrTimeout(ctx, mode); err != nil {
		return err
	}
	// manual 超时 force〔现状〕/空闲即重启/auto 空闲即重启
	p, _ := os.FindProcess(os.Getpid())
	_ = p.Signal(syscall.SIGTERM)
	// 兜底：SIGTERM 处理器异常未退出时 90s 后强退（Restart=always 语义保障）
	// §59.759 刀D1: 拆独立 goroutine〔主流程即返——auto 同步调用方
	// （runTask）不被兜底 sleep 阻塞〕
	go func() {
		time.Sleep(90 * time.Second)
		os.Exit(0)
	}()
	return nil
}

// waitIdleOrTimeout §59.759 刀D1: busy 等待门控（30s 轮询×20 轮=10min 上限）。
//
// 三态：
//   - 空闲 → nil（放行重启）
//   - ctx.Done → ctx.Err（停机中断——原裸 Sleep「busy 等待不理停机」缺陷
//     的根治点；auto 模式依赖此通道响应停机）
//   - 超时耗尽：manual 继续 force〔调用方后续 SIGTERM——现状语义〕nil 返回；
//     auto 返回 ErrOTABusyTimeout〔弃权本轮——H1〕
//
// 测试注入友好：busyChecker/轮次上限可构造（单测用短轮次——真实 20 轮
// 30s 不可测，测试直接驱动本函数的三态语义）。
func (h *SystemHandler) waitIdleOrTimeout(ctx context.Context, mode otaExecMode) error {
	timedOut := true
	for i := 0; i < 20; i++ {
		if h.busyChecker == nil || h.busyChecker() == "" {
			timedOut = false
			break
		}
		h.logger.Info("OTA restart deferred: task active",
			zap.String("task", h.busyChecker()),
			zap.Int("wait_round", i+1))
		timer := time.NewTimer(30 * time.Second)
		select {
		case <-ctx.Done():
			timer.Stop()
			// 停机中断〔二进制已替换——重启后新版本直接跑（E1 边角：
			// 验证由启动链执行——刀D2〕
			return ctx.Err()
		case <-timer.C:
		}
	}
	if timedOut && mode == otaModeAuto {
		// §59.759 H1: auto 弃权——不重启不 SIGTERM，下轮 cron 重试
		return ErrOTABusyTimeout
	}
	return nil
}

// downloadAndReplace §59.358: OTA 单飞互斥——并发竞态修复（99 案：
// 双 goroutine 同写 .pt-forward.new → ETXTBSY+no such file 交错失败）。
// atomic CAS 门防重复触发；临时文件 pid 后缀进程内唯一。
var otaInProgress atomic.Bool

// ErrOTAInProgress §59.759 刀D1: 单飞互斥拒〔手动链日志可读；auto 链
// errors.Is 判定转 nil——已有更新流程在跑=本轮目标已有人做〕。
var ErrOTAInProgress = errors.New("OTA update already in progress")

func (h *SystemHandler) downloadAndReplace(downloadURL, targetVersion string) error {
	// §59.358: 单飞门——已有更新进行中直接拒绝（前端超时重试/双击常态）
	// §59.759 刀D1: 哨兵错误——auto_update handler errors.Is 转「本轮无事」
	// 〔防密集 cron 下任务列表 fail 统计暴涨——S3〕
	if !otaInProgress.CompareAndSwap(false, true) {
		return ErrOTAInProgress
	}
	defer otaInProgress.Store(false)

	// Get current executable path
	exePath, err := os.Executable()
	if err != nil {
		return fmt.Errorf("get exe path: %w", err)
	}
	exePath, _ = filepath.EvalSymlinks(exePath)
	exeDir := filepath.Dir(exePath)

	// §59.358: pid 后缀唯一路径——同进程双 goroutine 不再同写一个
	// 临时文件（text file busy 根因）；完成后 rename 到目标时自动消后缀
	tmpPath := filepath.Join(exeDir, fmt.Sprintf(".pt-forward.new.%d", os.Getpid()))
	h.logger.Info("OTA: downloading", zap.String("url", downloadURL), zap.String("dest", tmpPath))

	// §59.568 刀1: 外部请求类：OTA 下载 5min——大文件下载预算·失败=OTA 中止可重试
	dlCtx, dlCancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer dlCancel()

	req, _ := http.NewRequestWithContext(dlCtx, "GET", downloadURL, nil)
	client := h.newHTTPClientWithProxy(5 * time.Minute)
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("download: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != 200 {
		return fmt.Errorf("download HTTP %d", resp.StatusCode)
	}

	tmpFile, err := os.OpenFile(tmpPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o700) //nolint:gosec // 可执行文件需 owner x 位
	if err != nil {
		return fmt.Errorf("create temp file: %w", err)
	}

	written, err := io.Copy(tmpFile, resp.Body)
	_ = tmpFile.Close()
	if err != nil {
		_ = os.Remove(tmpPath)
		return fmt.Errorf("write temp file: %w", err)
	}

	h.logger.Info("OTA: download complete", zap.Int64("bytes", written))

	// SHA256 校验（强制）
	expectedHash, err := h.downloadSHA256(downloadURL + ".sha256")
	if err != nil {
		_ = os.Remove(tmpPath)
		return fmt.Errorf("download SHA256 checksum: %w", err)
	}
	actualHash, err := computeFileSHA256(tmpPath)
	if err != nil {
		_ = os.Remove(tmpPath)
		return fmt.Errorf("compute SHA256: %w", err)
	}
	if actualHash != expectedHash {
		_ = os.Remove(tmpPath)
		return fmt.Errorf("SHA256 mismatch: expected %s, got %s", expectedHash, actualHash)
	}
	h.logger.Info("OTA: SHA256 verified", zap.String("hash", actualHash[:16]+"..."))

	// Verify the downloaded file is executable
	if err := os.Chmod(tmpPath, 0o700); err != nil { //nolint:gosec // OTA 二进制需 owner 执行位
		return fmt.Errorf("chmod: %w", err)
	}

	// Quick sanity check: run --version
	cmd := exec.CommandContext(context.Background(), tmpPath, "--version") //nolint:gosec // OTA 机制本体：执行的是已校验的下载二进制
	versionOutput, err := cmd.CombinedOutput()
	if err != nil {
		_ = os.Remove(tmpPath)
		return fmt.Errorf("verify binary: %w (output: %s)", err, string(versionOutput))
	}
	h.logger.Info("OTA: binary verified", zap.String("version_output", strings.TrimSpace(string(versionOutput))))

	// §59.759 刀D2: 验证标记写入——**rename 之前**（N1：消除无验证裸奔
	// 窗口；写失败=更新中止安全退出〔磁盘满等——旧版继续跑〕）。
	// 新二进制启动头部消费（StartupGuard 计数/回滚）；rename 前崩的残留
	// 死标记被版本校验失效（target≠旧版运行版本→无操作）。
	if err := ota.WritePending(exeDir, targetVersion); err != nil {
		_ = os.Remove(tmpPath)
		return fmt.Errorf("write ota pending: %w", err)
	}

	// Backup current binary
	backupPath := exePath + ".bak"
	_ = os.Remove(backupPath)
	if err := os.Rename(exePath, backupPath); err != nil {
		_ = os.Remove(tmpPath)
		return fmt.Errorf("backup current binary: %w", err)
	}

	// Atomic replace
	if err := os.Rename(tmpPath, exePath); err != nil {
		// Rollback
		_ = os.Rename(backupPath, exePath) // 回滚失败：备份路径残留，人工介入
		return fmt.Errorf("replace binary: %w", err)
	}

	// §59.281: .bak 保留至下次 OTA（顶部 os.Remove(backupPath) 滚动覆盖）——
	// 新二进制环境性起不来（端口被占等）时人工可回滚
	h.logger.Info("OTA: old binary backed up", zap.String("bak", backupPath))
	return nil
}

func (h *SystemHandler) downloadSHA256(url string) (string, error) {
	// §59.568 刀1: 外部请求类：SHA256 下载 30s——小文件校验预算·失败=校验跳过可重试
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	req, _ := http.NewRequestWithContext(ctx, "GET", url, nil)
	client := h.newHTTPClientWithProxy(30 * time.Second)
	resp, err := client.Do(req)
	if err != nil {
		return "", fmt.Errorf("download checksum: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != 200 {
		return "", fmt.Errorf("checksum download HTTP %d", resp.StatusCode)
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, 1024))
	if err != nil {
		return "", fmt.Errorf("read checksum: %w", err)
	}

	line := strings.TrimSpace(string(body))
	parts := strings.Fields(line)
	if len(parts) == 0 {
		return "", fmt.Errorf("empty checksum file")
	}

	hash := parts[0]
	if len(hash) != 64 {
		return "", fmt.Errorf("invalid SHA256 length: %d", len(hash))
	}
	return hash, nil
}

func computeFileSHA256(path string) (string, error) {
	f, err := os.Open(path) //nolint:gosec // OTA 校验目标路径
	if err != nil {
		return "", err
	}
	defer func() { _ = f.Close() }()

	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
