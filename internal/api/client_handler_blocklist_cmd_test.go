package api

import (
	"context"
	"errors"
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
	setEnabled  []bool
	updateCalls int
	setErr      error
	updateErr   error
}

func (m *mockTRClient) GetID() uint { return 9 }

func (m *mockTRClient) SetBlocklist(ctx context.Context, url string, enabled bool) error {
	m.setCalls = append(m.setCalls, url)
	m.setEnabled = append(m.setEnabled, enabled)
	return m.setErr
}

func (m *mockTRClient) BlocklistUpdate(ctx context.Context) (int64, error) {
	m.updateCalls++
	if m.updateErr != nil {
		return 0, m.updateErr
	}
	return 42, nil
}

// mustTestDB 测试库（clients 表）。
func mustTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&model.ClientConfig{}); err != nil {
		t.Fatal(err)
	}
	return db
}

// TestHandleUpdate_BlocklistCommand §59.792 桥接层锚:
// PUT trBlocklistEnabled 变化 → 指令直连 TR〔SetBlocklist+Update〕。
// §59.796 V-2031-02: 指令在事务后下发（先校验落库）。
func TestHandleUpdate_BlocklistCommand(t *testing.T) {
	db := mustTestDB(t)
	tr := &model.ClientConfig{ID: 9, Name: "TR", Type: "transmission", Enabled: true}
	if err := db.Create(tr).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Model(&model.ClientConfig{}).Where("id = ?", 9).Update("tr_blocklist_enabled", false).Error; err != nil {
		t.Fatal(err)
	}

	mockTR := &mockTRClient{}
	h := newClientHandlerForTest(db, mockTR)
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPut, "/api/v1/downloaders/9",
		strings.NewReader(`{"trBlocklistEnabled": true}`))
	req.Header.Set("Content-Type", "application/json")
	h.HandleUpdate(w, req)
	t.Logf("PUT resp: %d %s", w.Code, w.Body.String()[:min(80, w.Body.Len())])

	if w.Code != http.StatusOK {
		t.Fatalf("开启路径应 200, got %d", w.Code)
	}
	// 断言: 指令发了 SetBlocklist〔URL 含端点路径+enabled=true〕+ Update 被调
	if len(mockTR.setCalls) == 0 {
		t.Fatal("★ 指令未发: SetBlocklist 零调用——桥接层断裂复现")
	}
	if !strings.Contains(mockTR.setCalls[0], "blocklist.gz") {
		t.Errorf("SetBlocklist URL 应含端点路径, got %q", mockTR.setCalls[0])
	}
	if !mockTR.setEnabled[0] {
		t.Error("SetBlocklist enabled 应为 true")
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

// TestHandleUpdate_BlocklistCmdFailure §59.796 V-2031-02 锚:
// 指令失败 → 502 回传（原 200 假成功）+ DB 列回滚 false。
func TestHandleUpdate_BlocklistCmdFailure(t *testing.T) {
	db := mustTestDB(t)
	if err := db.Create(&model.ClientConfig{ID: 9, Name: "TR", Type: "transmission", Enabled: true}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Model(&model.ClientConfig{}).Where("id = ?", 9).Update("tr_blocklist_enabled", false).Error; err != nil {
		t.Fatal(err)
	}

	mockTR := &mockTRClient{setErr: errors.New("TR busy")}
	h := newClientHandlerForTest(db, mockTR)
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPut, "/api/v1/downloaders/9",
		strings.NewReader(`{"trBlocklistEnabled": true}`))
	req.Header.Set("Content-Type", "application/json")
	h.HandleUpdate(w, req)

	if w.Code != http.StatusBadGateway {
		t.Fatalf("指令失败应 502, got %d body=%s", w.Code, w.Body.String())
	}
	var after model.ClientConfig
	db.First(&after, 9)
	if after.TRBlocklistEnabled {
		t.Error("指令失败后 tr_blocklist_enabled 应回滚 false")
	}
}

// TestHandleUpdate_BlocklistNonTRGuard §59.796 V-2031-02 锚:
// 非 TR 类型强制 false（原持久化 true 根除）。
func TestHandleUpdate_BlocklistNonTRGuard(t *testing.T) {
	db := mustTestDB(t)
	if err := db.Create(&model.ClientConfig{ID: 8, Name: "qB", Type: "qbittorrent", Enabled: true}).Error; err != nil {
		t.Fatal(err)
	}
	mockTR := &mockTRClient{}
	h := newClientHandlerForTest(db, mockTR)
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPut, "/api/v1/downloaders/8",
		strings.NewReader(`{"trBlocklistEnabled": true}`))
	req.Header.Set("Content-Type", "application/json")
	h.HandleUpdate(w, req)

	if len(mockTR.setCalls) != 0 {
		t.Error("qB 不应下发 TR 指令")
	}
	var after model.ClientConfig
	db.First(&after, 8)
	if after.TRBlocklistEnabled {
		t.Error("非 TR 类型 tr_blocklist_enabled 应强制 false")
	}
}

// TestHandleUpdate_BlocklistDisableCommand §59.796 V-2031-02 锚:
// true→false 关闭下发 SetBlocklist("",false)。
func TestHandleUpdate_BlocklistDisableCommand(t *testing.T) {
	db := mustTestDB(t)
	if err := db.Create(&model.ClientConfig{ID: 9, Name: "TR", Type: "transmission", Enabled: true}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Model(&model.ClientConfig{}).Where("id = ?", 9).Update("tr_blocklist_enabled", true).Error; err != nil {
		t.Fatal(err)
	}
	mockTR := &mockTRClient{}
	h := newClientHandlerForTest(db, mockTR)
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPut, "/api/v1/downloaders/9",
		strings.NewReader(`{"trBlocklistEnabled": false}`))
	req.Header.Set("Content-Type", "application/json")
	h.HandleUpdate(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("关闭路径应 200, got %d", w.Code)
	}
	if len(mockTR.setCalls) != 1 || mockTR.setEnabled[0] {
		t.Fatalf("应下发一次 SetBlocklist(enabled=false), got %v", mockTR.setEnabled)
	}
	if mockTR.setCalls[0] != "" {
		t.Errorf("disable URL 应为空, got %q", mockTR.setCalls[0])
	}
}

func newClientHandlerForTest(db *gorm.DB, tr *mockTRClient) *ClientHandler {
	h := NewClientHandler(db, zap.NewNop(), &mockClientMgrForTR{tr: tr})
	// §59.792/793: 注入模拟〔复刻 router 链: baseURL〕
	h.SetBlocklistPusher(nil, "http://localhost:8765")
	return h
}

// mockQBClient 无 blocklist 方法的 qB 实例（type assertion 必失败）。
type mockQBClient struct {
	model.DownloaderClient
}

func (m *mockQBClient) GetID() uint { return 7 }

// seqMgr §59.797 时序锚桩: ReloadClient 前 Get 返回 qB（旧池）、之后
// 返回 TR（新池）——指令必须在 Reload 后才能拿到 TR 实例。
type seqMgr struct {
	qB       *mockQBClient
	tr       *mockTRClient
	reloaded bool
}

func (m *seqMgr) Get(uid uint) (model.DownloaderClient, error) {
	if m.reloaded {
		return m.tr, nil
	}
	return m.qB, nil
}
func (m *seqMgr) ReloadClient(_ context.Context, _ uint) error { m.reloaded = true; return nil }
func (m *seqMgr) IsConnected(id uint) bool                     { return true }
func (m *seqMgr) ListClients() []uint                          { return []uint{9} }
func (m *seqMgr) ConnectedCount() int                          { return 1 }
func (m *seqMgr) Reload(ctx context.Context) error             { return nil }
func (m *seqMgr) Pool(client model.DownloaderClient)           {}

// TestHandleUpdate_BlocklistTypeSwitch §59.797 时序锚: qB→TR 同请求
// 开启——指令必须在 ReloadClient 之后下发（新 TR 实例入池才可 Get）。
// 顺序回退（指令在 Reload 前）→ Get 到旧 qB → 断言失败 → 本锚红。
func TestHandleUpdate_BlocklistTypeSwitch(t *testing.T) {
	db := mustTestDB(t)
	if err := db.Create(&model.ClientConfig{ID: 9, Name: "PT0", Type: "qbittorrent", Enabled: true}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Model(&model.ClientConfig{}).Where("id = ?", 9).Update("tr_blocklist_enabled", false).Error; err != nil {
		t.Fatal(err)
	}

	tr := &mockTRClient{}
	mgr := &seqMgr{qB: &mockQBClient{}, tr: tr}
	h := NewClientHandler(db, zap.NewNop(), mgr)
	h.SetBlocklistPusher(nil, "http://localhost:8765")

	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPut, "/api/v1/downloaders/9",
		strings.NewReader(`{"type":"transmission","trBlocklistEnabled": true}`))
	req.Header.Set("Content-Type", "application/json")
	h.HandleUpdate(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("Reload 后指令应成功 200, got %d body=%s", w.Code, w.Body.String())
	}
	if len(tr.setCalls) != 1 {
		t.Fatalf("应下发一次 SetBlocklist, got %d", len(tr.setCalls))
	}
	var after model.ClientConfig
	db.First(&after, 9)
	if after.Type != "transmission" || !after.TRBlocklistEnabled {
		t.Errorf("DB 应 type=transmission+blocklist=true, got %s/%v", after.Type, after.TRBlocklistEnabled)
	}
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
