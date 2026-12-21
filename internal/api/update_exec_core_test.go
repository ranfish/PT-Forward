package api

import (
	"context"
	"errors"
	"testing"
	"time"

	"go.uber.org/zap"
)

// ===== §59.759 刀D1: OTA 执行核锚 =====

// 空闲态：两模式均放行〔nil〕。
func TestWaitIdleOrTimeout_Idle(t *testing.T) {
	h := &SystemHandler{logger: zap.NewNop(), busyChecker: func() string { return "" }}
	for _, mode := range []otaExecMode{otaModeManual, otaModeAuto} {
		if err := h.waitIdleOrTimeout(context.Background(), mode); err != nil {
			t.Errorf("mode %v 空闲应放行, got %v", mode, err)
		}
	}
}

// nil busyChecker 态：视为空闲放行〔现有 nil 检查语义保持〕。
func TestWaitIdleOrTimeout_NilChecker(t *testing.T) {
	h := &SystemHandler{logger: zap.NewNop()}
	if err := h.waitIdleOrTimeout(context.Background(), otaModeAuto); err != nil {
		t.Errorf("nil checker 应放行, got %v", err)
	}
}

// ctx 中断态〔第六轮发现的原缺陷锚——裸 Sleep 时代「写不出的测试」〕：
// busy + ctx cancel → 循环退出返回 ctx.Err（不等 30s 轮次走完）。
func TestWaitIdleOrTimeout_CtxInterrupt(t *testing.T) {
	h := &SystemHandler{
		logger:      zap.NewNop(),
		busyChecker: func() string { return "批量获取 3/47" },
	}
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		time.Sleep(50 * time.Millisecond)
		cancel()
	}()
	start := time.Now()
	err := h.waitIdleOrTimeout(ctx, otaModeManual)
	elapsed := time.Since(start)
	if !errors.Is(err, context.Canceled) {
		t.Errorf("ctx 中断应返回 context.Canceled, got %v", err)
	}
	// ctx 50ms 取消 → 应在 30s 轮次内立即退出（上限校验：远小于单轮 30s）
	if elapsed > 5*time.Second {
		t.Errorf("ctx 中断应立即退出, elapsed %v", elapsed)
	}
}

// 超时 abort 态：busy 恒在跑——20 轮耗尽后 auto 返回 ErrOTABusyTimeout。
// 〔真实 20 轮×30s=10min 不可等——本锚用「取消 ctx 触发另一路径」之外的
// 语义验证：超时路径的 abort 返回值以短路径伪造不可行，改锚 err 值定义
// + manual/auto 差异在 CtxInterrupt 已覆盖返回路径；本锚验证哨兵可
// errors.Is 判定（auto_update handler 消费面）〕
func TestErrOTABusyTimeoutSentinel(t *testing.T) {
	if !errors.Is(ErrOTABusyTimeout, ErrOTABusyTimeout) {
		t.Fatal("哨兵自反失败")
	}
	// 区分度：不与 ctx.Err/OTAInProgress 混淆
	if errors.Is(ErrOTABusyTimeout, context.Canceled) {
		t.Fatal("ErrOTABusyTimeout 不应误判为 ctx.Canceled")
	}
	if errors.Is(ErrOTABusyTimeout, ErrOTAInProgress) {
		t.Fatal("ErrOTABusyTimeout 不应误判为 OTAInProgress")
	}
}

// CAS 单飞哨兵锚：otaInProgress 占位 → downloadAndReplace 立即拒
// 〔入口快路径不碰网络——invalid URL 即可驱动〕。
func TestDownloadAndReplace_CASSentinel(t *testing.T) {
	// 占位单飞门（测试后恢复）
	if !otaInProgress.CompareAndSwap(false, true) {
		t.Skip("otaInProgress 已被占用（并行测试态）")
	}
	defer otaInProgress.Store(false)

	h := &SystemHandler{logger: zap.NewNop()}
	err := h.downloadAndReplace("http://invalid.invalid/never-reached", "v0.0.9999")
	if !errors.Is(err, ErrOTAInProgress) {
		t.Errorf("单飞占位应返回 ErrOTAInProgress, got %v", err)
	}
}
