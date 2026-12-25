// Package patrol §59.799: 站点删种检测信号服务（解耦自刷流引擎的独立信号能力）。
//
// 与 free/HR 静态信号对齐：unregistered 是站侧动态信号（站点随时删种），
// 须主动巡检——本服务独立于刷流任务纳管状态，扫已配置下载器全量种子
// （torrentMap），写入信号源 unregistered_marks。
//
// 四原则（§59.31 保持）：检测与处置分离（纯标记无副作用）/声明式规则
// （unregistered==true 条件消费信号）/宁可慢不可错（关键词×排除词判定，
// 排除词防站点查询故障误判——fnos redis timeout 实证）/标记单向
// （PT 站不恢复种子，无复查无重置）。
//
// 处置分层：检测面全量；处置面仍由 RuleTask Scope(managed|all) 严格把关
// （§59.655）——检测广、处置严，未绑定规则则只标记不删除。
package patrol

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/ranfish/pt-forward/internal/model"
	"go.uber.org/zap"
	"gorm.io/gorm"
)

// TrackerMsgGetter 检测的最小客户端依赖（qb 逐个确认/批扫通道）。
type TrackerMsgGetter interface {
	GetTrackerMessagesAll(ctx context.Context, hash string) ([]model.TrackerMessage, error)
}

// Service 站点删种检测信号服务。
type Service struct {
	db     *gorm.DB
	logger *zap.Logger

	// §59.31 遗漏 A/审计 #4：怀疑池冷却 + per-client 全量轮询游标
	// （内存态，重启重建，不持久化——冷却丢失=多查一轮，无害）。
	patrolMu        sync.Mutex
	patrolCursors   map[uint]int
	patrolCooldowns map[string]*patrolCooldownEntry

	checking atomicBool
}

type patrolCooldownEntry struct {
	lastChecked time.Time
}

type atomicBool struct {
	v sync.Mutex
	b bool
}

func (a *atomicBool) CompareAndSwap(old, new bool) bool {
	a.v.Lock()
	defer a.v.Unlock()
	if a.b == old {
		a.b = new
		return true
	}
	return false
}

func (a *atomicBool) Store(v bool) {
	a.v.Lock()
	a.b = v
	a.v.Unlock()
}

func NewService(db *gorm.DB, logger *zap.Logger) *Service {
	return &Service{db: db, logger: logger, patrolCursors: map[uint]int{}, patrolCooldowns: map[string]*patrolCooldownEntry{}}
}

// Detect 检测入口（三档调度，§59.31 v2 原样迁移——候选源解耦为 torrentMap 全量）。
//
// 三档调度（按框架/版本自动分档）：
//   - TR：torrentMap 自带全部 tracker 消息（TrackerMsgs），每轮全量关键词匹配，
//     零额外请求、无冷却
//   - qb 5.2+：maindata HasTrackerError 圈怀疑池（仅调度信号，永不参与判定），
//     池内逐个 GetTrackerMessagesAll；查过不命中冷却 30 分钟
//   - qb <5.2：无可靠免费信号（不做启发式推断——宁可慢不可错），全量低频轮询：
//     每 10s tick 批 N=50（patrol.batch_size 可配），周期指针循环
//
// §59.799 候选解耦：候选=torrentMap 全量（含下载/暂停态——源站删种对下载中
// 种子同样致命），已标记（信号源）跳过。
func (s *Service) Detect(ctx context.Context, clientUID uint, dlClient TrackerMsgGetter, torrentMap map[string]*model.TorrentInfo) {
	if !s.checking.CompareAndSwap(false, true) {
		return
	}
	defer s.checking.Store(false)

	keywords := s.LoadKeywords(ctx)
	if len(keywords) == 0 {
		return
	}

	// 已标记集合（信号源）——标记单向，跳过后续扫描
	marked, err := s.LoadMarkedHashes(ctx, clientUID)
	if err != nil {
		s.logger.Warn("patrol: load marks failed", zap.Uint("client_uid", clientUID), zap.Error(err))
		return
	}

	framework := s.clientFramework(clientUID)
	// §59.801 V-2038-02: 未知/空 framework 走 qb 全量兜底（宁扫勿漏）
	if framework != "transmission" {
		framework = "qbittorrent"
	}
	switch framework {
	case "transmission":
		// TR 档：torrentMap 自带全部消息，全量匹配（零额外请求）
		s.matchFromTorrentMap(ctx, clientUID, torrentMap, keywords, marked)
	case "qbittorrent":
		// qb 档（§59.31 审计修复 #1/#2）：5.2+ 信号字段只做调度加速，
		// 不改变覆盖语义——每个 tick 同时跑两路：
		//   ① 怀疑池即时确认（有信号者，带冷却 + 单 tick 上限防爆）
		//   ② 周期性全量兜底批扫（无信号者按游标轮转，覆盖
		//      无 announce 信号候选与增量信号被清零的窗口）
		// 旧版 qb（信号恒零）自然退化为纯 ②——与设计 <5.2 档一致。
		var suspects, rest []string
		for hash, ti := range torrentMap {
			if marked[strings.ToLower(hash)] {
				continue
			}
			if ti != nil && (ti.HasTrackerError || ti.HasTrackerWarning || ti.HasOtherAnnounceError) {
				suspects = append(suspects, hash)
			} else {
				rest = append(rest, hash)
			}
		}
		s.confirmBatch(ctx, clientUID, dlClient, suspects, keywords)
		s.fullScanBatch(ctx, clientUID, dlClient, rest, keywords)
	}
}

// matchFromTorrentMap TR 档：torrentMap 全量消息关键词匹配（零额外请求）。
func (s *Service) matchFromTorrentMap(ctx context.Context, clientUID uint, torrentMap map[string]*model.TorrentInfo, keywords []string, marked map[string]bool) {
	for hash, ti := range torrentMap {
		if ctx.Err() != nil {
			return
		}
		if marked[strings.ToLower(hash)] {
			continue
		}
		if ti == nil || len(ti.TrackerMsgs) == 0 {
			continue
		}
		// §59.800 聚合语义第一遍历：任一 tracker 报工作 → 种活 → 跳过
		if hasWorkingTracker(ti.TrackerMsgs) {
			continue
		}
		for _, tm := range ti.TrackerMsgs {
			msg := strings.TrimSpace(tm.Msg)
			if msg == "" || strings.EqualFold(msg, "success") || strings.EqualFold(msg, "ok") {
				continue
			}
			if s.evaluateAndMark(ctx, clientUID, hash, msg, tm.TrackerDomain(), keywords, marked) {
				break
			}
		}
	}
}

// confirmBatch qb 5.2+ 档：怀疑池逐个确认（带冷却 + 单 tick 上限）。
// 冷却（遗漏 A）：查过不命中 30 分钟内不重查，防 tracker 站点故障反复浪费额度。
// 单 tick 上限（审计 #3）：站点故障爆发首 tick 冷却表为空，若不限量会全池
// 串行打完并阻塞 refreshMaindataLoop——限 50/tick，溢出留待下 tick（此时
// 已有冷却记录，不重复）。
func (s *Service) confirmBatch(ctx context.Context, clientUID uint, dlClient TrackerMsgGetter, suspects []string, keywords []string) {
	now := time.Now()
	cooldown := s.patrolCooldownDuration()
	batchSize := s.patrolBatchSize() // §59.31 三审 NEW-F：外提，防循环内逐候选 SQL（#7 模式）
	checked := 0
	for _, hash := range suspects {
		if ctx.Err() != nil {
			return
		}
		if checked >= batchSize {
			return
		}
		if s.inUnregCooldown(clientUID, hash, now, cooldown) {
			continue
		}
		// §59.31 二审 NEW-2：尝试即计数（含失败）——错误风暴（CSRF 过期/客户端
		// 抖动导致逐个失败）同样消耗 tick 预算，防单 tick 串行打满全池
		checked++
		msgs, err := dlClient.GetTrackerMessagesAll(ctx, hash)
		if err != nil {
			continue
		}
		// §59.800 聚合语义：任一 tracker 报工作 → 种活 → 跳过
		// §59.801 V-2039-04: 跳过也写冷却（防混合态种子每 tick 重复
		// 调 GetTrackerMessagesAll 浪费批预算）。
		if hasWorkingTracker(msgs) {
			s.setUnregCooldown(clientUID, hash, now)
			continue
		}
		matched := false
		for _, tm := range msgs {
			msg := strings.TrimSpace(tm.Msg)
			if msg == "" {
				continue
			}
			if s.evaluateAndMark(ctx, clientUID, hash, msg, tm.TrackerDomain(), keywords, nil) {
				matched = true
				break
			}
		}
		if !matched {
			s.setUnregCooldown(clientUID, hash, now)
		}
	}
}

// fullScanBatch 全量兜底轮询（批 N，per-client 周期指针循环）。
// qb <5.2 主路径；qb 5.2+ 的无信号候选兜底（审计 #1）。
func (s *Service) fullScanBatch(ctx context.Context, clientUID uint, dlClient TrackerMsgGetter, rest []string, keywords []string) {
	// §59.31 二审 A：按 hash 排序使游标为确定性轮转（map 迭代序随机，
	// 不排序时游标是对随机排列的滑窗采样，最坏覆盖延迟 ~2× 标称周期）
	sorted := make([]string, len(rest))
	copy(sorted, rest)
	sort.Strings(sorted)
	rest = sorted

	batchSize := s.patrolBatchSize()
	s.patrolMu.Lock()
	cursor := s.patrolCursors[clientUID]
	if cursor >= len(rest) {
		cursor = 0
	}
	end := cursor + batchSize
	if end > len(rest) {
		end = len(rest)
	}
	s.patrolCursors[clientUID] = end
	s.patrolMu.Unlock()
	batch := rest[cursor:end]

	for _, hash := range batch {
		if ctx.Err() != nil {
			return
		}
		msgs, err := dlClient.GetTrackerMessagesAll(ctx, hash)
		if err != nil {
			continue
		}
		// §59.800 聚合语义：任一 tracker 报工作 → 种活 → 跳过
		if hasWorkingTracker(msgs) {
			continue
		}
		for _, tm := range msgs {
			msg := strings.TrimSpace(tm.Msg)
			if msg == "" {
				continue
			}
			if s.evaluateAndMark(ctx, clientUID, hash, msg, tm.TrackerDomain(), keywords, nil) {
				break
			}
		}
	}
}

// evaluateAndMark §59.799: 判定（关键词命中 × 排除词不中）+ 写信号源。
// 返回是否命中关键词（供调用方 break/冷却判定）；排除命中=未命中（站点
// 查询故障不判删种——fnos redis timeout 误判防线）。
func (s *Service) evaluateAndMark(ctx context.Context, clientUID uint, hash, msg, trackerDomain string, keywords []string, marked map[string]bool) bool {
	if !HitKeyword(msg, keywords) {
		return false
	}
	s.Mark(ctx, clientUID, hash, msg, trackerDomain)
	if marked != nil {
		marked[strings.ToLower(hash)] = true
	}
	return true
}

// Mark 写信号源（INSERT OR IGNORE——唯一索引防重复；标记单向）。
func (s *Service) Mark(ctx context.Context, clientUID uint, hash, msg, trackerDomain string) {
	s.logger.Info("unregistered torrent detected",
		zap.Uint("client_uid", clientUID),
		zap.String("info_hash", hash),
		zap.String("tracker", trackerDomain),
		zap.String("tracker_msg", msg),
		zap.String("disposition", "marked (rules consume)"))

	now := time.Now()
	if err := s.db.WithContext(ctx).Exec(
		"INSERT INTO unregistered_marks (client_uid, info_hash, msg, tracker, marked_at) VALUES (?, ?, ?, ?, ?) "+
			"ON CONFLICT(client_uid, info_hash) DO NOTHING",
		clientUID, strings.ToLower(hash), msg, trackerDomain, now).Error; err != nil {
		s.logger.Warn("patrol: write mark failed", zap.Uint("client_uid", clientUID), zap.String("hash", hash), zap.Error(err))
	}
}

// clientFramework 下载器框架类型（三档调度分档依据）。
// §59.508 附二: WHERE id（§59.251 UID 化铁律）。
func (s *Service) clientFramework(clientUID uint) string {
	var t string
	if err := s.db.Raw("SELECT type FROM clients WHERE id = ? AND deleted_at IS NULL LIMIT 1", clientUID).Row().Scan(&t); err != nil {
		return ""
	}
	return t
}

func (s *Service) patrolCooldownDuration() time.Duration {
	var val string
	row := s.db.Raw("SELECT value FROM system_settings WHERE key = 'patrol.cooldown_minutes' LIMIT 1").Row()
	if err := row.Scan(&val); err == nil && val != "" {
		var minutes int
		if _, err := fmt.Sscanf(val, "%d", &minutes); err == nil && minutes > 0 {
			return time.Duration(minutes) * time.Minute
		}
	}
	return 30 * time.Minute
}

func (s *Service) patrolBatchSize() int {
	var val string
	row := s.db.Raw("SELECT value FROM system_settings WHERE key = 'patrol.batch_size' LIMIT 1").Row()
	if err := row.Scan(&val); err == nil && val != "" {
		var n int
		if _, err := fmt.Sscanf(val, "%d", &n); err == nil && n > 0 {
			return n
		}
	}
	return 50
}

func (s *Service) inUnregCooldown(clientUID uint, hash string, now time.Time, cooldown time.Duration) bool {
	s.patrolMu.Lock()
	defer s.patrolMu.Unlock()
	key := fmt.Sprintf("%d|%s", clientUID, hash)
	if entry, ok := s.patrolCooldowns[key]; ok {
		if now.Sub(entry.lastChecked) < cooldown {
			return true
		}
	}
	return false
}

func (s *Service) setUnregCooldown(clientUID uint, hash string, now time.Time) {
	s.patrolMu.Lock()
	defer s.patrolMu.Unlock()
	key := fmt.Sprintf("%d|%s", clientUID, hash)
	s.patrolCooldowns[key] = &patrolCooldownEntry{lastChecked: now}
}

// hasWorkingTracker §59.800 聚合语义：任一 tracker 报工作（空/Success/OK）
// → 种在站点数据库中存在 → 不标记（公理二：同站镜像查同一个库，
// 不会 tracker1 报删种 tracker2 报工作——出现分歧=故障误报，种活）。
func hasWorkingTracker(msgs []model.TrackerMessage) bool {
	for _, tm := range msgs {
		msg := strings.TrimSpace(tm.Msg)
		if msg == "" || strings.EqualFold(msg, "success") || strings.EqualFold(msg, "ok") {
			return true
		}
	}
	return false
}
