package rss

import "testing"

// §59.659 锚：审计 67 篇 V-04——ValidFetchCron 方言（engine 的
// parseCronInterval 只认「空/5 字段分钟域 */N 或 * 且其余域 *」·
// 其余静默回退默认 5m——写入口据此拒绝）。
func TestValidFetchCron_Dialect(t *testing.T) {
	valid := []string{"", "*/5 * * * *", "* * * * *", "*/15 * * * *", "*/1 * * * *"}
	for _, c := range valid {
		if !ValidFetchCron(c) {
			t.Errorf("ValidFetchCron: %q 应可解析", c)
		}
	}
	invalid := []string{
		"0 3 * * *",     // 标准每日形态——引擎会静默 5m（审计案由）
		"*/5 3 * * *",   // 小时域非 *——引擎忽略·存储值与执行频率不符
		"daily",         // 非法词
		"*/0 * * * *",   // N=0
		"*/5 * * *",     // 4 字段
		"*/5 * * * * *", // 6 字段（秒域形态）
	}
	for _, c := range invalid {
		if ValidFetchCron(c) {
			t.Errorf("ValidFetchCron: %q 应不可解析", c)
		}
	}
}
