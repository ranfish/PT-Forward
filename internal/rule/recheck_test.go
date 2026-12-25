package rule

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/ranfish/pt-forward/internal/model"
	"go.uber.org/zap"
	"gorm.io/gorm"
)

func newRecheckTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db := newActionTestDB(t)
	if err := db.AutoMigrate(&model.UnregisteredMark{}); err != nil {
		t.Fatalf("migrate marks: %v", err)
	}
	return db
}

// TestRuleDependsOnSiteDeletion §59.803: 依赖检测精确解析锚——
// JSON field 判定 / expr AST IdentifierNode 判定 / 字符串常量与成员属性不误判 /
// 非活跃 Expr 路径忽略 / 非 delete 不触发。
func TestRuleDependsOnSiteDeletion(t *testing.T) {
	cases := []struct {
		name string
		rule model.DeleteRule
		want bool
	}{
		{"json_unregistered", model.DeleteRule{Action: "delete", Conditions: `[{"field":"unregistered","operator":"equals","value":"true"}]`}, true},
		{"json_unregistered_msg", model.DeleteRule{Action: "delete", Conditions: `[{"field":"unregistered_msg","operator":"contains","value":"not registered"}]`}, true},
		{"json_other_field", model.DeleteRule{Action: "delete", Conditions: `[{"field":"site_name","operator":"equals","value":"x"}]`}, false},
		{"expr_unregistered", model.DeleteRule{Action: "delete", Type: "expr", Expr: `unregistered && site_name == "x"`}, true},
		{"expr_unregistered_msg", model.DeleteRule{Action: "delete", Type: "expr", Expr: `unregistered_msg contains "not found"`}, true},
		{"expr_string_literal_only", model.DeleteRule{Action: "delete", Type: "expr", Expr: `name == "unregistered"`}, false},
		{"expr_member_property_only", model.DeleteRule{Action: "delete", Type: "expr", Expr: `len(tags) > 0 && name contains "unregistered"`}, false},
		{"expr_inactive_when_expr_set", model.DeleteRule{Action: "delete", Type: "expr", Expr: `name == "x"`, Conditions: `[{"field":"unregistered","operator":"equals","value":"true"}]`}, false},
		{"json_fallback_when_expr_empty", model.DeleteRule{Action: "delete", Type: "expr", Expr: "", Conditions: `[{"field":"unregistered","operator":"equals","value":"true"}]`}, true},
		{"non_delete_action", model.DeleteRule{Action: "pause", Conditions: `[{"field":"unregistered","operator":"equals","value":"true"}]`}, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := RuleDependsOnSiteDeletion(&c.rule)
			if got != c.want {
				t.Errorf("RuleDependsOnSiteDeletion=%v want %v", got, c.want)
			}
			need := NeedsPreDeleteRecheck(&c.rule)
			wantNeed := c.want && c.rule.Action == "delete"
			if need != wantNeed {
				t.Errorf("NeedsPreDeleteRecheck=%v want %v", need, wantNeed)
			}
		})
	}
	if RuleDependsOnSiteDeletion(nil) || NeedsPreDeleteRecheck(nil) {
		t.Error("nil rule should not depend/recheck")
	}
}

type fakeTrackerGetter struct {
	msgs []model.TrackerMessage
	err  error
}

func (f *fakeTrackerGetter) GetTrackerMessagesAll(_ context.Context, _ string) ([]model.TrackerMessage, error) {
	return f.msgs, f.err
}

// TestPreDeleteRecheckTriState §59.803: 删前复核三态锚——
// 仍命中→Proceed；信号消失→清 mark+SignalGone；复合条件不再匹配→保留 mark+ConditionChanged；
// 查询失败→fail-closed QueryFailed；fnos 故障文案守卫→SignalGone。
func TestPreDeleteRecheckTriState(t *testing.T) {
	ctx := context.Background()
	baseRule := func() *model.DeleteRule {
		return &model.DeleteRule{ID: 1, Alias: "unr", Action: "delete",
			Conditions: `[{"field":"unregistered","operator":"equals","value":"true"}]`}
	}

	t.Run("still_present_proceed", func(t *testing.T) {
		db := newRecheckTestDB(t)
		db.Create(&model.UnregisteredMark{ClientUID: 1, InfoHash: "h1", Msg: "torrent not found", MarkedAt: time.Now().Add(-time.Minute)})
		r := NewPreDeleteRechecker(db, zap.NewNop())
		base := &Context{Unregistered: true, UnregisteredMsg: "torrent not found"}
		out := r.Recheck(ctx, &fakeTrackerGetter{msgs: []model.TrackerMessage{{Msg: "torrent not found"}}}, 1, "h1", baseRule(), base)
		if out.Status != RecheckProceed {
			t.Fatalf("status=%v want Proceed (%s)", out.Status, out.Reason)
		}
		var n int64
		db.Model(&model.UnregisteredMark{}).Count(&n)
		if n != 1 {
			t.Errorf("mark should remain, n=%d", n)
		}
	})

	t.Run("signal_gone_clears_mark", func(t *testing.T) {
		db := newRecheckTestDB(t)
		db.Create(&model.UnregisteredMark{ClientUID: 1, InfoHash: "h1", Msg: "torrent not found", MarkedAt: time.Now().Add(-time.Minute)})
		r := NewPreDeleteRechecker(db, zap.NewNop())
		base := &Context{Unregistered: true, UnregisteredMsg: "torrent not found"}
		out := r.Recheck(ctx, &fakeTrackerGetter{msgs: []model.TrackerMessage{{Msg: "Success"}}}, 1, "h1", baseRule(), base)
		if out.Status != RecheckSignalGone || !out.MarkCleared {
			t.Fatalf("status=%v cleared=%v reason=%s", out.Status, out.MarkCleared, out.Reason)
		}
		if base.Unregistered || base.UnregisteredMsg != "" {
			t.Errorf("base context should be cleared: %+v", base)
		}
		var n int64
		db.Model(&model.UnregisteredMark{}).Count(&n)
		if n != 0 {
			t.Errorf("mark should be cleared, n=%d", n)
		}
	})

	t.Run("guard_fault_marker_gone", func(t *testing.T) {
		db := newRecheckTestDB(t)
		db.Create(&model.UnregisteredMark{ClientUID: 1, InfoHash: "h1", Msg: "err torrent not registered with this tracker: redis timeout during torrent lookup", MarkedAt: time.Now().Add(-time.Minute)})
		r := NewPreDeleteRechecker(db, zap.NewNop())
		base := &Context{Unregistered: true, UnregisteredMsg: "err torrent not registered with this tracker: redis timeout during torrent lookup"}
		out := r.Recheck(ctx, &fakeTrackerGetter{msgs: []model.TrackerMessage{{Msg: base.UnregisteredMsg}}}, 1, "h1", baseRule(), base)
		if out.Status != RecheckSignalGone {
			t.Fatalf("fnos timeout should be guarded -> SignalGone, got %v", out.Status)
		}
	})

	t.Run("condition_changed_keeps_mark", func(t *testing.T) {
		db := newRecheckTestDB(t)
		db.Create(&model.UnregisteredMark{ClientUID: 1, InfoHash: "h1", Msg: "torrent not found", MarkedAt: time.Now().Add(-time.Minute)})
		r := NewPreDeleteRechecker(db, zap.NewNop())
		rule := &model.DeleteRule{ID: 1, Alias: "unr-msg", Action: "delete",
			Conditions: `[{"field":"unregistered","operator":"equals","value":"true"},{"field":"unregistered_msg","operator":"contains","value":"not found"}]`}
		base := &Context{Unregistered: true, UnregisteredMsg: "torrent not found"}
		out := r.Recheck(ctx, &fakeTrackerGetter{msgs: []model.TrackerMessage{{Msg: "torrent banned"}}}, 1, "h1", rule, base)
		if out.Status != RecheckConditionChanged {
			t.Fatalf("status=%v want ConditionChanged (%s)", out.Status, out.Reason)
		}
		var n int64
		db.Model(&model.UnregisteredMark{}).Count(&n)
		if n != 1 {
			t.Errorf("mark should remain on condition change, n=%d", n)
		}
		if !base.Unregistered {
			t.Error("base context should keep mark signal when condition changed")
		}
	})

	t.Run("query_failed_fail_closed", func(t *testing.T) {
		db := newRecheckTestDB(t)
		db.Create(&model.UnregisteredMark{ClientUID: 1, InfoHash: "h1", Msg: "torrent not found", MarkedAt: time.Now().Add(-time.Minute)})
		r := NewPreDeleteRechecker(db, zap.NewNop())
		base := &Context{Unregistered: true, UnregisteredMsg: "torrent not found"}
		out := r.Recheck(ctx, &fakeTrackerGetter{err: errors.New("timeout")}, 1, "h1", baseRule(), base)
		if out.Status != RecheckQueryFailed {
			t.Fatalf("status=%v want QueryFailed", out.Status)
		}
		if !base.Unregistered {
			t.Error("base context should be preserved on query failure")
		}
		var n int64
		db.Model(&model.UnregisteredMark{}).Count(&n)
		if n != 1 {
			t.Errorf("mark should remain on query failure, n=%d", n)
		}
	})

	t.Run("canceled_context_fail_closed", func(t *testing.T) {
		db := newRecheckTestDB(t)
		r := NewPreDeleteRechecker(db, zap.NewNop())
		base := &Context{Unregistered: true, UnregisteredMsg: "torrent not found"}
		cctx, cancel := context.WithCancel(ctx)
		cancel()
		out := r.Recheck(cctx, &fakeTrackerGetter{err: context.Canceled}, 1, "h1", baseRule(), base)
		if out.Status != RecheckQueryFailed {
			t.Fatalf("status=%v want QueryFailed", out.Status)
		}
	})

	t.Run("live_keyword_union_used", func(t *testing.T) {
		db := newRecheckTestDB(t)
		if err := db.Exec("CREATE TABLE system_settings (key TEXT PRIMARY KEY, value TEXT)").Error; err != nil {
			t.Fatalf("create settings: %v", err)
		}
		if err := db.Exec("INSERT INTO system_settings (key, value) VALUES ('seeding.unregistered_keywords', ?)",
			`["my-custom-deleted"]`).Error; err != nil {
			t.Fatalf("insert settings: %v", err)
		}
		db.Create(&model.UnregisteredMark{ClientUID: 1, InfoHash: "h1", Msg: "my-custom-deleted", MarkedAt: time.Now().Add(-time.Minute)})
		r := NewPreDeleteRechecker(db, zap.NewNop())
		base := &Context{Unregistered: true, UnregisteredMsg: "my-custom-deleted"}
		out := r.Recheck(ctx, &fakeTrackerGetter{msgs: []model.TrackerMessage{{Msg: "custom my-custom-deleted msg"}}}, 1, "h1", baseRule(), base)
		if out.Status != RecheckProceed {
			t.Fatalf("live custom keyword should trigger hit -> Proceed, got %v (%s)", out.Status, out.Reason)
		}
	})

	t.Run("expr_rule_rechecked", func(t *testing.T) {
		db := newRecheckTestDB(t)
		db.Create(&model.UnregisteredMark{ClientUID: 1, InfoHash: "h1", Msg: "torrent not found", MarkedAt: time.Now().Add(-time.Minute)})
		r := NewPreDeleteRechecker(db, zap.NewNop())
		rule := &model.DeleteRule{ID: 2, Alias: "expr-unr", Action: "delete", Type: "expr",
			Expr: `unregistered && unregistered_msg contains "not found"`}
		base := &Context{Unregistered: true, UnregisteredMsg: "torrent not found"}
		out := r.Recheck(ctx, &fakeTrackerGetter{msgs: []model.TrackerMessage{{Msg: "torrent banned"}}}, 1, "h1", rule, base)
		if out.Status != RecheckConditionChanged {
			t.Fatalf("expr rule condition changed should skip, got %v (%s)", out.Status, out.Reason)
		}
		out = r.Recheck(ctx, &fakeTrackerGetter{msgs: []model.TrackerMessage{{Msg: "torrent not found"}}}, 1, "h1", rule, base)
		if out.Status != RecheckProceed {
			t.Fatalf("expr rule still match should proceed, got %v (%s)", out.Status, out.Reason)
		}
	})
}

// TestActionExecutorPreDeleteRecheck §59.803: 下载域执行器三态集成锚——
// skip 不删且记录 result=skip；查询失败 fail-closed 且 result=fail；
// 非删种字段 delete 规则不触发复核（不调用 GetTrackerMessagesAll）。
func TestActionExecutorPreDeleteRecheck(t *testing.T) {
	ctx := context.Background()

	t.Run("skip_records_skip", func(t *testing.T) {
		db := newRecheckTestDB(t)
		db.Create(&model.UnregisteredMark{ClientUID: 5, InfoHash: "h1", Msg: "torrent not found", MarkedAt: time.Now().Add(-time.Minute)})
		e := NewActionExecutor(db, zap.NewNop())
		m := &mockClient{trackerMsgs: []model.TrackerMessage{{Msg: "Success"}}}
		rule := &model.DeleteRule{ID: 7, Alias: "unr", Action: "delete",
			Conditions: `[{"field":"unregistered","operator":"equals","value":"true"}]`}
		base := &Context{Unregistered: true, UnregisteredMsg: "torrent not found"}
		res, reason := e.ExecuteAction(ctx, ActionInput{Client: m, ClientUID: 5, InfoHash: "h1", Rule: rule, Context: base})
		if res != ActionResultSkip {
			t.Fatalf("res=%v want skip (reason=%s)", res, reason)
		}
		if len(m.deleteHashes) != 0 {
			t.Fatalf("skip must not delete, deleted=%v", m.deleteHashes)
		}
		var rec model.RuleExecution
		db.Last(&rec)
		if rec.Result != "skip" {
			t.Errorf("rule_executions.result=%q want skip", rec.Result)
		}
	})

	t.Run("query_fail_records_fail", func(t *testing.T) {
		db := newRecheckTestDB(t)
		db.Create(&model.UnregisteredMark{ClientUID: 5, InfoHash: "h1", Msg: "torrent not found", MarkedAt: time.Now().Add(-time.Minute)})
		e := NewActionExecutor(db, zap.NewNop())
		m := (&mockClient{}).WithFail("tracker_messages", errors.New("timeout"))
		rule := &model.DeleteRule{ID: 8, Alias: "unr", Action: "delete",
			Conditions: `[{"field":"unregistered","operator":"equals","value":"true"}]`}
		base := &Context{Unregistered: true, UnregisteredMsg: "torrent not found"}
		res, _ := e.ExecuteAction(ctx, ActionInput{Client: m, ClientUID: 5, InfoHash: "h1", Rule: rule, Context: base})
		if res != ActionResultFail {
			t.Fatalf("res=%v want fail", res)
		}
		if len(m.deleteHashes) != 0 {
			t.Fatalf("fail-closed must not delete, deleted=%v", m.deleteHashes)
		}
		var rec model.RuleExecution
		db.Last(&rec)
		if rec.Result != "fail" {
			t.Errorf("rule_executions.result=%q want fail", rec.Result)
		}
	})

	t.Run("non_dependent_delete_executes", func(t *testing.T) {
		db := newRecheckTestDB(t)
		e := NewActionExecutor(db, zap.NewNop())
		m := &mockClient{trackerMsgs: nil}
		rule := &model.DeleteRule{ID: 9, Alias: "site", Action: "delete",
			Conditions: `[{"field":"site_name","operator":"equals","value":"x"}]`}
		res, reason := e.ExecuteAction(ctx, ActionInput{Client: m, ClientUID: 5, InfoHash: "h1", Rule: rule, Context: &Context{SiteName: "x"}})
		if res != ActionResultOK {
			t.Fatalf("res=%v want ok (reason=%s)", res, reason)
		}
		if len(m.deleteHashes) != 1 {
			t.Fatalf("delete should execute once, got %v", m.deleteHashes)
		}
		if m.trackerLookups != 0 {
			t.Errorf("non-dependent delete should not query tracker messages, lookups=%d", m.trackerLookups)
		}
	})

	t.Run("pause_not_rechecked", func(t *testing.T) {
		db := newRecheckTestDB(t)
		db.Create(&model.UnregisteredMark{ClientUID: 5, InfoHash: "h1", Msg: "torrent not found", MarkedAt: time.Now().Add(-time.Minute)})
		e := NewActionExecutor(db, zap.NewNop())
		m := &mockClient{}
		rule := &model.DeleteRule{ID: 11, Alias: "pause-unr", Action: "pause",
			Conditions: `[{"field":"unregistered","operator":"equals","value":"true"}]`}
		base := &Context{Unregistered: true, UnregisteredMsg: "torrent not found"}
		res, reason := e.ExecuteAction(ctx, ActionInput{Client: m, ClientUID: 5, InfoHash: "h1", Rule: rule, Context: base})
		if res != ActionResultOK {
			t.Fatalf("pause should execute ok, res=%v reason=%s", res, reason)
		}
		if m.trackerLookups != 0 {
			t.Errorf("pause must not trigger tracker recheck, lookups=%d", m.trackerLookups)
		}
		if len(m.pauseHashes) != 1 {
			t.Errorf("pause should be called once, got %v", m.pauseHashes)
		}
	})

	t.Run("still_present_deletes", func(t *testing.T) {
		db := newRecheckTestDB(t)
		db.Create(&model.UnregisteredMark{ClientUID: 5, InfoHash: "h1", Msg: "torrent not found", MarkedAt: time.Now().Add(-time.Minute)})
		e := NewActionExecutor(db, zap.NewNop())
		m := &mockClient{trackerMsgs: []model.TrackerMessage{{Msg: "torrent not found"}}}
		rule := &model.DeleteRule{ID: 10, Alias: "unr", Action: "delete",
			Conditions: `[{"field":"unregistered","operator":"equals","value":"true"}]`}
		base := &Context{Unregistered: true, UnregisteredMsg: "torrent not found"}
		res, reason := e.ExecuteAction(ctx, ActionInput{Client: m, ClientUID: 5, InfoHash: "h1", Rule: rule, Context: base})
		if res != ActionResultOK {
			t.Fatalf("res=%v want ok (reason=%s)", res, reason)
		}
		if len(m.deleteHashes) != 1 {
			t.Fatalf("delete should execute once, got %v", m.deleteHashes)
		}
	})
}
