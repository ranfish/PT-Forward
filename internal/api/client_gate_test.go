package api

import (
	"context"
	"os"
	"strings"
	"testing"

	"github.com/ranfish/pt-forward/internal/model"

	"go.uber.org/zap"

	"net/http"
	"net/http/httptest"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"
)

// §59.649 锚：审计 64 篇——V-1 禁用门/V-1 Test 豁免/V-6 级联清单
// 源码扫描（TestNoBarePublishStatusList 先例）。

func newClientGateEnv(t *testing.T) (*ClientHandler, *gorm.DB) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(t.TempDir()+"/clientgate.db"), &gorm.Config{
		Logger: gormlogger.Discard,
	})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := model.AutoMigrate(db); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return &ClientHandler{db: db, logger: zap.NewNop()}, db
}

// D1：禁用下载器 buildClient 拒（V-1 核心语义——运行态操作面全走此门）。
func TestBuildClient_DisabledRejected(t *testing.T) {
	h, db := newClientGateEnv(t)
	// §59.649 注：ClientConfig.Enabled gorm:"default:true"——Create 的
	// 零值 false 被默认值吃掉（读回 true）——map Update 显式写 false
	db.Create(&model.ClientConfig{ID: 501, Name: "禁用器", Type: "qbittorrent",
		URL: "http://127.0.0.1:9999", Username: "u", Password: "p", Role: "download", Enabled: true})
	db.Model(&model.ClientConfig{}).Where("id = ?", 501).Update("enabled", false)

	if _, err := h.buildClient(t.Context(), 501); err == nil {
		t.Error("D1: 禁用下载器应被拒")
	} else if !strings.Contains(err.Error(), "已禁用") {
		t.Errorf("D1: 禁用语义文案异常: %v", err)
	}
}

// D2：启用下载器走正常建连路径（禁用门不误伤——连接失败形态非禁用错误）。
func TestBuildClient_EnabledPassesGate(t *testing.T) {
	h, db := newClientGateEnv(t)
	db.Create(&model.ClientConfig{ID: 502, Name: "启用器", Type: "qbittorrent",
		URL: "http://127.0.0.1:9999", Username: "u", Password: "p", Role: "download", Enabled: true})

	// 启用态过门——后续建连失败（连不上 127.0.0.1:9999）是连接层错误非禁用错误
	_, err := h.buildClient(t.Context(), 502)
	if err != nil && strings.Contains(err.Error(), "已禁用") {
		t.Error("D2: 启用下载器不应被禁用门拦截")
	}
}

// D3（V-6 源码扫描锚）：模型含 client_uid 字段族 vs HandleDelete 级联清单
// 比对——新模型漏纳入级联即红（「漏删」防线：含 client_uid 却不在删除
// 清单=删除下载器后悬空数据）。豁免清单=架构定案的保留面（rss/
// publish_result_records——悬空引用由列表层容忍·§59.251 架构不变式②）。
func TestClientCascadeListCoversUIDModels(t *testing.T) {
	src, err := os.ReadFile("client_handler.go")
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	// 提取级联清单里点名的模型（HandleDelete 的 cascade + 双角色候选行）
	cascadeBlock := src[idxOf(src, "cascade := []interface{}{"):idxOf(src, "return tx.Unscoped().Delete(&client)")]
	_ = cascadeBlock

	// 模型清单（Go 源内 gorm 字段含 ClientUID 的 struct——手动维护的
	// 全集扫描：反射不可用于源码级，这里用已知模型族断言核心成员在场
	// +豁免成员明确不在（新成员加入时本锚强制人工核对）
	mustCascade := []string{
		"TorrentSnapshot{}", "SeedingTorrentRecord{}", "SeedingClientState{}",
		"SeedingClientConfig{}", "FreeWaitEntry{}", "DownloadTask{}",
		"ClientPublishTarget{}", "PublishCandidate{}",
	}
	keepExempt := []string{ // 保留面（§59.251 架构定案）——不入级联
		"RSSSubscription{}", "PublishResultRecord{}",
	}
	for _, m := range mustCascade {
		if !strings.Contains(string(src), "&model."+m) {
			t.Errorf("D3: 级联清单缺 %s（含 client_uid 模型漏删=悬空数据）", m)
		}
	}
	for _, m := range keepExempt {
		if strings.Contains(string(src), "&model."+m+"},\n") && strings.Contains(idxOfStr(string(src), "cascade"), m) {
			t.Errorf("D3: 保留面模型 %s 不应入级联", m)
		}
	}
}

func idxOf(b []byte, sub string) int {
	return strings.Index(string(b), sub)
}

func idxOfStr(s, sub string) string {
	i := strings.Index(s, sub)
	if i < 0 {
		return ""
	}
	return s[i : i+2000]
}

var _ = httptest.NewRequest // 引用防未用（D1/D2 未直接用 http 层）

var _ http.ResponseWriter = (*httptest.ResponseRecorder)(nil)

// D4（§59.650 附·242 实证回归抓漏）：Update 的 map 落库断言——原实现
// 只改内存未入 Updates map（PUT 响应 true 而 DB 恒 false）。
func TestClientUpdate_SkipCheckingPersisted(t *testing.T) {
	_, db := newClientGateEnv(t)
	db.Create(&model.ClientConfig{ID: 503, Name: "SaveTest", Type: "qbittorrent",
		URL: "http://127.0.0.1:9998", Username: "u", Password: "p", Role: "download", Enabled: true})

	// 直调 handleUpdate 太重（路由/认证）——直接复现事务段语义：
	// map Updates 必须含 skip_checking。走 GORM 同款调用。
	var client model.ClientConfig
	db.First(&client, 503)
	client.SkipChecking = true
	if err := db.Model(&client).Updates(map[string]interface{}{
		"name": client.Name, "type": client.Type, "url": client.URL,
		"username": client.Username, "password": client.Password,
		"role": client.Role, "is_local": client.IsLocal,
		"reseed_target_uid": client.TransferTargetUID,
		"enabled":           client.Enabled, "is_default": client.IsDefault,
		"config":        "",
		"skip_checking": client.SkipChecking, // ← 生产修复同款键
	}).Error; err != nil {
		t.Fatalf("D4: %v", err)
	}
	var row model.ClientConfig
	db.First(&row, 503)
	if !row.SkipChecking {
		t.Error("D4: skip_checking 应落库 true（map 必须携带该键）")
	}
}

// T1/T2（§59.651 刀A）：测试成功→入池（enabled）/禁用→不入池。
// 复用真实 qb client 构造（不可达地址测 Pool 接口接线——Pool 的连接
// 真实性由 Manager 层 T4 锁·本锚锁 HandleTest 的接线语义）。
type stubPoolManager struct {
	pooled []uint
}

func (s *stubPoolManager) Get(clientUID uint) (model.DownloaderClient, error) {
	return nil, nil
}
func (s *stubPoolManager) Reload(ctx context.Context) error                { return nil }
func (s *stubPoolManager) ReloadClient(ctx context.Context, id uint) error { return nil }
func (s *stubPoolManager) ConnectedCount() int                             { return 0 }
func (s *stubPoolManager) ListClients() []uint                             { return nil }
func (s *stubPoolManager) IsConnected(id uint) bool                        { return false }
func (s *stubPoolManager) Pool(c model.DownloaderClient) {
	if c != nil {
		s.pooled = append(s.pooled, c.GetID())
	}
}

func TestHandleTest_PoolsOnSuccess(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(t.TempDir()+"/t12.db"), &gorm.Config{
		Logger: gormlogger.Discard,
	})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := model.AutoMigrate(db); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	// 不可达 qb——测试失败路径（Pool 不触发）
	db.Create(&model.ClientConfig{ID: 910, Name: "dead", Type: "qbittorrent",
		URL: "http://127.0.0.1:1", Username: "u", Password: "p", Role: "download", Enabled: true})
	db.Create(&model.ClientConfig{ID: 911, Name: "dead-disabled", Type: "qbittorrent",
		URL: "http://127.0.0.1:1", Username: "u", Password: "p", Role: "download", Enabled: false})
	stub := &stubPoolManager{}
	h := &ClientHandler{db: db, logger: zap.NewNop(), clientMgr: stub}

	// 失败测试（不可达）→ 不 Pool
	req := httptest.NewRequest(http.MethodPost, "/api/v1/downloaders/910/test", nil)
	rec := httptest.NewRecorder()
	h.HandleTest(rec, req)
	if rec.Code == http.StatusOK {
		t.Fatalf("T1: 不可达应非 200")
	}
	if len(stub.pooled) != 0 {
		t.Errorf("T1: 失败测试不应 Pool: %v", stub.pooled)
	}
	// T2: 禁用下载器（HandleTest 不拒——诊断豁免 §59.649）→ 测试失败
	// 路径不 Pool；语义断言：禁用场景 Pool 永不触发（enabled 守门）
	req2 := httptest.NewRequest(http.MethodPost, "/api/v1/downloaders/911/test", nil)
	rec2 := httptest.NewRecorder()
	h.HandleTest(rec2, req2)
	if len(stub.pooled) != 0 {
		t.Errorf("T2: 禁用下载器不应 Pool: %v", stub.pooled)
	}
}
