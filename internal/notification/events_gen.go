package notification

// §16.3b.2 统一事件体系（4 大类 22 种）+ NF-2 建议 2 种（system.transfer.*）
// ——审计 50 刀4（D-5·U-P1-4 落地）：事件定义表 events_gen。
//
// 权威源：docs/31 §16.3b.2 事件表（手动维护——设计原文「代码生成或手动维护」。
// U-P1-4 原文要求 50+ 事件·设计正文表格实 23 种+NF-2 建议 2 种——以设计
// 表格行为准零杜撰·后续新事件在此追加。
//
// 消费点：resolveMode 第 3 级（事件默认模式）+ Dispatch 未知事件 warn
// （U-P1-4：「LoadConfig 时校验：未知事件名 warn + fallback 到 realtime 模式」
// ——实施为 Dispatch 入口惰性 warn〔零启动扫描成本〕+ resolveMode 兜底 realtime）。

// EventDef §16.3b.2 事件定义（名称/级别/默认聚合模式）。
type EventDef struct {
	Name        string // 点分命名：域.资源.动作
	Level       string // Success / Info / Error
	DefaultMode string // realtime / batch / digest
}

// eventDefs §16.3b.2 权威事件表（25 事件：表格 23 种〔seeding 6+publish 5+
// reseed 2+system 10——设计标称「22 种」系文档计数出入·以表格行为准〕
// +NF-2 建议 2 种）。
var eventDefs = map[string]EventDef{
	// ===== 刷流引擎（seeding.*·6 种）=====
	"seeding.torrent.added":    {Name: "seeding.torrent.added", Level: "Success", DefaultMode: "batch"},
	"seeding.torrent.deleted":  {Name: "seeding.torrent.deleted", Level: "Info", DefaultMode: "batch"},
	"seeding.torrent.rejected": {Name: "seeding.torrent.rejected", Level: "Info", DefaultMode: "batch"},
	"seeding.scored":           {Name: "seeding.scored", Level: "Info", DefaultMode: "batch"},
	"seeding.skipped":          {Name: "seeding.skipped", Level: "Info", DefaultMode: "batch"},
	"seeding.push_failed":      {Name: "seeding.push_failed", Level: "Error", DefaultMode: "realtime"},

	// ===== 发布流水线（publish.*·5 种）=====
	"publish.completed":          {Name: "publish.completed", Level: "Success", DefaultMode: "digest"},
	"publish.failed":             {Name: "publish.failed", Level: "Error", DefaultMode: "realtime"},
	"publish.filtered":           {Name: "publish.filtered", Level: "Info", DefaultMode: "digest"},
	"publish.duplicate_detected": {Name: "publish.duplicate_detected", Level: "Info", DefaultMode: "digest"},
	"publish.site_paused":        {Name: "publish.site_paused", Level: "Error", DefaultMode: "realtime"},

	// ===== 辅种引擎（reseed.*·2 种）=====
	"reseed.injected":      {Name: "reseed.injected", Level: "Success", DefaultMode: "batch"},
	"reseed.inject_failed": {Name: "reseed.inject_failed", Level: "Error", DefaultMode: "realtime"},

	// ===== 系统/站点（system.*·9+2 种——含 NF-2 建议 transfer 两事件）=====
	"system.site.frozen":             {Name: "system.site.frozen", Level: "Error", DefaultMode: "realtime"},
	"system.site.unfrozen":           {Name: "system.site.unfrozen", Level: "Info", DefaultMode: "realtime"},
	"system.disk.full":               {Name: "system.disk.full", Level: "Error", DefaultMode: "realtime"},
	"system.disk.recovered":          {Name: "system.disk.recovered", Level: "Info", DefaultMode: "realtime"},
	"system.rss_fetch_error":         {Name: "system.rss_fetch_error", Level: "Error", DefaultMode: "realtime"},
	"system.scrape_error":            {Name: "system.scrape_error", Level: "Error", DefaultMode: "realtime"},
	"system.client_offline":          {Name: "system.client_offline", Level: "Error", DefaultMode: "realtime"},
	"system.backpressure_queue_full": {Name: "system.backpressure_queue_full", Level: "Error", DefaultMode: "realtime"},
	// §59.762: 自动更新双事件（§59.759 刀E 通知——stale 暂缓/黑名单等待等
	// 状态通报 realtime；回滚补通知 warn 级）
	"system.auto_update":             {Name: "system.auto_update", Level: "Warn", DefaultMode: "realtime"},
	"system.ota_rollback":            {Name: "system.ota_rollback", Level: "Warn", DefaultMode: "realtime"},
	"system.lifecycle_member_paused": {Name: "system.lifecycle_member_paused", Level: "Info", DefaultMode: "realtime"},
	"system.lifecycle_group_deleted": {Name: "system.lifecycle_group_deleted", Level: "Info", DefaultMode: "realtime"},
	"system.transfer.success":        {Name: "system.transfer.success", Level: "Info", DefaultMode: "batch"},    // NF-2 建议
	"system.transfer.failed":         {Name: "system.transfer.failed", Level: "Error", DefaultMode: "realtime"}, // NF-2 建议
}

// LookupEventDef 事件定义查询（未知事件 ok=false——调用方 warn）。
func LookupEventDef(name string) (EventDef, bool) {
	def, ok := eventDefs[name]
	return def, ok
}

// EventDefCount 事件总数（测试锚：防误删事件行）。
func EventDefCount() int {
	return len(eventDefs)
}
