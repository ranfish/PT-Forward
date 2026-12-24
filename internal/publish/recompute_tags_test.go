package publish

import (
	"testing"
)

// TestCleanExistingForMerge_DiyVeto §59.789 锚①: existing 清理的 diy
// 剔除〔miEncoded 场景——「重新获取」通道的存量 diy 修复——River Wild 案。
func TestCleanExistingForMerge_DiyVeto(t *testing.T) {
	mi := "General\nVideo\nFormat : HEVC\nWriting library : x265 - 3.4"
	existing := []string{"diy", "chinese_subtitle", "10_bit"}
	got := CleanExistingForMerge(existing, mi)
	for _, tag := range got {
		if tag == "diy" {
			t.Error("miEncoded 场景 existing 的 diy 应被剔除〔§59.789〕")
		}
	}
	// 无 MI 铁证——diy 保留〔文案兜底语义不收紧——§59.496 同族〕
	got2 := CleanExistingForMerge(existing, "")
	foundDiy := false
	for _, tag := range got2 {
		if tag == "diy" {
			foundDiy = true
		}
	}
	if !foundDiy {
		t.Error("无 MI 铁证时 diy 保留〔弱证据不收紧〕")
	}
}
