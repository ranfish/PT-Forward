package reseed

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/ranfish/pt-forward/internal/model"
	"go.uber.org/zap"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// §59.639 锚：僵尸态修复——①取消 ctx 下 failMatch 仍落库（Finalize 形态）
// ②启动恢复僵尸（injecting→failed）。

func newZombieTestEnv(t *testing.T) (*Engine, *gorm.DB) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(t.TempDir()+"/zombie.db"), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := db.AutoMigrate(&model.ReseedMatch{}, &model.ReseedTask{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	e := NewEngine(db, zap.NewNop())
	return e, db
}

func seedInjectingMatch(t *testing.T, db *gorm.DB) *model.ReseedMatch {
	t.Helper()
	// 簇键唯一（UNIQUE client+source_site+source_tid+target_site+target_tid
	// ——多颗种子需不同 tid）
	tid := fmt.Sprintf("t%d", time.Now().UnixNano()%100000)
	m := &model.ReseedMatch{
		ClientUID: 1, SourceSite: "A站", SourceTorrentID: "111" + tid,
		SourceInfoHash: "aa111" + tid, TargetSite: "B站", TargetTorrentID: "222" + tid,
		MatchMethod: "hash", Confidence: 1.0, Status: model.MatchStatusInjecting,
	}
	if err := db.Create(m).Error; err != nil {
		t.Fatalf("seed: %v", err)
	}
	return m
}

// Z1（修①核心）：取消 ctx 下 failMatch 仍落库（原 :328 静默跳过=僵尸根因）。
func TestZombie_FailMatchUnderCanceledCtx(t *testing.T) {
	e, db := newZombieTestEnv(t)
	m := seedInjectingMatch(t, db)

	// 构造已取消的 ctx（模拟注入中途进程关闭）
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	_ = e.failMatch(ctx, m, "注入种子到下载器失败: RPC 超时")

	var reloaded model.ReseedMatch
	db.First(&reloaded, m.ID)
	if reloaded.Status != model.MatchStatusFailed {
		t.Errorf("Z1: 取消 ctx 下 failMatch 仍应落库 failed·got %q（原静默跳过=僵尸）", reloaded.Status)
	}
	if reloaded.FailReason == "" {
		t.Error("Z1: fail_reason 应有值")
	}
}

// Z2（修②核心）：启动恢复僵尸（injecting→failed+原因+重试面接手）。
func TestZombie_RecoverStaleInjecting(t *testing.T) {
	e, db := newZombieTestEnv(t)
	m1 := seedInjectingMatch(t, db)
	m2 := seedInjectingMatch(t, db)

	e.recoverStaleInjecting()

	for _, m := range []*model.ReseedMatch{m1, m2} {
		var reloaded model.ReseedMatch
		db.First(&reloaded, m.ID)
		if reloaded.Status != model.MatchStatusFailed {
			t.Errorf("Z2: 启动应恢复 injecting→failed·got %q", reloaded.Status)
		}
		if reloaded.FailReason != "进程重启中断注入" {
			t.Errorf("Z2: 恢复原因应标注·got %q", reloaded.FailReason)
		}
		if reloaded.NextRetryAt == nil || reloaded.NextRetryAt.Before(time.Now()) {
			t.Error("Z2: next_retry_at 应为近期值（重试面接手）")
		}
	}
}

// Z3（零误伤边界）：非 injecting 态不被触碰。
func TestZombie_RecoverNoFalsePositive(t *testing.T) {
	e, db := newZombieTestEnv(t)
	injected := &model.ReseedMatch{
		ClientUID: 1, SourceSite: "A", SourceTorrentID: "1", SourceInfoHash: "h1",
		TargetSite: "B", TargetTorrentID: "2", MatchMethod: "hash", Confidence: 1.0,
		Status: model.MatchStatusInjected,
	}
	db.Create(injected)

	e.recoverStaleInjecting()

	var reloaded model.ReseedMatch
	db.First(&reloaded, injected.ID)
	if reloaded.Status != model.MatchStatusInjected {
		t.Errorf("Z3: injected 态不应被触碰·got %q", reloaded.Status)
	}
}
