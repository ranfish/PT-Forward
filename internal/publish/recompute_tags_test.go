package publish

import (
	"encoding/json"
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

// TestRecomputeTagsSemantics §59.789 锚②: B 方案核心契约——
// ① miEncoded〔x265〕+副标题 DIY 文案 → InferFull 不产出 diy
// ② 空产物两义契约〔§59.791 V-2028-02：素材全缺=跳过〔真零产出〕；
//
//	有素材全否决=清空落 "[]"——hasMaterial 判定见 recompute_task.go〕
func TestRecomputeTagsSemantics(t *testing.T) {
	// River Wild 实据形态: MI x265 + 副标题「DIY官译简繁字幕」
	inferred := NewMediaTagInferer().InferFull(TagInput{
		Title:     "The River Wild 1994 UHD BluRay 2160p x265 10bit DV HDR mUHD-FRDS",
		Subtitle:  "【狂野之河/惊涛骇浪】DIY官译简繁字幕",
		MediaInfo: "General\nVideo\nFormat : HEVC\nWriting library : x265 - 3.4",
	})
	for _, tag := range inferred {
		if tag == "diy" {
			t.Error("x265 encode + DIY 副标题文案 → diy 不产出〔§59.788 veto〕")
		}
	}
	// 序列化契约〔recompute 落库形态〕
	if len(inferred) > 0 {
		data, err := json.Marshal(inferred)
		if err != nil || len(data) == 0 {
			t.Errorf("JSON 序列化契约: %v", err)
		}
	}
	// §59.794 V-2030-01: nil 归一化契约——InferFull 返回 nil 时
	// recompute 侧归一 []string{} 落 "[]"〔非 "null"——消费端
	// 反序列化契约〕。全否决场景〔x265+diy-only〕。
	vetoedInferred := NewMediaTagInferer().InferFull(TagInput{
		Title:     "Movie 2020 1080p BluRay x265",
		Subtitle:  "自DIY原盘压制",
		MediaInfo: "General\nVideo\nFormat : HEVC\nWriting library : x265",
	})
	if vetoedInferred == nil {
		vetoedInferred = []string{}
	}
	d, _ := json.Marshal(vetoedInferred)
	if string(d) != "[]" {
		t.Errorf("nil 归一化后应落 \"[]\"，实际 %q", string(d))
	}
}
