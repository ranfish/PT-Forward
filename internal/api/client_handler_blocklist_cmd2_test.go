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
// §59.796 补: session-set 参数断言（blocklist-enabled/blocklist-url）
// +失败路径 502+列回滚。
type trRPCRecorder struct {
	setCalls      int
	setEnabled    []bool
	setURL        string
	updateCalls   int
	updateErrMode bool
}

func TestHandleUpdate_BlocklistRealTR(t *testing.T) {
	rec := &trRPCRecorder{}
	rpcSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Method    string `json:"method"`
			Arguments struct {
				BlocklistEnabled *bool   `json:"blocklist-enabled"`
				BlocklistURL     *string `json:"blocklist-url"`
			} `json:"arguments"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		switch req.Method {
		case "session-get":
			_, _ = w.Write([]byte(`{"result":"success","arguments":{}}`))
		case "session-set":
			rec.setCalls++
			if req.Arguments.BlocklistEnabled != nil {
				rec.setEnabled = append(rec.setEnabled, *req.Arguments.BlocklistEnabled)
			}
			if req.Arguments.BlocklistURL != nil {
				rec.setURL = *req.Arguments.BlocklistURL
			}
			_, _ = w.Write([]byte(`{"result":"success"}`))
		case "blocklist-update":
			rec.updateCalls++
			if rec.updateErrMode {
				_, _ = w.Write([]byte(`{"result":"error"}`))
				return
			}
			_, _ = w.Write([]byte(`{"result":"success","arguments":{"blocklist-size":42}}`))
		default:
			_, _ = w.Write([]byte(`{"result":"error"}`))
		}
	}))
	defer rpcSrv.Close()

	db, _ := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	_ = db.AutoMigrate(&model.ClientConfig{})
	if err := db.Create(&model.ClientConfig{ID: 9, Name: "TR", Type: "transmission", URL: rpcSrv.URL, Enabled: true}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Model(&model.ClientConfig{}).Where("id = ?", 9).Update("tr_blocklist_enabled", false).Error; err != nil {
		t.Fatal(err)
	}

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
	// §59.796: 参数级断言（原仅计数）
	if len(rec.setEnabled) == 0 || !rec.setEnabled[0] {
		t.Errorf("session-set blocklist-enabled 应为 true, got %v", rec.setEnabled)
	}
	if !strings.Contains(rec.setURL, "blocklist.gz") {
		t.Errorf("session-set blocklist-url 应含端点路径, got %q", rec.setURL)
	}
	if rec.updateCalls == 0 {
		t.Error("blocklist-update 未发")
	}
	var after model.ClientConfig
	db.First(&after, 9)
	if !after.TRBlocklistEnabled {
		t.Error("成功路径 tr_blocklist_enabled 应为 true")
	}
}

// TestHandleUpdate_BlocklistRealTRUpdateFailure §59.796 V-2031-02:
// 真实 TR+blocklist-update 失败 → PUT 502+列回滚（200 假成功根除）。
func TestHandleUpdate_BlocklistRealTRUpdateFailure(t *testing.T) {
	rec := &trRPCRecorder{updateErrMode: true}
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
			_, _ = w.Write([]byte(`{"result":"error"}`))
		default:
			_, _ = w.Write([]byte(`{"result":"error"}`))
		}
	}))
	defer rpcSrv.Close()

	db, _ := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	_ = db.AutoMigrate(&model.ClientConfig{})
	if err := db.Create(&model.ClientConfig{ID: 9, Name: "TR", Type: "transmission", URL: rpcSrv.URL, Enabled: true}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Model(&model.ClientConfig{}).Where("id = ?", 9).Update("tr_blocklist_enabled", false).Error; err != nil {
		t.Fatal(err)
	}

	cfg := &model.ClientConfig{ID: 9, Name: "TR", Type: "transmission", URL: rpcSrv.URL, Username: "u", Password: "p"}
	tr, err := transmission.NewTRClient(cfg, nil, zap.NewNop())
	if err != nil {
		t.Fatal(err)
	}
	if err := tr.Connect(context.Background()); err != nil {
		t.Fatalf("connect: %v", err)
	}

	h := NewClientHandler(db, zap.NewNop(), &realTRMgr{tr: tr})
	h.SetBlocklistPusher(nil, "http://localhost:8765")

	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPut, "/api/v1/downloaders/9",
		strings.NewReader(`{"trBlocklistEnabled": true}`))
	req.Header.Set("Content-Type", "application/json")
	h.HandleUpdate(w, req)

	if w.Code != http.StatusBadGateway {
		t.Fatalf("blocklist-update 失败应 502, got %d body=%s", w.Code, w.Body.String())
	}
	var after model.ClientConfig
	db.First(&after, 9)
	if after.TRBlocklistEnabled {
		t.Error("失败路径 tr_blocklist_enabled 应回滚 false")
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
