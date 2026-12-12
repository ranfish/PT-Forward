package api

import (
	"net/http"
	"strings"
	"testing"
)

// §59.688 审计85 V-02 锚：加密密钥管理三路（明文零回读+confirm 确认+
// 更新落库）。原缺陷：GET 明文回读（密钥泄露面）+POST 裸替换无确认
// 无审计（不可逆破坏静默通过）。
func TestSystemEncryptionKey_Anchors(t *testing.T) {
	env := setupTestEnv(t)

	// ① GET：未设置 → configured=false + 无明文字段
	w := env.doRequest("GET", "/api/v1/system/encryption-key", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("get empty: expected 200, got %d: %s", w.Code, w.Body.String())
	}
	if strings.Contains(w.Body.String(), `"key"`) {
		t.Errorf("GET must not return key field: %s", w.Body.String())
	}
	if !strings.Contains(w.Body.String(), `"configured":false`) {
		t.Errorf("GET should return configured=false: %s", w.Body.String())
	}

	// ② POST 无 confirm → 400（高破坏操作二次确认锚）
	w = env.doRequest("POST", "/api/v1/system/encryption-key", map[string]string{"key": "new-key-123"})
	if w.Code != http.StatusBadRequest {
		t.Errorf("post without confirm: expected 400, got %d: %s", w.Code, w.Body.String())
	}

	// ③ POST confirm=true → 200 + 落库 + GET 指纹化回读
	w = env.doRequest("POST", "/api/v1/system/encryption-key", map[string]interface{}{"key": "new-key-123", "confirm": true})
	if w.Code != http.StatusOK {
		t.Fatalf("post with confirm: expected 200, got %d: %s", w.Code, w.Body.String())
	}
	w = env.doRequest("GET", "/api/v1/system/encryption-key", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("get after set: expected 200, got %d", w.Code)
	}
	body := w.Body.String()
	if !strings.Contains(body, `"configured":true`) {
		t.Errorf("GET should return configured=true: %s", body)
	}
	if !strings.Contains(body, `"fingerprint"`) {
		t.Errorf("GET should return fingerprint: %s", body)
	}
	// 明文与指纹互斥：密钥本体绝不出现在响应
	if strings.Contains(body, "new-key-123") {
		t.Errorf("GET must not leak key material: %s", body)
	}
}

// §59.688 审计85 V-03 锚：OTA 目标版本显式确认（无 version → 400——
// 防误触/降级；版本不匹配路需 GitHub mock·此处锁必填门）。
func TestSystemUpdate_VersionGate(t *testing.T) {
	env := setupTestEnv(t)

	// 无 body/无 version → 400（请求门在最前·不触 GitHub）
	w := env.doRequest("POST", "/api/v1/system/update", nil)
	if w.Code != http.StatusBadRequest {
		t.Errorf("update without version: expected 400, got %d: %s", w.Code, w.Body.String())
	}
	w = env.doRequest("POST", "/api/v1/system/update", map[string]string{})
	if w.Code != http.StatusBadRequest {
		t.Errorf("update empty version: expected 400, got %d: %s", w.Code, w.Body.String())
	}
}
