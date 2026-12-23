package model

import "testing"

// TestReseedModeDefaults_NoFingerprint §59.777（V-2007-01 整改锚）：
// seed_feature 默认匹配层不得含已退役的 fingerprint 层——reseed_handler
// :259/:358 以此默认写入新任务 MatchMethods〔活链〕。
func TestReseedModeDefaults_NoFingerprint(t *testing.T) {
	for mode, methods := range ReseedModeDefaults {
		if methods == "" {
			t.Errorf("mode %s 默认 MatchMethods 为空", mode)
		}
		if mode == ReseedModeSeedFeature && methods != "pieces_hash" {
			t.Errorf("seed_feature 默认=%q，期望 pieces_hash（fingerprint 已随 §59.772 退役）", methods)
		}
	}
}
