package db

// §59.832 锚：RetryOnce 三态（首成零重试/首错重试成/两错返二错）
// + 退避注入计数 + policy 矩阵消费面结构锁。

import (
	"errors"
	"os"
	"strings"
	"testing"
	"time"
)

func TestRetryOnce(t *testing.T) {
	// ① 首次成功零重试零退避
	calls, sleeps := 0, 0
	err := retryOnceWith(func() error { calls++; return nil },
		func(time.Duration) { sleeps++ })
	if err != nil || calls != 1 || sleeps != 0 {
		t.Errorf("① 首成应零重试: err=%v calls=%d sleeps=%d", err, calls, sleeps)
	}

	// ② 首错重试成功：两次调用一次退避，返回 nil
	calls, sleeps = 0, 0
	err = retryOnceWith(func() error {
		calls++
		if calls == 1 {
			return errors.New("busy")
		}
		return nil
	},
		func(time.Duration) { sleeps++ })
	if err != nil || calls != 2 || sleeps != 1 {
		t.Errorf("② 首错重试应成: err=%v calls=%d sleeps=%d", err, calls, sleeps)
	}

	// ③ 两错：返回第二次错误，共两次调用一次退避
	calls, sleeps = 0, 0
	first, second := errors.New("first"), errors.New("second")
	got := retryOnceWith(func() error {
		calls++
		if calls == 1 {
			return first
		}
		return second
	},
		func(time.Duration) { sleeps++ })
	if !errors.Is(got, second) || calls != 2 || sleeps != 1 {
		t.Errorf("③ 两错应返二错: got=%v calls=%d sleeps=%d", got, calls, sleeps)
	}
}

func TestRetryOnce_PolicyStructural(t *testing.T) {
	// §59.832 policy 矩阵结构锁：五个收敛消费面 + 一个新接线面在场
	// （防 RetryOnce 调用被误删——§59.691 结构锚的语义后继）。
	files := map[string]string{
		"../api/auto_publish_worker.go":                  "updateStatus",
		"../api/auto_publish_stamp.go":                   "recordSiteDetail",
		"../api/seed_fetch.go":                           "fetch 链刷列",
		"../api/publish_torrents_handler_seed_detail.go": "编辑链刷列",
		"../publish/source_detector.go":                  "fetch_select_events",
		"../publish/executor.go":                         "publish persist（新接线）",
	}
	for f, what := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatalf("read %s: %v", f, err)
		}
		if !strings.Contains(string(b), "RetryOnce(") {
			t.Errorf("%s: 缺 RetryOnce 调用（%s·§59.832 刀B 收敛面）", f, what)
		}
	}
}
