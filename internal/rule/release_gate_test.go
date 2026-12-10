package rule

import (
	"context"
	"testing"
	"time"

	"go.uber.org/zap"

	"github.com/ranfish/pt-forward/internal/model"
)

// §59.670 刀2 锚：限速方向实态门（targetStateReached 的 limit_speed/
// upload_limit 扩展——原「律二自收敛不设门」因无实态数据·刀1 UploadLimit 补上）。
//
// 门语义：已限同值（KB 归一）→ skip 不执行不落记录；未限/异值/无判据 → 执行。
// KB 归一吸收 tr 整除损失（1500000B→tr 存 1464KB→读回 1499136B≠1500000B
// 但同 KB→skip·防无限重发循环）。
func TestActionExecutor_LimitRealityGate(t *testing.T) {
	db := newActionTestDB(t)
	e := NewActionExecutor(db, zap.NewNop())
	ctx := context.Background()
	countExecs := func(ruleID uint) int64 {
		var n int64
		db.Model(&model.RuleExecution{}).Where("rule_id = ?", ruleID).Count(&n)
		return n
	}
	limitTi := func(hash string, uploadLimit int64) *model.TorrentInfo {
		return &model.TorrentInfo{Hash: hash, UploadLimit: uploadLimit}
	}

	cases := []struct {
		name       string
		ruleID     uint
		action     string
		params     string
		limitField int64
		current    int64 // 实态（0=未限）
		wantSkip   bool
	}{
		{"同值_skip", 201, "limit_speed", "", 1048576, 1048576, true},
		{"未限_执行", 202, "limit_speed", "", 1048576, 0, false},
		{"异值_执行", 203, "limit_speed", "", 1048576, 512000, false},
		{"KB归一_skip", 204, "limit_speed", "", 1500000, 1499136, true}, // tr 整除损失：1500000→存1464KB→读回1499136·同KB→skip
		{"upload_limit_同值_skip", 205, "upload_limit", `{"limit_bytes_per_sec":1048576}`, 0, 1048576, true},
		{"upload_limit_未限_执行", 206, "upload_limit", `{"limit_bytes_per_sec":1048576}`, 0, 0, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m := &mockClient{}
			r := &model.DeleteRule{ID: tc.ruleID, Alias: "lg", Action: tc.action, ActionParams: tc.params, LimitSpeedBytes: tc.limitField}
			ok, reason := e.Execute(ctx, ActionInput{Client: m, InfoHash: "h1", Rule: r,
				AllTorrents: []*model.TorrentInfo{limitTi("h1", tc.current)}})
			if tc.wantSkip {
				// skip：ok=true + 无 RPC + 无记录
				if !ok || len(m.uploadLimits) != 0 || countExecs(tc.ruleID) != 0 {
					t.Errorf("skip 失败: ok=%v reason=%s rpc=%d execs=%d", ok, reason, len(m.uploadLimits), countExecs(tc.ruleID))
				}
			} else {
				if !ok || m.uploadLimits["h1"] == 0 || countExecs(tc.ruleID) != 1 {
					t.Errorf("执行失败: ok=%v reason=%s rpc=%v execs=%d", ok, reason, m.uploadLimits["h1"], countExecs(tc.ruleID))
				}
			}
		})
	}

	// 无判据放行（§59.652 哲学：AllTorrents nil → 门不拦）
	m := &mockClient{}
	r := &model.DeleteRule{ID: 299, Alias: "lg-nil", Action: "limit_speed", LimitSpeedBytes: 1048576}
	ok, _ := e.Execute(ctx, ActionInput{Client: m, InfoHash: "h1", Rule: r, AllTorrents: nil})
	if !ok || m.uploadLimits["h1"] != 1048576 || countExecs(299) != 1 {
		t.Errorf("无判据放行失败: ok=%v rpc=%v", ok, m.uploadLimits["h1"])
	}
}

// §59.670 刀2 锚：解除方向执行（ExecuteRelease——实态门+分派边界+记录标签）。
func TestActionExecutor_ExecuteRelease(t *testing.T) {
	db := newActionTestDB(t)
	e := NewActionExecutor(db, zap.NewNop())
	ctx := context.Background()
	countReleaseExecs := func(ruleID uint) int64 {
		var n int64
		db.Model(&model.RuleExecution{}).Where("rule_id = ? AND action = ?", ruleID, "clear_upload_limit").Count(&n)
		return n
	}
	limitTi := func(hash string, uploadLimit int64) *model.TorrentInfo {
		return &model.TorrentInfo{Hash: hash, UploadLimit: uploadLimit}
	}

	// ① 实态被限 → Clear RPC + 记录（action=clear_upload_limit）
	m := &mockClient{}
	r := &model.DeleteRule{ID: 301, Alias: "rl1", Action: "limit_speed", LimitSpeedBytes: 1048576}
	ok, reason := e.ExecuteRelease(ctx, ActionInput{Client: m, InfoHash: "h1", Rule: r,
		AllTorrents: []*model.TorrentInfo{limitTi("h1", 512000)}})
	if !ok || len(m.clears) != 1 || countReleaseExecs(301) != 1 {
		t.Errorf("① 执行失败: ok=%v reason=%s clears=%d execs=%d", ok, reason, len(m.clears), countReleaseExecs(301))
	}

	// ② 实态未限 → skip（无 RPC·无记录——防冗余）
	m = &mockClient{}
	r = &model.DeleteRule{ID: 302, Alias: "rl2", Action: "limit_speed", LimitSpeedBytes: 1048576}
	ok, _ = e.ExecuteRelease(ctx, ActionInput{Client: m, InfoHash: "h1", Rule: r,
		AllTorrents: []*model.TorrentInfo{limitTi("h1", 0)}})
	if !ok || len(m.clears) != 0 || countReleaseExecs(302) != 0 {
		t.Errorf("② skip 失败: ok=%v clears=%d execs=%d", ok, len(m.clears), countReleaseExecs(302))
	}

	// ③ 无判据放行（AllTorrents nil → 假设可能被限·发 Clear）
	m = &mockClient{}
	r = &model.DeleteRule{ID: 303, Alias: "rl3", Action: "upload_limit", ActionParams: `{"limit_bytes_per_sec":1048576}`}
	ok, _ = e.ExecuteRelease(ctx, ActionInput{Client: m, InfoHash: "h1", Rule: r, AllTorrents: nil})
	if !ok || len(m.clears) != 1 {
		t.Errorf("③ 无判据放行失败: ok=%v clears=%d", ok, len(m.clears))
	}

	// ④ 分派边界：非限速动作（Q3 定案——对等指令只配对出现）
	m = &mockClient{}
	r = &model.DeleteRule{ID: 304, Alias: "rl4", Action: "delete"}
	ok, reason = e.ExecuteRelease(ctx, ActionInput{Client: m, InfoHash: "h1", Rule: r,
		AllTorrents: []*model.TorrentInfo{limitTi("h1", 512000)}})
	if ok || len(m.clears) != 0 {
		t.Errorf("④ 边界失败: ok=%v（应 false）reason=%s", ok, reason)
	}
}

// §59.670 刀2 锚：解除条件判定（MatchReleaseRule——or/and/空/非法回退）。
func TestMatchReleaseRule(t *testing.T) {
	// 上下文：seeder=2 / uploadSpeed=200KB（flat 字段——fieldValue 直读）
	mkCtx := func() *Context {
		return &Context{NumComplete: 2, UploadSpeed: 204800}
	}

	cases := []struct {
		name  string
		conds string
		logic string
		want  bool
	}{
		{"or_任一命中", `[{"field":"seeder","operator":"smaller","value":"3"}]`, "or", true},
		{"or_全不命中", `[{"field":"seeder","operator":"bigger","value":"3"}]`, "or", false},
		{"and_全命中", `[{"field":"seeder","operator":"smaller","value":"3"},{"field":"uploadSpeed","operator":"smaller","value":"512000"}]`, "and", true},
		{"and_部分命中", `[{"field":"seeder","operator":"smaller","value":"3"},{"field":"uploadSpeed","operator":"bigger","value":"512000"}]`, "and", false},
		{"空条件_false", "", "or", false},
		{"逻辑空_回退or", `[{"field":"seeder","operator":"smaller","value":"3"}]`, "", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := &model.DeleteRule{ReleaseConditions: tc.conds, ReleaseLogic: tc.logic}
			if got := MatchReleaseRule(mkCtx(), r); got != tc.want {
				t.Errorf("MatchReleaseRule = %v, want %v", got, tc.want)
			}
		})
	}
}

// §59.670 刀2 锚：RemoveRule 精确清（⑥——原 Remove(hash) 清全部规则计时）。
func TestFitTimer_RemoveRule(t *testing.T) {
	ft := NewFitTimer()
	now := time.Now()

	ft.MarkMatched(1, "h1", now)
	ft.MarkMatched(2, "h1", now) // 同 hash 两规则

	ft.RemoveRule(1, "h1") // 只清规则 1

	if ft.GetMatchedAt(2, "h1") == nil {
		t.Fatalf("规则 2 计时被误清（RemoveRule 应只清 rule 1）")
	}
	if !ft.IsFit(2, "h1", 100, now.Add(200*time.Second)) {
		t.Errorf("规则 2 计时被误清（RemoveRule 应只清 rule 1）")
	}
	ft.RemoveRule(2, "h1")
	if ft.GetMatchedAt(2, "h1") != nil {
		t.Errorf("规则 2 计时未被清除")
	}
}
