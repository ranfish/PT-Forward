package util

import (
	"bytes"
	"strings"
	"testing"

	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
)

// TestSanitizerRespectsSinkLevel §59.863: sanitize 逐 sink 包裹后——sink 自身
// 级别过滤恢复（info 级 sink 拒收 error 以下条目时 sanitizer 不越权灌入）。
// 原「sanitizer 包裹 tee」组合旁路实证：error 文件实收 cfg.Level 起全部。
func TestSanitizerRespectsSinkLevel(t *testing.T) {
	encCfg := zap.NewProductionEncoderConfig()
	encoder := zapcore.NewJSONEncoder(encCfg)

	// 两个 sink：info 级（模拟主文件）+ error 级（模拟 error 文件），
	// 各自 sanitize 包裹后 tee——§59.863 修复后的 reconfigureLogger 组合同构。
	var infoBuf, errBuf bytes.Buffer
	infoCore := NewSanitizerCore(zapcore.NewCore(encoder, zapcore.AddSync(&infoBuf), zapcore.InfoLevel))
	errCore := NewSanitizerCore(zapcore.NewCore(encoder, zapcore.AddSync(&errBuf), zapcore.ErrorLevel))
	logger := zap.New(zapcore.NewTee(infoCore, errCore))
	defer logger.Sync()

	logger.Info("info anchor", zap.String("k", "v"))
	// 净化输入形态：字段值内含 key= 形态（真实日志形态——错误消息含 token=xxx）
	logger.Warn("warn storm", zap.String("err", "auth failed: token=tok_abc123"))
	logger.Error("real error", zap.String("k", "v"))

	infoOut := infoBuf.String()
	errOut := errBuf.String()

	// info 级 sink：收 info/warn/error（级别语义）
	for _, want := range []string{"info anchor", "warn storm", "real error"} {
		if !strings.Contains(infoOut, want) {
			t.Errorf("info sink 应含 %q: %s", want, infoOut)
		}
	}
	// error 级 sink：**只收 error**（§59.863 核心回归——原旁路会把 info/warn 全灌入）
	if strings.Contains(errOut, "info anchor") || strings.Contains(errOut, "warn storm") {
		t.Errorf("error sink 不得收 info/warn（级别旁路回涨）: %s", errOut)
	}
	if !strings.Contains(errOut, "real error") {
		t.Errorf("error sink 应收 error: %s", errOut)
	}
	// 净化语义保留（敏感字段脱敏——sanitize 在逐 sink 包裹下仍生效）
	if strings.Contains(infoOut, "tok_abc123") || strings.Contains(errOut, "tok_abc123") {
		t.Errorf("敏感字段应被净化: info=%q err=%q", infoOut, errOut)
	}
	if !strings.Contains(infoOut, "token=***") {
		t.Errorf("净化掩码形态缺失: %s", infoOut)
	}
}
