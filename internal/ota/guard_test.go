package ota

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// fixture 构造测试目录：假二进制+bbak。
func fixture(t *testing.T) (dir, exePath, bakPath string) {
	t.Helper()
	dir = t.TempDir()
	exePath = filepath.Join(dir, "pt-forward")
	bakPath = exePath + ".bak"
	if err := os.WriteFile(exePath, []byte("NEW-BROKEN"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(bakPath, []byte("OLD-GOOD"), 0o700); err != nil {
		t.Fatal(err)
	}
	return dir, exePath, bakPath
}

// 完整状态机锚：写标记→3 次崩〔计数累积〕→第 4 次启动回滚。
func TestStartupGuard_RollbackAfterThreeFailures(t *testing.T) {
	dir, exePath, _ := fixture(t)
	const target = "v0.0.9999"

	if err := WritePending(dir, target); err != nil {
		t.Fatal(err)
	}

	// 3 次启动〔每次崩在健康点前=计数+1 放行〕
	for i := 1; i <= 3; i++ {
		g := StartupGuard(exePath, target)
		if g.RolledBack {
			t.Fatalf("第 %d 次（attempts=%d）不应回滚", i, i)
		}
	}

	// 第 4 次启动：attempts 已=3 → 回滚
	g := StartupGuard(exePath, target)
	if !g.RolledBack {
		t.Fatal("attempts=3 第 4 次启动应回滚")
	}

	// 回滚断言：二进制恢复 bbak 内容 / pending 删 / 黑名单含 target
	got, _ := os.ReadFile(exePath)
	if string(got) != "OLD-GOOD" {
		t.Errorf("回滚后二进制应=bbak, got %q", got)
	}
	if _, err := os.Stat(filepath.Join(dir, PendingFile)); !os.IsNotExist(err) {
		t.Error("回滚后 pending 应删除")
	}
	bl := LoadBlacklist(dir)
	if len(bl) != 1 || bl[0] != target {
		t.Errorf("黑名单应含 %s, got %v", target, bl)
	}
}

// 死标记锚：target≠当前版本（rename 前崩残留/compose 重建后旧标记）→无操作。
func TestStartupGuard_StaleMarkerNoOp(t *testing.T) {
	dir, exePath, _ := fixture(t)
	if err := WritePending(dir, "v0.0.9999"); err != nil {
		t.Fatal(err)
	}
	// 当前版本不同 → 无操作（不计数不回滚）
	g := StartupGuard(exePath, "v0.0.1984")
	if g.RolledBack {
		t.Fatal("死标记不应回滚")
	}
	if _, err := os.Stat(filepath.Join(dir, PendingFile)); err != nil {
		t.Error("死标记场景 pending 不应被动")
	}
}

// 无 pending 态：正常启动零动作。
func TestStartupGuard_NoPending(t *testing.T) {
	_, exePath, _ := fixture(t)
	g := StartupGuard(exePath, "v0.0.1984")
	if g.RolledBack || g.Message != "" {
		t.Fatalf("无 pending 应零动作, got %+v", g)
	}
}

// 损坏 pending：fail-open 放行（未知≠失败——全案哲学一致）。
func TestStartupGuard_CorruptPendingFailOpen(t *testing.T) {
	dir, exePath, _ := fixture(t)
	if err := os.WriteFile(filepath.Join(dir, PendingFile), []byte("not-json"), 0o600); err != nil {
		t.Fatal(err)
	}
	g := StartupGuard(exePath, "v0.0.1984")
	if g.RolledBack {
		t.Fatal("损坏 pending 应 fail-open 放行")
	}
}

// bbak 缺失态【§59.764/V-1985-01 翻转】: 回滚失败→放行（原 RolledBack=true
// →main exit →Restart=always 无限 crash loop——审计 1985 探针实证）+Failed
// 终态+连续启动不再触发回滚（crash loop 终结锚）。
func TestStartupGuard_RollbackFailureMissingBak(t *testing.T) {
	dir, exePath, _ := fixture(t)
	_ = os.Remove(exePath + ".bak")

	// 直造 attempts=3 的 pending
	if err := writePendingState(dir, pendingState{Target: "v0.0.9999", Attempts: 3}); err != nil {
		t.Fatal(err)
	}
	g := StartupGuard(exePath, "v0.0.9999")
	if g.RolledBack {
		t.Fatal("【V-1985-01 整改翻转】bbak 缺失应放行（RolledBack=false——原 true 致 crash loop）")
	}
	if g.Message == "" {
		t.Error("回滚失败应有详情信息")
	}

	// Failed 终态已写盘
	var p2 pendingState
	raw, _ := os.ReadFile(filepath.Join(dir, PendingFile))
	_ = json.Unmarshal(raw, &p2)
	if !p2.Failed || p2.FailReason == "" {
		t.Errorf("Failed 终态应落盘, got %+v", p2)
	}
	// 黑名单已写（V-1985-01 整改：黑名单提前——原在 ReadFile bak 后 miss）
	if bl := LoadBlacklist(dir); len(bl) != 1 || bl[0] != "v0.0.9999" {
		t.Errorf("回滚失败也应写黑名单, got %v", bl)
	}

	// §59.764 crash loop 终结锚：连续启动〔第 2/3 次〕均放行（审计 1985
	// 探针「连续 3 次同一失败」的反向断言）
	for i := 2; i <= 3; i++ {
		g2 := StartupGuard(exePath, "v0.0.9999")
		if g2.RolledBack {
			t.Fatalf("第 %d 次启动仍触发回滚退出（crash loop 未终结）", i)
		}
	}
}

// O1 序锚：回滚中途态重放幂等——黑名单已写但 pending 未删（模拟崩在两步
// 之间）→ 重放回滚不产生重复黑名单条目。
func TestRollbackIdempotent_BlacklistDedup(t *testing.T) {
	dir, exePath, _ := fixture(t)
	const target = "v0.0.9999"
	// 预置：黑名单已含 target（上一轮回滚中途崩的残留）
	if err := appendBlacklist(dir, target); err != nil {
		t.Fatal(err)
	}
	// pending attempts=3 仍在（未删——O1 崩窗态）
	if err := writePendingState(dir, pendingState{Target: target, Attempts: 3}); err != nil {
		t.Fatal(err)
	}
	// 重放回滚
	g := StartupGuard(exePath, target)
	if !g.RolledBack {
		t.Fatal("重放应完成回滚")
	}
	bl := LoadBlacklist(dir)
	if len(bl) != 1 {
		t.Errorf("黑名单应去重（1 条）, got %v", bl)
	}
}

// WritePending 写失败=调用方中止语义锚〔N1 红利：磁盘满等场景〕。
func TestWritePending_Error(t *testing.T) {
	// 不存在的目录 → 写失败
	if err := WritePending(filepath.Join(t.TempDir(), "no-such-dir"), "v0.0.1"); err == nil {
		t.Fatal("写失败应返回错误（调用方中止 OTA）")
	}
}

// 黑名单 ClearEntry 锚：清目标条目/无条目幂等/清空删文件。
func TestBlacklistClearEntry(t *testing.T) {
	dir := t.TempDir()
	if err := appendBlacklist(dir, "v0.0.1"); err != nil {
		t.Fatal(err)
	}
	if err := appendBlacklist(dir, "v0.0.2"); err != nil {
		t.Fatal(err)
	}

	ClearBlacklistEntry(dir, "v0.0.1")
	bl := LoadBlacklist(dir)
	if len(bl) != 1 || bl[0] != "v0.0.2" {
		t.Errorf("清 v0.0.1 后应剩 v0.0.2, got %v", bl)
	}

	// 无条目幂等
	ClearBlacklistEntry(dir, "v0.0.999")
	if bl = LoadBlacklist(dir); len(bl) != 1 {
		t.Errorf("无条目应幂等, got %v", bl)
	}

	// 清空 → 文件删除
	ClearBlacklistEntry(dir, "v0.0.2")
	if bl = LoadBlacklist(dir); len(bl) != 0 {
		t.Errorf("清空后应空, got %v", bl)
	}
	if _, err := os.Stat(filepath.Join(dir, BlacklistFile)); !os.IsNotExist(err) {
		t.Error("清空后黑名单文件应删除")
	}
}

// RemovePending 幂等锚：不存在场景零动作。
func TestRemovePendingIdempotent(t *testing.T) {
	dir := t.TempDir()
	RemovePending(dir) // 不存在——不应 panic
	if err := WritePending(dir, "v0.0.1"); err != nil {
		t.Fatal(err)
	}
	RemovePending(dir)
	if _, err := os.Stat(filepath.Join(dir, PendingFile)); !os.IsNotExist(err) {
		t.Error("删除后应不存在")
	}
	RemovePending(dir) // 再删幂等
}
