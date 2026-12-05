package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/ranfish/pt-forward/internal/model"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"
)

// §59.645 V-5 锚：CookieCloud config GET 脱敏——响应无明文 password
// （组合链钥匙口——审计 62 V-05）+passwordMasked/hasPassword 形态在场。

func newCookieCloudMaskEnv(t *testing.T) (*CookieCloudHandler, *gorm.DB) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open("file:ccmask_test?mode=memory&cache=shared"), &gorm.Config{
		Logger: gormlogger.Discard,
	})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := db.AutoMigrate(&model.CookieCloudConfig{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return &CookieCloudHandler{db: db}, db
}

func TestCookieCloudConfigGet_NoPlaintextPassword(t *testing.T) {
	h, db := newCookieCloudMaskEnv(t)
	secret := "S3cr3t!Pass"
	db.Create(&model.CookieCloudConfig{
		Mode: "remote", ServerURL: "https://cc.example.com",
		UUID: "test-uuid-123", Password: secret, CryptoType: "legacy",
	})

	req := httptest.NewRequest(http.MethodGet, "/api/v1/cookiecloud/config", nil)
	rec := httptest.NewRecorder()
	h.handleGetConfig(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status: %d", rec.Code)
	}
	var resp struct {
		Data struct {
			Password       string `json:"password"`
			PasswordMasked string `json:"passwordMasked"`
			HasPassword    bool   `json:"hasPassword"`
			UUID           string `json:"uuid"`
		} `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("parse: %v", err)
	}
	// P1：明文 password 键不得出现（响应体级断言——含键值全查）
	if resp.Data.Password != "" {
		t.Errorf("P1: 明文 password 出现: %q", resp.Data.Password)
	}
	if body := rec.Body.String(); containsPlain(body, secret) {
		t.Error("P1: 响应体含明文密码串")
	}
	// P2：脱敏回显形态在场（github_token 先例同款语义）
	if !resp.Data.HasPassword {
		t.Error("P2: hasPassword 应为 true")
	}
	if resp.Data.PasswordMasked == "" || resp.Data.PasswordMasked == secret {
		t.Errorf("P2: passwordMasked 形态异常: %q", resp.Data.PasswordMasked)
	}
	// P3：uuid 仍回显（三要素模型——uuid 非秘密·官方插件明文显示先例）
	if resp.Data.UUID != "test-uuid-123" {
		t.Errorf("P3: uuid 回显异常: %q", resp.Data.UUID)
	}
}

func containsPlain(body, secret string) bool {
	return len(secret) > 0 && len(body) >= len(secret) && (func() bool {
		for i := 0; i+len(secret) <= len(body); i++ {
			if body[i:i+len(secret)] == secret {
				return true
			}
		}
		return false
	})()
}
