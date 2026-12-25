package patrol

import (
	"context"
	"testing"
	"time"

	"github.com/ranfish/pt-forward/internal/model"
	"go.uber.org/zap"
)

// TestClearMarkIfUnchanged §59.803: 安全清 mark 并发/快照锚——
// ①msg 快照一致且 marked_at <= 复核开始 → 删除 ②msg 不一致（并发新 mark）→ 不删
// ③marked_at 晚于复核开始（复核期间被重新标记）→ 不删。
func TestClearMarkIfUnchanged(t *testing.T) {
	db := newPatrolTestDB(t)
	svc := NewService(db, zap.NewNop())
	ctx := context.Background()
	old := time.Now().Add(-time.Minute)
	now := time.Now()

	db.Create(&model.UnregisteredMark{ClientUID: 1, InfoHash: "hash-a", Msg: "torrent not found", Tracker: "t", MarkedAt: old})

	// ② msg 快照不一致 → 不删
	cleared, err := svc.ClearMarkIfUnchanged(ctx, 1, "hash-a", "other msg", now)
	if err != nil || cleared {
		t.Fatalf("msg mismatch should not clear, cleared=%v err=%v", cleared, err)
	}

	// ③ marked_at 晚于 before → 不删
	cleared, err = svc.ClearMarkIfUnchanged(ctx, 1, "hash-a", "torrent not found", old.Add(-time.Second))
	if err != nil || cleared {
		t.Fatalf("fresh mark should not clear, cleared=%v err=%v", cleared, err)
	}

	// ① 命中快照 → 删除
	cleared, err = svc.ClearMarkIfUnchanged(ctx, 1, "HASH-A", "torrent not found", now)
	if err != nil || !cleared {
		t.Fatalf("unchanged mark should clear, cleared=%v err=%v", cleared, err)
	}
	var n int64
	db.Model(&model.UnregisteredMark{}).Where("client_uid = ? AND info_hash = ?", 1, "hash-a").Count(&n)
	if n != 0 {
		t.Fatalf("mark should be gone, n=%d", n)
	}
}

// TestHitTrackerMessagesGuardBoundary §59.803: 故障守卫边界——
// 精确片段屏蔽；仅含关键词的真实删种文案仍命中。
func TestHitTrackerMessagesGuardBoundary(t *testing.T) {
	kws := DefaultKeywords
	if HitKeyword("err torrent not registered with this tracker: redis timeout during torrent lookup", kws) {
		t.Error("fnos lookup timeout should be guarded")
	}
	if !HitKeyword("err torrent not registered with this tracker: no such torrent", kws) {
		t.Error("genuine not registered should hit")
	}
	if HitKeyword("redis timeout during torrent lookup", kws) {
		t.Error("lookup timeout alone should not hit")
	}
}

// TestPureKeywordPathAnchors §59.803: TR/qB 双路径纯关键词锚——
// TR matchFromTorrentMap 混合 Success+删除消息仍标记；fnos 故障文案守卫不标记；
// qB confirmBatch/fullScanBatch 同样对混合消息标记（Success 不再构成聚合门）。
func TestPureKeywordPathAnchors(t *testing.T) {
	ctx := context.Background()
	kws := DefaultKeywords

	t.Run("tr_path", func(t *testing.T) {
		s, db := newPatrolTestService(t)
		tmap := map[string]*model.TorrentInfo{
			"tr-mixed": {Hash: "tr-mixed", TrackerMsgs: []model.TrackerMessage{
				{URL: "https://tracker.qingwa.pro/announce", Msg: "Success"},
				{URL: "https://tracker.qingwapt.com/announce", Msg: "torrent not registered with this tracker"},
			}},
			"tr-fnos": {Hash: "tr-fnos", TrackerMsgs: []model.TrackerMessage{
				{URL: "https://t.example.com/announce", Msg: "err torrent not registered with this tracker: redis timeout during torrent lookup"},
			}},
			"tr-ok": {Hash: "tr-ok", TrackerMsgs: []model.TrackerMessage{
				{URL: "https://t.example.com/announce", Msg: "Success"},
			}},
		}
		s.matchFromTorrentMap(ctx, 1, tmap, kws, map[string]bool{})
		count := func(h string) int64 {
			var n int64
			db.Model(&model.UnregisteredMark{}).Where("client_uid = ? AND info_hash = ?", 1, h).Count(&n)
			return n
		}
		if count("tr-mixed") != 1 {
			t.Error("TR mixed Success+deleted should mark")
		}
		if count("tr-fnos") != 0 {
			t.Error("TR fnos lookup timeout should be guarded")
		}
		if count("tr-ok") != 0 {
			t.Error("TR all Success should not mark")
		}
	})

	t.Run("qb_confirm_batch", func(t *testing.T) {
		s, db := newPatrolTestService(t)
		mock := &patrolMockClient{msgs: map[string][]model.TrackerMessage{
			"qb-mixed": {
				{URL: "https://tracker.qingwa.pro/announce", Msg: "Success"},
				{URL: "https://tracker.qingwapt.com/announce", Msg: "torrent not registered with this tracker"},
			},
			"qb-fnos": {{URL: "https://t.example.com/announce", Msg: "err torrent not registered with this tracker: redis timeout during torrent lookup"}},
		}}
		s.confirmBatch(ctx, 1, mock, []string{"qb-mixed", "qb-fnos"}, kws)
		var nMixed, nFnos int64
		db.Model(&model.UnregisteredMark{}).Where("client_uid = ? AND info_hash = ?", 1, "qb-mixed").Count(&nMixed)
		db.Model(&model.UnregisteredMark{}).Where("client_uid = ? AND info_hash = ?", 1, "qb-fnos").Count(&nFnos)
		if nMixed != 1 {
			t.Errorf("qB confirm mixed should mark, rows=%d", nMixed)
		}
		if nFnos != 0 {
			t.Errorf("qB confirm fnos timeout should not mark, rows=%d", nFnos)
		}
	})

	t.Run("qb_full_scan_batch", func(t *testing.T) {
		s, db := newPatrolTestService(t)
		mock := &patrolMockClient{msgs: map[string][]model.TrackerMessage{
			"qb-scan": {
				{URL: "https://tracker.qingwa.pro/announce", Msg: "Success"},
				{URL: "https://tracker.qingwapt.org/announce", Msg: "torrent not registered with this tracker"},
			},
		}}
		s.fullScanBatch(ctx, 2, mock, []string{"qb-scan"}, kws)
		var n int64
		db.Model(&model.UnregisteredMark{}).Where("client_uid = ? AND info_hash = ?", 2, "qb-scan").Count(&n)
		if n != 1 {
			t.Errorf("qB full scan mixed should mark, rows=%d", n)
		}
	})
}
