package util

import (
	"bytes"
	"strings"
	"sync"
	"testing"
	"time"

	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
)

// ratelimit 测试台：可控时钟+内存 sink。
func newRateTestCore(t *testing.T) (*RateLimitCore, *bytes.Buffer, *fakeClock) {
	t.Helper()
	var buf bytes.Buffer
	enc := zapcore.NewJSONEncoder(zap.NewProductionEncoderConfig())
	inner := zapcore.NewCore(enc, zapcore.AddSync(&buf), zapcore.DebugLevel)
	clock := &fakeClock{t: time.Now()}
	r := &RateLimitCore{Core: inner, keys: map[string]*rateKeyCounter{}, winStart: clock.t, nowFn: clock.Now}
	// 不启动 flushLoop（测试直调 flushSummaries）
	return r, &buf, clock
}

type fakeClock struct {
	mu sync.Mutex
	t  time.Time
}

func (f *fakeClock) Now() time.Time {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.t
}

func (f *fakeClock) Advance(d time.Duration) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.t = f.t.Add(d)
}

// §59.865: 单键翻窗限频——15 条同键→前 10 放行 5 抑制；异键独立；
// 窗口翻转重置额度（注入时钟）。
func TestRateLimitKeyWindow(t *testing.T) {
	r, buf, clock := newRateTestCore(t)
	logger := zap.New(r)
	defer logger.Sync()

	// 15 条同键（同 caller 由 zap.AddCaller 补——测试用同 msg 即同键〔caller 测试态恒定〕）
	for i := 0; i < 15; i++ {
		logger.Warn("storm msg")
	}
	out := buf.String()
	if n := strings.Count(out, `"msg":"storm msg"`); n != logRateKeyPerMinute {
		t.Errorf("单键应放行 %d 条，实际 %d: %s", logRateKeyPerMinute, n, out)
	}
	// 异键不受牵连（同窗口新键额度独立）
	buf.Reset()
	logger.Warn("other msg")
	if !strings.Contains(buf.String(), "other msg") {
		t.Errorf("异键应独立放行: %q", buf.String())
	}
	// 窗口翻转（+2 分钟）→ 额度重置
	buf.Reset()
	clock.Advance(2 * time.Minute)
	for i := 0; i < 3; i++ {
		logger.Warn("storm msg")
	}
	if n := strings.Count(buf.String(), `"msg":"storm msg"`); n != 3 {
		t.Errorf("翻窗后应重置额度（3 条放行），实际 %d", n)
	}
	// 抑制计数待汇总（flushSummaries 测试覆盖）
}

// §59.865: 全局兜底——跨键洪流（各键低于单键阈值）总量超 2000/分钟
// → 全局抑制。
func TestRateLimitGlobalCap(t *testing.T) {
	r, buf, clock := newRateTestCore(t)
	logger := zap.New(r)
	defer logger.Sync()

	// 250 个键 × 10 条（各键都在单键阈值内）= 2500 > 2000 全局阈值
	for k := 0; k < 250; k++ {
		for i := 0; i < logRateKeyPerMinute; i++ {
			logger.Warn("unique-msg-" + string(rune('a'+k%26)) + "-" + string(rune('a'+k/26)) + "-" + strings.Repeat("x", 3) + itoa(k))
		}
	}
	_ = clock
	lines := strings.Count(buf.String(), "\n")
	if lines > logRateGlobalPerMinute {
		t.Errorf("全局阈值应拦在 %d 条内，实际写入 %d", logRateGlobalPerMinute, lines)
	}
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b [8]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	return string(b[i:])
}

// §59.865: 汇总 flush——被抑制键吐 info 级「log storm suppressed」行
// （直接写 inner tee）+计数清零。
func TestRateLimitSummaryFlush(t *testing.T) {
	r, buf, clock := newRateTestCore(t)
	logger := zap.New(r)
	defer logger.Sync()

	// 制造 25 条同键 → 10 放行 15 抑制
	for i := 0; i < 25; i++ {
		logger.Warn("flush storm")
	}
	buf.Reset()
	r.flushSummaries()
	out := buf.String()
	if !strings.Contains(out, "log storm suppressed") {
		t.Errorf("应吐汇总行: %q", out)
	}
	if !strings.Contains(out, `"suppressed":15`) {
		t.Errorf("汇总应含 suppressed=15: %q", out)
	}
	if !strings.Contains(out, "flush storm") {
		t.Errorf("汇总应指认键（msg）: %q", out)
	}
	// 二次 flush（无新增抑制）→ 空输出（计数已清零）
	buf.Reset()
	r.flushSummaries()
	if buf.String() != "" {
		t.Errorf("无新增抑制应零汇总: %q", buf.String())
	}
	_ = clock
}

// §59.865: 级别语义保留——放行条目经 inner per-sink Check（error-only
// sink 不收 info——§59.863 语义在限频层之下完整保留）。
func TestRateLimitPreservesSinkLevels(t *testing.T) {
	var infoBuf, errBuf bytes.Buffer
	enc := zapcore.NewJSONEncoder(zap.NewProductionEncoderConfig())
	inner := zapcore.NewTee(
		zapcore.NewCore(enc, zapcore.AddSync(&infoBuf), zapcore.InfoLevel),
		zapcore.NewCore(enc, zapcore.AddSync(&errBuf), zapcore.ErrorLevel),
	)
	r := &RateLimitCore{Core: inner, keys: map[string]*rateKeyCounter{}, winStart: time.Now(), nowFn: time.Now}
	logger := zap.New(r)
	defer logger.Sync()

	logger.Info("i1")
	logger.Error("e1")
	// info 级 sink（级别≥info）：i1 与 e1 均收
	if !strings.Contains(infoBuf.String(), "i1") || !strings.Contains(infoBuf.String(), "e1") {
		t.Errorf("info sink 应收 i1+e1: %q", infoBuf.String())
	}
	// error 级 sink 只收 e1（限频层不破坏 sink 级别——§59.863 语义）
	if strings.Contains(errBuf.String(), "i1") || !strings.Contains(errBuf.String(), "e1") {
		t.Errorf("error sink 只收 e1（限频层不破坏 sink 级别）: %q", errBuf.String())
	}
}

// §59.872: 汇总行级别收口——flush 走 bypass logger 完整 Check 链
// （info 级汇总行只进 info sink·error sink 不收——刀四直调 r.Write
// 绕过 Check 的缺陷行为锚；SanitizerCore.Write 级别防线兜底同测）。
func TestRateLimitSummaryRespectsSinkLevels(t *testing.T) {
	var infoBuf, errBuf bytes.Buffer
	enc := zapcore.NewJSONEncoder(zap.NewProductionEncoderConfig())
	inner := zapcore.NewTee(
		zapcore.NewCore(enc, zapcore.AddSync(&infoBuf), zapcore.InfoLevel),
		zapcore.NewCore(enc, zapcore.AddSync(&errBuf), zapcore.ErrorLevel),
	)
	r := &RateLimitCore{Core: inner, keys: map[string]*rateKeyCounter{}, winStart: time.Now(), nowFn: time.Now}
	logger := zap.New(r)
	defer logger.Sync()

	// 制造抑制（25 条同键 → 10 放行 15 抑制）
	for i := 0; i < 25; i++ {
		logger.Warn("level-storm")
	}
	infoBuf.Reset()
	errBuf.Reset()

	r.flushSummaries()

	// 汇总行（info 级）进 info sink
	if !strings.Contains(infoBuf.String(), "log storm suppressed") {
		t.Errorf("info sink 应收汇总行: %q", infoBuf.String())
	}
	if !strings.Contains(infoBuf.String(), `"suppressed":15`) {
		t.Errorf("汇总应含 suppressed=15: %q", infoBuf.String())
	}
	// error sink 不得收 info 级汇总行（§59.872——直调 Write 旁路已修）
	if strings.Contains(errBuf.String(), "log storm suppressed") {
		t.Errorf("error sink 不得收 info 汇总行（§59.872 error-only 语义）: %q", errBuf.String())
	}
}
