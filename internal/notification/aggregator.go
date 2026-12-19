package notification

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"sync"
	"text/template"
	"time"

	"github.com/ranfish/pt-forward/internal/model"
	"go.uber.org/zap"
)

// §16.3b.8 审计 50 刀2：通知聚合三档落地（V-1——设计能力全量实现）。
//
// 三档模式：
//   realtime → sendToChannel 直发（现有链路）
//   batch    → bufferBatch 攒缓冲（TTL 5min 超时自动 flush·FlushBatch 汇总发）
//   digest   → bufferDigest 攒缓冲（digestIntervalMin 定时 FlushDigest 汇总发）
//
// resolveMode（§16.3b.8）：通道 overrides > 全局 defaults > 事件默认 > realtime 兜底。
//   overrides/defaults 均为 JSON `{"event.*": "batch"}` 形态。
// Close 优雅关闭：flush 所有未发送 batch/digest（#425 防丢）。
//
// 注（实施发现）：notification Service 的 Send/Dispatch 生产消费面为零
// （circuit_breaker/pipeline 持有 notifyService 但从不调用·唯一真实入口=
// API Test 端点走独立 TestService）——聚合引擎就位后·事件接线（D-4 SSE/
// 事件定义 events_gen）属刀3 D 类范围。

// Aggregator 聚合引擎（Service 内嵌——batch/digest 缓冲与 flush 单点）。
type Aggregator struct {
	mu        sync.Mutex
	batchBuf  map[uint][]batchEntry // channelID → batch 缓冲
	digestBuf map[uint][]digestEntry
	digestTpl map[uint]string // channelID → DigestTemplate 快照（D-7·buffer 时取最新）
	logger    *zap.Logger
	nowFn     func() time.Time                                                      // §59.292 时钟注入（测试 flake 修复）
	flushFn   func(ctx context.Context, channelID uint, msg model.FormattedMessage) // 发送注入（Service 闭包：查通道+健康门+failover+sendToChannel+record）
}

// digestEntry D-7：digest 条目带时间戳（U-P1-2 模板 {{.TimeRange}} 数据源）。
type digestEntry struct {
	msg     model.FormattedMessage
	addedAt time.Time
}

// digestTplData D-7（U-P1-2）：digest 自定义模板数据结构（对齐设计模板字段）。
type digestTplData struct {
	TimeRange string
	Total     int
	Groups    []digestGroup
}

type digestGroup struct {
	EventType string
	Count     int
	Items     []digestItem
}

type digestItem struct {
	Title string
}

type batchEntry struct {
	msg     model.FormattedMessage
	addedAt time.Time
}

// batchTTL §16.3b.8 #425：batch 缓冲 TTL（最早条目超过 5 分钟自动 flush）。
const batchTTL = 5 * time.Minute

func newAggregator(logger *zap.Logger, nowFn func() time.Time,
	flushFn func(ctx context.Context, channelID uint, msg model.FormattedMessage)) *Aggregator {
	if nowFn == nil {
		nowFn = time.Now
	}
	return &Aggregator{
		batchBuf:  make(map[uint][]batchEntry),
		digestBuf: make(map[uint][]digestEntry),
		digestTpl: make(map[uint]string),
		logger:    logger,
		nowFn:     nowFn,
		flushFn:   flushFn,
	}
}

// resolveMode §16.3b.8 四级：通道 overrides > 全局 defaults > 事件默认
// （eventDef.DefaultMode·D-5 落地）> realtime 兜底。
// overrides/defaults 均为 JSON {"pattern": "mode"}——pattern 支持精确+.* 前缀。
func resolveMode(ch *model.NotificationChannel, event string, defaults map[string]string) string {
	// 1. 通道 overrides
	if ch.Overrides != "" {
		var overrides map[string]string
		if err := json.Unmarshal([]byte(ch.Overrides), &overrides); err == nil {
			if mode := matchModePattern(overrides, event); mode != "" {
				return mode
			}
		}
	}
	// 2. 全局 defaults（精确+前缀）
	if mode := matchModePattern(defaults, event); mode != "" {
		return mode
	}
	// 3. 事件默认（§16.3b.2 eventDefs——D-5）
	if def, ok := LookupEventDef(event); ok && def.DefaultMode != "" {
		return def.DefaultMode
	}
	// 4. 兜底 realtime
	return "realtime"
}

// matchModePattern 模式匹配（精确优先→.* 前缀）——返回匹配的模式值（空=未命中）。
func matchModePattern(m map[string]string, event string) string {
	if mode, ok := m[event]; ok {
		return mode
	}
	// 前缀匹配（event.* → event 前缀的任意事件）
	for pattern, mode := range m {
		if strings.HasSuffix(pattern, ".*") {
			prefix := strings.TrimSuffix(pattern, ".*")
			if strings.HasPrefix(event, prefix+".") {
				return mode
			}
		}
	}
	return ""
}

// Route 聚合分派入口（Dispatch/Send 内部经此路由）。
func (a *Aggregator) Route(ctx context.Context, ch *model.NotificationChannel, msg model.FormattedMessage, mode string) {
	switch mode {
	case "batch":
		a.bufferBatch(ch, msg)
	case "digest":
		a.bufferDigest(ch, msg)
	default:
		// realtime（外层已处理——此路不达·防御）
	}
}

// bufferBatch #425：缓冲+TTL 检查（最早条目超 5min 自动 flush）。
func (a *Aggregator) bufferBatch(ch *model.NotificationChannel, msg model.FormattedMessage) {
	a.mu.Lock()
	a.batchBuf[ch.ID] = append(a.batchBuf[ch.ID], batchEntry{msg: msg, addedAt: a.nowFn()})
	entries := a.batchBuf[ch.ID]
	a.mu.Unlock()

	if len(entries) > 0 && a.nowFn().Sub(entries[0].addedAt) > batchTTL {
		a.FlushBatch(context.Background(), ch.ID)
	}
}

func (a *Aggregator) bufferDigest(ch *model.NotificationChannel, msg model.FormattedMessage) {
	a.mu.Lock()
	a.digestBuf[ch.ID] = append(a.digestBuf[ch.ID], digestEntry{msg: msg, addedAt: a.nowFn()})
	a.digestTpl[ch.ID] = ch.DigestTemplate // D-7：模板快照（最新配置生效）
	a.mu.Unlock()
}

// FlushBatch 汇总发送 batch 缓冲（「N 条通知合并」形态）。
// 模板：N 条标题列表合并为单条消息。
func (a *Aggregator) FlushBatch(ctx context.Context, channelID uint) {
	a.mu.Lock()
	entries := a.batchBuf[channelID]
	delete(a.batchBuf, channelID)
	a.mu.Unlock()
	if len(entries) == 0 {
		return
	}

	var b strings.Builder
	fmt.Fprintf(&b, "📊 批量通知（%d 条）\n", len(entries))
	for i, e := range entries {
		fmt.Fprintf(&b, "%d. %s\n", i+1, e.msg.Title)
		if i >= 9 { // §16.3b.8b U-P1-8 分片：≤10 条
			fmt.Fprintf(&b, "…（共 %d 条·超出截断）\n", len(entries))
			break
		}
	}

	msg := model.FormattedMessage{
		Title:   fmt.Sprintf("批量通知（%d 条）", len(entries)),
		Message: b.String(),
		Level:   entries[0].msg.Level,
	}
	a.flushToChannel(ctx, channelID, msg)
}

// FlushDigest 汇总发送 digest 缓冲（按事件分组+统计——U-P1-2 模板形态）。
// 定时触发（digestIntervalMin·调用方管理定时器）或 Close 时。
func (a *Aggregator) FlushDigest(ctx context.Context) {
	a.mu.Lock()
	// 快照+清空（digest 全通道 flush——模板快照同批带走）
	buffers := make(map[uint][]digestEntry, len(a.digestBuf))
	for k, v := range a.digestBuf {
		buffers[k] = v
	}
	tpls := make(map[uint]string, len(a.digestTpl))
	for k, v := range a.digestTpl {
		tpls[k] = v
	}
	a.digestBuf = make(map[uint][]digestEntry)
	a.mu.Unlock()

	for chID, entries := range buffers {
		if len(entries) == 0 {
			continue
		}
		msg := a.buildDigestMessage(entries, tpls[chID])
		a.flushToChannel(ctx, chID, msg)
	}
}

// buildDigestMessage U-P1-2 digest 模板：按事件分组+统计摘要。
// D-7：tplStr 非空 → text/template 渲染 digestTplData（对齐设计模板字段
// TimeRange/Groups[].EventType/Count/Items[].Title）——渲染失败 fallback
// 内置模板（warn 日志·不丢通知）。
func (a *Aggregator) buildDigestMessage(entries []digestEntry, tplStr string) model.FormattedMessage {
	title := fmt.Sprintf("通知摘要（%d 条）", len(entries))

	if tplStr != "" {
		if msg, ok := a.renderDigestTemplate(tplStr, entries, title); ok {
			return msg
		}
	}

	// 内置模板（无自定义/渲染失败 fallback）
	groups := map[string][]model.FormattedMessage{}
	for _, e := range entries {
		groups[e.msg.Level] = append(groups[e.msg.Level], e.msg)
	}
	keys := make([]string, 0, len(groups))
	for k := range groups {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	var b strings.Builder
	fmt.Fprintf(&b, "📊 通知摘要（共 %d 条）\n", len(entries))
	for _, k := range keys {
		items := groups[k]
		fmt.Fprintf(&b, "\n【%s】%d 条\n", k, len(items))
		for i, m := range items {
			if i >= 5 { // 每组最多列 5 条（摘要形态）
				fmt.Fprintf(&b, "…（+%d 条）\n", len(items)-5)
				break
			}
			fmt.Fprintf(&b, "• %s\n", m.Title)
		}
	}
	return model.FormattedMessage{
		Title:   title,
		Message: b.String(),
		Level:   "info",
	}
}

// renderDigestTemplate D-7：自定义模板渲染（失败=false→调用方 fallback）。
func (a *Aggregator) renderDigestTemplate(tplStr string, entries []digestEntry, fallbackTitle string) (model.FormattedMessage, bool) {
	groups := map[string][]model.FormattedMessage{}
	for _, e := range entries {
		groups[e.msg.Level] = append(groups[e.msg.Level], e.msg)
	}
	keys := make([]string, 0, len(groups))
	for k := range groups {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	// TimeRange：首末条目时间（无条目防御——调用方已保证非空）
	timeRange := ""
	if len(entries) > 0 {
		first, last := entries[0].addedAt, entries[len(entries)-1].addedAt
		if last.Before(first) {
			first, last = last, first
		}
		timeRange = first.Format("01-02 15:04") + " ~ " + last.Format("15:04")
	}

	data := digestTplData{
		TimeRange: timeRange,
		Total:     len(entries),
	}
	for _, k := range keys {
		g := digestGroup{EventType: k, Count: len(groups[k])}
		for _, m := range groups[k] {
			g.Items = append(g.Items, digestItem{Title: m.Title})
		}
		data.Groups = append(data.Groups, g)
	}

	tpl, err := template.New("digest").Parse(tplStr)
	if err != nil {
		a.logger.Warn("digest template parse failed, fallback builtin", zap.Error(err))
		return model.FormattedMessage{}, false
	}
	var b strings.Builder
	if err := tpl.Execute(&b, data); err != nil {
		a.logger.Warn("digest template execute failed, fallback builtin", zap.Error(err))
		return model.FormattedMessage{}, false
	}
	return model.FormattedMessage{
		Title:   fallbackTitle,
		Message: b.String(),
		Level:   "info",
	}, true
}

// flushToChannel 发送汇总消息（flushFn=Service 闭包：查通道+健康门+failover+sendToChannel+record）。
func (a *Aggregator) flushToChannel(ctx context.Context, channelID uint, msg model.FormattedMessage) {
	if a.flushFn != nil {
		a.flushFn(ctx, channelID, msg)
	}
}

// Close 优雅关闭：flush 所有未发送 batch/digest（#425 防丢）。
func (a *Aggregator) Close(ctx context.Context) {
	a.mu.Lock()
	batchIDs := make([]uint, 0, len(a.batchBuf))
	for id := range a.batchBuf {
		batchIDs = append(batchIDs, id)
	}
	a.mu.Unlock()
	for _, id := range batchIDs {
		a.FlushBatch(ctx, id)
	}
	a.FlushDigest(ctx)
}

// PendingCounts 缓冲计数（测试/诊断）。
func (a *Aggregator) PendingCounts() (batch, digest int) {
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, v := range a.batchBuf {
		batch += len(v)
	}
	for _, v := range a.digestBuf {
		digest += len(v)
	}
	return
}
