package compliance

import (
	"strings"
	"sync"

	"github.com/ranfish/pt-forward/internal/model"
)

// §59.692 刀2：109+CatEDU 全局劣质黑名单 embed 内存 set。
// 数据源=default_rules.json（与 DB 同源——启动 SyncComplianceRulesToDB 同步〕。
// 三处消费：审核门盖章判定+classify 物化+辅种门（DB checker 消费走 checker 链——
// embed set 是审核门/物化的直判源——不经 DB 查询——静态随版本〕。
var (
	banSetOnce sync.Once
	banSet     map[string]struct{}
)

// loadBanSet §59.692: 启动懒加载 109 组到内存 set〔EqualFold key=小写〕。
func loadBanSet() {
	banSetOnce.Do(func() {
		banSet = make(map[string]struct{})
		rules, err := LoadDefaultRules()
		if err != nil {
			return
		}
		for _, r := range rules {
			if r.RuleType == model.RuleTypeForbiddenGroup {
				banSet[strings.ToLower(r.Pattern)] = struct{}{}
			}
		}
	})
}

// IsBannedGroup §59.692: 组名是否命中全局劣质黑名单〔EqualFold——大小写不敏感〕。
// 审核门/物化判定用——发布纵深走 checker（DB 消费——scope 传递链〕。
func IsBannedGroup(group string) bool {
	if group == "" {
		return false
	}
	loadBanSet()
	_, ok := banSet[strings.ToLower(group)]
	return ok
}
