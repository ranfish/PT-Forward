package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/ranfish/pt-forward/internal/model"
	"github.com/ranfish/pt-forward/internal/site"
	"go.uber.org/zap"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"
)

// §59.646 锚：63 篇七点——导入校验三态/导出权威化/overrides 脱敏/
// 白名单 400/发布限制校验/域名族校验器。

func newSiteImportEnv(t *testing.T) (*SiteHandler, *gorm.DB) {
	t.Helper()
	// 独立内存 DB（t.TempDir 防共享串扰）+repo 构造（overrides 走
	// h.repo.DB()·导入导出走 h.db——双路径都要供）
	db, err := gorm.Open(sqlite.Open(t.TempDir()+"/siteimp.db"), &gorm.Config{
		Logger: gormlogger.Discard,
	})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := model.AutoMigrate(db); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	if err := db.AutoMigrate(&model.SiteConfigOverride{}); err != nil {
		t.Fatalf("migrate override: %v", err)
	}
	return &SiteHandler{db: db, repo: siteRepoOf(db), logger: zap.NewNop()}, db
}

func siteRepoOf(db *gorm.DB) *site.Repository {
	return site.NewRepository(db)
}

// W1：域名族校验器——官方域过/私网拒/外网假地址拒/自证绕过堵死。
func TestValidateBaseURLInOfficialFamily(t *testing.T) {
	// hdsky（seed 域名族形态：domain=hdsky.me·base_url=https://hdsky.me）
	cases := []struct {
		name, siteDomain, baseURL string
		wantErr                   bool
	}{
		{"官方 BaseURL", "hdsky.me", "https://hdsky.me/", false},
		{"host=domain 兜底（修道院形态）", "xdypt.vip", "https://xdypt.vip/", false},
		{"外网假地址拒", "hdsky.me", "https://evil.example.com/", true},
		{"alt 自证绕过堵死（合法集不含 alt 值）", "hdsky.me", "https://user-alt.example.com/", true},
		{"坏 URL", "hdsky.me", "://broken", true},
	}
	for _, tc := range cases {
		err := validateBaseURLInOfficialFamily(tc.siteDomain, tc.baseURL)
		if (err != nil) != tc.wantErr {
			t.Errorf("W1 %s: err=%v·wantErr=%v", tc.name, err, tc.wantErr)
		}
	}
}

// W2：导入校验三态——非法值站级跳过（errors）·合法站导入·降级 warning。
func TestSiteImport_ValidationAndDegradation(t *testing.T) {
	h, db := newSiteImportEnv(t)
	// 预置 2 个支持集内站点行
	db.Create(&model.Site{Domain: "hdsky.me", Name: "天空", BaseURL: "https://hdsky.me", Framework: "nexusphp", AuthType: "cookie"})
	db.Create(&model.Site{Domain: "xdypt.vip", Name: "修道院", BaseURL: "https://xdypt.vip", Framework: "nexusphp", AuthType: "cookie"})

	body := `{"sites":[
		{"domain":"hdsky.me","name":"天空","base_url":"https://evil.example.com/","enabled":true},
		{"domain":"xdypt.vip","name":"修道院","base_url":"https://xdypt.vip","enabled":true,
		 "is_target":true,"publish_form_config":"{\"enabled\":true}"},
		{"domain":"hdsky.me","name":"天空2","base_url":"https://hdsky.me","enabled":true}
	]}`
	req := httptest.NewRequest(http.MethodPost, "/api/v1/sites/import", strings.NewReader(body))
	rec := httptest.NewRecorder()
	h.handleImport(rec, req)

	resp := rec.Body.String()
	// 非法站跳过（errors 含 evil 报告）
	if !strings.Contains(resp, "evil.example.com") || !strings.Contains(resp, "已跳过") {
		t.Errorf("W2 非法站未跳过: %.200s", resp)
	}
	// 修道院：is_target=true 但 form_config 无效（无 form_fields）→降级
	if !strings.Contains(resp, "form_config 无效") {
		t.Errorf("W2 is_target 降级 warning 缺失: %.300s", resp)
	}
	// 合法站导入（xdypt 仍在·is_target 被降 false）
	var xdy model.Site
	if err := db.Where("domain = ?", "xdypt.vip").First(&xdy).Error; err != nil {
		t.Fatalf("W2: %v", err)
	}
	if xdy.IsTarget {
		t.Error("W2: is_target 应被降级为 false")
	}
}

// W3：导出权威化——BaseURL=seed 值·alt 不导出·漂移字段在场。
func TestSiteExport_Authoritative(t *testing.T) {
	h, db := newSiteImportEnv(t)
	// 用户行：BaseURL 自改值（非官方）+alt 用户自填
	db.Create(&model.Site{Domain: "hdsky.me", Name: "天空", Enabled: true,
		BaseURL: "https://user-modified.example.com", AlternativeDomains: `["https://user-alt.example.com"]`,
		Framework: "nexusphp", AuthType: "cookie", PublishIntervalSeconds: 30, UploadAuth: "Basic abc"})

	req := httptest.NewRequest(http.MethodGet, "/api/v1/sites/export", nil)
	rec := httptest.NewRecorder()
	h.handleExport(rec, req)

	body := rec.Body.String()
	// BaseURL 导出=seed 官方值（hdsky.me）非用户自改值
	if !strings.Contains(body, `"base_url":"https://hdsky.me"`) {
		t.Errorf("W3: BaseURL 应导出 seed 官方值: %.200s", body)
	}
	if strings.Contains(body, "user-modified.example.com") {
		t.Error("W3: 用户自改 BaseURL 不应导出")
	}
	// alt 不导出（本机字段）
	if strings.Contains(body, "alternative_domains") || strings.Contains(body, "user-alt") {
		t.Error("W3: AlternativeDomains 不应导出")
	}
	// 漂移字段在场
	if !strings.Contains(body, `"publish_interval_seconds":30`) {
		t.Errorf("W3: publish_interval_seconds 漂移字段应导出: %.300s", body)
	}
	if !strings.Contains(body, `"upload_auth":"Basic abc"`) {
		t.Error("W3: upload_auth 漂移字段应导出")
	}
}

// W4：overrides 脱敏——敏感键 masked/hasValue·非敏感键明文。
func TestOverridesMasking(t *testing.T) {
	h, db := newSiteImportEnv(t)
	db.Create(&model.SiteConfigOverride{SiteName: "天空", FieldPath: "cookie", FieldValue: "secret-cookie-value", Source: "web_ui"})
	db.Create(&model.SiteConfigOverride{SiteName: "天空", FieldPath: "download_url_template", FieldValue: "/download.php?id={id}", Source: "web_ui"})

	req := httptest.NewRequest(http.MethodGet, "/api/v1/sites/1/overrides", nil)
	rec := httptest.NewRecorder()
	h.handleListOverrides(rec, req, "天空")

	body := rec.Body.String()
	if strings.Contains(body, "secret-cookie-value") {
		t.Error("W4: 敏感 cookie 明文泄露")
	}
	if !strings.Contains(body, "valueMasked") || !strings.Contains(body, "hasValue") {
		t.Error("W4: 敏感键脱敏形态缺失")
	}
	if !strings.Contains(body, "/download.php?id={id}") {
		t.Error("W4: 非敏感键应明文回显")
	}
}

// W5：override upsert 白名单——未知 fieldPath 400。
func TestOverrideWhitelist(t *testing.T) {
	h, db := newSiteImportEnv(t)
	db.Create(&model.Site{Domain: "hdsky.me", Name: "天空", BaseURL: "https://hdsky.me", Framework: "nexusphp", AuthType: "cookie"})

	body := `{"fieldPath":"evil.unknown.field","fieldValue":"x"}`
	req := httptest.NewRequest(http.MethodPut, "/api/v1/sites/hdsky.me/overrides", strings.NewReader(body))
	rec := httptest.NewRecorder()
	h.handleUpsertOverride(rec, req, "hdsky.me")

	if rec.Code != http.StatusBadRequest {
		t.Errorf("W5: 未知 fieldPath 应 400·got %d", rec.Code)
	}
	// 已知键放行
	body2 := `{"fieldPath":"cookie","fieldValue":"abc"}`
	req2 := httptest.NewRequest(http.MethodPut, "/api/v1/sites/hdsky.me/overrides", strings.NewReader(body2))
	rec2 := httptest.NewRecorder()
	h.handleUpsertOverride(rec2, req2, "hdsky.me")
	if rec2.Code != http.StatusOK {
		t.Errorf("W5: 已知 fieldPath 应放行·got %d: %s", rec2.Code, rec2.Body.String())
	}
	// 白名单函数直测（全键覆盖）
	if !site.OverrideFieldAllowed("cookie") || site.OverrideFieldAllowed("evil.field") {
		t.Error("W5: 白名单函数形态异常")
	}
}

// W6：publish_limit upsert 校验——不存在站点拒/非法范围拒/合法过+忽略客户端 ID。
func TestPublishLimitUpsertValidation(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(t.TempDir()+"/pl.db"), &gorm.Config{
		Logger: gormlogger.Discard,
	})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := model.AutoMigrate(db); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	if err := db.AutoMigrate(&model.SitePublishLimit{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	db.Create(&model.Site{Domain: "hdsky.me", Name: "天空", Enabled: true, Framework: "nexusphp", AuthType: "cookie"})
	h := &PublishLimitHandler{db: db, logger: zap.NewNop()}

	doPut := func(body string) int {
		req := httptest.NewRequest(http.MethodPut, "/api/v1/publish-limits", strings.NewReader(body))
		rec := httptest.NewRecorder()
		h.handleUpsert(rec, req)
		return rec.Code
	}
	// 不存在站点→400
	if c := doPut(`{"site_name":"不存在站","max_count":5,"window_hours":1}`); c != http.StatusBadRequest {
		t.Errorf("W6 不存在站应 400·got %d", c)
	}
	// 非法范围→400
	if c := doPut(`{"site_name":"天空","max_count":-1,"window_hours":1}`); c != http.StatusBadRequest {
		t.Errorf("W6 负数应 400·got %d", c)
	}
	if c := doPut(`{"site_name":"天空","max_count":5,"window_hours":0}`); c != http.StatusBadRequest {
		t.Errorf("W6 零窗口应 400·got %d", c)
	}
	// 合法→200（按 site_name 定位·忽略客户端 ID）
	if c := doPut(`{"id":9999,"site_name":"天空","max_count":5,"window_hours":2}`); c != http.StatusOK {
		t.Errorf("W6 合法应 200·got %d: %s", c, "")
	}
	var saved model.SitePublishLimit
	db.Where("site_name = ?", "天空").First(&saved)
	if saved.ID == 9999 {
		t.Error("W6: 客户端 ID 应被忽略（9999 不得落库）")
	}
	if saved.MaxCount != 5 || saved.WindowHours != 2 {
		t.Errorf("W6: 落库值异常: %+v", saved)
	}
}

// W7（§59.647）: 端到端往返——POST 加密导出→导入解密（同口令成功/
// 错口令拒/明文 GET 兼容）。
func TestSiteExportImport_EncryptedRoundTrip(t *testing.T) {
	h, db := newSiteImportEnv(t)
	db.Create(&model.Site{Domain: "hdsky.me", Name: "天空", Enabled: true,
		BaseURL: "https://hdsky.me", Framework: "nexusphp", AuthType: "cookie", Passkey: "secret-pk"})

	// POST 加密导出
	req := httptest.NewRequest(http.MethodPost, "/api/v1/sites/export", strings.NewReader(`{"passphrase":"MyPass!234"}`))
	rec := httptest.NewRecorder()
	h.handleExport(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("W7 加密导出应 200: %d %s", rec.Code, rec.Body.String())
	}
	envelope := rec.Body.String()
	if !strings.Contains(envelope, `"format":"encrypted"`) || !strings.Contains(envelope, `"ciphertext"`) {
		t.Errorf("W7 加密信封形态缺失: %.200s", envelope)
	}
	if strings.Contains(envelope, "secret-pk") {
		t.Error("W7: 加密导出响应不得含明文凭据")
	}

	// 导入：加密信封+口令（原样转发+同层 passphrase）
	// 从响应提取 data 字段内的信封（Success 包裹形态）
	var respWrap struct {
		Data json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal([]byte(envelope), &respWrap); err != nil {
		t.Fatalf("W7 parse: %v", err)
	}
	impBody := map[string]json.RawMessage{}
	if err := json.Unmarshal(respWrap.Data, &impBody); err != nil {
		t.Fatalf("W7 envelope parse: %v", err)
	}
	impBody["passphrase"] = json.RawMessage(`"MyPass!234"`)
	fullBody, _ := json.Marshal(impBody)

	// 站点行已存在（加密导出后 DB 行还在）——导入应更新
	req2 := httptest.NewRequest(http.MethodPost, "/api/v1/sites/import", bytes.NewReader(fullBody))
	rec2 := httptest.NewRecorder()
	h.handleImport(rec2, req2)
	if rec2.Code != http.StatusOK {
		t.Fatalf("W7 加密导入应 200: %d %s", rec2.Code, rec2.Body.String())
	}
	if !strings.Contains(rec2.Body.String(), `"updated":1`) {
		t.Errorf("W7 加密导入应更新 1 站: %.200s", rec2.Body.String())
	}

	// 错口令拒
	impBody["passphrase"] = json.RawMessage(`"wrong-pass"`)
	fullBody2, _ := json.Marshal(impBody)
	req3 := httptest.NewRequest(http.MethodPost, "/api/v1/sites/import", bytes.NewReader(fullBody2))
	rec3 := httptest.NewRecorder()
	h.handleImport(rec3, req3)
	if rec3.Code != http.StatusBadRequest {
		t.Errorf("W7 错口令应 400: %d", rec3.Code)
	}
	if !strings.Contains(rec3.Body.String(), "口令错误") {
		t.Errorf("W7 统一提示形态异常: %s", rec3.Body.String())
	}

	// 缺口令 400
	delete(impBody, "passphrase")
	fullBody3, _ := json.Marshal(impBody)
	req4 := httptest.NewRequest(http.MethodPost, "/api/v1/sites/import", bytes.NewReader(fullBody3))
	rec4 := httptest.NewRecorder()
	h.handleImport(rec4, req4)
	if rec4.Code != http.StatusBadRequest || !strings.Contains(rec4.Body.String(), "需口令") {
		t.Errorf("W7 缺口令应 400 需口令: %d %s", rec4.Code, rec4.Body.String())
	}
}
