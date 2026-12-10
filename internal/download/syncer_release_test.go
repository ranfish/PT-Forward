package download

import (
	"context"
	"testing"
	"time"

	"go.uber.org/zap"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/ranfish/pt-forward/internal/model"
	"github.com/ranfish/pt-forward/internal/rule"
)

// releaseMockClient §59.670 刀2 测试桩（嵌入接口+覆写 Clear——
// mockEvalClient 同款模式）。
type releaseMockClient struct {
	model.DownloaderClient
	id     uint
	clears []string
}

func (m *releaseMockClient) GetID() uint         { return m.id }
func (m *releaseMockClient) GetName() string     { return "release-mock" }
func (m *releaseMockClient) ClearUploadLimit(_ context.Context, hash string) error {
	m.clears = append(m.clears, hash)
	return nil
}

// §59.670 刀2 锚：下载域解除评估循环（evaluateTaskReleases）。
//
// 覆盖：①解除条件命中+实态被限 → Clear RPC+clear_upload_limit 记录
// ②实态未限 → skip 无 RPC 无记录 ③条件不命中 → 不进 active 集
// ④FitTime 门槛（防闪跳——首轮 MarkMatched 等待不执行）
// ⑤trigger 已中（matchedSet 占位）→ 不评估解除（首中即停管辖权）。
func TestEvaluateTaskReleases(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(t.TempDir()+"/release.db"), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := db.AutoMigrate(&model.RuleExecution{}, &model.DownloadTask{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	mkSyncer := func() *Syncer {
		return &Syncer{
			db:              db,
			logger:          zap.NewNop(),
			fitTimer:        rule.NewFitTimer(),
			releaseFitTimer: rule.NewFitTimer(),
		}
	}
	mkCtx := func(hash string, seeders int) *rule.Context {
		return &rule.Context{InfoHash: hash, NumComplete: seeders}
	}
	mkTorrents := func() ([]*model.TorrentInfo, map[string]*model.TorrentInfo) {
		torrents := []*model.TorrentInfo{
			{Hash: "h1", Name: "t1", UploadLimit: 512000}, // 被限+条件命中 → 清
			{Hash: "h2", Name: "t2", UploadLimit: 0},      // 未限+条件命中 → skip
			{Hash: "h3", Name: "t3", UploadLimit: 512000}, // 被限+条件不命中 → 不评估
			{Hash: "h4", Name: "t4", UploadLimit: 512000}, // 被限+条件命中+trigger 已中 → 不评估
		}
		m := make(map[string]*model.TorrentInfo, len(torrents))
		for _, ti := range torrents {
			m[ti.Hash] = ti
		}
		return torrents, m
	}
	task := &model.RuleTask{ID: 9001, Name: "T"}

	// ①-③ FitTime=0（无门槛直执行）
	rl := &model.DeleteRule{ID: 501, Alias: "rl", Action: "limit_speed", LimitSpeedBytes: 1048576,
		ReleaseConditions: `[{"field":"seeder","operator":"smaller","value":"3"}]`, ReleaseLogic: "or"}
	s := mkSyncer()
	scopedCtx := []*rule.Context{mkCtx("h1", 2), mkCtx("h2", 2), mkCtx("h3", 10), mkCtx("h4", 2)}
	torrents, torrentMap := mkTorrents()
	matchedSet := map[string]*model.DeleteRule{"h4": {ID: 502}} // h4 被 trigger 规则管辖
	mc := &releaseMockClient{id: 7}
	releases := s.evaluateTaskReleases(context.Background(), mc, task, []*model.DeleteRule{rl}, scopedCtx, matchedSet, torrentMap, torrents, time.Now())

	if len(mc.clears) != 1 || mc.clears[0] != "h1" {
		t.Errorf("① 仅 h1 应被清（实态被限+条件命中）·实得 %v", mc.clears)
	}
	// active 集=条件命中的 trigger-未中种子（h1+h2——含被 skip 的 h2：
	// releaseFitTimer 的 ClearUnmatched 判据口径）
	if len(releases[501]) != 2 || !releases[501]["h1"] || !releases[501]["h2"] {
		t.Errorf("② active 集应含 h1/h2·实得 %v", releases[501])
	}
	if _, ok := releases[501]["h3"]; ok {
		t.Error("③ h3 条件不命中不应进 active 集")
	}
	if _, ok := releases[501]["h4"]; ok {
		t.Error("⑤ h4 trigger 已中不应进 active 集（首中即停管辖权）")
	}
	// 记录：clear_upload_limit 恰 1 行（h1——h2 被实态门 skip 无记录）
	var n int64
	db.Model(&model.RuleExecution{}).Where("rule_id = ? AND action = ?", 501, "clear_upload_limit").Count(&n)
	if n != 1 {
		t.Errorf("clear_upload_limit 记录应=1·实得 %d", n)
	}

	// ④ FitTime 门槛：首轮 MarkMatched 等待（不执行）
	s2 := mkSyncer()
	rlFit := &model.DeleteRule{ID: 503, Alias: "rlf", Action: "limit_speed", LimitSpeedBytes: 1048576,
		ReleaseConditions: `[{"field":"seeder","operator":"smaller","value":"3"}]`, FitTime: 100}
	mc2 := &releaseMockClient{id: 7}
	scopedCtx2 := []*rule.Context{mkCtx("h1", 2)}
	torrents2, torrentMap2 := mkTorrents()
	s2.evaluateTaskReleases(context.Background(), mc2, task, []*model.DeleteRule{rlFit}, scopedCtx2, map[string]*model.DeleteRule{}, torrentMap2, torrents2, time.Now())
	if len(mc2.clears) != 0 {
		t.Errorf("④ FitTime 首轮应等待不执行·实得 clears=%v", mc2.clears)
	}
	// 条件持续命中（同 now+200s）→ 达门槛 → 执行
	s2.evaluateTaskReleases(context.Background(), mc2, task, []*model.DeleteRule{rlFit}, scopedCtx2, map[string]*model.DeleteRule{}, torrentMap2, torrents2, time.Now().Add(200*time.Second))
	if len(mc2.clears) != 1 {
		t.Errorf("④b 门槛达到后应执行·实得 clears=%v", mc2.clears)
	}
}
