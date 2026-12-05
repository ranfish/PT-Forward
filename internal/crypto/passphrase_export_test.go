package crypto

import (
	"testing"
)

// §59.647 锚：口令加密导出 helper 五态——往返/错口令/坏文件/空口令/
// 识别探测。

// E1：加密往返——导出→解密=原文（含非 ASCII/JSON 结构）。
func TestExportPassphraseRoundTrip(t *testing.T) {
	plaintext := []byte(`{"sites":[{"domain":"hdsky.me","passkey":"中文密钥§"}]}`)
	env, err := EncryptExportWithPassphrase(plaintext, "MyPass!234")
	if err != nil {
		t.Fatalf("encrypt: %v", err)
	}
	got, err := DecryptExportWithPassphrase(env, "MyPass!234")
	if err != nil {
		t.Fatalf("decrypt: %v", err)
	}
	if string(got) != string(plaintext) {
		t.Errorf("E1: 往返不一致: %q", got)
	}
	// 同口令不同盐：两次加密密文不同（防彩虹表比对）
	env2, _ := EncryptExportWithPassphrase(plaintext, "MyPass!234")
	if string(env) == string(env2) {
		t.Error("E1: 两次加密输出应不同（随机盐）")
	}
}

// E2：错口令统一拒（不泄露失败原因区分）。
func TestExportPassphraseWrong(t *testing.T) {
	env, _ := EncryptExportWithPassphrase([]byte("x"), "right-pass")
	if _, err := DecryptExportWithPassphrase(env, "wrong-pass"); err == nil {
		t.Error("E2: 错口令应拒")
	} else if err.Error() != "口令错误或文件损坏" {
		t.Errorf("E2: 统一提示形态异常: %v", err)
	}
}

// E3：坏文件（密文篡改→GCM tag 失败）。
func TestExportPassphraseTampered(t *testing.T) {
	env, _ := EncryptExportWithPassphrase([]byte("x"), "pass")
	// 篡改密文末字节
	tampered := append([]byte{}, env[:len(env)-3]...)
	tampered = append(tampered, 'A', 'A', 'A')
	if _, err := DecryptExportWithPassphrase(tampered, "pass"); err == nil {
		t.Error("E3: 篡改文件应拒")
	}
	// 坏 JSON
	if _, err := DecryptExportWithPassphrase([]byte("{not-json"), "pass"); err == nil {
		t.Error("E3: 坏 JSON 应拒")
	}
}

// E4：空口令——加密拒/解密拒。
func TestExportPassphraseEmpty(t *testing.T) {
	if _, err := EncryptExportWithPassphrase([]byte("x"), ""); err == nil {
		t.Error("E4: 空口令加密应拒")
	}
	if _, err := DecryptExportWithPassphrase([]byte(`{"format":"encrypted"}`), ""); err == nil {
		t.Error("E4: 空口令解密应拒")
	}
}

// E5：识别探测——加密信封 true/明文 false/坏 JSON false。
func TestIsEncryptedExport(t *testing.T) {
	if !IsEncryptedExport([]byte(`{"format":"encrypted","ciphertext":"x"}`)) {
		t.Error("E5: 加密信封应识别")
	}
	if IsEncryptedExport([]byte(`{"sites":[]}`)) {
		t.Error("E5: 明文文件不应误识别")
	}
	if IsEncryptedExport([]byte("{broken")) {
		t.Error("E5: 坏 JSON 不应识别")
	}
}
