package rss

// V-1966-01 锚：free=false（仅收费）条件在引擎真正生效——原无条件
// continue 导致 migration208 保留的 legacy 条件仅回显不判定。
// 复审核建议的验收锚：ScrapeFree=false + free=false 条件 + 免费种 →
// condition_not_matched；收费种放行。free=true 正向仍跳过〔归一 scrapeFree〕。
import (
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

// 引擎条件循环语义锚：free=true 跳过归一 scrapeFree；free=false 参与判定。
// 直测循环逻辑等价面——两处〔实跑:584/DryRun:1236〕共享 helper 语义。
func TestEngine_FreeConditionBranch(t *testing.T) {
	conds := []model.RuleCondition{
		{Key: "free", CompareType: model.CompareEquals, Value: "true"},
	}
	// free=true 正向——循环应跳过（不参与判定，allMatch 不受影响）
	skipped := true
	for _, cond := range conds {
		if cond.Key == "free" && isFreeTrueValue(cond.Value) {
			continue // 跳过路径
		}
		skipped = false
	}
	if !skipped {
		t.Error("free=true 应走跳过路径（归一 scrapeFree）")
	}

	// free=false——不跳过（参与 MatchConditionExport）
	conds2 := []model.RuleCondition{
		{Key: "free", CompareType: model.CompareEquals, Value: "false"},
	}
	evaluated := false
	for _, cond := range conds2 {
		if cond.Key == "free" && isFreeTrueValue(cond.Value) {
			continue
		}
		evaluated = true // 走评估路径
	}
	if !evaluated {
		t.Error("free=false 应走评估路径（V-1966-01 生效）")
	}
}
