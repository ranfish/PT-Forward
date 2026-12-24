package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/ranfish/pt-forward/internal/model"
	"github.com/ranfish/pt-forward/internal/setting"
	"go.uber.org/zap"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// mockTRClient HandleUpdate 指令桥接复现桩〔记 SetBlocklist 调用〕。
type mockTRClient struct {
	model.DownloaderClient
	setCalls    []string
	updateCalls int
}

func (m *mockTRClient) GetID() uint { return 9 }

func (m *mockTRClient) SetBlocklist(ctx context.Context, url string, enabled bool) error {
	m.setCalls = append(m.setCalls, url)
	return nil
}

func (m *mockTRClient) BlocklistUpdate(ctx context.Context) (int64, error) {
	m.updateCalls++
	return 42, nil
}

// TestHandleUpdate_BlocklistCommand §59.792 桥接层锚:
// PUT trBlocklistEnabled 变化 → 指令直连 TR〔SetBlocklist+Update〕。
// 本锚源于 243 实测指令不发的排查——桥接层零锚盲区。
func TestHandleUpdate_BlocklistCommand(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&model.ClientConfig{}); err != nil {
		t.Fatal(err)
	}
	tr := &model.ClientConfig{ID: 9, Name: "TR", Type: "transmission", Enabled: true}
	db.Create(tr)
	db.Model(&model.ClientConfig{}).Where("id = ?", 9).Update("tr_blocklist_enabled", false)

	mockTR := &mockTRClient{}
	h := newClientHandlerForTest(db, mockTR)
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPut, "/api/v1/downloaders/9",
		strings.NewReader(`{"trBlocklistEnabled": true}`))
	req.Header.Set("Content-Type", "application/json")
	h.HandleUpdate(w, req)
	t.Logf("PUT resp: %d %s", w.Code, w.Body.String()[:min(80, w.Body.Len())])

	// 断言: 指令发了 SetBlocklist〔URL 含端点路径〕+ Update 被调
	if len(mockTR.setCalls) == 0 {
		t.Fatal("★ 指令未发: SetBlocklist 零调用——桥接层断裂复现")
	}
	if !strings.Contains(mockTR.setCalls[0], "blocklist.gz") {
		t.Errorf("SetBlocklist URL 应含端点路径, got %q", mockTR.setCalls[0])
	}
	if mockTR.updateCalls == 0 {
		t.Error("BlocklistUpdate 未被调用")
	}
	// DB 落库验证
	var after model.ClientConfig
	db.First(&after, 9)
	if !after.TRBlocklistEnabled {
		t.Error("tr_blocklist_enabled 应落库 true")
	}
	_ = setting.NewRepository
	_ = zap.NewNop
}

func newClientHandlerForTest(db *gorm.DB, tr *mockTRClient) *ClientHandler {
	h := NewClientHandler(db, zap.NewNop(), &mockClientMgrForTR{tr: tr})
	// §59.792/793: 注入模拟〔复刻 router 链: baseURL〕
	h.SetBlocklistPusher(nil, "http://localhost:8765")
	return h
}

type mockClientMgrForTR struct {
	tr *mockTRClient
}

func (m *mockClientMgrForTR) Get(uid uint) (model.DownloaderClient, error) {
	return m.tr, nil
}
func (m *mockClientMgrForTR) IsConnected(id uint) bool         { return true }
func (m *mockClientMgrForTR) ListClients() []uint              { return []uint{9} }
func (m *mockClientMgrForTR) ConnectedCount() int              { return 1 }
func (m *mockClientMgrForTR) Reload(ctx context.Context) error { return nil }
func (m *mockClientMgrForTR) ReloadClient(ctx context.Context, id uint) error {
	return nil
}
func (m *mockClientMgrForTR) Pool(client model.DownloaderClient) {}
