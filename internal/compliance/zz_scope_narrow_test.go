package compliance

// §59.606 专项锚：scope 收窄（案 B）+未知值显式拒绝（F-02）。
// 案源：审计 22 篇——download 档写入放行/检查恒不匹配的静默失效；用户
// 裁决「不需要」+演进定性（按动作分域图景已被权利/站点范式取代）。

import (
	"testing"

	"github.com/ranfish/pt-forward/internal/model"
)

// 锚1: scopeMatch 矩阵逐值锁定（download 恒不匹配·未知值拒绝·四已知
// case 原样——share 罩三出口的现有行为不变）。
func TestScopeMatch_Matrix(t *testing.T) {
	cases := []struct {
		ruleScope string
		check     CheckScope
		want      bool
	}{
		// all 恒匹配
		{model.ScopeAll, ScopeShare, true},
		{model.ScopeAll, ScopePublish, true},
		{model.ScopeAll, ScopeReseed, true},
		// share 罩三出口（辅种防线现状锁定）
		{model.ScopeShare, ScopeShare, true},
		{model.ScopeShare, ScopePublish, true},
		{model.ScopeShare, ScopeReseed, true},
		// publish/reseed 精确匹配
		{model.ScopePublish, ScopePublish, true},
		{model.ScopePublish, ScopeShare, false},
		{model.ScopePublish, ScopeReseed, false},
		{model.ScopeReseed, ScopeReseed, true},
		{model.ScopeReseed, ScopeShare, false},
		{model.ScopeReseed, ScopePublish, false},
		// download 恒不匹配（§59.606 案B 收窄——存量行兼容）
		{model.ScopeDownload, ScopeShare, false},
		{model.ScopeDownload, ScopePublish, false},
		{model.ScopeDownload, ScopeReseed, false},
		// F-02: 未知值显式拒绝（原恒 true 当 all 放行）
		{"no_such_scope", ScopeShare, false},
		{"no_such_scope", ScopePublish, false},
		{"no_such_scope", ScopeReseed, false},
		{"", ScopeShare, false},
	}
	for _, c := range cases {
		if got := scopeMatch(c.ruleScope, c.check); got != c.want {
			t.Errorf("scopeMatch(%q, %v) = %v, want %v", c.ruleScope, c.check, got, c.want)
		}
	}
}

// 锚2: knownScope 值域登记（含 download 存量兼容·集合外=数据异常）。
func TestKnownScope(t *testing.T) {
	for _, s := range []string{model.ScopeAll, model.ScopeShare, model.ScopePublish, model.ScopeReseed, model.ScopeDownload} {
		if !knownScope(s) {
			t.Errorf("knownScope(%q) 应为 true（合法值/存量兼容）", s)
		}
	}
	for _, s := range []string{"", "no_such", "shre", "Share"} {
		if knownScope(s) {
			t.Errorf("knownScope(%q) 应为 false（未知值）", s)
		}
	}
}
