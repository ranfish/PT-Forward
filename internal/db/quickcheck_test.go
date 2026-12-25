package db

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"go.uber.org/zap"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"
)

// TestQuickCheck §59.807 刀2 锚：好库放行（"ok"）；篡改 btree 页字节后
// 拦截（错误含损坏指引文案）。防「损坏静默进 AutoMigrate」回归。
func TestQuickCheck(t *testing.T) {
	path := filepath.Join(t.TempDir(), "quickcheck.db")
	dsn := path + "?_journal_mode=WAL&_busy_timeout=5000"
	gdb, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{Logger: gormlogger.Default.LogMode(gormlogger.Silent)})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	// 建表+写数据+建索引（真实 btree 页）
	if err := gdb.Exec(`CREATE TABLE t (id INTEGER PRIMARY KEY, v TEXT)`).Error; err != nil {
		t.Fatalf("create: %v", err)
	}
	if err := gdb.Exec(`INSERT INTO t (v) VALUES ('x'), ('y')`).Error; err != nil {
		t.Fatalf("insert: %v", err)
	}
	if err := gdb.Exec(`CREATE INDEX idx_t_v ON t(v)`).Error; err != nil {
		t.Fatalf("index: %v", err)
	}

	// ① 好库放行
	if err := QuickCheck(gdb, zap.NewNop()); err != nil {
		t.Fatalf("好库应放行: %v", err)
	}

	// ② 关库后篡改 btree 页字节 → 重开 → 拦截
	sqlDB, _ := gdb.DB()
	_ = sqlDB.Close()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if len(raw) < 4096*3 {
		t.Fatalf("库过小: %d", len(raw))
	}
	// 破坏一个数据 btree 页的页头（页 2 起是数据页——页头 type 字段写非法值）
	// SQLite 页默认 4096；页 1 头 100 字节。篡改页 2 的首字节（btree type
	// 合法值 2/5/10/13——写 0x00 非法）。
	raw[4096] = 0x00
	raw[4097] = 0x00
	if err := os.WriteFile(path, raw, 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}
	gdb2, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{Logger: gormlogger.Default.LogMode(gormlogger.Silent)})
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer func() {
		if sqlDB2, _ := gdb2.DB(); sqlDB2 != nil {
			_ = sqlDB2.Close()
		}
	}()
	err = QuickCheck(gdb2, zap.NewNop())
	if err == nil {
		t.Fatal("篡改页应拦截（quick_check 应报非 ok）")
	}
	msg := err.Error()
	if !strings.Contains(msg, "损坏") {
		t.Errorf("错误文案应含损坏指引: %s", msg)
	}
	t.Logf("intercepted: %s", msg)
}
