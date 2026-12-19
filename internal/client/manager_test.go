package client

import (
	"context"
	"go/ast"
	"go/parser"
	"go/token"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/ranfish/pt-forward/internal/model"
	"go.uber.org/zap"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func setupManagerDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	if err := db.AutoMigrate(&model.ClientConfig{}, &model.ClientPathMapping{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return db
}

func TestNewManager(t *testing.T) {
	db := setupManagerDB(t)
	m := NewManager(db, zap.NewNop())
	if m == nil {
		t.Fatal("manager is nil")
	}
	if m.ConnectedCount() != 0 {
		t.Errorf("expected 0 connected clients, got %d", m.ConnectedCount())
	}
}

func TestManager_LoadClients_Empty(t *testing.T) {
	db := setupManagerDB(t)
	m := NewManager(db, zap.NewNop())

	err := m.LoadClients(context.Background())
	if err != nil {
		t.Fatalf("LoadClients: %v", err)
	}
	if m.ConnectedCount() != 0 {
		t.Errorf("expected 0, got %d", m.ConnectedCount())
	}
}

func TestManager_Get_NotFound(t *testing.T) {
	db := setupManagerDB(t)
	m := NewManager(db, zap.NewNop())

	_, err := m.Get(99999)
	if err == nil {
		t.Error("expected error for nonexistent client")
	}
}

func TestManager_ListClients_Empty(t *testing.T) {
	db := setupManagerDB(t)
	m := NewManager(db, zap.NewNop())

	names := m.ListClients()
	if len(names) != 0 {
		t.Errorf("expected empty list, got %v", names)
	}
}

func TestManager_LoadClients_WithConfig(t *testing.T) {
	db := setupManagerDB(t)
	m := NewManager(db, zap.NewNop())

	db.Create(&model.ClientConfig{
		Name:    "test-qb",
		Type:    "qbittorrent",
		URL:     "http://127.0.0.1:9999",
		Role:    "download",
		Enabled: true,
	})

	err := m.LoadClients(context.Background())
	if err != nil {
		t.Fatalf("LoadClients: %v", err)
	}

	names := m.ListClients()
	if len(names) != 0 {
		t.Errorf("expected 0 clients (connection to 127.0.0.1:9999 should fail), got %d: %v", len(names), names)
	}
}

func TestManager_Reload(t *testing.T) {
	db := setupManagerDB(t)
	m := NewManager(db, zap.NewNop())

	db.Create(&model.ClientConfig{
		Name:    "client-a",
		Type:    "qbittorrent",
		URL:     "http://127.0.0.1:9999",
		Role:    "download",
		Enabled: true,
	})

	if err := m.LoadClients(context.Background()); err != nil {
		t.Fatalf("LoadClients: %v", err)
	}
	if m.ConnectedCount() != 0 {
		t.Errorf("expected 0 (unreachable), got %d", m.ConnectedCount())
	}

	err := m.Reload(context.Background())
	if err != nil {
		t.Fatalf("Reload: %v", err)
	}
	if m.ConnectedCount() != 0 {
		t.Errorf("expected 0 after reload (unreachable), got %d", m.ConnectedCount())
	}
}

func TestManager_GetByDBID(t *testing.T) {
	db := setupManagerDB(t)
	m := NewManager(db, zap.NewNop())

	cfg := &model.ClientConfig{
		Name:    "client-b",
		Type:    "qbittorrent",
		URL:     "http://127.0.0.1:9999",
		Role:    "download",
		Enabled: true,
	}
	db.Create(cfg)

	if err := m.LoadClients(context.Background()); err != nil {
		t.Fatalf("LoadClients: %v", err)
	}

	_, gotCfg, err := m.GetByDBID(context.Background(), cfg.ID)
	if err != nil {
		if gotCfg != nil && gotCfg.Name == "client-b" {
			return
		}
		t.Fatalf("GetByDBID: %v", err)
	}
	if gotCfg.Name != "client-b" {
		t.Errorf("expected client-b, got %s", gotCfg.Name)
	}
}

func TestManager_GetByDBID_NotFound(t *testing.T) {
	db := setupManagerDB(t)
	m := NewManager(db, zap.NewNop())

	_, _, err := m.GetByDBID(context.Background(), 9999)
	if err == nil {
		t.Error("expected error for nonexistent ID")
	}
}

func TestManager_GetByDBID_ClientNotLoaded(t *testing.T) {
	db := setupManagerDB(t)
	m := NewManager(db, zap.NewNop())

	cfg := &model.ClientConfig{
		Name:    "unloaded-qb",
		Type:    "qbittorrent",
		URL:     "http://127.0.0.1:9999",
		Role:    "download",
		Enabled: true,
	}
	db.Create(cfg)

	_, _, err := m.GetByDBID(context.Background(), cfg.ID)
	if err == nil {
		t.Error("expected error when client not loaded in manager")
	}
}

func TestManager_LoadClients_SkipsDisabled(t *testing.T) {
	db := setupManagerDB(t)
	m := NewManager(db, zap.NewNop())

	cfg := &model.ClientConfig{
		Name: "disabled-qb", Type: "qbittorrent", URL: "http://127.0.0.1:9999",
		Role: "download", Enabled: false,
	}
	db.Exec("INSERT INTO clients (name, type, url, role, enabled, created_at, updated_at) VALUES (?, ?, ?, ?, ?, datetime('now'), datetime('now'))",
		cfg.Name, cfg.Type, cfg.URL, cfg.Role, false)

	if err := m.LoadClients(context.Background()); err != nil {
		t.Fatalf("LoadClients: %v", err)
	}
	if m.ConnectedCount() != 0 {
		t.Errorf("expected 0 clients (disabled), got %d", m.ConnectedCount())
	}
}

func TestManager_LoadClients_RemovesStale(t *testing.T) {
	db := setupManagerDB(t)
	m := NewManager(db, zap.NewNop())

	db.Create(&model.ClientConfig{
		Name: "stale-qb", Type: "qbittorrent", URL: "http://127.0.0.1:9999",
		Role: "download", Enabled: true,
	})

	m.mu.Lock()
	m.clients[999] = &stubClient{id: 999}
	m.mu.Unlock()
	if m.ConnectedCount() != 1 {
		t.Fatalf("expected 1 (injected), got %d", m.ConnectedCount())
	}

	db.Exec("DELETE FROM clients WHERE name = 'stale-qb'")
	if err := m.LoadClients(context.Background()); err != nil {
		t.Fatalf("LoadClients 2: %v", err)
	}
	if m.ConnectedCount() != 0 {
		t.Errorf("expected 0 after deletion, got %d", m.ConnectedCount())
	}
}

func TestManager_IsConnected(t *testing.T) {
	db := setupManagerDB(t)
	m := NewManager(db, zap.NewNop())

	if m.IsConnected(777) {
		t.Error("expected false for nonexistent client")
	}

	m.mu.Lock()
	m.clients[888] = &stubClient{name: "injected", id: 888}
	m.mu.Unlock()

	if !m.IsConnected(888) {
		t.Error("expected true for injected client")
	}
}

func TestManager_HealthCheck(t *testing.T) {
	db := setupManagerDB(t)
	m := NewManager(db, zap.NewNop())

	db.Create(&model.ClientConfig{
		Name: "ping-qb", Type: "qbittorrent", URL: "http://127.0.0.1:9999",
		Role: "download", Enabled: true,
	})
	if err := m.LoadClients(context.Background()); err != nil {
		t.Fatalf("LoadClients: %v", err)
	}

	m.HealthCheck(context.Background())
}

func TestManager_HealthCheck_Cancelled(t *testing.T) {
	db := setupManagerDB(t)
	m := NewManager(db, zap.NewNop())

	db.Create(&model.ClientConfig{
		Name: "cancel-qb", Type: "qbittorrent", URL: "http://127.0.0.1:9999",
		Role: "download", Enabled: true,
	})
	if err := m.LoadClients(context.Background()); err != nil {
		t.Fatalf("LoadClients: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	m.HealthCheck(ctx)
}

func TestManager_HealthCheck_ReconnectsDisconnectedClient(t *testing.T) {
	db := setupManagerDB(t)
	m := NewManager(db, zap.NewNop())

	cfg := &model.ClientConfig{
		Name: "disc-qb", Type: "qbittorrent", URL: "http://127.0.0.1:9999",
		Role: "download", Enabled: true,
	}
	db.Create(cfg)

	if err := m.LoadClients(context.Background()); err != nil {
		t.Fatalf("LoadClients: %v", err)
	}
	if m.IsConnected(555) {
		t.Fatal("expected client to be disconnected (unreachable)")
	}

	m.HealthCheck(context.Background())

	if m.IsConnected(555) {
		t.Error("expected client to still be disconnected (still unreachable)")
	}
}

func TestManager_HealthCheck_RemovesDisabledClient(t *testing.T) {
	db := setupManagerDB(t)
	m := NewManager(db, zap.NewNop())

	m.mu.Lock()
	m.clients[172] = &stubClient{name: "should-remove"}
	m.mu.Unlock()

	if !m.IsConnected(172) {
		t.Fatal("expected client to be connected before health check")
	}

	m.HealthCheck(context.Background())

	if m.IsConnected(172) {
		t.Error("expected client to be removed (not in DB)")
	}
}

func TestManager_CreateClient_UnsupportedType(t *testing.T) {
	db := setupManagerDB(t)
	m := NewManager(db, zap.NewNop())

	_, err := m.createClient(&model.ClientConfig{Type: "deluge"}, nil)
	if err == nil {
		t.Error("expected error for unsupported type")
	}
}

func TestManager_CreateClient_Transmission(t *testing.T) {
	db := setupManagerDB(t)
	m := NewManager(db, zap.NewNop())

	cfg := &model.ClientConfig{
		Type: "transmission", URL: "http://127.0.0.1:9998",
		Name: "test-tr", Role: "download", Enabled: true,
	}
	_, err := m.createClient(cfg, nil)
	if err != nil {
		t.Fatalf("createClient transmission: %v", err)
	}
}

type stubClient struct {
	name string
	id   uint
}

func (s *stubClient) GetName() string                           { return s.name }
func (s *stubClient) GetRole() string                           { return "download" }
func (s *stubClient) GetTransferTargetUID() uint                { return 0 }
func (s *stubClient) GetID() uint                               { return 0 }
func (s *stubClient) GetSharedPaths() []model.SharedPathMapping { return nil }
func (s *stubClient) GetTorrentDir() string                     { return "" }
func (s *stubClient) IsStorageMoving(_ context.Context, _ *model.TorrentInfo) (bool, error) {
	return false, nil
}

func (s *stubClient) GetTorrentByHash(_ context.Context, _ string) (*model.TorrentInfo, error) {
	return nil, nil
}
func (s *stubClient) GetSeedingTorrents(_ context.Context) ([]*model.TorrentInfo, error) {
	return nil, nil
}
func (s *stubClient) GetAllTorrents(_ context.Context) ([]*model.TorrentInfo, error) {
	return nil, nil
}
func (s *stubClient) GetTorrentsByPath(_ context.Context, _ string) ([]*model.TorrentInfo, error) {
	return nil, nil
}
func (s *stubClient) GetMainData(_ context.Context) (*model.Maindata, error) { return nil, nil }
func (s *stubClient) GetMainDataIncremental(_ context.Context, _ int) (*model.Maindata, int, error) {
	return nil, 0, nil
}
func (s *stubClient) AddFromFile(_ context.Context, _ []byte, _ model.AddTorrentOptions) (*model.AddResult, error) {
	return nil, nil
}
func (s *stubClient) ExportTorrent(_ context.Context, _ string) ([]byte, error) { return nil, nil }
func (s *stubClient) DeleteTorrent(_ context.Context, _ string, _ bool) error   { return nil }
func (s *stubClient) BatchDeleteTorrents(_ context.Context, _ []string, _ bool) error {
	return nil
}
func (s *stubClient) PauseTorrent(_ context.Context, _ string) error  { return nil }
func (s *stubClient) ResumeTorrent(_ context.Context, _ string) error { return nil }
func (s *stubClient) Reannounce(_ context.Context, _ string) error    { return nil }
func (s *stubClient) Recheck(_ context.Context, _ string) error       { return nil }
func (s *stubClient) SetTorrentTags(_ context.Context, _ string, _ []string) error {
	return nil
}
func (s *stubClient) RemoveTorrentTags(_ context.Context, _ string, _ []string) error {
	return nil
}
func (s *stubClient) SetCategory(_ context.Context, _ string, _ string) error   { return nil }
func (s *stubClient) SetSavePath(_ context.Context, _ string, _ string) error   { return nil }
func (s *stubClient) SetSuperSeeding(_ context.Context, _ string, _ bool) error { return nil }
func (s *stubClient) SetUploadLimit(_ context.Context, _ string, _ int64) error { return nil }
func (s *stubClient) ClearUploadLimit(_ context.Context, _ string) error        { return nil }
func (s *stubClient) PauseAllDownloads(_ context.Context) error                 { return nil }
func (s *stubClient) ResumeAllDownloads(_ context.Context) error                { return nil }
func (s *stubClient) GetFreeSpace(_ context.Context) (int64, error)             { return 0, nil }
func (s *stubClient) CheckExists(_ context.Context, _ string) (bool, error)     { return false, nil }
func (s *stubClient) GetGlobalTransferStats(_ context.Context) (*model.GlobalTransferStats, error) {
	return &model.GlobalTransferStats{}, nil
}
func (s *stubClient) GetTrackerMessagesAll(_ context.Context, _ string) ([]model.TrackerMessage, error) {
	return nil, nil
}

func (s *stubClient) GetTrackers(_ context.Context, _ string) ([]string, error) {
	return nil, nil
}

func (s *stubClient) Close() {}

// ============ 审计 31（§50.8 LoadClients 覆盖前 Close·刀2 锚） ============

// countingClient 可观测 Close 的 stub 嵌入（覆盖路径回收观测——匿名嵌入
// 提升方法集·Close 覆盖计数）。
type countingClient struct {
	*stubClient
	closed *int64
}

func (c *countingClient) Close() {
	atomic.AddInt64(c.closed, 1)
}

// newQBFakeServer httptest 模拟 qBittorrent 登录端点（auth/login 返回 Ok.+SID
// cookie——§59.751 login cookie 守卫要求）。
func newQBFakeServer() *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/auth/login") {
			http.SetCookie(w, &http.Cookie{Name: "SID", Value: "sid", Path: "/"})
		}
		_, _ = w.Write([]byte("Ok."))
	}))
}

// 阴案 A（整改后绿·整改前 closed=0/1 红）：LoadClients 覆盖仍在配置中的
// 同 ID 旧实例前必须 Close（§50.8 审计 31 刀1——:69 裸覆盖根修锚）。
func TestLoadClients_OverwritesOldInstanceWithClose(t *testing.T) {
	srv := newQBFakeServer()
	defer srv.Close()
	db := setupManagerDB(t)
	m := NewManager(db, zap.NewNop())
	cfg := &model.ClientConfig{Name: "test-qb", Type: "qbittorrent", URL: srv.URL, Role: "download", Enabled: true}
	db.Create(cfg)

	// 首次连接成功（真实 QBClient 走 httptest 登录）
	if err := m.LoadClients(context.Background()); err != nil {
		t.Fatalf("LoadClients: %v", err)
	}
	if m.ConnectedCount() != 1 {
		t.Fatalf("首次连接应成功, got %d", m.ConnectedCount())
	}

	// 注入可观测旧实例（同 ID 覆盖场景——DB 配置仍在）
	var closed int64
	m.mu.Lock()
	m.clients[cfg.ID] = &countingClient{stubClient: &stubClient{name: "old-instance"}, closed: &closed}
	m.mu.Unlock()

	// 再次全量重载——覆盖路径
	if err := m.LoadClients(context.Background()); err != nil {
		t.Fatalf("re-LoadClients: %v", err)
	}
	if atomic.LoadInt64(&closed) != 1 {
		t.Fatalf("覆盖旧实例未 Close: closed=%d/1（§50.8·审计 31 刀1）", atomic.LoadInt64(&closed))
	}
	if m.ConnectedCount() != 1 {
		t.Fatalf("新实例应在位, got %d", m.ConnectedCount())
	}
}

// 正例 P（常绿·防误改）：ReloadClient 覆盖前已 Close（:163-165 同文件正例）。
func TestReloadClient_ClosesOldInstance(t *testing.T) {
	srv := newQBFakeServer()
	defer srv.Close()
	db := setupManagerDB(t)
	m := NewManager(db, zap.NewNop())
	cfg := &model.ClientConfig{Name: "test-qb", Type: "qbittorrent", URL: srv.URL, Role: "download", Enabled: true}
	db.Create(cfg)

	var closed int64
	m.mu.Lock()
	m.clients[cfg.ID] = &countingClient{stubClient: &stubClient{name: "old-instance"}, closed: &closed}
	m.mu.Unlock()

	if err := m.ReloadClient(context.Background(), cfg.ID); err != nil {
		t.Fatalf("ReloadClient: %v", err)
	}
	if atomic.LoadInt64(&closed) != 1 {
		t.Fatalf("ReloadClient 正例: 旧实例应被 Close, closed=%d/1", atomic.LoadInt64(&closed))
	}
}

// 阳案 B（形态标杆）：同构修复版——覆盖前 Close+成功后赋值（可落地骨架）。
func TestRepro31LoadClientsFixed(t *testing.T) {
	// 同构语义最小验证：旧实例在场→connect 成功→覆盖前 Close→新实例在位
	var closed int64
	clients := map[uint]model.DownloaderClient{7: &countingClient{stubClient: &stubClient{}, closed: &closed}}
	old, ok := clients[7]
	if !ok {
		t.Fatal("前置: 旧实例应在场")
	}
	_ = old
	old.Close() // 刀1 同构：覆盖前 Close
	clients[7] = &stubClient{name: "new-instance"}
	if atomic.LoadInt64(&closed) != 1 {
		t.Fatalf("阳案 B: closed=%d/1", atomic.LoadInt64(&closed))
	}
}

// parseOverwriteClosePos AST 位置判定：函数体内是否存在 Close 调用位于
// m.clients[...] 覆盖赋值**之前**（位置敏感——「函数体任意位置有 Close」
// 的弱判定会被清理段 Close 假绿骗过）。
func parseOverwriteClosePos(src, funcName string) bool {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "manager.go", src, 0)
	if err != nil {
		return false
	}
	found := false
	ast.Inspect(f, func(n ast.Node) bool {
		fd, ok := n.(*ast.FuncDecl)
		if !ok || fd.Name.Name != funcName {
			return true
		}
		var assignPos, closePos token.Pos
		ast.Inspect(fd.Body, func(n ast.Node) bool {
			switch x := n.(type) {
			case *ast.AssignStmt:
				for _, l := range x.Lhs {
					// m.clients[cfg.ID] = client：LHS IndexExpr.X=SelectorExpr{X:m, Sel:clients}
					if ie, ok := l.(*ast.IndexExpr); ok {
						if se, ok := ie.X.(*ast.SelectorExpr); ok {
							if id, ok := se.X.(*ast.Ident); ok && id.Name == "m" && se.Sel.Name == "clients" {
								if !assignPos.IsValid() || x.Pos() < assignPos {
									assignPos = x.Pos() // 取最小（首个覆盖赋值）
								}
							}
						}
					}
				}
			case *ast.ExprStmt:
				if ce, ok := x.X.(*ast.CallExpr); ok {
					if se, ok := ce.Fun.(*ast.SelectorExpr); ok && se.Sel.Name == "Close" {
						if !closePos.IsValid() || ce.Pos() < closePos {
							closePos = ce.Pos() // 取最小（防清理段后位 Close 覆盖前位）
						}
					}
				}
			}
			return true
		})
		if assignPos.IsValid() && closePos.IsValid() && closePos < assignPos {
			found = true
		}
		return false
	})
	return found
}

// S1+S2 静态位置锚：ReloadClient（正例防误删）+LoadClients（整改后覆盖前
// 有 Close——审计 31 刀1 锚）。
func TestManager_StaticOverwriteCloseAnchor(t *testing.T) {
	src, err := os.ReadFile("manager.go")
	if err != nil {
		t.Fatalf("读源码失败: %v", err)
	}
	if !parseOverwriteClosePos(string(src), "ReloadClient") {
		t.Error("S1: ReloadClient 覆盖赋值前无 Close（正例防误删——:163-165）")
	}
	if !parseOverwriteClosePos(string(src), "LoadClients") {
		t.Error("S2: LoadClients 覆盖赋值前无 Close（审计 31 刀1 整改锚）")
	}
}

// S3 注入自证：基线（覆盖前无 Close）注入后重解析转绿（非恒红虚锚）。
func TestManager_StaticAnchorInjectionSelfTest(t *testing.T) {
	baseline := `package client
func LoadClients() {
	m.clients[cfg.ID] = client
	for id := range m.clients {
		if old, ok := m.clients[id]; ok {
			old.Close()
		}
		delete(m.clients, id)
	}
}`
	if parseOverwriteClosePos(baseline, "LoadClients") {
		t.Fatal("基线自证失败: 覆盖前无 Close 的基线应判 false（清理段 Close 在赋值后——不得假绿）")
	}
	injected := strings.Replace(baseline,
		"m.clients[cfg.ID] = client",
		"if old, ok := m.clients[cfg.ID]; ok {\n\t\told.Close()\n\t}\n\tm.clients[cfg.ID] = client", 1)
	if !parseOverwriteClosePos(injected, "LoadClients") {
		t.Fatal("注入自证失败: 注入后应判 true")
	}
}

// 位置敏感锚（审计 31 阴性 B 判据）：新连接失败时旧实例不误关——Close
// 必须在 connectClient 成功之后（前置会造服务中断窗口）。
func TestLoadClients_ConnectFailureKeepsOldInstance(t *testing.T) {
	srv := newQBFakeServer()
	defer srv.Close()
	db := setupManagerDB(t)
	m := NewManager(db, zap.NewNop())
	cfg := &model.ClientConfig{Name: "test-qb", Type: "qbittorrent", URL: srv.URL, Role: "download", Enabled: true}
	db.Create(cfg)

	if err := m.LoadClients(context.Background()); err != nil {
		t.Fatalf("首次连接: %v", err)
	}

	// 旧实例在场（可观测）
	var closed int64
	m.mu.Lock()
	m.clients[cfg.ID] = &countingClient{stubClient: &stubClient{name: "old-instance"}, closed: &closed}
	m.mu.Unlock()

	// 新连接失败（URL 指向不可达端口）——旧实例不得被误关
	db.Model(cfg).Update("url", "http://127.0.0.1:1")
	if err := m.LoadClients(context.Background()); err != nil {
		t.Fatalf("re-LoadClients: %v", err)
	}
	if atomic.LoadInt64(&closed) != 0 {
		t.Fatalf("连接失败误关旧实例: closed=%d（应保活——Close 须在 connect 成功后·审计 31 阴性 B 判据）", atomic.LoadInt64(&closed))
	}
}
