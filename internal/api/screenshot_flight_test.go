package api

import "testing"

// §59.858 B: 截图链在途登记/尝试计数语义——在途去重（复查轮重 spawn 拦截）·
// cap=3 封顶·全可信归零·force 新预算·nil 安全。
func TestScreenshotFlightLifecycle(t *testing.T) {
	r := newScreenshotFlight()
	const hash = "aflight00000000000000000000000000000"

	// ① 首次启动放行
	if !r.begin(hash, false) {
		t.Fatal("首次 begin 应放行")
	}
	// ② 在途去重（复查轮 30s 重 spawn 拦截——双职责之二）
	if r.begin(hash, false) {
		t.Fatal("在途二次 begin 应拒绝（重触发去重）")
	}
	// ③ 链退出·产物非全可信 → attempts=1·在途清
	r.end(hash, false)
	if inflight, attempts := r.snapshot(hash); inflight || attempts != 1 {
		t.Fatalf("期望 (false,1)，实际 (%v,%d)", inflight, attempts)
	}
	// ③b 全可信退出归零（成功链/缓存命中——防爬升误放）
	if !r.begin(hash, false) {
		t.Fatal("第 2 次尝试应放行")
	}
	r.end(hash, true)
	if _, attempts := r.snapshot(hash); attempts != 0 {
		t.Fatalf("全可信应归零，实际 %d", attempts)
	}
	// ④ 三连失败到 cap
	for i := 0; i < screenshotMaxAttempts; i++ {
		if !r.begin(hash, false) {
			t.Fatalf("第 %d 次 begin 应放行", i+1)
		}
		r.end(hash, false)
	}
	if _, attempts := r.snapshot(hash); attempts != screenshotMaxAttempts {
		t.Fatalf("期望 attempts=%d（cap），实际 %d", screenshotMaxAttempts, attempts)
	}
	// ⑤ cap 后不再 spawn
	if r.begin(hash, false) {
		t.Fatal("attempts≥cap 后 begin 应拒绝（不再重试）")
	}
}

func TestScreenshotFlightForceResets(t *testing.T) {
	r := newScreenshotFlight()
	const hash = "bflight00000000000000000000000000000"
	for i := 0; i < screenshotMaxAttempts; i++ {
		if !r.begin(hash, false) {
			t.Fatalf("第 %d 次 begin 应放行", i+1)
		}
		r.end(hash, false)
	}
	if r.begin(hash, false) {
		t.Fatal("cap 耗尽后应拒绝")
	}
	// force=单种重获（§59.63 force 语义）：新预算无条件启动
	if !r.begin(hash, true) {
		t.Fatal("force 应重置预算并放行")
	}
	if _, attempts := r.snapshot(hash); attempts != 0 {
		t.Fatalf("force 重置后 attempts 应 0，实际 %d", attempts)
	}
	r.end(hash, true)
}

func TestScreenshotFlightNilSafe(t *testing.T) {
	// 空态三问：nil registry（零值 handler/测试构造）——保持现状行为
	var r *screenshotFlight
	if !r.begin("x", false) {
		t.Error("nil registry begin 应放行（现状直 spawn 行为）")
	}
	r.end("x", false) // 不得 panic
	if inflight, attempts := r.snapshot("x"); inflight || attempts != 0 {
		t.Error("nil snapshot 应 (false,0)——守门直落放行分支")
	}
}
