package api

import (
	"context"
	"errors"
	"fmt"
	"github.com/ranfish/pt-forward/internal/model"
	"github.com/ranfish/pt-forward/internal/notification"
	"github.com/ranfish/pt-forward/internal/ota"
	"github.com/ranfish/pt-forward/internal/setting"
	"os"
	"path/filepath"
	"sync"

	"go.uber.org/zap"
)

// ===== §59.759 刀E: auto_update 定时任务 handler =====
//
// 接入 scheduler 框架（register("auto_update", "update", "0 */6 * * *", …)）
// ——调度/热重载/Trigger/任务列表 UI/停机链全套复用。
//
// 流程（§59.759 决策层）：
//   enabled 门〔默认 false——S4 Trigger 同尊重：未启用时空转〕
//   → 黑名单补通知〔D2：黑名单文件=待补通知源，首轮发+节流〕
//   → checkUpdateCore〔fresh=1——决策输入不能吃缓存 §59.386〕
//   → isNewer?〔防降级〕
//   → latest ∈ 黑名单? → 跳过+节流通知「等待修复版」
//   → tools_ok?〔stale→暂缓+节流通知「重拉镜像」〕
//   → performOTAUpdate(auto)〔同步——runTask 完整记录〕
//     ErrOTAInProgress → nil〔S3：已有流程在跑=本轮无事〕
//     ErrOTABusyTimeout → nil〔H1 弃权：Info 日志，下轮 cron 重试〕

// autoUpdateNotifyState §59.759 刀E+§59.764〔V-1986-01 整改〕: 通知节流——
// 状态变化才发（内存态；重启重发一次=「重启后提醒仍有效」——D3）。
// 原单一 lastState 承载 rolledback/blacklist/stale 三态相互覆盖——黑名单
// 场景每轮与回滚通知交替重复投递（审计 1986 探针实证）。拆维度：
// rolledback 补通知独立 bool〔进程周期一次〕+ stale/blacklist 各自独立节流。
type autoUpdateNotifyState struct {
	mu             sync.Mutex      // Trigger 与 cron 并发触发 AutoUpdateTask 时竞争防护
	rolledbackSent bool            // 回滚补通知已发（进程周期一次）
	stateSent      map[string]bool // stale/blacklist 各自独立节流
}

const (
	autoNotifyStale = "stale"
	autoNotifyBlack = "blacklist"
)

// AutoUpdateTask §59.759 刀E: scheduler TaskFunc 形态的自动更新 handler。
// 返回 error 进 runTask 的 last_error/统计（下载失败等真实失败）；
// 弃权/未启用/单飞拒返回 nil（不是失败）。
func (h *SystemHandler) AutoUpdateTask(ctx context.Context) error {
	// enabled 门——settings 软模式（缺省 false=默认关）
	repo := setting.NewRepository(h.db)
	val, err := repo.Get(ctx, setting.KeyAutoUpdateEnabled)
	if err != nil || val != "true" {
		if err != nil {
			h.logger.Warn("auto_update: read enabled key failed, treat as disabled",
				zap.Error(err)) // fail-open 读取失败视为关（保守——不更新）
		}
		return nil
	}

	// 黑名单补通知（D2 回滚后旧版运行——首个 tick 发一次，节流防每轮轰炸）
	h.notifyRolledBackOnce(ctx)

	// 检查（fresh=1——auto 的 check 是决策输入，不能吃 10min 缓存 §59.386）
	result := h.checkUpdateCore(ctx, true)
	if result.Err != nil {
		// 网络抖动非失败——Info 下轮重试（runTask 记 nil 防统计噪声）
		h.logger.Info("auto_update: check skipped", zap.Error(result.Err))
		return nil
	}
	if !result.HasUpdate {
		return nil
	}

	// 黑名单跳过〔删 tag 停更+等修复版〕
	if bl := loadOTABlacklist(); containsVersion(bl, result.LatestVersion) {
		h.notifyStateThrottled(ctx, autoNotifyBlack, "自动更新等待修复版",
			fmt.Sprintf("新版本 %s 曾在本环境启动失败已自动回滚，跳过更新等待修复版（当前 %s）",
				result.LatestVersion, result.CurrentVersion), "warn")
		h.logger.Info("auto_update: latest in rollback blacklist, skip",
			zap.String("latest", result.LatestVersion))
		return nil
	}

	// stale 暂缓〔工具层落后——通知重拉镜像；不更新（§59.756 组合不兼容）〕
	if !result.ToolsOK {
		detail := "本版本包含工具层升级，重拉镜像以获取新功能（docker compose pull && docker compose up -d）；仅 OTA 会导致相关功能异常，已暂停自动更新"
		if len(result.ImageLayerStale) > 0 {
			detail += "：" + joinStale(result.ImageLayerStale)
		}
		h.notifyStateThrottled(ctx, autoNotifyStale, "自动更新暂缓：需重拉镜像", detail, "warn")
		h.logger.Info("auto_update: tools stale, deferred",
			zap.Strings("stale", result.ImageLayerStale))
		return nil
	}

	// 执行（auto：abort-on-timeout 同步——runTask 完整记录结果）
	err = h.performOTAUpdate(ctx, otaModeAuto, result.DownloadURL, result.LatestVersion, "scheduler:auto_update")
	switch {
	case err == nil:
		// 更新完成（SIGTERM 已发——进程即将重启）
		return nil
	case errors.Is(err, ErrOTAInProgress):
		// S3：已有更新流程在跑=本轮目标已有人做
		h.logger.Info("auto_update: OTA already in progress, skip")
		return nil
	case errors.Is(err, ErrOTABusyTimeout):
		// H1 弃权：busy 撞上——下轮 cron 重试（无限轮，终态必然等到空闲）
		h.logger.Info("auto_update: busy, deferred to next cycle")
		return nil
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		// §59.759 联合回归 J3: 停机中断非失败态（waitIdleOrTimeout ctx.Done
		// 返回——与 S3/H1 nil 语义一致；防 runTask last_error 记
		// 「context canceled」统计噪声）
		h.logger.Info("auto_update: interrupted by shutdown")
		return nil
	default:
		// 真实失败（下载/校验/替换）——runTask last_error 可见
		return fmt.Errorf("auto OTA %s 失败: %w", result.LatestVersion, err)
	}
}

// notifyRolledBackOnce 黑名单存在时的补通知（D2：黑名单=待补通知源）。
// 节流：进程生命周期内一次。
func (h *SystemHandler) notifyRolledBackOnce(ctx context.Context) {
	bl := loadOTABlacklist()
	if len(bl) == 0 {
		return
	}
	if h.autoNotify == nil || h.notifyService == nil {
		return
	}
	// §59.766〔1999 观察项·幂等直接锚的抽出〕: 判定门独立函数——
	// 「仅派发一次」的可测单元（notifyService 具体类型不可 mock——
	// 幂等语义锚定在判定门两调第二次 false）。
	if !h.shouldNotifyRolledback() {
		return
	}
	_ = h.notifyService.Dispatch(ctx, "system.ota_rollback",
		model.FormattedMessage{
			Title:   "OTA 已自动回滚",
			Message: fmt.Sprintf("此前版本在本环境启动失败已自动回滚（%v），系统运行旧版本中，将自动跳过该版本等待修复版", bl),
			Level:   "warn",
		})
	h.autoNotify.mu.Lock()
	h.autoNotify.rolledbackSent = true
	h.autoNotify.mu.Unlock()
}

// shouldNotifyRolledback §59.766: 回滚补通知幂等门——首次调用 true 并
// 置位，后续恒 false（仅派发一次语义的直接锚单元）。
func (h *SystemHandler) shouldNotifyRolledback() bool {
	h.autoNotify.mu.Lock()
	defer h.autoNotify.mu.Unlock()
	if h.autoNotify.rolledbackSent {
		return false
	}
	h.autoNotify.rolledbackSent = true
	return true
}

// notifyStateThrottled 状态变化才发（节流核心——同一状态不重复轰炸）。
func (h *SystemHandler) notifyStateThrottled(ctx context.Context, state, title, message, level string) {
	if h.autoNotify == nil {
		return
	}
	h.autoNotify.mu.Lock()
	defer h.autoNotify.mu.Unlock()
	// §59.764〔V-1986-01 整改〕: stale/blacklist 独立节流（原单 lastState
	// 相互覆盖→交替重发）
	if h.autoNotify.stateSent == nil {
		h.autoNotify.stateSent = map[string]bool{}
	}
	if h.autoNotify.stateSent[state] {
		return
	}
	if h.notifyService != nil {
		_ = h.notifyService.Dispatch(ctx, "system.auto_update",
			model.FormattedMessage{Title: title, Message: message, Level: level})
	}
	h.autoNotify.stateSent[state] = true
}

// loadOTABlacklist 黑名单读取（exeDir 定位+fail-open）。
// §59.759 刀E 测试注入点：包级函数变量——单测替换（真 exeDir 写黑名单
// 有测试进程环境污染风险）。
var loadOTABlacklist = loadOTABlacklistExec

func loadOTABlacklistExec() []string {
	exePath, err := os.Executable()
	if err != nil {
		return nil
	}
	exePath, _ = filepath.EvalSymlinks(exePath)
	return ota.LoadBlacklist(filepath.Dir(exePath))
}

func containsVersion(list []string, v string) bool {
	for _, s := range list {
		if s == v {
			return true
		}
	}
	return false
}

func joinStale(items []string) string {
	out := ""
	for i, s := range items {
		if i > 0 {
			out += "；"
		}
		out += s
	}
	return out
}

// SetNotifyService §59.759 刀E: 通知服务注入（Router 构造接线——
// SetBusyChecker §59.281 同模式）。
func (h *SystemHandler) SetNotifyService(svc *notification.Service) {
	h.notifyService = svc
	h.autoNotify = &autoUpdateNotifyState{}
}
