package client

import (
	"context"
	"testing"

	"github.com/ranfish/pt-forward/internal/client/qbittorrent"
	"github.com/ranfish/pt-forward/internal/model"

	"go.uber.org/zap"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"
)

// §59.651 锚：池自愈+测试激活——掉池补入/幂等。

func newSelfHealEnv(t *testing.T) (*Manager, *gorm.DB) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(t.TempDir()+"/heal.db"), &gorm.Config{
		Logger: gormlogger.Discard,
	})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := model.AutoMigrate(db); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return NewManager(db, zap.NewNop()), db
}

// T3：掉池自愈的失败容忍——DB enabled 且不可达 → selfHealOnce 跳过
// 不 panic 不死·不入池。
func TestSelfHealOnce_FailureTolerant(t *testing.T) {
	m, db := newSelfHealEnv(t)
	db.Create(&model.ClientConfig{ID: 901, Name: "dead", Type: "qbittorrent",
		URL: "http://127.0.0.1:1", Username: "u", Password: "p", Role: "download", Enabled: true})
	m.selfHealOnce(context.Background())
	if m.IsConnected(901) {
		t.Error("T3: 不可达下载器不应入池")
	}
}

// T4：Pool 接口幂等——真实 qb 客户端实例（不连接——Pool 只管池语义）。
func TestPool_Idempotent(t *testing.T) {
	m, _ := newSelfHealEnv(t)
	cfg := &model.ClientConfig{ID: 902, Name: "t4", Type: "qbittorrent",
		URL: "http://127.0.0.1:2", Username: "u", Password: "p", Role: "download"}
	c1, err := qbittorrent.NewQBClient(cfg, nil, zap.NewNop())
	if err != nil {
		t.Fatalf("T4: %v", err)
	}
	m.Pool(c1)
	if !m.IsConnected(902) {
		t.Error("T4: Pool 后应 connected")
	}
	// 二次 Pool 覆盖不 panic
	c2, _ := qbittorrent.NewQBClient(cfg, nil, zap.NewNop())
	m.Pool(c2)
	if !m.IsConnected(902) {
		t.Error("T4: 二次 Pool 覆盖后应仍 connected")
	}
	m.Pool(nil) // nil 防御
}
