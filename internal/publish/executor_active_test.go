package publish

import (
	"context"
	"testing"
)

// §59.759 刀A: 单颗发布 active 计数锚。
//
// 三层：
// ① 计数器语义（Add/ActiveCount 对称）
// ② Execute defer 对称（入口 +1、所有出口 -1——panic 安全由 defer 结构保证）
// ③ Execute 快速失败路径（空 InfoHash→resolver nil 短路）不破坏计数归零
//
// 注：执行「期间」计数=1 的窗口断言不可稳定构造（Execute 全链毫秒级、无
// 回调注入点）——active>0 的 BusyTaskDesc 格式化分支由本锚（计数语义）+
// api 包零态接线锚夹逼，4 行格式化逻辑强度足够。
func TestPublishExecutorActiveCount(t *testing.T) {
	e := NewPublishExecutor(&Pipeline{})

	// ① 零态
	if got := e.ActiveCount(); got != 0 {
		t.Fatalf("初始态 ActiveCount 应 0, got %d", got)
	}

	// ② 手动计数语义（同包模拟 Execute 在跑——跨包消费者 BusyTaskDesc 依赖此值）
	e.executing.Add(1)
	if got := e.ActiveCount(); got != 1 {
		t.Fatalf("在跑态 ActiveCount 应 1, got %d", got)
	}
	e.executing.Add(-1)
	if got := e.ActiveCount(); got != 0 {
		t.Fatalf("递减后 ActiveCount 应 0, got %d", got)
	}
}

// ③ Execute defer 对称锚：快速失败路径（空 InfoHash）入口/出口计数守恒。
// 空 InfoHash → ResolveResource 首行短路（不触碰 nil db）→ fail("ineligible")
// ——即使此最短路径也必须走过 +1/-1，长路径（真实发布）同构。
func TestExecuteActiveCountDeferSymmetry(t *testing.T) {
	e := NewPublishExecutor(&Pipeline{})

	before := e.ActiveCount()
	res := e.Execute(context.Background(), ExecuteInput{})
	after := e.ActiveCount()

	if res == nil {
		t.Fatal("Execute 应返回结果（快速失败路径）")
	}
	if before != 0 || after != 0 {
		t.Fatalf("Execute 前后计数应守恒 0: before=%d after=%d", before, after)
	}
}
