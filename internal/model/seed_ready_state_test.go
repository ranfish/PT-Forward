package model

import "testing"

// §59.752/V-1926-02: SeedReadyState 表驱动单测落位 model 包（原只在
// pusher 消费方测试——model 包单独跑测时不可见）。
func TestSeedReadyState(t *testing.T) {
	ready := []string{"uploading", "stalledUP", "forcedUP", "pausedUP", "stoppedUP"}
	for _, s := range ready {
		if !SeedReadyState(s) {
			t.Errorf("%q 应为 seed-ready", s)
		}
	}
	notReady := []string{
		"checkingUP", "checkingDL", "checkingResumeData", // 校验中结果未知
		"error", "missingFiles", "moving",
		"queuedUP", "queuedDL", "unknown", "",
	}
	for _, s := range notReady {
		if SeedReadyState(s) {
			t.Errorf("%q 不应为 seed-ready", s)
		}
	}
}
