package publish

import (
	"os"
	"strings"
	"testing"
)

// TestMusicBranchCircuitAnchors §59.776: 音乐分支 SiteCircuit 接入静态锚。
// V-2005-01 整改防回归——源码形态锚（执行器路径真实锚需 fake adapter，
// 与主链同款已知缺口）。锚点：
//
//	① 失败计数×2（超时复查不可用+站方类失败汇聚点）
//	② 成功清零×1（上传成功点）
//	③ 超时文案对齐主链「超时已计入站点熔断连败」
func TestMusicBranchCircuitAnchors(t *testing.T) {
	src, err := os.ReadFile("utopia_music_executor.go")
	if err != nil {
		t.Fatalf("read source: %v", err)
	}
	code := string(src)
	failCalls := strings.Count(code, "e.recordCircuitFailure(in.TargetSite)")
	if failCalls != 2 {
		t.Errorf("recordCircuitFailure 期望 2 处（超时+站方类汇聚），实际 %d", failCalls)
	}
	if strings.Count(code, "e.recordCircuitSuccess(in.TargetSite)") != 1 {
		t.Error("recordCircuitSuccess 期望 1 处（上传成功清零）——丢失即 V-2005-01 回归")
	}
	if !strings.Contains(code, "超时已计入站点熔断连败") {
		t.Error("超时文案未对齐主链（「超时已计入站点熔断连败」缺失）")
	}
	if strings.Contains(code, "超时≠失败") {
		t.Error("旧文案「超时≠失败」残留——§59.776 已对齐主链语义")
	}
}
