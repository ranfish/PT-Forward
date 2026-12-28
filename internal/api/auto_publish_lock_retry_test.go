package api

import (
	"os"
	"strings"
	"testing"
)

// §59.691 锚：锁忙重试一次的源码结构锁（三处写点必须带重试——242 实证
// 锁面五处中的 auto_publish 三处）。行为级单测需 SQLite 锁注入基建（超
// 本刀）——源码扫描锚防「重试被误删回归」（TestNoBarePublishStatusList
// 同型先例）。
// §59.832 刀B：重试收敛为 dbpkg.RetryOnce 单点（§59.653/§59.691 五处
// 手写同款）——锚语义后继：字面量 time.Sleep(200ms) 断言改为 RetryOnce
// 调用断言（行为等价收敛·退避时长由 retry_test 锚定）。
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
		if !strings.Contains(s, "dbpkg.RetryOnce(") {
			t.Errorf("%s: 缺 dbpkg.RetryOnce 重试调用（§59.691→§59.832 刀B 收敛）", f)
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
	if !strings.Contains(string(b), "dbpkg.RetryOnce(") {
		t.Error("source_detector.go: 缺 dbpkg.RetryOnce 重试调用（§59.832 刀B）")
	}
}
