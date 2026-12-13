package compliance

import (
	"context"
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

// §59.692 重新回归补：DB 空 fallback 走 embed 110 组——原走 keywords.go
// 硬编码常量〔仅 CatEDU 1 组〕——用 RARBG〔109 新组·不在旧常量〕判别。
func TestCheck_EmbedFallback(t *testing.T) {
	c := NewChecker(nil, nil)
	// fallback 数据源=embed（110 组）——RARBG 应命中
	r := c.Check(context.Background(), "Movie.2026.1080p.BluRay.x264-RARBG")
	if r.Passed || r.Category != "forbidden_group" {
		t.Errorf("DB 空应 fallback embed 110 组〔RARBG 命中〕·got Passed=%v Category=%s——fallback 仍走 1 组旧常量", r.Passed, r.Category)
	}
	// 阴性：非黑名单组
	r2 := c.Check(context.Background(), "Movie.2026.1080p.BluRay.x264-FRDS")
	if !r2.Passed {
		t.Errorf("FRDS 非 109 组应放行·got %v %s", r2.Passed, r2.Category)
	}
}
