package api

// §59.858 接线锚：发布守门+在途登记+ctx 命名常量+入口过滤+main 接线——
// 源码字符串锚（TestOxipngWired 先例同型）。行为锚由
// TestScreenshotFlightLifecycle/ForceResets/NilSafe + publish 侧
// TestFilterTemplateScreenshots/TestAllScreenshotsTrusted 覆盖。
import (
	"os"
	"strings"
	"testing"
)

func TestShotGateWired(t *testing.T) {
	// ① 守门挂载（publishCluster 入口·local_upload 门控·三查语义）
	wb, err := os.ReadFile("auto_publish_worker.go")
	if err != nil {
		t.Fatalf("read auto_publish_worker.go: %v", err)
	}
	w := string(wb)
	if !strings.Contains(w, `screenshotStrategyFor(ctx) == "local_upload"`) {
		t.Error("接线锚: 守门缺 local_upload 门控（§59.858 定案6——source_direct 不空等）")
	}
	if !strings.Contains(w, "local_shots_pending") {
		t.Error("接线锚: 缺守门回置 reason（§59.858 零计数回置·interval 顺延同型）")
	}
	if !strings.Contains(w, "shotFlight.snapshot") {
		t.Error("接线锚: 守门未接 registry snapshot（§59.858 B 三查单锁原子）")
	}
	if !strings.Contains(w, "screenshotMaxAttempts") {
		t.Error("接线锚: 守门未接 attempts cap 常量（§59.858 定案3）")
	}

	// ② spawn 点在途登记（重触发去重+退出信号）
	sb, err := os.ReadFile("seed_fetch.go")
	if err != nil {
		t.Fatalf("read seed_fetch.go: %v", err)
	}
	s := string(sb)
	if !strings.Contains(s, "h.shotFlight.begin(meta.InfoHash, force)") {
		t.Error("接线锚: spawn 点缺 begin 登记（§59.858 重触发去重·同步先于 go）")
	}
	if !strings.Contains(s, "h.shotFlight.end(meta.InfoHash, trusted)") {
		t.Error("接线锚: spawn 点缺 end 退出信号（§59.858 尝试计数）")
	}

	// ③ ctx 命名常量（§59.858 定案4——15/13min·§59.403 命名常量纪律）
	pb, err := os.ReadFile("publish_torrents_handler_fetch_postprocess.go")
	if err != nil {
		t.Fatalf("read postprocess: %v", err)
	}
	p := string(pb)
	for _, want := range []string{
		"screenshotChainTimeout    = 15 * time.Minute",
		"screenshotStrategyTimeout = 13 * time.Minute",
		"context.WithTimeout(context.Background(), screenshotChainTimeout)",
		"context.WithTimeout(ctx, screenshotStrategyTimeout)",
	} {
		if !strings.Contains(p, want) {
			t.Errorf("接线锚: 缺 %s（§59.858 ctx 常量）", want)
		}
	}
	// 禁裸字面量回涨（12/10min 旧形态）
	if strings.Contains(p, "12*time.Minute") || strings.Contains(p, "10*time.Minute") {
		t.Error("接线锚: ctx 裸字面量回涨（§59.403 命名常量纪律）")
	}

	// ④ 入口过滤（C 黑名单消费+写列+全可信判据返回）
	if !strings.Contains(p, "publish.FilterTemplateScreenshots(source)") {
		t.Error("接线锚: 缺策略入口黑名单过滤（§59.858 C）")
	}
	for _, want := range []string{
		"return publish.AllScreenshotsTrusted(cached)",
		"return publish.AllScreenshotsTrusted(final)",
		"return false // §59.858 B: 行不可读=链失败（保守计数）",
	} {
		if !strings.Contains(p, want) {
			t.Errorf("接线锚: 缺 %s（§59.858 链退出 trusted 语义）", want)
		}
	}

	// ⑤ main 接线（A——§59.254 动态读收尾）
	mb, err := os.ReadFile("../../cmd/pt-forward/main.go")
	if err != nil {
		t.Fatalf("read main.go: %v", err)
	}
	if !strings.Contains(string(mb), "publishPipeline.SetSettingsRepository(settingsRepo)") {
		t.Error("接线锚: main 缺 SetSettingsRepository 接线（§59.858 A·§59.254 收尾）")
	}

	// ⑥ 黑名单数据源（C——发现一站收录一站·HDSky 3 张首发）
	cb, err := os.ReadFile("../publish/screenshot_clean.go")
	if err != nil {
		t.Fatalf("read screenshot_clean.go: %v", err)
	}
	c := string(cb)
	for _, want := range []string{
		"https://img.hdsky.me/images/2022/05/27/j60gH.png",
		"https://img.hdsky.me/images/2022/05/27/jihKw.png",
		"https://hdsky.me/attachments/201410/20141003100205b81803ac0903724ad88de90649c5a36e.jpg",
	} {
		if !strings.Contains(c, want) {
			t.Errorf("接线锚: 黑名单缺 HDSky 模板图 %s（§59.858 C 首发）", want)
		}
	}
}
