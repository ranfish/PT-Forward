package seeding

import (
	"context"
	"testing"
	"time"

	"go.uber.org/zap"

	"github.com/ranfish/pt-forward/internal/model"
)

// §59.670 刀2 锚：刷流域限速门实态化 + 解除执行 + 解除评估循环。
//
// 实态门语义（两域统一）：只看现状（下载器实态）·不看 LastActionBy 簿记。

// 锚①：executeRuleLimitSpeed 实态门（LastActionBy 门退役）。
// 覆盖：已限同值 skip / 已限异值重发（值变更传播——顺修既有缺陷）/
// 未限执行 / LastActionBy 值变更后仍按实态判定（簿记不再是判据）。
func TestExecuteRuleLimitSpeed_RealityGate(t *testing.T) {
	db := setupEngineTestDBAll(t)
	e := NewEngine(db, zap.NewNop())
	ctx := context.Background()

	mkRec := func(lastActionBy string) *model.SeedingTorrentRecord {
		return &model.SeedingTorrentRecord{ID: 101, ClientUID: 1, InfoHash: "h1", SiteName: "s1", Status: model.SeedingStatusSeeding, LastActionBy: lastActionBy}
	}
	rule := &model.DeleteRule{ID: 601, Alias: "lg", Action: "limit_speed", LimitSpeedBytes: 1048576}
	mkEC := func(uploadLimit int64) *evaluateContext {
		return &evaluateContext{
			client:     &mockDownloaderClient{},
			torrentMap: map[string]*model.TorrentInfo{"h1": {Hash: "h1", UploadLimit: uploadLimit}},
		}
	}

	// ① 已限同值 → skip（无 RPC）
	ec := mkEC(1048576)
	mc := ec.client.(*mockDownloaderClient)
	res := &EvaluateResult{}
	e.executeRuleLimitSpeed(ctx, mkRec("limit_speed:lg"), ec, rule, res)
	if len(mc.uploadLimits) != 0 || res.Limited != 0 {
		t.Errorf("① 同值应 skip: rpc=%v limited=%d", mc.uploadLimits, res.Limited)
	}

	// ② 已限异值（值变更 512KB→规则 1MB）→ 重发（LastActionBy 仍=别名——
	// 旧门在此场景 skip·值变更不传播=既有缺陷·实态门顺修）
	ec = mkEC(512000)
	mc = ec.client.(*mockDownloaderClient)
	res = &EvaluateResult{}
	e.executeRuleLimitSpeed(ctx, mkRec("limit_speed:lg"), ec, rule, res)
	if mc.uploadLimits["h1"] != 1048576 || res.Limited != 1 {
		t.Errorf("② 值变更应重发: rpc=%v limited=%d", mc.uploadLimits["h1"], res.Limited)
	}

	// ③ 未限 → 执行
	ec = mkEC(0)
	mc = ec.client.(*mockDownloaderClient)
	res = &EvaluateResult{}
	e.executeRuleLimitSpeed(ctx, mkRec(""), ec, rule, res)
	if mc.uploadLimits["h1"] != 1048576 || res.Limited != 1 {
		t.Errorf("③ 未限应执行: rpc=%v limited=%d", mc.uploadLimits["h1"], res.Limited)
	}

	// ④ KB 归一：tr 整除损失（1500000 规则 vs 1499136 实态读回）→ 同 KB skip
	ruleKB := &model.DeleteRule{ID: 602, Alias: "lgkb", Action: "limit_speed", LimitSpeedBytes: 1500000}
	ec = mkEC(1499136)
	mc = ec.client.(*mockDownloaderClient)
	res = &EvaluateResult{}
	e.executeRuleLimitSpeed(ctx, mkRec(""), ec, ruleKB, res)
	if len(mc.uploadLimits) != 0 || res.Limited != 0 {
		t.Errorf("④ KB 归一应 skip: rpc=%v limited=%d", mc.uploadLimits, res.Limited)
	}
}

// 锚②：executeRuleRelease（解除执行——实态门+计数+LastActionBy 可观测）。
func TestExecuteRuleRelease(t *testing.T) {
	db := setupEngineTestDBAll(t)
	e := NewEngine(db, zap.NewNop())
	ctx := context.Background()

	rec := &model.SeedingTorrentRecord{ID: 102, ClientUID: 1, InfoHash: "h1", SiteName: "s1", Status: model.SeedingStatusSeeding, LastActionBy: "limit_speed:lg"}
	db.Create(rec)
	rule := &model.DeleteRule{ID: 603, Alias: "lg", Action: "limit_speed", LimitSpeedBytes: 1048576}

	// ① 实态被限 → Clear+计数+LastActionBy=clear_limit:别名
	ec := &evaluateContext{
		client:     &mockDownloaderClient{},
		torrentMap: map[string]*model.TorrentInfo{"h1": {Hash: "h1", UploadLimit: 512000}},
	}
	mc := ec.client.(*mockDownloaderClient)
	res := &EvaluateResult{}
	e.executeRuleRelease(ctx, rec, ec.torrentMap["h1"], ec, rule, res)
	if len(mc.clears) != 1 || res.Released != 1 {
		t.Fatalf("① 应清+计数: clears=%v released=%d", mc.clears, res.Released)
	}
	var after model.SeedingTorrentRecord
	db.First(&after, rec.ID)
	if after.LastActionBy != "clear_limit:lg" {
		t.Errorf("① LastActionBy = %q, want clear_limit:lg（可观测）", after.LastActionBy)
	}

	// ② 实态未限 → skip（无 RPC·无计数·无状态写）
	rec2 := &model.SeedingTorrentRecord{ID: 103, ClientUID: 1, InfoHash: "h2", SiteName: "s1", Status: model.SeedingStatusSeeding}
	ec2 := &evaluateContext{
		client:     &mockDownloaderClient{},
		torrentMap: map[string]*model.TorrentInfo{"h2": {Hash: "h2", UploadLimit: 0}},
	}
	mc2 := ec2.client.(*mockDownloaderClient)
	res2 := &EvaluateResult{}
	e.executeRuleRelease(ctx, rec2, ec2.torrentMap["h2"], ec2, rule, res2)
	if len(mc2.clears) != 0 || res2.Released != 0 {
		t.Errorf("② 未限应 skip: clears=%v released=%d", mc2.clears, res2.Released)
	}

	// ③ 解后再限不死锁：LastActionBy=clear_limit:lg + trigger 再命中 →
	// 实态门按「未限」放行 → 再限（第一轮死锁担忧的实态门消除验证）
	rec3 := &model.SeedingTorrentRecord{ID: 104, ClientUID: 1, InfoHash: "h3", SiteName: "s1", Status: model.SeedingStatusSeeding, LastActionBy: "clear_limit:lg"}
	ec3 := &evaluateContext{
		client:     &mockDownloaderClient{},
		torrentMap: map[string]*model.TorrentInfo{"h3": {Hash: "h3", UploadLimit: 0}},
	}
	mc3 := ec3.client.(*mockDownloaderClient)
	res3 := &EvaluateResult{}
	e.executeRuleLimitSpeed(ctx, rec3, ec3, rule, res3)
	if mc3.uploadLimits["h3"] != 1048576 || res3.Limited != 1 {
		t.Errorf("③ 解后再限应放行: rpc=%v limited=%d", mc3.uploadLimits["h3"], res3.Limited)
	}

	// ④ RPC 失败 → Errors++ 不写状态
	rec4 := &model.SeedingTorrentRecord{ID: 105, ClientUID: 1, InfoHash: "h4", SiteName: "s1", Status: model.SeedingStatusSeeding}
	ec4 := &evaluateContext{
		client:     &mockDownloaderClient{clearErr: context.DeadlineExceeded},
		torrentMap: map[string]*model.TorrentInfo{"h4": {Hash: "h4", UploadLimit: 512000}},
	}
	res4 := &EvaluateResult{}
	e.executeRuleRelease(ctx, rec4, ec4.torrentMap["h4"], ec4, rule, res4)
	if res4.Errors != 1 || res4.Released != 0 {
		t.Errorf("④ 失败应 Errors++: errors=%d released=%d", res4.Errors, res4.Released)
	}
}

// 锚③：evaluateReleasesPhase（解除评估循环——trigger 已中过滤+分派边界）。
func TestEvaluateReleasesPhase(t *testing.T) {
	db := setupEngineTestDBAll(t)
	e := NewEngine(db, zap.NewNop())
	ctx := context.Background()

	now := time.Now()
	// 规则族：限速+解除规则（seeder<3 解除）·delete 规则带解除条件（不参与——分派边界）
	tr := &taskRuleGroup{rules: []model.DeleteRule{
		{ID: 701, Alias: "rl", Action: "limit_speed", LimitSpeedBytes: 1048576,
			ReleaseConditions: `[{"field":"seeder","operator":"smaller","value":"3"}]`, ReleaseLogic: "or", FitTime: 0},
		{ID: 702, Alias: "del", Action: "delete",
			ReleaseConditions: `[{"field":"seeder","operator":"smaller","value":"3"}]`},
	}}

	recs := []model.SeedingTorrentRecord{
		{ID: 201, ClientUID: 1, InfoHash: "h1", SiteName: "s1", Status: model.SeedingStatusSeeding},   // 未 trigger+条件命中 → 解
		{ID: 202, ClientUID: 1, InfoHash: "h5", SiteName: "s1", Status: model.SeedingStatusSeeding},   // trigger 已中 → 不评估
	}
	ec := &evaluateContext{
		client: &mockDownloaderClient{},
		torrentMap: map[string]*model.TorrentInfo{
			"h1": {Hash: "h1", NumComplete: 2, UploadLimit: 512000},
			"h5": {Hash: "h5", NumComplete: 2, UploadLimit: 512000},
		},
		records: recs,
	}
	mc := ec.client.(*mockDownloaderClient)
	res := &EvaluateResult{}
	matches := []RuleMatch{{Rule: tr.rules[0], Records: []model.SeedingTorrentRecord{recs[1]}}} // h5 trigger 已中

	e.evaluateReleasesPhase(ctx, ec, tr, recs, matches, false, res, now)

	if len(mc.clears) != 1 || mc.clears[0] != "h1" {
		t.Errorf("仅 h1 应被解（h5 trigger 已中不评估）·实得 %v", mc.clears)
	}
	if res.Released != 1 {
		t.Errorf("Released 应=1·实得 %d", res.Released)
	}
}
