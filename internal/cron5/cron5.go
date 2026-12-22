// Package cron5 §59.763: 全系统 cron 解析单点〔5 位唯一〕。
//
// 案源：解析器 4 处构造两种形态〔scheduler 6 位×3 + rss/iyuu/no_transfer
// 5 位×3 各自 NewParser〕+全角容错分裂〔仅 scheduler normalize 有〕——
// 用户裁定全系统 5 位唯一+单点统一。
//
// 本包零内部依赖〔中立位——model/rss/api/scheduler 四方 import 无环；
// 原方案放 scheduler 包因 errors.go→model 成环作废〕。
//
// 语义〔用户定案〕：
//   - 只容 5 字段（4/6/单字段/空全拒——含"6 位秒 0"：scheduler 链原容错
//     通道关闭）
//   - `*` 单字段拒〔裁非法短输入的自动补全宽容〕；`* * * * *` 合法
//     〔5 字段每分钟——正常路径〕
//   - 全角空格（\u3000 中文输入法残留）解析时刻自动归一——用户无感知
//   - 返回净化串（cleaned）供 display/存储消费〔§59.759 display 裁秒
//     逻辑随 5 位唯一失去意义——display=净化值〕
//
// 消费方：scheduler Register/Reschedule〔内部〕+ rss parseCronSchedule/
// ValidFetchCron + api no_transfer_recheck 写入口 + model iyuu
// CoverageWindow。RSS 空串默认 5m 等业务语义留在调用方〔本包空=err〕。
package cron5

import (
	"fmt"
	"strings"

	"github.com/robfig/cron/v3"
)

// parser 6 域 parse 器〔内部拼秒后消费——全仓唯一 parser 构造点〕。
var parser = cron.NewParser(cron.Second | cron.Minute | cron.Hour | cron.Dom | cron.Month | cron.Dow)

// ValidateCron5 5 位 cron 校验+净化一体。
// 返回净化串（全角→半角+trim 后）——display/存储消费；err 非空=非法
// 〔字段数≠5/parse 拒〕。空串=err〔调用方业务默认自行处理〕。
func ValidateCron5(expr string) (string, error) {
	cleaned := cleanCron5(expr)
	if fields := countFields(cleaned); fields != 5 {
		return "", fmt.Errorf("仅支持 5 位 cron 表达式（got %d 字段）", fields)
	}
	if _, err := parser.Parse(appendSecond(cleaned)); err != nil {
		return "", fmt.Errorf("invalid cron schedule %q: %w", expr, err)
	}
	return cleaned, nil
}

// ParseCron5 5 位 cron 解析〔返回 Schedule 对象+净化串〕。
// Schedule 消费：调度计算（robfig AddSchedule/Next）；净化串：display。
func ParseCron5(expr string) (cron.Schedule, string, error) {
	cleaned, err := ValidateCron5(expr)
	if err != nil {
		return nil, "", err
	}
	sched, err := parser.Parse(appendSecond(cleaned))
	if err != nil {
		return nil, "", fmt.Errorf("invalid cron schedule %q: %w", expr, err)
	}
	return sched, cleaned, nil
}

// appendSecond 5 字段→6 域（秒位恒 "0"）〔§59.763 收敛：原 normalize 的
// 空默认/6 位直通/`*` 特例三分支删除——5 位唯一后唯一语义〕。
func appendSecond(s string) string {
	return "0 " + s
}

// cleanCron5 输入净化：全角空格→半角+trim〔§59.760 用户报告案——
// 中文输入法残留 \u3000 肉眼与半角无差〕。
func cleanCron5(expr string) string {
	return strings.TrimSpace(strings.ReplaceAll(expr, "\u3000", " "))
}

// countFields 空白分隔字段计数（半角空格/tab）。
func countFields(s string) int {
	n := 0
	inField := false
	for _, c := range s {
		if c == ' ' || c == '\t' {
			inField = false
		} else if !inField {
			inField = true
			n++
		}
	}
	return n
}

// ParseSched §59.763: 仅取 Schedule 对象便捷形态（净化+校验已过的串
// 或原始输入均可——registry Register/Reschedule 消费）。
func ParseSched(expr string) (cron.Schedule, error) {
	sched, _, err := ParseCron5(expr)
	return sched, err
}
