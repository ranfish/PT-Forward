package compliance

import (
	"testing"

	"github.com/ranfish/pt-forward/internal/model"
)

// §59.692 锚：109+CatEDU=110 条全局劣质黑名单数据完整性
// （default_rules.json 录入锁——任一组缺失/格式错=锚红〕。
func TestDefaultRules_BanGroupCount(t *testing.T) {
	rules, err := LoadDefaultRules()
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	groups := map[string]bool{}
	for _, r := range rules {
		if r.RuleType == model.RuleTypeForbiddenGroup {
			groups[r.Pattern] = true
			if r.Scope != model.ScopeShare {
				t.Errorf("forbidden_group %q scope=%q, want share", r.Pattern, r.Scope)
			}
		}
	}
	if len(groups) < 110 {
		t.Errorf("forbidden_group count=%d, want >=110（109+CatEDU〕", len(groups))
	}
	// 核心组抽查
	for _, g := range []string{"CatEDU", "FGT", "RARBG", "Mp4Ba", "HQC", "WEBHD", "ViPHD", "orion", "YMDR", "11FANS", "BMDruCHinYaN", "Hyperay"} {
		if !groups[g] {
			t.Errorf("核心组 %q 缺失", g)
		}
	}
	// 不应含有的组〔HDTime/HDT 已剔·恩怨组不入全局〕
	for _, g := range []string{"HDTime", "HDT", "FRDS", "GodDramas", "BMDru", "13City", "QHStudio"} {
		if groups[g] {
			t.Errorf("不应含 %q〔HDTime/HDT=时光官组冲突·恩怨组=A 类〕", g)
		}
	}
}
