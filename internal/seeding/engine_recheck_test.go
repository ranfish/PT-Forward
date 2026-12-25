package seeding

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/ranfish/pt-forward/internal/model"
	"github.com/ranfish/pt-forward/internal/patrol"
	rul "github.com/ranfish/pt-forward/internal/rule"
	"go.uber.org/zap"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func newEngineRecheckEnv(t *testing.T, msgs []model.TrackerMessage, trackerErr error, ruleConditions string) (*Engine, *gorm.DB, *model.SeedingTorrentRecord, *evaluateContext, *model.DeleteRule) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(t.TempDir()+"/recheck.db"), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := db.AutoMigrate(&model.SeedingTorrentRecord{}, &model.RuleExecution{}, &model.UnregisteredMark{}, &model.TorrentTraffic{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	e := &Engine{
		db:              db,
		logger:          zap.NewNop(),
		patrol:          patrol.NewService(db, zap.NewNop()),
		fitTimer:        NewFitTimer(),
		releaseFitTimer: NewFitTimer(),
	}
	rec := &model.SeedingTorrentRecord{
		ClientUID: 1, InfoHash: "h1", SiteName: "s", Status: model.SeedingStatusSeeding,
		Unregistered: true, UnregisteredMsg: "torrent not found",
	}
	if err := db.Create(rec).Error; err != nil {
		t.Fatalf("create rec: %v", err)
	}
	db.Create(&model.UnregisteredMark{ClientUID: 1, InfoHash: "h1", Msg: "torrent not found", MarkedAt: time.Now().Add(-time.Minute)})

	ti := &model.TorrentInfo{Name: "n", Hash: "h1", SavePath: "/p", Uploaded: 1}
	mc := &mockDownloaderClient{trackerMsgs: msgs, trackerErr: trackerErr, seeds: []*model.TorrentInfo{ti}}
	ec := &evaluateContext{
		clientUID:  1,
		client:     mc,
		records:    []model.SeedingTorrentRecord{*rec},
		torrents:   []*model.TorrentInfo{ti},
		torrentMap: map[string]*model.TorrentInfo{"h1": ti},
	}
	rule := &model.DeleteRule{ID: 1, Alias: "unr", Action: "delete", Conditions: ruleConditions}
	return e, db, rec, ec, rule
}

// TestExecuteRuleDeleteRecheckTriState §59.803: 刷流域删前复核三态——
// skip 不改计数/不设 delete_failed/记录 result=skip 且清 mark 同步内存；
// fail-closed 不删保留 mark 记录 result=fail；仍命中正常删除计数 Deleted=1。
func TestExecuteRuleDeleteRecheckTriState(t *testing.T) {
	ctx := context.Background()
	cond := `[{"field":"unregistered","operator":"equals","value":"true"}]`

	t.Run("skip_signal_gone", func(t *testing.T) {
		e, db, rec, ec, rule := newEngineRecheckEnv(t, []model.TrackerMessage{{Msg: "Success"}}, nil, cond)
		base := &rul.Context{Unregistered: true, UnregisteredMsg: "torrent not found"}
		result := &EvaluateResult{}
		e.executeRuleAction(ctx, rec, ec.torrentMap["h1"], ec, rule, nil, result, base)
		if result.Deleted != 0 || result.Errors != 0 {
			t.Fatalf("skip should not count deleted/errors, got %+v", result)
		}
		var execRec model.RuleExecution
		db.Last(&execRec)
		if execRec.Result != "skip" {
			t.Errorf("rule execution result=%q want skip", execRec.Result)
		}
		var marks int64
		db.Model(&model.UnregisteredMark{}).Count(&marks)
		if marks != 0 {
			t.Errorf("mark should be cleared on signal gone, got %d", marks)
		}
		var dbRec model.SeedingTorrentRecord
		db.First(&dbRec, rec.ID)
		if dbRec.Status != model.SeedingStatusSeeding {
			t.Errorf("record status should remain seeding, got %s", dbRec.Status)
		}
		if ec.records[0].Unregistered || ec.records[0].UnregisteredMsg != "" {
			t.Errorf("in-memory record should be cleared, got %+v", ec.records[0])
		}
	})

	t.Run("skip_condition_changed_keeps_mark", func(t *testing.T) {
		e, db, rec, ec, rule := newEngineRecheckEnv(t, []model.TrackerMessage{{Msg: "torrent banned"}}, nil,
			`[{"field":"unregistered","operator":"equals","value":"true"},{"field":"unregistered_msg","operator":"contains","value":"not found"}]`)
		base := &rul.Context{Unregistered: true, UnregisteredMsg: "torrent not found"}
		result := &EvaluateResult{}
		e.executeRuleAction(ctx, rec, ec.torrentMap["h1"], ec, rule, nil, result, base)
		if result.Deleted != 0 || result.Errors != 0 {
			t.Fatalf("condition changed should skip without counters, got %+v", result)
		}
		var execRec model.RuleExecution
		db.Last(&execRec)
		if execRec.Result != "skip" {
			t.Errorf("rule execution result=%q want skip", execRec.Result)
		}
		var marks int64
		db.Model(&model.UnregisteredMark{}).Count(&marks)
		if marks != 1 {
			t.Errorf("mark should be kept on condition changed, got %d", marks)
		}
	})

	t.Run("fail_closed_query_error", func(t *testing.T) {
		e, db, rec, ec, rule := newEngineRecheckEnv(t, nil, errors.New("timeout"), cond)
		base := &rul.Context{Unregistered: true, UnregisteredMsg: "torrent not found"}
		result := &EvaluateResult{}
		e.executeRuleAction(ctx, rec, ec.torrentMap["h1"], ec, rule, nil, result, base)
		if result.Deleted != 0 || result.Errors != 1 {
			t.Fatalf("query failure should count error not delete, got %+v", result)
		}
		var execRec model.RuleExecution
		db.Last(&execRec)
		if execRec.Result != "fail" {
			t.Errorf("rule execution result=%q want fail", execRec.Result)
		}
		if !strings.Contains(execRec.Reason, "pre-delete recheck query failed") {
			t.Errorf("fail reason should carry recheck failure, got %q", execRec.Reason)
		}
		var marks int64
		db.Model(&model.UnregisteredMark{}).Count(&marks)
		if marks != 1 {
			t.Errorf("mark should be kept on query failure, got %d", marks)
		}
		var dbRec model.SeedingTorrentRecord
		db.First(&dbRec, rec.ID)
		if dbRec.Status != model.SeedingStatusSeeding {
			t.Errorf("query failure must not mark delete_failed, got %s", dbRec.Status)
		}
	})

	t.Run("proceed_still_registered_deletes", func(t *testing.T) {
		e, db, rec, ec, rule := newEngineRecheckEnv(t, []model.TrackerMessage{{Msg: "torrent not found"}}, nil, cond)
		base := &rul.Context{Unregistered: true, UnregisteredMsg: "torrent not found"}
		result := &EvaluateResult{}
		e.executeRuleAction(ctx, rec, ec.torrentMap["h1"], ec, rule, nil, result, base)
		if result.Deleted != 1 || result.Errors != 0 {
			t.Fatalf("still present should delete, got %+v", result)
		}
		var execRec model.RuleExecution
		db.Last(&execRec)
		if execRec.Result != "ok" {
			t.Errorf("rule execution result=%q want ok", execRec.Result)
		}
	})
}
