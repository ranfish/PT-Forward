package main

import (
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/ranfish/pt-forward/internal/cron5"
)

// TestSchedulerRegistrationsValid §59.761 防回涨锚：源码扫描 main.go 全部
// register 调用的 cron 串——逐条 ValidateSchedule（全角容错+非零秒拒+
// normalize+6 域 parse）。
//
// 案源：v0.0.1991 regex 事故把 11 个「0 开头 5 位」注册串〔0=分钟域非秒位〕
// 误删分钟域成 4 字段——启动注册静默失败 23→12〔仅运行时日志、零测试拦〕。
// 本锚源码即数据：改注册串测试自动跟〔无需数据清单双源〕。
// §59.765〔1997 观察项〕: 注释同步——校验走 cron5.ValidateCron5（原
// scheduler.ValidateSchedule 已删）。
func TestSchedulerRegistrationsValid(t *testing.T) {
	src, err := os.ReadFile("main.go")
	if err != nil {
		t.Fatalf("read main.go: %v", err)
	}
	// register("name", "type", "schedule", func( — 提取三元组
	re := regexp.MustCompile(`register\("([a-z_]+)",\s*"([a-z]+)",\s*"([^"]+)"`)
	matches := re.FindAllStringSubmatch(string(src), -1)
	// §59.767: 下限 20→18（lifecycle 两 cron 随域退役——22→20 注册，
	// 留缓冲防其它注册误删静默通过）
	if len(matches) < 18 {
		t.Fatalf("register 调用数异常少: %d（源码扫描失败或大量注册被删）", len(matches))
	}
	for _, m := range matches {
		name, sched := m[1], m[3]
		if _, verr := cron5.ValidateCron5(sched); verr != nil {
			t.Errorf("任务 %s 的 cron %q 无效: %v", name, sched, verr)
		}
		// 5 位形态断言（§59.759 统一约束——注册串必须 5 字段）
		if fields := len(strings.Fields(sched)); fields != 5 {
			t.Errorf("任务 %s 的 cron %q 应 5 字段, got %d", name, sched, fields)
		}
	}
	t.Logf("共验证 %d 个注册串", len(matches))
}
