// Package util §59.865: 限频聚合 core——「同键高频重复」抑制+周期汇总。
//
// 治真失败信号风暴（2121 扫清常态路径后剩余的）：242 syncer:851 传输
// 失败 2.7 万条/天·243 stats_sync 锁 warn·99 风暴日 domain frozen 跨域
// 洪流——删不得（真失败）但同键重复打信息量≈0 磁盘成本照付。原则：
// 信息的价值在第 1 条和变化处不在重复处。
//
// 机制三步：指纹（caller+msg=同一种事件）→ 拦截（翻分钟窗计数·单键
// ≥10/全局 ≥2000 抑制）→ 汇总（5 分钟 ticker 吐 suppressed 计数行·
// 走 bypass logger 完整 Check 链 §59.872——per-sink 级别过滤+零递归）。
//
// 管道位置：最外层包裹 tee。Check 放行则**委托 tee 的 per-sink Check**
// （§59.863 教训：不自作 AddCore 自身·级别过滤语义完整保留）；拦下则
// 原样返回 ce（丢弃）。error 级同受阈值（真 error 风暴也该聚合）。
// 全 sink 统一保护（stdout/main/error/SSE）。
package util

import (
	"sync"
	"time"

	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
)

const (
	// logRateKeyPerMinute §59.865: 单键放行阈值（条/分钟·翻窗重置）——
	// 正常锚峰值 <5 条/分钟（infer gated 7.6k/天≈5/min）零影响。
	logRateKeyPerMinute = 10
	// logRateGlobalPerMinute §59.865: 全局放行阈值（条/分钟）——跨键
	// 分布式风暴兜底（99 风暴日 domain frozen 跨域形态·单键闸防不住）。
	logRateGlobalPerMinute = 2000
	// logStormSummaryInterval §59.865: 抑制汇总周期。
	logStormSummaryInterval = 5 * time.Minute
)

// rateKeyCounter 单指纹计数（翻窗重置 count·suppressed 汇总后清零）。
type rateKeyCounter struct {
	count      int // 本窗口放行数
	suppressed int // 累积抑制数（自上次汇总）
}

// RateLimitCore §59.865: 限频聚合 core（管道件·sanitizer 同型）。
type RateLimitCore struct {
	zapcore.Core // inner（tee）
	mu           sync.Mutex
	keys         map[string]*rateKeyCounter
	winStart     time.Time
	globalCount  int               // 本窗口全局放行数
	nowFn        func() time.Time  // 可注入时钟（测试替身）
	bypass       *zap.Logger       // §59.872: 汇总行旁路 logger（惰性）
}

// NewRateLimitCore 构造并启动汇总 ticker（goroutine 生命周期=进程——
// 根 logger 本体·Background 语义自洽：reconfigureLogger 调用点先于根
// ctx 存在·非任务域 goroutine）。
func NewRateLimitCore(inner zapcore.Core) *RateLimitCore {
	r := &RateLimitCore{
		Core:     inner,
		keys:     map[string]*rateKeyCounter{},
		winStart: time.Now(),
		nowFn:    time.Now,
	}
	go r.flushLoop()
	return r
}

// bypassLogger §59.872: 汇总行旁路 logger——zap.New(inner tee)。
// 走完整 Check 链（tee per-sink 级别过滤：error sink 不收 info 汇总行
// ——刀四直调 r.Write 绕过 Check 的缺陷修复）；core=tee 非自身——
// 零递归语义保留；净化语义顺路继承（tee 子核已 sanitize）。
// 惰性构造：测试字面量构造（无 bypass 字段）兼容；flush 仅
// flushLoop 单 goroutine 调用（无并发竞争——测试直调亦串行）。
func (r *RateLimitCore) bypassLogger() *zap.Logger {
	if r.bypass == nil {
		r.bypass = zap.New(r.Core)
	}
	return r.bypass
}

// Check §59.865: 闸门。放行→委托 inner（tee per-sink Check·级别语义
// 完整）；拦下→原样返回（丢弃）+ suppressed 计数。
func (r *RateLimitCore) Check(entry zapcore.Entry, ce *zapcore.CheckedEntry) *zapcore.CheckedEntry {
	if r.allow(entry) {
		return r.Core.Check(entry, ce)
	}
	return ce
}

// allow 判定（翻窗+单键+全局三层）。
func (r *RateLimitCore) allow(entry zapcore.Entry) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	now := r.nowFn()
	if now.Sub(r.winStart) >= time.Minute { // 翻分钟窗（tumbling）
		r.winStart = now
		for _, k := range r.keys {
			k.count = 0
		}
		r.globalCount = 0
	}
	// 全局兜底层（先判——全局风暴下连单键额度也收紧）
	if r.globalCount >= logRateGlobalPerMinute {
		return false
	}
	key := rateKeyOf(entry)
	k := r.keys[key]
	if k == nil {
		k = &rateKeyCounter{}
		r.keys[key] = k
	}
	if k.count >= logRateKeyPerMinute {
		k.suppressed++
		return false
	}
	k.count++
	r.globalCount++
	return true
}

// rateKeyOf 指纹：caller+msg（同一处代码发的同一种消息=同一种事件·
// 不含变量字段——syncer:851 每条 torrent 名不同恰并成「传输失败一股」）。
func rateKeyOf(entry zapcore.Entry) string {
	return entry.Caller.String() + "|" + entry.Message
}

// flushLoop 汇总 ticker（5 分钟周期·进程生命周期）。
func (r *RateLimitCore) flushLoop() {
	ticker := time.NewTicker(logStormSummaryInterval)
	defer ticker.Stop()
	for range ticker.C {
		r.flushSummaries()
	}
}

// flushSummaries 吐被抑制键的汇总行（info 级·走 bypass logger 完整
// Check 链 §59.872——per-sink 级别过滤生效〔error sink 不收 info〕+
// 零递归〔bypass core=inner tee 非自身〕+ 净化语义继承）。测试直调。
func (r *RateLimitCore) flushSummaries() {
	r.mu.Lock()
	type summary struct {
		caller, msg string
		suppressed  int
	}
	var pending []summary
	for key, k := range r.keys {
		if k.suppressed > 0 {
			caller, msg, _ := splitRateKey(key)
			pending = append(pending, summary{caller, msg, k.suppressed})
			k.suppressed = 0
		}
	}
	r.mu.Unlock()
	for _, s := range pending {
		r.bypassLogger().Info("log storm suppressed",
			zap.String("caller", s.caller),
			zap.String("msg", s.msg),
			zap.Int("suppressed", s.suppressed),
			zap.String("period", logStormSummaryInterval.String()),
		)
	}
}

func (r *RateLimitCore) now() time.Time {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.nowFn()
}

// splitRateKey 拆 caller|msg（首个 | 分割——msg 内 | 归 msg）。
func splitRateKey(key string) (caller, msg string, ok bool) {
	for i := 0; i < len(key); i++ {
		if key[i] == '|' {
			return key[:i], key[i+1:], true
		}
	}
	return "", "", false
}
