package api

import (
	"bytes"
	"context"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/ranfish/pt-forward/internal/client"
	"github.com/ranfish/pt-forward/internal/download"
	"github.com/ranfish/pt-forward/internal/model"

	"go.uber.org/zap"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"
)

// §59.657 锚：审计 65 篇——V-01 SSRF 门 / V-02 配置写入校验 /
// V-03 池错误文案区分 / V-06 手动加种幂等门。
// 惯例：client_gate_test 同款（sqlite+AutoMigrate+直调 handler）。

func newDownloadAuditEnv(t *testing.T) (*DownloadHandler, *gorm.DB) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(t.TempDir()+"/dl65.db"), &gorm.Config{
		Logger: gormlogger.Discard,
	})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := model.AutoMigrate(db); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	// 空池 Manager（Get 恒 not found——§59.651 自愈在位但池为空）
	mgr := client.NewManager(db, zap.NewNop())
	return &DownloadHandler{
		repo:      download.NewRepository(db),
		db:        db,
		clientMgr: mgr,
		logger:    zap.NewNop(),
	}, db
}

func addJSON(t *testing.T, h *DownloadHandler, body string) *httptest.ResponseRecorder {
	t.Helper()
	w := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodPost, "/api/v1/downloads", strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	h.handleAdd(w, r)
	return w
}

// V-01：URL 拉取 SSRF 门——scheme 白名单（http/https）+ 私网/环回/保留段
// 拒绝（ValidatePublicURL 惯例对齐 site/rss/iyuu 外源 URL 三先例）。
func TestHandleAdd_SSRFGate_V01(t *testing.T) {
	h, _ := newDownloadAuditEnv(t)
	bad := []string{
		"file:///etc/passwd",                    // 非 http/https scheme
		"gopher://example.com/x",                // 非 http/https scheme
		"http://127.0.0.1:8080/t.torrent",       // 环回
		"http://10.0.0.5/t.torrent",             // 私网 A 段
		"http://192.168.1.1/t.torrent",          // 私网 C 段
		"http://169.254.169.254/latest/meta",    // 链路本地/云元数据
		"http://localhost:8765/healthz",         // localhost 主机名
	}
	for _, u := range bad {
		body, _ := json.Marshal(map[string]any{"clientId": 1, "url": u})
		w := addJSON(t, h, string(body))
		if w.Code != http.StatusBadRequest {
			t.Errorf("V-01: %s 应 400，实 %d", u, w.Code)
			continue
		}
		if !strings.Contains(w.Body.String(), "下载链接不合法") {
			t.Errorf("V-01: %s 应命中 SSRF 门文案，实: %s", u, w.Body.String())
		}
	}
}

// V-02 POST：client 存在性强校验（原 First 失败跳过角色检查——不存在的
// client 直接放行建孤儿配置）。
func TestHandleConfigs_POSTClientNotExist_V02(t *testing.T) {
	h, _ := newDownloadAuditEnv(t)
	body, _ := json.Marshal(map[string]any{"client_uid": 999})
	w := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodPost, "/api/v1/downloads/configs", strings.NewReader(string(body)))
	r.Header.Set("Content-Type", "application/json")
	h.handleConfigs(w, r, "")
	if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "下载器不存在") {
		t.Errorf("V-02 POST: 不存在 client 应 400「下载器不存在」，实 %d: %s", w.Code, w.Body.String())
	}
}

// V-02 POST：seeding 角色拒绝（既有语义保持）+ 非法 cron/scope 拒绝 +
// 合法载荷 200 + 越权字段忽略（专用结构体天然不收）。
func TestHandleConfigs_POSTValidation_V02(t *testing.T) {
	h, db := newDownloadAuditEnv(t)
	db.Create(&model.ClientConfig{ID: 31, Name: "D31", Type: "qbittorrent",
		URL: "http://127.0.0.1:9", Role: "download", Enabled: true})
	db.Create(&model.ClientConfig{ID: 32, Name: "S32", Type: "transmission",
		URL: "http://127.0.0.1:9", Role: "seeding", Enabled: true})

	post := func(payload map[string]any) *httptest.ResponseRecorder {
		body, _ := json.Marshal(payload)
		w := httptest.NewRecorder()
		r := httptest.NewRequest(http.MethodPost, "/api/v1/downloads/configs", strings.NewReader(string(body)))
		r.Header.Set("Content-Type", "application/json")
		h.handleConfigs(w, r, "")
		return w
	}

	// ① seeding 角色拒
	if w := post(map[string]any{"client_uid": 32}); w.Code != http.StatusBadRequest ||
		!strings.Contains(w.Body.String(), "刷流专用") {
		t.Errorf("V-02: seeding 应拒，实 %d: %s", w.Code, w.Body.String())
	}
	// ② 非法 cron（cronToInterval 解析不了→运行时静默 20s 的脚枪）
	if w := post(map[string]any{"client_uid": 31, "maindata_cron": "0 3 * * *"}); w.Code != http.StatusBadRequest ||
		!strings.Contains(w.Body.String(), "同步周期格式不合法") {
		t.Errorf("V-02: 非法 cron 应拒，实 %d: %s", w.Code, w.Body.String())
	}
	// ③ 非法 scope
	if w := post(map[string]any{"client_uid": 31, "scope": "wild"}); w.Code != http.StatusBadRequest {
		t.Errorf("V-02: 非法 scope 应拒，实 %d", w.Code)
	}
	// ④ 合法载荷 + 越权字段忽略（磁盘字段不收）+ enabled=false 显式落库
	w := post(map[string]any{"client_uid": 31, "enabled": false, "min_disk_space_gb": 999.0})
	if w.Code != http.StatusOK {
		t.Fatalf("V-02: 合法载荷应 200，实 %d: %s", w.Code, w.Body.String())
	}
	var cfg model.SeedingClientConfig
	if err := db.Where("client_uid = ?", 31).First(&cfg).Error; err != nil {
		t.Fatalf("V-02: 配置应落库: %v", err)
	}
	if cfg.MinDiskSpaceGB == 999 {
		t.Error("V-02: 越权字段 min_disk_space_gb 不应写入（专用结构体白名单）")
	}
	if cfg.Enabled {
		t.Error("V-02: enabled=false 应显式落库（原 gorm default:true 零值陷阱吃掉 false）")
	}
	if cfg.Role != "download" {
		t.Errorf("V-02: role 应 download，实 %q", cfg.Role)
	}
}

// V-02 PUT：白名单 + client_uid 不可变 + 404 空态 + 校验矩阵。
func TestHandleConfigs_PUTWhitelist_V02(t *testing.T) {
	h, db := newDownloadAuditEnv(t)
	db.Create(&model.ClientConfig{ID: 41, Name: "D41", Type: "qbittorrent",
		URL: "http://127.0.0.1:9", Role: "download", Enabled: true})
	cfg := model.SeedingClientConfig{ClientUID: 41, Role: "download", Enabled: true,
		MainDataCron: "*/20 * * * *", Scope: "managed"}
	db.Create(&cfg)

	put := func(payload map[string]any) *httptest.ResponseRecorder {
		idStr := strconv.FormatUint(uint64(cfg.ID), 10)
		body, _ := json.Marshal(payload)
		w := httptest.NewRecorder()
		r := httptest.NewRequest(http.MethodPut, "/api/v1/downloads/configs/"+idStr, strings.NewReader(string(body)))
		r.Header.Set("Content-Type", "application/json")
		h.handleConfigs(w, r, idStr)
		return w
	}

	// ① 不存在 id → 404（原 Updates 影响 0 行静默成功——空态三问）
	{
		idStr := "99999"
		body, _ := json.Marshal(map[string]any{"enabled": true})
		w := httptest.NewRecorder()
		r := httptest.NewRequest(http.MethodPut, "/api/v1/downloads/configs/"+idStr, strings.NewReader(string(body)))
		r.Header.Set("Content-Type", "application/json")
		h.handleConfigs(w, r, idStr)
		if w.Code != http.StatusNotFound {
			t.Errorf("V-02 PUT: 空态应 404，实 %d: %s", w.Code, w.Body.String())
		}
	}
	// ② client_uid 变更拒
	if w := put(map[string]any{"client_uid": 999, "enabled": true}); w.Code != http.StatusBadRequest ||
		!strings.Contains(w.Body.String(), "client_uid 不可变更") {
		t.Errorf("V-02 PUT: client_uid 变更应拒，实 %d: %s", w.Code, w.Body.String())
	}
	// ③ 未知字段拒
	if w := put(map[string]any{"reject_rule_ids": "1,2"}); w.Code != http.StatusBadRequest ||
		!strings.Contains(w.Body.String(), "不允许更新的字段") {
		t.Errorf("V-02 PUT: 未知字段应拒，实 %d: %s", w.Code, w.Body.String())
	}
	// ④ 非法 cron
	if w := put(map[string]any{"maindata_cron": "daily"}); w.Code != http.StatusBadRequest {
		t.Errorf("V-02 PUT: 非法 cron 应拒，实 %d", w.Code)
	}
	// ⑤ 非法 scope
	if w := put(map[string]any{"scope": "x"}); w.Code != http.StatusBadRequest {
		t.Errorf("V-02 PUT: 非法 scope 应拒，实 %d", w.Code)
	}
	// ⑥ 同值 client_uid（前端编辑态回传）→ 忽略不拒 + 白名单字段更新成功
	w := put(map[string]any{"client_uid": 41, "enabled": false, "maindata_cron": "*/45 * * * *"})
	if w.Code != http.StatusOK {
		t.Fatalf("V-02 PUT: 合法载荷应 200，实 %d: %s", w.Code, w.Body.String())
	}
	var got model.SeedingClientConfig
	db.First(&got, cfg.ID)
	if got.Enabled || got.MainDataCron != "*/45 * * * *" {
		t.Errorf("V-02 PUT: 更新未生效 enabled=%v cron=%q", got.Enabled, got.MainDataCron)
	}
	if got.ClientUID != 41 {
		t.Errorf("V-02 PUT: client_uid 被意外改动: %d", got.ClientUID)
	}
}

// V-03：Get 失败时区分「不存在」与「未连接（自愈中）」。
func TestHandleAdd_PoolErrorMessages_V03(t *testing.T) {
	h, db := newDownloadAuditEnv(t)

	// multipart 携带 torrent 文件 → 走到 clientMgr.Get（空池恒失败）
	mkReq := func(clientID string) *httptest.ResponseRecorder {
		var buf bytes.Buffer
		mw := multipart.NewWriter(&buf)
		fw, _ := mw.CreateFormFile("torrent", "t.torrent")
		fw.Write([]byte("d4:infod6:lengthi1eee"))
		mw.WriteField("client_id", clientID)
		mw.Close()
		w := httptest.NewRecorder()
		r := httptest.NewRequest(http.MethodPost, "/api/v1/downloads", &buf)
		r.Header.Set("Content-Type", mw.FormDataContentType())
		h.handleAdd(w, r)
		return w
	}

	// ① DB 无此 client → 「下载器不存在」
	if w := mkReq("77"); w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "下载器不存在") {
		t.Errorf("V-03: 不存在应区分，实 %d: %s", w.Code, w.Body.String())
	}
	// ② DB 有 client 但池未连接 → 「未连接」
	db.Create(&model.ClientConfig{ID: 78, Name: "D78", Type: "qbittorrent",
		URL: "http://127.0.0.1:9", Role: "download", Enabled: true})
	if w := mkReq("78"); w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "未连接") {
		t.Errorf("V-03: 未连接应区分，实 %d: %s", w.Code, w.Body.String())
	}
}

// V-06：手动加种幂等门——同 client 同 hash 未删除任务存在时返回既有行。
func TestPersistManualTask_Idempotency_V06(t *testing.T) {
	h, db := newDownloadAuditEnv(t)
	result := &model.AddResult{InfoHash: "hash-v06", Name: "n"}

	// ① 首次 → 建行
	t1, err := h.persistManualTask(mkCtx(), 5, result, "cat", false)
	if err != nil || t1.ID == 0 {
		t.Fatalf("V-06 ①: 首次应建行: %v", err)
	}
	// ② 重复 → 返回既有行（不建新行）
	t2, err := h.persistManualTask(mkCtx(), 5, result, "cat", false)
	if err != nil {
		t.Fatalf("V-06 ②: %v", err)
	}
	if t2.ID != t1.ID {
		t.Errorf("V-06 ②: 幂等应返回既有行 %d，实 %d", t1.ID, t2.ID)
	}
	var cnt int64
	db.Model(&model.DownloadTask{}).Where("client_uid = ? AND info_hash = ?", 5, "hash-v06").Count(&cnt)
	if cnt != 1 {
		t.Errorf("V-06 ②: 应 1 行，实 %d", cnt)
	}
	// ③ 已删行不计存活集（与 syncer FindExistingHashes 同语义）→ 建新行
	db.Model(&model.DownloadTask{}).Where("id = ?", t1.ID).
		Updates(map[string]any{"status": model.DownloadStatusDeleted, "delete_action": model.DeleteActionExternal})
	t3, err := h.persistManualTask(mkCtx(), 5, result, "cat", false)
	if err != nil || t3.ID == 0 || t3.ID == t1.ID {
		t.Fatalf("V-06 ③: 已删形态应建新行: id=%d err=%v", t3.ID, err)
	}
	if t3.Status != model.DownloadStatusDownloading {
		t.Errorf("V-06 ③: 新行应为 downloading，实 %s", t3.Status)
	}
}

func mkCtx() context.Context { return context.Background() }
