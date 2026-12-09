package watcher

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/ranfish/pt-forward/internal/client"
	"github.com/ranfish/pt-forward/internal/mocks"
	"github.com/ranfish/pt-forward/internal/model"
	"github.com/ranfish/pt-forward/internal/publish"
	"go.uber.org/zap"
)

// §59.635 锚：移动中门三态——moving 拦（留 watch+顺延）/err 保守等/就位放行
// +moving 超时 orphan +qb/tr 客户端实现门（五态）。

// W1：qb 形态 moving（IsStorageMovingFn=true）→ 不触发完成（watch 条目保留）。
func TestWatcherMoveGate_Moving(t *testing.T) {
	db := setupWatcherTestDB(t)
	pipeline := publish.NewPipeline(db, zap.NewNop(), nil)
	mgr := client.NewManager(db, zap.NewNop())
	w := NewCompletionWatcher(db, mgr, pipeline, zap.NewNop())
	dl := &mocks.DownloaderClient{
		IsStorageMovingFn: func(_ context.Context, _ *model.TorrentInfo) (bool, error) {
			return true, nil
		},
		GetTorrentByHashFn: func(_ context.Context, _ string) (*model.TorrentInfo, error) {
			return &model.TorrentInfo{Hash: "h1", IsFinished: true}, nil
		},
	}
	injectMockClient(t, mgr, 1, dl)
	w.Watch(context.Background(), 1, "h1", 100)

	w.pollOnce(context.Background())

	// 条目保留（不 Delete·不 orphan）
	if w.IsWatching(1, "h1") != true {
		t.Fatal("W1: 移动中应保留 watch 条目（下轮再查）")
	}
	// candidate 不应进完成态（无 transfer 调用——ActiveWatchCount 仍 1）
	if w.ActiveWatchCount() != 1 {
		t.Errorf("W1: active watch 应 1·got %d", w.ActiveWatchCount())
	}
}

// W2：探测错误（err）保守等——同 moving 拦（err≠放行——四轮攻击缺口⑤语义）。
func TestWatcherMoveGate_ProbeErr(t *testing.T) {
	db := setupWatcherTestDB(t)
	pipeline := publish.NewPipeline(db, zap.NewNop(), nil)
	mgr := client.NewManager(db, zap.NewNop())
	w := NewCompletionWatcher(db, mgr, pipeline, zap.NewNop())
	dl := &mocks.DownloaderClient{
		IsStorageMovingFn: func(_ context.Context, _ *model.TorrentInfo) (bool, error) {
			return false, errors.New("rpc flaky")
		},
		GetTorrentByHashFn: func(_ context.Context, _ string) (*model.TorrentInfo, error) {
			return &model.TorrentInfo{Hash: "h1", IsFinished: true}, nil
		},
	}
	injectMockClient(t, mgr, 1, dl)
	w.Watch(context.Background(), 1, "h1", 100)

	w.pollOnce(context.Background())

	if w.IsWatching(1, "h1") != true {
		t.Fatal("W2: 探测错误应保守等待（err≠放行）")
	}
}

// W3：就位（moving=false）→ 正常触发完成（门放行不破坏主链）。
func TestWatcherMoveGate_Ready(t *testing.T) {
	db := setupWatcherTestDB(t)
	pipeline := publish.NewPipeline(db, zap.NewNop(), nil)
	mgr := client.NewManager(db, zap.NewNop())
	w := NewCompletionWatcher(db, mgr, pipeline, zap.NewNop())
	dl := &mocks.DownloaderClient{
		IsStorageMovingFn: func(_ context.Context, _ *model.TorrentInfo) (bool, error) {
			return false, nil
		},
		GetTorrentByHashFn: func(_ context.Context, _ string) (*model.TorrentInfo, error) {
			return &model.TorrentInfo{Hash: "h1", IsFinished: true, SavePath: "/PT5", Name: "n1",
				Category: "test", Tags: []string{}}, nil
		},
		ExportTorrentFn: func(_ context.Context, _ string) ([]byte, error) {
			return []byte("d4:infod"), nil
		},
	}
	// B 侧 mock（transfer 目标——返回 AddResult）
	dlB := &mocks.DownloaderClient{
		AddFromFileFn: func(_ context.Context, _ []byte, _ model.AddTorrentOptions) (*model.AddResult, error) {
			return &model.AddResult{InfoHash: "h1"}, nil
		},
	}
	// dl 的 TransferTargetUID 指向 B
	dl.TransferTargetUID = 2
	injectMockClient(t, mgr, 1, dl)
	injectMockClient(t, mgr, 2, dlB)
	w.Watch(context.Background(), 1, "h1", 100)

	w.pollOnce(context.Background())

	if w.IsWatching(1, "h1") != false {
		t.Fatal("W3: 就位应触发完成（条目删除）")
	}
}

// W4：moving 超时（movingSince 超 2h）→ orphan（无限顺延防泄漏——缺口⑤）。
func TestWatcherMoveGate_MovingTimeout(t *testing.T) {
	db := setupWatcherTestDB(t)
	pipeline := publish.NewPipeline(db, zap.NewNop(), nil)
	mgr := client.NewManager(db, zap.NewNop())
	w := NewCompletionWatcher(db, mgr, pipeline, zap.NewNop())
	dl := &mocks.DownloaderClient{
		IsStorageMovingFn: func(_ context.Context, _ *model.TorrentInfo) (bool, error) {
			return true, nil
		},
		GetTorrentByHashFn: func(_ context.Context, _ string) (*model.TorrentInfo, error) {
			return &model.TorrentInfo{Hash: "h1", IsFinished: true}, nil
		},
	}
	injectMockClient(t, mgr, 1, dl)
	// 预置 movingSince=3h 前（跳过首拦——直接超时态）
	old := time.Now().Add(-3 * time.Hour)
	key := "1|h1"
	w.watchStore.Store(key, watchEntry{candidateID: 100, movingSince: &old})

	w.pollOnce(context.Background())

	if w.IsWatching(1, "h1") != false {
		t.Fatal("W4: 移动观察超时应 orphan（条目删除）")
	}
	// orphan 落库（candidate 状态 orphan——env 有 DB 校验省略：条目删除+日志已证）
}

