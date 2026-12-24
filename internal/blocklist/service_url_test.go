package blocklist

import (
	"context"
	"testing"

	"github.com/ranfish/pt-forward/internal/setting"
	"go.uber.org/zap"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// TestDownloadURL §59.793 锚: 地址单点契约——settings 优先/
// 空=fallback 自动推导。
func TestDownloadURL(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&setting.Setting{}); err != nil {
		// Setting model 形态可能不同——直查表创建
		_ = db.Exec("CREATE TABLE IF NOT EXISTS system_settings (key TEXT PRIMARY KEY, value TEXT)").Error
	}
	repo := setting.NewRepository(db)
	svc := NewService(repo, db, nil, zap.NewNop())
	fallback := "http://localhost:8765/api/v1/public/blocklist.gz"
	ctx := context.Background()

	// 空 settings → fallback
	if got := svc.DownloadURL(ctx, fallback); got != fallback {
		t.Errorf("空 settings 应 fallback，got %q", got)
	}
	// 显式覆盖
	_ = repo.Set(ctx, "blocklist_download_url", "http://10.0.0.1:8765/api/v1/public/blocklist.gz")
	want := "http://10.0.0.1:8765/api/v1/public/blocklist.gz"
	if got := svc.DownloadURL(ctx, fallback); got != want {
		t.Errorf("settings 优先，got %q want %q", got, want)
	}
}
