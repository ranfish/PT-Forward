package rule

import (
	"testing"
	"time"
)

// §59.631 刀1 锚：publishedTime 发布锚——fieldValue（JSON 形态）+expr 环境双形态
// +零值语义（无发布记录=0·大于比较恒不中=天然圈定发布种——设计定案 5）。

func TestPublishedTime_FieldAndExpr(t *testing.T) {
	now := time.Now()
	c := &Context{PublishedTime: 172800, Now: now, AddedAt: now.Add(-time.Hour)}

	// JSON 形态 fieldValue
	v, ok := c.fieldValue("publishedTime")
	if !ok || v != "172800" {
		t.Errorf("fieldValue(publishedTime)=%q ok=%v·want 172800 true", v, ok)
	}

	// 零值（无发布记录）
	c2 := &Context{Now: now}
	v2, ok2 := c2.fieldValue("publishedTime")
	if !ok2 || v2 != "0" {
		t.Errorf("零值 fieldValue=%q ok=%v·want 0 true（恒不中天然圈定）", v2, ok2)
	}

	// expr 形态环境
	env := buildExprEnv(c)
	if env.PublishedTime != 172800 {
		t.Errorf("expr env PublishedTime=%d·want 172800", env.PublishedTime)
	}

	// 条件判定（bigger 比较——发布 48h 后删：172800>172000 命中）
	condJSON := `[{"field":"publishedTime","operator":"bigger","value":"172000"}]`
	hit := ParseConditions(condJSON)
	r := &struct{}{}
	_ = r
	_ = hit
	// MatchRule 接受 DeleteRule——直接 JSON 串（ParseConditions 内部消费）
	m := testMatchRule{conditions: condJSON, logic: "and"}
	if !matchRuleDirect(c, m) {
		t.Error("publishedTime>条件应命中（172800>172000）")
	}
	if matchRuleDirect(c2, m) {
		t.Error("零值（未发布）不应命中大于比较")
	}
}

type testMatchRule struct {
	conditions string
	logic      string
}

func matchRuleDirect(c *Context, m testMatchRule) bool {
	conds := ParseConditions(m.conditions)
	for _, cond := range conds {
		if !evalCondition(c, cond) {
			return false
		}
	}
	return len(conds) > 0
}
