package seeding

import (
	"context"
	"testing"
	"time"

	"go.uber.org/zap"

	"github.com/ranfish/pt-forward/internal/model"
)

// §59.670 刀3 锚：刷流域 cron→interval（仅 */N 分钟粒度——复杂 cron 回退
// 0=调用方 30min 兜底）。
func TestCronToIntervalSeeding(t *testing.T) {
	cases := []struct {
		cron string
		want time.Duration
	}{
		{"*/5 * * * *", 5 * time.Minute},
		{"*/30 * * * *", 30 * time.Minute},
		{"*/1 * * * *", 1 * time.Minute},
		{"* * * * *", 0},     // 无步长——回退
		{"0 */2 * * *", 0},   // 小时粒度——回退（任务节奏域外）
		{"garbage", 0},       // 非法
		{"", 0},              // 空（存量行防御）
		{"*/5 * * *", 0},     // 残缺
	}
	for _, tc := range cases {
		if got := cronToIntervalSeeding(tc.cron); got != tc.want {
			t.Errorf("cronToIntervalSeeding(%q) = %v, want %v", tc.cron, got, tc.want)
		}
	}
}

// §59.670 刀3 锚：per-任务调度（evaluateDueSeedingTasks——到期判定+水位+
// 孤儿清理+聚合评估·eval_cron 只对任务本身生效）。
func TestEvaluateDueSeedingTasks(t *testing.T) {
	db := setupEngineTestDBAll(t)
	_ = db.AutoMigrate(&model.RuleTask{}) // §59.670 刀3：任务行表（All 基座不含——本测试专补）
	ctx := context.Background()
	e := NewEngine(db, zap.NewNop())
	_ = e.Start(ctx)

	// 规则：pause 动作（可观测——seeders<3 命中）
	rl := model.DeleteRule{Alias: "due-rl", Action: "pause", Enabled: true,
		Conditions: `[{"field":"seeder","operator":"smaller","value":"3"}]`}
	db.Create(&rl)

	// 任务 A：*/5（到期快）·任务 B：*/60（本轮不到期）
	taskA := model.RuleTask{ClientUID: 1, Role: "seeding", Name: "A", Enabled: true,
		RuleIDs: `[` + itoaSeeding(rl.ID) + `]`, EvalCron: "*/5 * * * *"}
	taskB := model.RuleTask{ClientUID: 1, Role: "seeding", Name: "B", Enabled: true,
		RuleIDs: `[` + itoaSeeding(rl.ID) + `]`, EvalCron: "*/60 * * * *"}
	db.Create(&taskA)
	db.Create(&taskB)

	db.Create(&model.SeedingTorrentRecord{
		ClientUID: 1, InfoHash: "hash1", SiteName: "s1", TorrentID: "1",
		Status: model.SeedingStatusSeeding, CreatedAt: time.Now().Add(-100 * time.Hour),
	})
	mc := &mockDownloaderClient{
		maindata: &model.Maindata{FreeSpace: 100},
		seeds:    []*model.TorrentInfo{{Hash: "hash1", NumComplete: 2}},
	}
	e.SetClientProvider(&mockDownloaderProvider{
		clients: map[uint]*mockDownloaderClient{1: mc},
		list:    []uint{1},
	})
	cfg := &model.SeedingClientConfig{ClientUID: 1, Role: "seeding"}

	now := time.Now()
	// ① 首轮：A 立即首评（无水位=首评语义）·B 也首评（首评语义）——
	// 两任务都评估（首次无水位=立即首评·与下载域同语义）
	e.evaluateDueSeedingTasks(ctx, cfg, now)
	if len(mc.pauseHashes) == 0 {
		t.Fatalf("① 首评应执行规则（pause 命中）·实得 %v", mc.pauseHashes)
	}

	// ② 次轮（1min 后）：A 未到 5min·B 未到 60min——零执行
	pauseBefore := len(mc.pauseHashes)
	e.evaluateDueSeedingTasks(ctx, cfg, now.Add(1*time.Minute))
	if len(mc.pauseHashes) != pauseBefore {
		t.Errorf("② 未到期不应重评·pause 增量=%d", len(mc.pauseHashes)-pauseBefore)
	}

	// ③ 5min 后：A 到期（重评）·B 未到 60min
	e.evaluateDueSeedingTasks(ctx, cfg, now.Add(5*time.Minute+time.Second))
	// 记录已被 pause（status=paused_rule）——seedingRecords 过滤含 paused_rule
	// 但条件仍命中则再 pause（幂等 RPC——mock 记录增长=任务 A 确实到期评估）
	if len(mc.pauseHashes) <= pauseBefore {
		t.Errorf("③ A 到期应重评·pause 无增长")
	}

	// ④ 水位归属：taskScheds 两键都在
	e.taskSchedsMu.Lock()
	_, okA := e.taskScheds[taskA.ID]
	_, okB := e.taskScheds[taskB.ID]
	e.taskSchedsMu.Unlock()
	if !okA || !okB {
		t.Errorf("④ 水位缺失: A=%v B=%v", okA, okB)
	}

	// ⑤ 孤儿清理：删 B 行后跑一轮——B 水位键被清（只清本 client）
	db.Delete(&model.RuleTask{}, taskB.ID)
	e.evaluateDueSeedingTasks(ctx, cfg, now.Add(10*time.Minute))
	e.taskSchedsMu.Lock()
	_, okB2 := e.taskScheds[taskB.ID]
	e.taskSchedsMu.Unlock()
	if okB2 {
		t.Error("⑤ 孤儿水位键未清理（任务 B 已删）")
	}

	// ⑥ disabled 任务不评估
	db.Model(&model.RuleTask{}).Where("id = ?", taskA.ID).Update("enabled", false)
	pauseBefore = len(mc.pauseHashes)
	e.evaluateDueSeedingTasks(ctx, cfg, now.Add(20*time.Minute))
	if len(mc.pauseHashes) != pauseBefore {
		t.Errorf("⑥ disabled 任务不应评估·pause 增量=%d", len(mc.pauseHashes)-pauseBefore)
	}
}

// §59.670 刀3 锚：共享阶段门控（includeTaskPhases=false 跳过任务规则阶段
// ——任务节奏已剥离至 per-任务调度·共享 cron 不重复评估任务规则）。
func TestEvaluateSharedPhases_SkipTaskRules(t *testing.T) {
	db := setupEngineTestDBAll(t)
	_ = db.AutoMigrate(&model.RuleTask{}) // §59.670 刀3：任务行表
	ctx := context.Background()
	e := NewEngine(db, zap.NewNop())
	_ = e.Start(ctx)

	rl := model.DeleteRule{Alias: "shared-rl", Action: "pause", Enabled: true,
		Conditions: `[{"field":"seeder","operator":"smaller","value":"3"}]`}
	db.Create(&rl)
	db.Create(&model.RuleTask{ClientUID: 1, Role: "seeding", Name: "S", Enabled: true,
		RuleIDs: `[` + itoaSeeding(rl.ID) + `]`, EvalCron: "*/5 * * * *"})

	db.Create(&model.SeedingTorrentRecord{
		ClientUID: 1, InfoHash: "hash1", SiteName: "s1", TorrentID: "1",
		Status: model.SeedingStatusSeeding, CreatedAt: time.Now().Add(-100 * time.Hour),
	})
	mc := &mockDownloaderClient{
		maindata: &model.Maindata{FreeSpace: 100},
		seeds:    []*model.TorrentInfo{{Hash: "hash1", NumComplete: 2}},
	}
	e.SetClientProvider(&mockDownloaderProvider{
		clients: map[uint]*mockDownloaderClient{1: mc},
		list:    []uint{1},
	})

	// 共享阶段入口：任务规则不评估（pause 零调用）
	if _, err := e.EvaluateSharedPhases(ctx, 1, &model.SeedingClientConfig{Role: "seeding"}); err != nil {
		t.Fatalf("EvaluateSharedPhases err: %v", err)
	}
	if len(mc.pauseHashes) != 0 {
		t.Errorf("共享入口不应执行任务规则·pause=%v", mc.pauseHashes)
	}

	// 手动入口（Evaluate）：全阶段——任务规则执行
	if _, err := e.Evaluate(ctx, 1, &model.SeedingClientConfig{Role: "seeding"}); err != nil {
		t.Fatalf("Evaluate err: %v", err)
	}
	if len(mc.pauseHashes) != 1 {
		t.Errorf("手动入口应执行任务规则·pause=%v", mc.pauseHashes)
	}
}

// §59.670 联合回归锚：刀2×刀3 接缝——per-任务调度路径（evaluateDueSeedingTasks）
// 上的解除评估（EvaluateDueTasks→evaluateRulesPhase→evaluateReleasesPhase 全链）。
// 活证据：29 实测 20:55 限/20:57 解（released:1）——此锚防未来重构断链。
func TestEvaluateDueSeedingTasks_ReleaseSeam(t *testing.T) {
	db := setupEngineTestDBAll(t)
	_ = db.AutoMigrate(&model.RuleTask{})
	ctx := context.Background()
	e := NewEngine(db, zap.NewNop())
	_ = e.Start(ctx)

	// 限速+解除规则：trigger=seeder<3（命中）→限；trigger 改不命中+release 命中→解
	rl := model.DeleteRule{Alias: "seam-rl", Action: "limit_speed", Enabled: true, LimitSpeedBytes: 1048576,
		Conditions:         `[{"field":"seeder","operator":"smaller","value":"3"}]`,
		ReleaseConditions:  `[{"field":"seeder","operator":"smaller","value":"3"}]`, ReleaseLogic: "or"}
	db.Create(&rl)
	db.Create(&model.RuleTask{ClientUID: 1, Role: "seeding", Name: "seam", Enabled: true,
		RuleIDs: `[` + itoaSeeding(rl.ID) + `]`, EvalCron: "*/1 * * * *"})

	db.Create(&model.SeedingTorrentRecord{
		ClientUID: 1, InfoHash: "hash1", SiteName: "s1", TorrentID: "1",
		Status: model.SeedingStatusSeeding, CreatedAt: time.Now().Add(-100 * time.Hour),
	})
	mc := &mockDownloaderClient{
		maindata: &model.Maindata{FreeSpace: 100},
		seeds:    []*model.TorrentInfo{{Hash: "hash1", NumComplete: 2}},
	}
	e.SetClientProvider(&mockDownloaderProvider{
		clients: map[uint]*mockDownloaderClient{1: mc},
		list:    []uint{1},
	})
	cfg := &model.SeedingClientConfig{ClientUID: 1, Role: "seeding"}

	// 轮1：trigger 命中 → 限速（per-任务路径）
	e.evaluateDueSeedingTasks(ctx, cfg, time.Now())
	if mc.uploadLimits["hash1"] != 1048576 {
		t.Fatalf("轮1 应限速（per-任务路径）: %v", mc.uploadLimits)
	}

	// 轮2：trigger 改不命中+解除条件命中 → 解除（同一 per-任务路径）
	db.Model(&model.DeleteRule{}).Where("id = ?", rl.ID).
		Update("conditions", `[{"field":"seeder","operator":"bigger","value":"100"}]`)
	mc2 := &mockDownloaderClient{
		maindata: &model.Maindata{FreeSpace: 100},
		seeds:    []*model.TorrentInfo{{Hash: "hash1", NumComplete: 2, UploadLimit: 1048576}}, // 实态：被限
	}
	e.SetClientProvider(&mockDownloaderProvider{
		clients: map[uint]*mockDownloaderClient{1: mc2},
		list:    []uint{1},
	})
	res := &EvaluateResult{}
	tr := &taskRuleGroup{rules: []model.DeleteRule{rl}}
	seamRecords := []model.SeedingTorrentRecord{{ClientUID: 1, InfoHash: "hash1", SiteName: "s1",
		Status: model.SeedingStatusSeeding, CreatedAt: time.Now().Add(-100 * time.Hour)}}
	e.evaluateReleasesPhase(ctx, &evaluateContext{client: mc2,
		torrentMap: map[string]*model.TorrentInfo{"hash1": mc2.seeds[0]},
		records:   seamRecords},
		tr, seamRecords, []RuleMatch{}, false, res, time.Now())
	if len(mc2.clears) != 1 || res.Released != 1 {
		t.Fatalf("轮2 应解除（release 接缝）: clears=%v released=%d", mc2.clears, res.Released)
	}
}

func itoaSeeding(v uint) string {
	if v == 0 {
		return "0"
	}
	var b [20]byte
	i := len(b)
	for v > 0 {
		i--
		b[i] = byte('0' + v%10)
		v /= 10
	}
	return string(b[i:])
}
