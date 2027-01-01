// Package publish §59.858 C: 站点模板图黑名单——发现一站收录一站（用户定案：
// 硬编码精确 URL·零误杀；年份判据否决——新站模板=当年，老站换新模板同理）。
// 首发 HDSky 3 张（242 两案实证：两颗不同种子投递前 3 张完全相同——站点
// 模板/组宣传图铁证）。消费点：applyScreenshotStrategy source 入口过滤
// （internal/api·实际剔除时写净列+簇传播）；刀二 B''（§59.859 发布终检）
// 同源复用。
package publish

// siteTemplateImages 站模板图黑名单（精确 URL 匹配）。第三条为案证原文会话
// 转录（242 DB 已被人工重截簇级覆盖·原始 URL 不可再考）——精确匹配语义下
// 转录误差=无害 miss，复核后修正走常规发版。
var siteTemplateImages = map[string]struct{}{
	"https://img.hdsky.me/images/2022/05/27/j60gH.png":                                          {},
	"https://img.hdsky.me/images/2022/05/27/jihKw.png":                                         {},
	"https://hdsky.me/attachments/201410/20141003100205b81803ac0903724ad88de90649c5a36e.jpg":   {},
}

// IsTemplateScreenshot 判定 URL 是否站模板图（精确匹配·零误杀）。
func IsTemplateScreenshot(u string) bool {
	_, ok := siteTemplateImages[u]
	return ok
}

// FilterTemplateScreenshots 剔除黑名单图（保序）。返回（净列表, 剔除数）。
// 空输入返回 (nil, 0)——空态三问：无输入无动作。
func FilterTemplateScreenshots(urls []string) (kept []string, dropped int) {
	if len(urls) == 0 {
		return nil, 0
	}
	kept = make([]string, 0, len(urls))
	for _, u := range urls {
		if IsTemplateScreenshot(u) {
			dropped++
			continue
		}
		kept = append(kept, u)
	}
	return kept, dropped
}

// AllScreenshotsTrusted §59.858 B: 列内截图全部可信图源域（pixhost 家族/
// doubaninfo——§59.42 白名单同源 IsTrustedImageSource）。发布守门放行判据
// +截图链成功判据（screenshotFlight.end 的 trusted 语义）共用单点。
// 空列表=false（无图=无可信性——驱动守门等待/重试路径，空态可见不静默放行）。
func AllScreenshotsTrusted(urls []string) bool {
	if len(urls) == 0 {
		return false
	}
	for _, u := range urls {
		if !IsTrustedImageSource(u) {
			return false
		}
	}
	return true
}
