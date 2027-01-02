package util

import (
	"bytes"
	"strings"
	"testing"
	"time"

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

// TestSanitizerWriteRespectsLevel §59.872: Write 直调路径级别防线——
// SanitizerCore.Write 对低于 sink 级别的条目直接拦截（zap 语义级别过滤
// 只在 Check 路径·multiCore.Write 无条件下沉全部子核——任何绕过 Check
// 的直调若无此防线会把低级别条目灌入 sink）。info 拦截/error 放行双态。
func TestSanitizerWriteRespectsLevel(t *testing.T) {
	var buf bytes.Buffer
	enc := zapcore.NewJSONEncoder(zap.NewProductionEncoderConfig())
	core := zapcore.NewCore(enc, zapcore.AddSync(&buf), zapcore.ErrorLevel)
	s := NewSanitizerCore(core)

	// info 级直调 Write（绕过 Check）——应被级别防线拦截
	_ = s.Write(zapcore.Entry{Level: zapcore.InfoLevel, Time: time.Now(), Message: "leak-attempt"}, nil)
	if strings.Contains(buf.String(), "leak-attempt") {
		t.Errorf("Write 直调: info 级不得入 error sink: %s", buf.String())
	}
	// error 级直调 Write——放行（且净化正常工作）
	_ = s.Write(zapcore.Entry{Level: zapcore.ErrorLevel, Time: time.Now(), Message: "real-error"}, nil)
	if !strings.Contains(buf.String(), "real-error") {
		t.Errorf("Write 直调: error 级应写入: %s", buf.String())
	}
}
