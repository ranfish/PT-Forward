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
	// Failed §59.764〔V-1985-01 整改〕: 回滚失败终态——true 时后续启动
	// 放行（不再回滚退出），保留 pending 供诊断（下轮 OTA 覆盖）。
	Failed     bool   `json:"failed,omitempty"`
	FailReason string `json:"fail_reason,omitempty"`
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
	// RolledBack: 本次启动执行了自动回滚成功（调用方应退出进程——拉起后
	// 跑旧版本）。§59.764〔V-1985-01 整改〕: 回滚**失败**时 RolledBack=false
	// 放行启动（pending 已改写 Failed 终态+黑名单已写——原「同样退出」
	// 在 Restart=always 下是无限 crash loop）。
	RolledBack bool
	// RolledBackTo: 回滚动作详情（日志/通知用）。
	Message string
}

// StartupGuard §59.759 刀D2: 启动链头部自检〔**必须在 migration 之前**——
// §59.167 崩点在 AutoMigrate，自检晚于它则计数永远走不到〕。
//
// 四态〔§59.764 V-1985-01 后〕：
//   - 无 pending / target≠当前版本（死标记）→ 无操作（残留死标记无害——
//     下次 OTA 覆盖；版本校验天然防误判）
//   - Failed 终态〔回滚已失败放弃〕→ 放行启动（crash loop 终结点）
//   - target==当前 && attempts<max → attempts+1 写回，放行本次启动
//   - target==当前 && attempts≥max → 回滚：黑名单最先〔§59.764 前置〕
//     +bbak 复制回二进制位〔**先写黑名单→再删 pending**——O1 崩窗幂等〕
//     → RolledBack=true；回滚失败→Failed 终态+放行〔不再退出〕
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

	// §59.764〔V-1985-01 整改〕: Failed 终态——回滚已失败且放弃，放行启动
	// （原 attempts=3 恒触发回滚+exit 的 crash loop 终结点）。
	if p.Failed {
		return StartupGuardResult{Message: fmt.Sprintf("此前回滚失败已放弃（%s）——放行启动", p.FailReason)}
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

	// §59.764〔V-1985-01 整改〕: 回滚失败终态化——原样返回 RolledBack=true
	// + pending 保留 attempts=3 → main 每次启动 os.Exit(1) → Restart=always
	// 无限 crash loop（正是 §59.167 类故障）。改为：pending 改写 Failed 终态
	// +放行启动（跑当前二进制——migration 崩=不比现状差；能跑=降级服务）
	// +黑名单已写（rollbackBinary 首行）防再 OTA 坏版。
	if err := rollbackBinary(exeDir, exePath, backupPath, p.Target); err != nil {
		p2 := p
		p2.Failed, p2.FailReason = true, err.Error()
		if werr := writePendingState(exeDir, p2); werr != nil {
			// 终态写失败（磁盘异常）：删 pending 兜底（下轮全新计数——
			// 比恒 exit 循环轻）
			_ = os.Remove(filepath.Join(exeDir, PendingFile))
		}
		return StartupGuardResult{
			Message: fmt.Sprintf("OTA 回滚失败已放弃（%v）——人工介入恢复 bbak；黑名单已写防再 OTA", err),
		}
	}
	return StartupGuardResult{
		RolledBack: true,
		Message:    fmt.Sprintf("已自动回滚至 bbak（%s 连续 %d 次启动失败）", p.Target, p.Attempts),
	}
}

// rollbackBinary 回滚动作（幂等：bbak copy 回原位——中途崩重放安全）。
func rollbackBinary(exeDir, exePath, backupPath, target string) error {
	// §59.764〔V-1985-01 整改〕: 黑名单最先〔原在 ReadFile bak 后——bak
	// 缺失时黑名单未写，下轮 auto_update 再 OTA 坏版〕。写失败不阻断回滚
	// （回滚本身优先——黑名单 miss 仅影响下轮再撞一次）。
	if err := appendBlacklist(exeDir, target); err != nil {
		_ = err // 尽力写——失败不阻断（回滚优先）
	}
	bak, err := os.ReadFile(backupPath) // #nosec G304 -- bbak 路径=exePath 常量后缀（OTA 机制本体，非用户输入）
	if err != nil {
		return fmt.Errorf("读 bbak: %w", err)
	}
	// 拷回原位（写临时→rename 原子性——避免半写二进制）
	tmp := backupPath + ".restore"
	// #nosec G306 -- 恢复的二进制需 owner 执行位（下载链同口径 0o700）
	werr := os.WriteFile(tmp, bak, 0o700)
	if werr != nil {
		// §59.764〔V-1985-02 整改〕: 原误用外层 err（nil）——%w 产
		// %!w(<nil>)（审计探针实证）。
		return fmt.Errorf("写恢复临时文件: %w", werr)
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
