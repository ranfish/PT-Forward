package rss

// V-1966-01 锚：free=false（仅收费）条件在引擎真正生效——原无条件
// continue 导致 migration208 保留的 legacy 条件仅回显不判定。
// 复审核建议的验收锚：ScrapeFree=false + free=false 条件 + 免费种 →
// condition_not_matched；收费种放行。free=true 正向仍跳过〔归一 scrapeFree〕。
import (
	"os"
	"strings"
	"testing"

	"github.com/ranfish/pt-forward/internal/filter"
	"github.com/ranfish/pt-forward/internal/model"
)

func TestIsFreeTrueValue(t *testing.T) {
	cases := []struct {
		value string
		want  bool
	}{
		{"true", true}, {"True", true}, {" TRUE ", true},
		{"是", true}, {"yes", true},
		{"1", true}, {" 1 ", true}, // V-1979-02: 数字形态锚
		{"false", false}, {"", false}, {"not", false},
	}
	for _, tt := range cases {
		if got := isFreeTrueValue(tt.value); got != tt.want {
			t.Errorf("isFreeTrueValue(%q)=%v, want %v", tt.value, got, tt.want)
		}
	}
}

// V-1966-01 判定链锚：免费种 × free=false 条件 → 不匹配（仅收费生效）
func TestFreeFalseCondition_MatchesPaidOnly(t *testing.T) {
	freeSeed := &filter.EvalContext{SiteName: "test", Free: true}
	paidSeed := &filter.EvalContext{SiteName: "test", Free: false}
	cond := model.RuleCondition{Key: "free", CompareType: model.CompareEquals, Value: "false"}

	if filter.MatchConditionExport(cond, freeSeed) {
		t.Error("免费种 × free=false 应不匹配（仅收费）")
	}
	if !filter.MatchConditionExport(cond, paidSeed) {
		t.Error("收费种 × free=false 应匹配")
	}
}

// V-1976-02 修正：原锚复刻引擎循环体（回退修复不报警——锚空转）。
// 重写为：①直测引擎实际调用的 shouldSkipFreeCondition helper
// ②静态调用点锚——engine.go 两处必须经 helper 调用（回退为无条件
// cond.Key=="free" 时静态锚红）。
func TestShouldSkipFreeCondition(t *testing.T) {
	cases := []struct {
		cond model.RuleCondition
		want bool
	}{
		{model.RuleCondition{Key: "free", CompareType: model.CompareEquals, Value: "true"}, true},
		{model.RuleCondition{Key: "free", CompareType: model.CompareEquals, Value: "是"}, true},
		{model.RuleCondition{Key: "free", CompareType: model.CompareEquals, Value: "1"}, true},
		{model.RuleCondition{Key: "free", CompareType: model.CompareEquals, Value: "false"}, false}, // 仅收费→评估
		{model.RuleCondition{Key: "free", CompareType: model.CompareEquals, Value: ""}, false},
		// V-1979-03: 非 equals 的 free not_equals true（语义仅收费）→ 走评估不跳过
		{model.RuleCondition{Key: "free", CompareType: model.CompareNotContain, Value: "true"}, false},
		{model.RuleCondition{Key: "title", CompareType: model.CompareEquals, Value: "true"}, false}, // 非 free 键
	}
	for _, tt := range cases {
		if got := shouldSkipFreeCondition(tt.cond); got != tt.want {
			t.Errorf("shouldSkipFreeCondition(%+v)=%v, want %v", tt.cond, got, tt.want)
		}
	}
}

// TestEngine_FreeGateCallsHelper 静态调用点锚——引擎源码两处条件循环
// 必须调用 shouldSkipFreeCondition〔回退为无条件 if cond.Key=="free"
// 时本锚红——V-1976-02 消除回退不可见〕。
func TestEngine_FreeGateCallsHelper(t *testing.T) {
	src, err := os.ReadFile("engine.go")
	if err != nil {
		t.Skipf("源码不可读（非包目录运行）: %v", err)
	}
	s := string(src)
	if got := strings.Count(s, "if shouldSkipFreeCondition(cond) {"); got != 2 {
		t.Errorf("engine.go 应恰有 2 处 shouldSkipFreeCondition 调用, got %d（回退为无条件跳过？）", got)
	}
	// 回退形态检测：引擎内不允许再出现裸的 cond.Key == "free" 跳过条件
	if strings.Contains(s, `if cond.Key == "free" {`) {
		t.Error("engine.go 存在无条件 free 跳过（V-1966-01 回退形态）")
	}
}
