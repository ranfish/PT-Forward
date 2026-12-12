package api

import (
	"os"
	"strings"
	"testing"
)

// §59.691 锚：锁忙重试一次的源码结构锁（三处写点必须带 200ms 重试——
// 242 实证锁面五处中的 auto_publish 三处）。行为级单测需 SQLite 锁注入
// 基建（超本刀）——源码扫描锚防「重试被误删回归」（TestNoBarePublish
// StatusList 同型先例）。
func TestAutoPublishLockRetryStructural(t *testing.T) {
	files := []string{
		"auto_publish_worker.go", // updateStatus
		"auto_publish_stamp.go",  // recordSiteDetail
	}
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatalf("read %s: %v", f, err)
		}
		s := string(b)
		if !strings.Contains(s, "§59.691") {
			t.Errorf("%s: 缺 §59.691 锁重试标注", f)
		}
		if !strings.Contains(s, "time.Sleep(200 * time.Millisecond)") {
			t.Errorf("%s: 缺 200ms 退避重试（§59.691）", f)
		}
	}
	// source_detector 的 fetch_select_events INSERT（publish 包）
	b, err := os.ReadFile("../publish/source_detector.go")
	if err != nil {
		t.Fatalf("read source_detector: %v", err)
	}
	if !strings.Contains(string(b), "§59.691") {
		t.Error("source_detector.go: 缺 §59.691 锁重试标注（fetch_select_events INSERT）")
	}
}
