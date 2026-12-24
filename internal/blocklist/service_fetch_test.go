package blocklist

import (
	"bytes"
	"compress/gzip"
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"

	"github.com/ranfish/pt-forward/internal/setting"
	"go.uber.org/zap"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// newFetchTestSvc 测试服务（sqlite settings + t.Chdir 隔离写盘）。
func newFetchTestSvc(t *testing.T) *Service {
	t.Helper()
	t.Chdir(t.TempDir())
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&setting.Setting{}); err != nil {
		_ = db.Exec("CREATE TABLE IF NOT EXISTS system_settings (key TEXT PRIMARY KEY, value TEXT)").Error
	}
	return NewService(setting.NewRepository(db), db, nil, zap.NewNop())
}

// mustGzip 压缩 payload。
func mustGzip(t *testing.T, data []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	w := gzip.NewWriter(&buf)
	if _, err := w.Write(data); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// TestFetchGuard §59.796 V-2031-01/05 锚: Fetch 五态防线——
// ①1 字节不越界 ②非 gzip 不落盘 ③截断 gzip 不落盘 ④正常落盘
// ⑤同内容 changed=false〔原缺陷: 1 字节 panic+非 gzip Warn 后照写〕。
func TestFetchGuard(t *testing.T) {
	valid := mustGzip(t, []byte("10.0.0.1\n10.0.0.2\n"))
	truncated := valid[:len(valid)/2]

	cases := []struct {
		name    string
		body    []byte
		wantErr bool
	}{
		{"one byte", []byte{0x1f}, true},
		{"not gzip", []byte("plain text body"), true},
		{"truncated gzip", truncated, true},
		{"valid gzip", valid, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_, _ = w.Write(tc.body)
			}))
			defer srv.Close()

			s := newFetchTestSvc(t)
			changed, err := s.fetchFrom(context.Background(), srv.URL)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("%s 应报错", tc.name)
				}
				if _, statErr := os.Stat(s.localPath()); statErr == nil {
					t.Errorf("%s 报错但文件已落盘——缓存污染", tc.name)
				}
				return
			}
			if err != nil {
				t.Fatalf("%s 不应报错: %v", tc.name, err)
			}
			if !changed {
				t.Fatal("首次拉取应 changed=true")
			}
			if _, statErr := os.Stat(s.localPath()); statErr != nil {
				t.Fatalf("文件应存在: %v", statErr)
			}
			// 临时文件应已 rename 消失（原子写）
			if _, statErr := os.Stat(s.localPath() + ".tmp"); statErr == nil {
				t.Error(".tmp 临时文件应已 rename 消失")
			}
		})
	}

	// ⑤同内容二次拉取 → changed=false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(valid)
	}))
	defer srv.Close()
	s := newFetchTestSvc(t)
	if _, err := s.fetchFrom(context.Background(), srv.URL); err != nil {
		t.Fatal(err)
	}
	changed, err := s.fetchFrom(context.Background(), srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	if changed {
		t.Error("同内容二次拉取应 changed=false")
	}
}
