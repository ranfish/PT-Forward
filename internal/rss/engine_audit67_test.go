package rss

import (
	"testing"
	"time"
)

// §59.712 锚：ValidFetchCron 完整语义〔robfig 5 域——翻转 §59.659 V-04
// 方言限制集：定点/范围/列表/步进从拒→放·格式错误仍拒。严格按用户
// 配置执行（用户 2026-12-16 定案：不硬编码回退·表达式错误才拒保存）〕。
func TestValidFetchCron_FullSemantics(t *testing.T) {
	valid := []string{
		"",               // 空=默认 5m
		"*/5 * * * *",    // 每 5 分钟〔旧方言集兼容〕
		"* * * * *",      // 每分钟〔严格按配置——不再抬 5m〕
		"0 8 * * *",      // 每日 8 点定点〔§59.712 新放行——旧方言拒〕
		"30 */2 * * *",   // 每偶数小时 30 分
		"0 8,20 * * *",   // 列表
		"0 8-20/2 * * *", // 范围+步进
		"0 8 1 * *",      // 每月 1 日
		"0 8 * * 1",      // 每周一
		// §59.763: 全角容错（单点统一后 RSS 链同步覆盖——§59.760 同款防御）
		"*/5　*　*　*　*", // 全角分隔（原 cronParser 直 parse 会拒）
	}
	for _, c := range valid {
		if !ValidFetchCron(c) {
			t.Errorf("ValidFetchCron: %q 应可解析（完整 5 域语义）", c)
		}
	}
	invalid := []string{
		"daily",         // 非法词
		"*/0 * * * *",   // N=0
		"*/5 * * *",     // 4 字段
		"*/5 * * * * *", // 6 字段（秒域形态）
		"61 * * * *",    // 分钟越界
		"* 25 * * *",    // 小时越界
		"0 8 * * 8",     // 周越界
	}
	for _, c := range invalid {
		if ValidFetchCron(c) {
			t.Errorf("ValidFetchCron: %q 应不可解析（格式错误拒绝）", c)
		}
	}
}

// TestParseCronScheduleNext §59.712 锚：调度时刻计算〔严格按配置——
// 「0 8 * * *」次日 8 点定点·*/5 间隔语义与旧方言等价〕。
func TestParseCronScheduleNext(t *testing.T) {
	// ① 间隔形态〔兼容锚：*/5 与旧 parseCronInterval 行为等价〕
	sched, err := parseCronSchedule("*/5 * * * *")
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	from := time.Date(2026, 12, 16, 12, 3, 0, 0, time.Local)
	if got := sched.Next(from); !got.Equal(time.Date(2026, 12, 16, 12, 5, 0, 0, time.Local)) {
		t.Errorf("*/5 next: got %v want 12:05", got)
	}

	// ② 定点形态〔§59.712 核心——每日 8 点〕
	sched, err = parseCronSchedule("0 8 * * *")
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	// 当日 8 点已过→次日 8 点
	from = time.Date(2026, 12, 16, 12, 0, 0, 0, time.Local)
	if got := sched.Next(from); !got.Equal(time.Date(2026, 12, 17, 8, 0, 0, 0, time.Local)) {
		t.Errorf("0 8 next(12:00): got %v want 次日 08:00", got)
	}
	// 当日 8 点未到→当日 8 点
	from = time.Date(2026, 12, 16, 6, 30, 0, 0, time.Local)
	if got := sched.Next(from); !got.Equal(time.Date(2026, 12, 16, 8, 0, 0, 0, time.Local)) {
		t.Errorf("0 8 next(06:30): got %v want 当日 08:00", got)
	}

	// ③ 空串→默认 5m
	sched, err = parseCronSchedule("")
	if err != nil {
		t.Fatalf("parse empty: %v", err)
	}
	if got := sched.Next(from); !got.Equal(time.Date(2026, 12, 16, 6, 35, 0, 0, time.Local)) {
		t.Errorf("empty next(06:30): got %v want 06:35（默认 */5）", got)
	}

	// ④ 每分钟〔严格按配置〕
	sched, err = parseCronSchedule("* * * * *")
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	from = time.Date(2026, 12, 16, 12, 3, 30, 0, time.Local)
	if got := sched.Next(from); !got.Equal(time.Date(2026, 12, 16, 12, 4, 0, 0, time.Local)) {
		t.Errorf("* * next(12:03:30): got %v want 12:04", got)
	}
}
