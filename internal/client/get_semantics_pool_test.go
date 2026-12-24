package client

import (
	"testing"

	"github.com/ranfish/pt-forward/internal/model"
	"go.uber.org/zap"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// mockPoolClient 池注入最小桩〔嵌入接口——Get 只查存在性不触
// 其余方法〕。
type mockPoolClient struct {
	model.DownloaderClient
	id uint
}

func (m *mockPoolClient) GetID() uint { return m.id }

// TestGetPoolHit §59.787 锚3: Manager.Get 池命中路径〔V-2022-05
// 原「注释①放弃未测」补〕——包内注入池实例→Get 返回原实例。
func TestGetPoolHit(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatal(err)
	}
	m := NewManager(db, zap.NewNop())
	mock := &mockPoolClient{id: 1}
	m.mu.Lock()
	m.clients[1] = mock
	m.mu.Unlock()
	got, err := m.Get(1)
	if err != nil {
		t.Fatalf("池命中应成功: %v", err)
	}
	if got.GetID() != 1 {
		t.Errorf("应返回池内实例，got id=%d", got.GetID())
	}
}
