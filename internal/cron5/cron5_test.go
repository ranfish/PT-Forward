package cron5

import (
	"testing"
	"time"
)

// §59.763 单点语义锚——全系统 5 位唯一的权威测试面。
func TestValidateCron5(t *testing.T) {
	tests := []struct {
		name  string
		expr  string
		valid bool
	}{
		// 5 位 8 形态全收〔rss §59.712 语义同口径〕
		{"每5分钟", "*/5 * * * *", true},
		{"每分钟", "* * * * *", true},
		{"每日定点", "0 8 * * *", true},
		{"偶数时30分", "30 */2 * * *", true},
		{"列表", "0 8,20 * * *", true},
		{"范围步进", "0 8-20/2 * * *", true},
		{"每月1日", "0 8 1 * *", true},
		{"每周一", "0 8 * * 1", true},
		// 全字段数拒〔§59.763 用户定案〕
		{"6字段秒0", "0 */5 * * * *", false}, // scheduler 链原容错通道关闭
		{"6字段非0秒", "30 */5 * * * *", false},
		{"4字段", "*/5 * * *", false},
		{"单字段*", "*", false}, // 裁自动补全宽容（* * * * * 合法在主表）
		{"空串", "", false},
		// 越界/非法
		{"非法词", "daily", false},
		{"N=0", "*/0 * * * *", false},
		{"分钟越界", "61 * * * *", false},
		{"小时越界", "* 25 * * *", false},
		{"周越界", "0 8 * * 8", false},
	}
	for _, tt := range tests {
		cleaned, err := ValidateCron5(tt.expr)
		if tt.valid && err != nil {
			t.Errorf("%s: %q 应合法, got err %v", tt.name, tt.expr, err)
		}
		if !tt.valid && err == nil {
			t.Errorf("%s: %q 应拒, got cleaned %q", tt.name, tt.expr, cleaned)
		}
	}
}

// 全角容错+净化值锚——§59.760 用户报告案（中文输入法残留 \u3000）。
func TestValidateCron5_FullWidth(t *testing.T) {
	cases := []struct{ in, want string }{
		{"*/5　*　*　*　*", "*/5 * * * *"},   // 全角分隔
		{"　*/5 * * * *　", "*/5 * * * *"}, // 前后全角 trim
		// §59.765〔1997 观察项〕: 内部多空格折叠（净化值形态统一）
		{"*/5  *   * * *", "*/5 * * * *"},
		{"0　8 * * *", "0 8 * * *"}, // 首字段后全角
	}
	for _, c := range cases {
		cleaned, err := ValidateCron5(c.in)
		if err != nil {
			t.Errorf("全角输入 %q 应容错收: %v", c.in, err)
			continue
		}
		if cleaned != c.want {
			t.Errorf("净化值 %q != want %q", cleaned, c.want)
		}
	}
}

// ParseCron5 的 Schedule 对象语义锚——Next 行为〔rss 调度/iyuu 窗口
// 计算消费的等价性：5 位 parser 秒域 0 与拼秒 6 位 Next 逐位等价〕。
func TestParseCron5_Next(t *testing.T) {
	sched, cleaned, err := ParseCron5("0 8 * * *")
	if err != nil || cleaned != "0 8 * * *" {
		t.Fatalf("parse: %v cleaned=%q", err, cleaned)
	}
	now := time.Date(2026, 12, 22, 10, 0, 0, 0, time.Local)
	next := sched.Next(now)
	// 次日 8 点整〔秒域 0——与原 5 位 parser 逐位等价〕
	if next.Hour() != 8 || next.Minute() != 0 || next.Second() != 0 {
		t.Errorf("Next 应次日 8:00:00, got %v", next)
	}
	if next.Day() != 23 {
		t.Errorf("Next 应次日, got day %d", next.Day())
	}
}

// §59.765〔1999 写入口校验锚〕: 写入口校验链消费的语义面——非法串拒
// 〔iyuu/no_transfer handler 消费 ValidateCron5 的 400 路径基础〕。
func TestValidateCron5_RejectForms(t *testing.T) {
	invalid := []string{
		"0 */6 * * * *", // 6 字段（IYUU/禁转写入口 400 拒的数据基础）
		"not-a-cron",
		"*",
		"",
	}
	for _, in := range invalid {
		if _, err := ValidateCron5(in); err == nil {
			t.Errorf("ValidateCron5(%q) 应拒", in)
		}
	}
}
