package transmission

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"

	"github.com/ranfish/pt-forward/internal/model"
	"go.uber.org/zap"
)

// §59.635 锚：tr IsStorageMoving 四态（未启用/映射 miss/源存在/源消失+同路径）。
// session-get mock：incomplete-dir 配置注入。
func newTRMoveGateClient(t *testing.T, incompleteDir string, enabled bool, shared []model.SharedPathMapping) *TRClient {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"result":"success","arguments":{"incomplete-dir":"` + incompleteDir + `","incomplete-dir-enabled":` + boolJSON(enabled) + `}}`))
	}))
	t.Cleanup(srv.Close)
	cfg := &model.ClientConfig{Type: "transmission", URL: srv.URL}
	c, err := NewTRClient(cfg, shared, zap.NewNop())
	if err != nil {
		t.Fatalf("new client: %v", err)
	}
	return c
}

func boolJSON(b bool) string {
	if b {
		return "true"
	}
	return "false"
}

func TestTRIsStorageMoving(t *testing.T) {
	cacheDir := t.TempDir()
	saveDir := t.TempDir()

	shared := []model.SharedPathMapping{
		{SourcePath: "/trcache", ReseedPath: cacheDir},
		{SourcePath: "/trsave", ReseedPath: saveDir},
	}
	// 种子：save=/trsave/x（映射到 saveDir）·name=n1
	tor := &model.TorrentInfo{Name: "n1", SavePath: "/trsave", Hash: "h1"}

	t.Run("未启用（无缓存配置）→不移动", func(t *testing.T) {
		c := newTRMoveGateClient(t, "/trcache", false, shared)
		moving, err := c.IsStorageMoving(context.Background(), tor)
		if err != nil || moving {
			t.Errorf("未启用应 false·got (%v,%v)", moving, err)
		}
	})

	t.Run("映射 miss（incomplete 不在 sharedPaths）→跳过探测", func(t *testing.T) {
		c := newTRMoveGateClient(t, "/notmapped", true, shared)
		moving, err := c.IsStorageMoving(context.Background(), tor)
		if err != nil || moving {
			t.Errorf("映射 miss 应 false+跳过·got (%v,%v)", moving, err)
		}
	})

	t.Run("源目录存在→移动中", func(t *testing.T) {
		c := newTRMoveGateClient(t, "/trcache", true, shared)
		// 源目录=cacheDir/n1（映射后）——建它（模拟缓存里的种子）
		srcDir := cacheDir + "/n1"
		if err := mkdirAll(srcDir); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = removeAll(srcDir) })
		moving, err := c.IsStorageMoving(context.Background(), tor)
		if err != nil || !moving {
			t.Errorf("源存在应 moving·got (%v,%v)", moving, err)
		}
	})

	t.Run("源目录消失→就位（移动完成）", func(t *testing.T) {
		c := newTRMoveGateClient(t, "/trcache", true, shared)
		// cacheDir/n1 不存在（未建）——源消失形态
		moving, err := c.IsStorageMoving(context.Background(), tor)
		if err != nil || moving {
			t.Errorf("源消失应就位·got (%v,%v)", moving, err)
		}
	})

	t.Run("同路径怪配置（incomplete==save）→跳过（防死等）", func(t *testing.T) {
		c := newTRMoveGateClient(t, "/trsave", true, shared)
		// incomplete=/trsave 映射后=saveDir==save 映射后——同路径
		// saveDir/n1 若存在也跳过（不判移动）
		moving, err := c.IsStorageMoving(context.Background(), tor)
		if err != nil || moving {
			t.Errorf("同路径应跳过·got (%v,%v)", moving, err)
		}
	})
}

func mkdirAll(dir string) error  { return os.MkdirAll(dir, 0o755) }
func removeAll(dir string) error { return os.RemoveAll(dir) }
