package publish

import "testing"

// §59.858 C: 站模板图黑名单——精确匹配·保序·空输入；全可信判据三态
// （可信/混合/空——空=无图驱动守门等待路径·空态可见不静默放行）。
func TestFilterTemplateScreenshots(t *testing.T) {
	urls := []string{
		"https://img.hdsky.me/images/2022/05/27/j60gH.png",                    // 模板
		"https://img.hdsky.me/images/2026/12/31/TBuChL.jpg",                   // 真实截图（保）
		"https://img3.pixhost.to/images/8313/837287844_shot_000.jpg",          // 本地产物（保）
		"https://hdsky.me/attachments/201410/20141003100205b81803ac0903724ad88de90649c5a36e.jpg", // 模板
	}
	kept, dropped := FilterTemplateScreenshots(urls)
	if dropped != 2 || len(kept) != 2 {
		t.Fatalf("期望剔 2 保 2，实际剔 %d 保 %d", dropped, len(kept))
	}
	if kept[0] != urls[1] || kept[1] != urls[2] {
		t.Errorf("保序失败: %v", kept)
	}
}

func TestFilterTemplateScreenshotsEmpty(t *testing.T) {
	if kept, dropped := FilterTemplateScreenshots(nil); dropped != 0 || kept != nil {
		t.Errorf("空输入应 (nil,0)——无输入无动作，实际 (%v,%d)", kept, dropped)
	}
}

func TestIsTemplateScreenshotExact(t *testing.T) {
	// 精确匹配·零误杀：同域相似路径不命中（年份判据已否决——非黑名单域的
	// 2022 图不受影响）
	if !IsTemplateScreenshot("https://img.hdsky.me/images/2022/05/27/j60gH.png") {
		t.Error("黑名单精确 URL 应命中")
	}
	if IsTemplateScreenshot("https://img.hdsky.me/images/2022/05/27/other.png") {
		t.Error("非黑名单 URL 不得命中（精确匹配零误杀）")
	}
}

func TestAllScreenshotsTrusted(t *testing.T) {
	if !AllScreenshotsTrusted([]string{"https://img3.pixhost.to/images/8313/1.jpg", "https://t1.pixhost.cc/2.jpg"}) {
		t.Error("pixhost 家族全可信应 true")
	}
	if AllScreenshotsTrusted([]string{"https://img3.pixhost.to/1.jpg", "https://img.hdsky.me/images/2026/12/31/x.jpg"}) {
		t.Error("混合含非可信域应 false")
	}
	if AllScreenshotsTrusted(nil) || AllScreenshotsTrusted([]string{}) {
		t.Error("空列表应 false（无图=无可信性——驱动等待/重试路径）")
	}
}
