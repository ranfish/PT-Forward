// Package ota §59.759 刀D2: OTA 启动验证守卫〔两阶段提交+计数回滚〕。
//
// 机制（§59.759 保障层——§59.167 v0.0.844 无限重启案的运行时兜底）：
//
//	OTA 替换二进制时（rename 前——N1 消除无验证裸奔窗口）写 ota-pending.json
//	→ 新二进制启动头部读 pending：target==当前版本 → attempts+1 写回
//	→ 崩在健康点之前（§59.167 崩在 migration——到不了确认）→ 计数留存
//	→ 第 4 次启动读到 attempts≥3 → 回滚 bbak + 写黑名单 + 退出
//	→ 拉起旧版本正常服务 + auto_update handler 首轮读黑名单发补通知
//	→ 验证成功（健康点）删 pending + 清黑名单 target 条目
//
// 文件位置：二进制同目录（容器可写层——容器 restart 保留/compose 重建
// 随可写层清零〔重建=新二进制新工具，无需守卫〕）。
package ota

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// PendingFile/BlacklistFile §59.759 刀D2: 状态文件名（二进制同目录）。
const (
	PendingFile   = "ota-pending.json"
	BlacklistFile = "ota-rollback.json"
)

// maxAttempts §59.759: 连续启动失败阈值——读到 attempts≥maxAttempts 即回滚
// 〔3 次完整尝试后第 4 次启动执行回滚——防偶发失败〔端口瞬时占用等〕误回滚〕。
const maxAttempts = 3

// pendingState ota-pending.json schema。
type pendingState struct {
	Target   string `json:"target"`
	Attempts int    `json:"attempts"`
	TS       string `json:"ts"`
}

// blacklistState ota-rollback.json schema〔回滚过的版本——auto_update
// handler 消费：latest ∈ 黑名单 → 跳过更新+通知「等待修复版」〕。
type blacklistState struct {
	RolledBack []string `json:"rolled_back"`
}

// WritePending §59.759 刀D2: OTA 替换前写验证标记〔调用方=downloadAndReplace
// ——**rename 之前**：写失败=更新中止（安全退出——磁盘满等场景旧版继续跑〕。
// target=目标版本号；attempts 归零（新验证周期）。
func WritePending(exeDir, target string) error {
	p := pendingState{Target: target, Attempts: 0, TS: time.Now().Format(time.RFC3339)}
	b, err := json.MarshalIndent(p, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(exeDir, PendingFile), b, 0o600)
}

// RemovePending §59.759 刀D2: 健康点确认时删除验证标记〔调用方=main 启动链
// 末端——migration+全部组件 Start+server 即将监听〕。不存在=幂等无操作。
func RemovePending(exeDir string) {
	_ = os.Remove(filepath.Join(exeDir, PendingFile))
}

// StartupGuardResult §59.759 刀D2: 自检结果。
type StartupGuardResult struct {
	// RolledBack: 本次启动执行了自动回滚（调用方应退出进程——拉起后跑
	// 旧版本）。含回滚失败（bbak 缺失等）——同样退出（守卫已尽力，人工介入）。
	RolledBack bool
	// RolledBackTo: 回滚动作详情（日志/通知用）。
	Message string
}

// StartupGuard §59.759 刀D2: 启动链头部自检〔**必须在 migration 之前**——
// §59.167 崩点在 AutoMigrate，自检晚于它则计数永远走不到〕。
//
// 三态：
//   - 无 pending / target≠当前版本（死标记）→ 无操作（残留死标记无害——
//     下次 OTA 覆盖；版本校验天然防误判）
//   - target==当前 && attempts<max → attempts+1 写回，放行本次启动
//   - target==当前 && attempts≥max → 回滚：bbak 复制回二进制位
//     〔序：**先写黑名单→再删 pending**——O1 崩窗幂等：中途崩最多重复
//     回滚，不丢黑名单〕→ RolledBack=true
func StartupGuard(exePath, currentVersion string) StartupGuardResult {
	exeDir := filepath.Dir(exePath)

	// 回滚路径提前解析（bbak 与 pending 同生——downloadAndReplace 原子序）
	backupPath := exePath + ".bak"

	raw, err := os.ReadFile(filepath.Join(exeDir, PendingFile)) // #nosec G304 -- 路径=常量文件名拼 exeDir（本包状态文件，非用户输入）
	if err != nil {
		return StartupGuardResult{} // 无 pending=正常启动（含文件不存在）
	}
	var p pendingState
	if err := json.Unmarshal(raw, &p); err != nil {
		// 损坏 pending：无法判定验证态——保守放行（fail-open 与全案哲学
		// 一致：未知≠失败；死标记下次 OTA 覆盖）
		return StartupGuardResult{}
	}
	// 版本校验：target≠当前版本=残留死标记（rename 前崩的残留/compose
	// 重建后旧标记）——无操作
	if p.Target == "" || p.Target != currentVersion {
		return StartupGuardResult{}
	}

	// 计数累积（attempts≥max 意味着此前 max 次启动都崩在健康点前）
	if p.Attempts < maxAttempts {
		p.Attempts++
		if err := writePendingState(exeDir, p); err != nil {
			// 计数写失败：放行本次启动（下次重数）——计不上的最坏后果
			// =回滚延迟，无安全风险
			return StartupGuardResult{}
		}
		return StartupGuardResult{}
	}

	// 回滚执行（O1 序：先黑名单→后删 pending）
	if err := rollbackBinary(exeDir, exePath, backupPath, p.Target); err != nil {
		return StartupGuardResult{
			RolledBack: true,
			Message:    fmt.Sprintf("回滚失败（%v）——bbak 人工介入", err),
		}
	}
	return StartupGuardResult{
		RolledBack: true,
		Message:    fmt.Sprintf("已自动回滚至 bbak（%s 连续 %d 次启动失败）", p.Target, p.Attempts),
	}
}

// rollbackBinary 回滚动作（幂等：bbak copy 回原位——中途崩重放安全）。
func rollbackBinary(exeDir, exePath, backupPath, target string) error {
	bak, err := os.ReadFile(backupPath) // #nosec G304 -- bbak 路径=exePath 常量后缀（OTA 机制本体，非用户输入）
	if err != nil {
		return fmt.Errorf("读 bbak: %w", err)
	}
	// 先写黑名单（O1：丢黑名单=下轮自动再撞坏版本乒乓）
	if err := appendBlacklist(exeDir, target); err != nil {
		return fmt.Errorf("写黑名单: %w", err)
	}
	// 拷回原位（写临时→rename 原子性——避免半写二进制）
	tmp := backupPath + ".restore"
	// #nosec G306 -- 恢复的二进制需 owner 执行位（下载链同口径 0o700）
	werr := os.WriteFile(tmp, bak, 0o700)
	if werr != nil {
		return fmt.Errorf("写恢复临时文件: %w", err)
	}
	if err := os.Rename(tmp, exePath); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("恢复二进制: %w", err)
	}
	// 后删 pending（O1 序终点——删失败重放=再回滚一遍幂等无害）
	_ = os.Remove(filepath.Join(exeDir, PendingFile))
	return nil
}

// appendBlacklist 黑名单追加（去重）。
func appendBlacklist(exeDir, version string) error {
	bl := LoadBlacklist(exeDir)
	for _, v := range bl {
		if v == version {
			return nil
		}
	}
	bl = append(bl, version)
	b, err := json.MarshalIndent(blacklistState{RolledBack: bl}, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(exeDir, BlacklistFile), b, 0o600)
}

// LoadBlacklist §59.759 刀D2/E: 黑名单读取（fail-open：损坏/不存在→空）。
func LoadBlacklist(exeDir string) []string {
	raw, err := os.ReadFile(filepath.Join(exeDir, BlacklistFile)) // #nosec G304 -- 路径=常量文件名拼 exeDir（本包状态文件，非用户输入）
	if err != nil {
		return nil
	}
	var bl blacklistState
	if err := json.Unmarshal(raw, &bl); err != nil {
		return nil
	}
	return bl.RolledBack
}

// ClearBlacklistEntry §59.759 刀D2: 验证成功时清 target 条目〔O2——手动
// 重试成功后不留死条目〕。条目不存在=幂等无操作。
func ClearBlacklistEntry(exeDir, version string) {
	bl := LoadBlacklist(exeDir)
	out := make([]string, 0, len(bl))
	for _, v := range bl {
		if v != version {
			out = append(out, v)
		}
	}
	if len(out) == len(bl) {
		return // 无该条目
	}
	if len(out) == 0 {
		_ = os.Remove(filepath.Join(exeDir, BlacklistFile))
		return
	}
	b, err := json.MarshalIndent(blacklistState{RolledBack: out}, "", "  ")
	if err != nil {
		return
	}
	_ = os.WriteFile(filepath.Join(exeDir, BlacklistFile), b, 0o600)
}

func writePendingState(exeDir string, p pendingState) error {
	b, err := json.MarshalIndent(p, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(exeDir, PendingFile), b, 0o600)
}
