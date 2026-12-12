package compliance

import (
	"testing"
)

// §59.692 刀2 锚：IsBannedGroup embed set 判定〔EqualFold·大小写不敏感〕。
func TestIsBannedGroup(t *testing.T) {
	// 命中
	for _, g := range []string{"FGT", "fgt", "Fgt", "RARBG", "Mp4Ba", "CatEDU", "orion", "Hyperay", "ViPHD"} {
		if !IsBannedGroup(g) {
			t.Errorf("组 %q 应命中黑名单", g)
		}
	}
	// 不命中
	for _, g := range []string{"FRDS", "GodDramas", "BMDru", "13City", "HDTime", "HDT", "", "HDArea", "EPiC"} {
		if IsBannedGroup(g) {
			t.Errorf("组 %q 不应命中黑名单〔恩怨组/维度二组/已剔〕", g)
		}
	}
}
