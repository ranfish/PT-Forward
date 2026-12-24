package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/ranfish/pt-forward/internal/client/transmission"
	"github.com/ranfish/pt-forward/internal/model"
	"go.uber.org/zap"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// TestHandleUpdate_BlocklistRealTR §59.792 桥接层复现②:
// 真实 *transmission.TRClient〔mock RPC〕——验证类型断言层。
type trRPCRecorder struct {
	setCalls    int
	updateCalls int
}

func TestHandleUpdate_BlocklistRealTR(t *testing.T) {
	rec := &trRPCRecorder{}
	rpcSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Method string `json:"method"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		switch req.Method {
		case "session-get":
			_, _ = w.Write([]byte(`{"result":"success","arguments":{}}`))
		case "session-set":
			rec.setCalls++
			_, _ = w.Write([]byte(`{"result":"success"}`))
		case "blocklist-update":
			rec.updateCalls++
			_, _ = w.Write([]byte(`{"result":"success","arguments":{"blocklist-size":42}}`))
		default:
			_, _ = w.Write([]byte(`{"result":"error"}`))
		}
	}))
	defer rpcSrv.Close()

	db, _ := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	_ = db.AutoMigrate(&model.ClientConfig{})
	db.Create(&model.ClientConfig{ID: 9, Name: "TR", Type: "transmission", URL: rpcSrv.URL, Enabled: true})
	db.Model(&model.ClientConfig{}).Where("id = ?", 9).Update("tr_blocklist_enabled", false)

	// 真实 TRClient 构造+连接
	cfg := &model.ClientConfig{ID: 9, Name: "TR", Type: "transmission", URL: rpcSrv.URL, Username: "u", Password: "p"}
	tr, err := transmission.NewTRClient(cfg, nil, zap.NewNop())
	if err != nil {
		t.Fatal(err)
	}
	if err := tr.Connect(context.Background()); err != nil {
		t.Fatalf("connect: %v", err)
	}

	mgr := &realTRMgr{tr: tr}
	h := NewClientHandler(db, zap.NewNop(), mgr)
	h.SetBlocklistPusher(nil, "http://localhost:8765")

	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPut, "/api/v1/downloaders/9",
		strings.NewReader(`{"trBlocklistEnabled": true}`))
	req.Header.Set("Content-Type", "application/json")
	h.HandleUpdate(w, req)
	t.Logf("resp: %d", w.Code)

	if rec.setCalls == 0 {
		t.Fatal("★ 真实 TR 路径: session-set 未发——桥接断点在断言层之外")
	}
	if rec.updateCalls == 0 {
		t.Error("blocklist-update 未发")
	}
}

type realTRMgr struct {
	tr *transmission.TRClient
}

func (m *realTRMgr) Get(uid uint) (model.DownloaderClient, error) {
	return m.tr, nil
}
func (m *realTRMgr) IsConnected(id uint) bool         { return true }
func (m *realTRMgr) ListClients() []uint              { return []uint{9} }
func (m *realTRMgr) ConnectedCount() int              { return 1 }
func (m *realTRMgr) Reload(ctx context.Context) error { return nil }
func (m *realTRMgr) ReloadClient(ctx context.Context, id uint) error {
	return nil
}
func (m *realTRMgr) Pool(client model.DownloaderClient) {}
