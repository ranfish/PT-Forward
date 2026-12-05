package crypto

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"time"

	"golang.org/x/crypto/pbkdf2"
)

// §59.647 站点口令加密导出：口令→PBKDF2 派生→AES-256-GCM 信封。
// 定位：运输层壳（解密后数据过导入链既有安检——零新语义）；
// 不绑实例 key（跨设备同口令可解·用户定案）。

// pbkdf2Iterations §59.647: OWASP 2023 建议 PBKDF2-HMAC-SHA256 ≥60 万。
// 导出/导入各派生一次·性能不敏感。
const exportPbkdf2Iterations = 600000

// exportSaltSize/exportNonceSize 随机量（每次导出新盐——同口令不同
// 密文·防彩虹表比对）。
const (
	exportSaltSize   = 16
	exportNonceSize  = 12
	exportKeySize    = 32
	exportKDFAlgo    = "pbkdf2-sha256"
	exportCipherAlgo = "aes-256-gcm"
)

// ExportEnvelope §59.647: 加密导出信封（自描述可演进——KDF 参数在
// 信封内·未来迭代数提高不改格式·验证按信封参数派生）。
type ExportEnvelope struct {
	Version int    `json:"version"`
	Format  string `json:"format"` // "encrypted"
	KDF     struct {
		Algorithm  string `json:"algorithm"`
		Iterations int    `json:"iterations"`
		Salt       string `json:"salt"` // base64
	} `json:"kdf"`
	Cipher struct {
		Algorithm string `json:"algorithm"`
		Nonce     string `json:"nonce"` // base64
	} `json:"cipher"`
	Ciphertext string    `json:"ciphertext"` // base64（含 GCM tag）
	ExportedAt time.Time `json:"exported_at"`
}

// errPassphraseWrong §59.647: 口令错/文件损坏统一提示（GCM tag 失败
// 无法区分两者——故意模糊防口令探测）。
var errPassphraseWrong = errors.New("口令错误或文件损坏")

// EncryptExportWithPassphrase §59.647: 明文 payload → 加密信封 JSON。
// 每次调用新盐+新 nonce；口令不落库不落日志（内存态即焚）。
func EncryptExportWithPassphrase(plaintext []byte, passphrase string) ([]byte, error) {
	if passphrase == "" {
		return nil, errors.New("口令不能为空")
	}
	salt := make([]byte, exportSaltSize)
	if _, err := rand.Read(salt); err != nil {
		return nil, err
	}
	key := pbkdf2.Key([]byte(passphrase), salt, exportPbkdf2Iterations, exportKeySize, sha256.New)
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, exportNonceSize)
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	ciphertext := aead.Seal(nil, nonce, plaintext, nil)

	var env ExportEnvelope
	env.Version = 1
	env.Format = "encrypted"
	env.KDF.Algorithm = exportKDFAlgo
	env.KDF.Iterations = exportPbkdf2Iterations
	env.KDF.Salt = base64.StdEncoding.EncodeToString(salt)
	env.Cipher.Algorithm = exportCipherAlgo
	env.Cipher.Nonce = base64.StdEncoding.EncodeToString(nonce)
	env.Ciphertext = base64.StdEncoding.EncodeToString(ciphertext)
	env.ExportedAt = time.Now()
	return json.Marshal(env)
}

// DecryptExportWithPassphrase §59.647: 加密信封 JSON + 口令 → 明文 payload。
// KDF 参数按信封自描述派生（演进兼容）；失败统一 errPassphraseWrong。
func DecryptExportWithPassphrase(envelopeJSON []byte, passphrase string) ([]byte, error) {
	if passphrase == "" {
		return nil, errors.New("加密文件需口令")
	}
	var env ExportEnvelope
	if err := json.Unmarshal(envelopeJSON, &env); err != nil {
		return nil, errPassphraseWrong
	}
	if env.Format != "encrypted" || env.Ciphertext == "" {
		return nil, errors.New("非加密导出文件")
	}
	salt, err := base64.StdEncoding.DecodeString(env.KDF.Salt)
	if err != nil {
		return nil, errPassphraseWrong
	}
	nonce, err := base64.StdEncoding.DecodeString(env.Cipher.Nonce)
	if err != nil {
		return nil, errPassphraseWrong
	}
	ciphertext, err := base64.StdEncoding.DecodeString(env.Ciphertext)
	if err != nil {
		return nil, errPassphraseWrong
	}
	// KDF 参数按信封自描述（未来迭代数提高·老文件按自身参数解）
	iter := env.KDF.Iterations
	if iter <= 0 || iter > 10_000_000 {
		return nil, errPassphraseWrong
	}
	key := pbkdf2.Key([]byte(passphrase), salt, iter, exportKeySize, sha256.New)
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	plaintext, err := aead.Open(nil, nonce, ciphertext, nil)
	if err != nil {
		// GCM tag 失败=口令错或密文被改——统一提示防探测
		return nil, errPassphraseWrong
	}
	return plaintext, nil
}

// IsEncryptedExport §59.647: 导入端探测（format 字段识别——api 层消费）。
func IsEncryptedExport(body []byte) bool {
	var probe struct {
		Format string `json:"format"`
	}
	if err := json.Unmarshal(body, &probe); err != nil {
		return false
	}
	return probe.Format == "encrypted"
}
