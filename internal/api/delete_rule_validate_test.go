package api

import (
	"testing"
)

// §59.652 配置层动作校验：手动专用拒绝+必填参数提醒（显性失败语义）。
func TestValidateRuleActionConfig(t *testing.T) {
	cases := []struct {
		name    string
		action  string
		params  string
		wantErr bool
	}{
		{"recheck 拦截", "recheck", "", true},
		{"set_save_path 拦截", "set_save_path", `{"save_path":"/x"}`, true},
		{"set_category 空参数", "set_category", "", true},
		{"set_category 空串", "set_category", `{"category":""}`, true},
		{"set_category 有效", "set_category", `{"category":"catA"}`, false},
		{"set_tags 空参数", "set_tags", "", true},
		{"set_tags 空数组", "set_tags", `{"tags":[]}`, true},
		{"set_tags 有效", "set_tags", `{"tags":["t1"]}`, false},
		{"delete 不校验", "delete", "", false},
		{"pause 不校验", "pause", "", false},
		{"reannounce 不校验", "reannounce", "", false},
		{"bad json", "set_category", "{not-json", true},
	}
	for _, tc := range cases {
		err := validateRuleActionConfig(tc.action, tc.params)
		if (err != nil) != tc.wantErr {
			t.Errorf("%s: action=%s params=%q err=%v wantErr=%v", tc.name, tc.action, tc.params, err, tc.wantErr)
		}
	}
}

// §59.652 附：CSV 数值精确剥离（删除规则→绑定剥离的防误伤锚）。

// §59.652 附：handleDelete 端到端——删除规则后绑定引用被剥离（悬空 id 零残留）。
