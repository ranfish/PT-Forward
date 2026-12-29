package download

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"path/filepath"
	"strings"
	"time"

	"github.com/ranfish/pt-forward/internal/client"
	"github.com/ranfish/pt-forward/internal/model"
	"github.com/ranfish/pt-forward/internal/patrol"
	"github.com/ranfish/pt-forward/internal/rule"
	"github.com/ranfish/pt-forward/internal/setting"
	"github.com/ranfish/pt-forward/internal/site"
	"github.com/ranfish/pt-forward/internal/util"
	"go.uber.org/zap"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type Syncer struct {
	db         *gorm.DB
	repo       *Repository
	clientMgr  *client.Manager
	ruleModule *rule.Module
	fitTimer   *rule.FitTimer
	// releaseFitTimer §59.670 刀2：解除方向独立计时实例（防两方向互踩——
	// trigger 侧 ClearUnmatched 只保 trigger 匹配集·共用实例会把 release
	// 计时每轮清掉→永不达 FitTime→解除永不执行）。
	releaseFitTimer *rule.FitTimer
	runtimeCfg      *setting.RuntimeConfig
	logger          *zap.Logger
	schedules       map[uint]*clientSchedule // §59.251: 键=client UID
	// §59.603 刀3: hidden 化重算回调（闭包注入——§59.577 SetGroupKindChecker
	// 先例·main 装配期注入 api 层 ReclassifyByHashes；nil 容忍——单测）
	onHiddenReclassify func(ctx context.Context, hashes []string)
	// §59.631 刀2：统一动作分派引擎（lazy 构造）
	actionExecutor *rule.ActionExecutor
	// §59.655 刀2：任务级评估水位（task ID → mark——单 goroutine 循环
	// 免锁〔Run 单协程实证〕；mark 带 client 归属：孤儿清理只清【本
	// client】的键——多 client 误清缺陷修复（刀2 回归抓出：live 集只含
	// 本 client 任务·双 download 客户端环境 B 的 cron 被 A 每轮清掉）
	taskScheds map[uint]taskEvalMark
	// §59.832 刀D: snapshot 增量同步状态（Run 单 goroutine 串行访问——
	// 免锁〔§59.631 刀2 同款先例〕；nil/零值=首轮全量〔冷启动/新 Syncer
	// 测试构造零感知〕）。
	snapCache      map[uint]map[string]snapshotCacheEntry
	lastFullSyncAt map[uint]time.Time
	lastHeartbeat  map[uint]time.Time
	nowFunc        func() time.Time
}

// snapshotCacheEntry §59.832 刀D: snapshot 上轮写入面缓存（DoUpdates 11 列
// 的可比对子集——9 数据列+isHidden；updated_at 自动列与 LastSeen 不入
// 〔心跳走 DB 行级时间窗〕）。全字段可比对——struct == 语义。
type snapshotCacheEntry struct {
	name, savePath, state, comment, trackerDomain string
	size                                          int64
	progress                                      float64
	uploaded                                      int64
	isHidden                                      bool
}

// §59.832 刀D 常量：心跳/基线重建/分块。
const (
	// snapshotHeartbeatInterval: present 未变化行 last_seen 心跳（6h——
	// last_seen 三消费方四轮审计：present 行时间戳无人消费〔7 天清理与
	// 观察期视图按「全 hidden 簇」过滤·hidden 化改 presence 判定〕——
	// 心跳纯保数据新鲜度语义）。
	snapshotHeartbeatInterval = 6 * time.Hour
	// snapshotFullRebuildInterval: 强制全量基线重建（三合一：缓存重建
	// 〔幽灵条目=观察期物理删除的 inert 遗留·重建即回收〕+心跳+全量写）。
	snapshotFullRebuildInterval = 24 * time.Hour
	// snapshotInChunk: hidden 化/心跳 hash IN 分块（SQLite 999 变量上限）。
	snapshotInChunk = 500
)

// now §59.832 刀D: 可测时钟（§59.759 注入先例同款）。
func (s *Syncer) now() time.Time {
	if s.nowFunc != nil {
		return s.nowFunc()
	}
	return time.Now()
}

// taskEvalMark §59.655 刀2 回归补丁：任务评估水位（client 归属+lastEval
// ——孤儿清理的隔离判据）。
type taskEvalMark struct {
	clientUID uint
	lastEval  time.Time
}

// SetOnHiddenReclassify §59.603 刀3: hidden 化重算回调注入（nil 容忍）。
func (s *Syncer) SetOnHiddenReclassify(f func(ctx context.Context, hashes []string)) {
	s.onHiddenReclassify = f
}

type clientSchedule struct {
	lastSync     time.Time
	lastTransfer time.Time
	// §59.655 刀2：lastEval 退役（评估节奏 per-任务——taskScheds 承载）
	// §59.784 刀3: AIMD 自适应倍率（1/2/4——上限 4×=80s〔快照竞态窗口
	// 可控——木乃伊案机制权衡〕）。慢/失败→翻倍；连续 2 次快→折半。
	adaptiveMult int
	fastStreak   int
}

// adjustAdaptive §59.784 刀3+联合回归: AIMD 反馈——syncErr 与
// 时延双判定。失败〔含刀2 熔断拦截的快失败〕=升 mult 最保守
// 〔原「快失败被当健康快→恢复期全频轰炸」语义反转已修——syncClient
// 返回 error〕；成功路径：elapsed>5s 翻倍〔IO 挂起〕；连续 2 次
// <2s 折半〔渐进恢复〕。防抖：折半需 fastStreak≥2。
const (
	aimdSlowThreshold = 5 * time.Second
	aimdFastThreshold = 2 * time.Second
	aimdMaxMult       = 4
)

func (s *Syncer) adjustAdaptive(sched *clientSchedule, elapsed time.Duration, syncErr error) {
	if sched.adaptiveMult < 1 {
		sched.adaptiveMult = 1
	}
	// §59.784 联合回归缝隙#1 修复：失败〔含刀2 熔断拦截的快失败〕
	// = 最保守——升 mult 防恢复期全频轰炸。原「快失败被当健康快」
	// 导致失联期越长恢复越激进的语义反转。
	if syncErr != nil {
		if sched.adaptiveMult < aimdMaxMult {
			sched.adaptiveMult *= 2
		}
		sched.fastStreak = 0
		return
	}
	if elapsed > aimdSlowThreshold {
		if sched.adaptiveMult < aimdMaxMult {
			sched.adaptiveMult *= 2
			s.logger.Warn("sync AIMD: backoff",
				zap.Int("mult", sched.adaptiveMult),
				zap.Duration("elapsed", elapsed))
		}
		sched.fastStreak = 0
		return
	}
	if elapsed < aimdFastThreshold {
		sched.fastStreak++
		if sched.fastStreak >= 2 && sched.adaptiveMult > 1 {
			sched.adaptiveMult /= 2
			sched.fastStreak = 0
			s.logger.Info("sync AIMD: recovering",
				zap.Int("mult", sched.adaptiveMult))
		}
	} else {
		sched.fastStreak = 0
	}
}

func NewSyncer(db *gorm.DB, clientMgr *client.Manager, runtimeCfg *setting.RuntimeConfig, logger *zap.Logger) *Syncer {
	return &Syncer{
		db:              db,
		repo:            NewRepository(db),
		clientMgr:       clientMgr,
		ruleModule:      rule.NewModule(db),
		fitTimer:        rule.NewFitTimer(),
		releaseFitTimer: rule.NewFitTimer(),
		runtimeCfg:      runtimeCfg,
		logger:          logger,
		schedules:       make(map[uint]*clientSchedule),
		// §59.655 刀2 回归补丁：任务水位 map 初始化（刀2 首发遗漏——
		// 测试自建 make 掩盖了生产构造缺口〔§59.651 教训同款：测试构造
		// ≠生产构造〕——nil map 写入即 panic）
		taskScheds: make(map[uint]taskEvalMark),
	}
}

func (s *Syncer) Run(ctx context.Context) {
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()

	s.restoreFitTimer(ctx)
	s.logger.Info("download syncer started")
	s.runOnce(ctx)

	for {
		select {
		case <-ctx.Done():
			s.logger.Info("download syncer stopped")
			return
		case <-ticker.C:
			s.runOnce(ctx)
		}
	}
}

func (s *Syncer) runOnce(ctx context.Context) {
	now := time.Now()
	clientUIDs := s.clientMgr.ListClients()

	for _, clientUID := range clientUIDs {
		c, err := s.clientMgr.Get(clientUID)
		if err != nil {
			continue
		}
		if c.GetRole() == "seeding" {
			continue
		}

		sched := s.schedules[clientUID]
		if sched == nil {
			sched = &clientSchedule{}
			s.schedules[clientUID] = sched
		}

		var cfg model.SeedingClientConfig
		hasCfg := s.db.WithContext(ctx).Where("client_uid = ? AND role = ?", clientUID, "download").First(&cfg).Error == nil

		// §59.832 刀D γ2: 20s→60s——增量后轮时长秒级，20s 全频=读反噬 9 倍
		//（4.6 万点查/分钟）；60s=3 倍可承受（F1 实证：242 零 MainDataCron
		// 配置行——5min 周期系执行顶出非配置）。
		syncInterval := 60 * time.Second
		transferInterval := 20 * time.Second

		if hasCfg {
			if d := cronToInterval(cfg.MainDataCron); d > 0 {
				syncInterval = d
			}
			// §59.655 刀2：AutoDeleteCron（配置行）下载域退役——评估节奏
			// per-任务（rule_tasks.eval_cron 承载·双轨期旧列仅刷流域读）
		}

		// §59.784 刀3: syncInterval×adaptiveMult（AIMD——IO 重时降频
		// 防加重；恢复渐进回落）
		mult := sched.adaptiveMult
		if mult < 1 {
			mult = 1
		}
		if sched.lastSync.IsZero() || now.Sub(sched.lastSync) >= syncInterval*time.Duration(mult) {
			started := time.Now()
			err := s.syncClient(ctx, c)
			sched.lastSync = now
			s.adjustAdaptive(sched, time.Since(started), err)
		}

		// §59.655 刀2：评估 per-任务（全局行 Enabled=域级总开关——紧急
		// 刹车位；任务 Enabled=单任务开关——双层）。任务发现+到期判定在
		// evaluateDueTasks 内（含聚合拉种与孤儿键顺清）。
		if hasCfg && cfg.Enabled {
			s.evaluateDueTasks(ctx, c, now)
		}

		if sched.lastTransfer.IsZero() || now.Sub(sched.lastTransfer) >= transferInterval {
			s.processClientTransfers(ctx, clientUID)
			sched.lastTransfer = now
		}
	}
}

func cronToInterval(cron string) time.Duration {
	parts := splitCSVSpace(cron)
	if len(parts) < 5 {
		return 0
	}

	// "*/N * * * *" → every N seconds
	if len(parts[0]) > 2 && parts[0][:2] == "*/" {
		if n, err := parseSimpleInt(parts[0][2:]); err == nil && n > 0 {
			return time.Duration(n) * time.Second
		}
	}

	// "0 */N * * * *" → every N minutes
	if parts[0] == "0" && len(parts[1]) > 2 && parts[1][:2] == "*/" {
		if n, err := parseSimpleInt(parts[1][2:]); err == nil && n > 0 {
			return time.Duration(n) * time.Minute
		}
	}

	// "0 0 */N * * *" → every N hours
	if parts[0] == "0" && parts[1] == "0" && len(parts[2]) > 2 && parts[2][:2] == "*/" {
		if n, err := parseSimpleInt(parts[2][2:]); err == nil && n > 0 {
			return time.Duration(n) * time.Hour
		}
	}

	return 0
}

// ValidCron §59.657 审计65 V-02: cron 写入口校验单点——判定是否为本域
// 可解析形态。无法解析的 cron 在运行时静默落默认间隔（配置行 20s/
// 任务行 30s——行为偏离用户预期：写「0 3 * * *」以为每天 3 点、实际
// 每 20 秒同步），写入口（download_handler POST/PUT + rule_task
// validateTask）据此拒绝。
func ValidCron(cron string) bool {
	return cronToInterval(cron) > 0
}

func parseSimpleInt(s string) (int, error) {
	if s == "" {
		return 0, fmt.Errorf("empty")
	}
	n := 0
	for _, c := range s {
		if c < '0' || c > '9' {
			return 0, fmt.Errorf("not a number")
		}
		n = n*10 + int(c-'0')
	}
	return n, nil
}

func splitCSVSpace(s string) []string {
	var result []string
	current := ""
	for _, c := range s {
		if c == ' ' || c == '\t' {
			if current != "" {
				result = append(result, current)
				current = ""
			}
		} else {
			current += string(c)
		}
	}
	if current != "" {
		result = append(result, current)
	}
	return result
}

func (s *Syncer) restoreFitTimer(ctx context.Context) {
	var tasks []model.DownloadTask
	s.db.WithContext(ctx).
		Where("first_matched_at IS NOT NULL AND status != ?", model.DownloadStatusDeleted).
		Find(&tasks)
	for _, t := range tasks {
		s.fitTimer.MarkMatched(0, t.InfoHash, *t.FirstMatchedAt)
	}
	if len(tasks) > 0 {
		s.logger.Info("fit timer restored", zap.Int("entries", len(tasks)))
	}
}

func (s *Syncer) syncClient(ctx context.Context, c model.DownloaderClient) error {
	clientUID := c.GetID()

	torrents, err := c.GetAllTorrents(ctx)
	if err != nil {
		s.logger.Warn("failed to get torrents from client",
			zap.Uint("client_uid", clientUID),
			zap.Error(err))
		return err
	}

	// 同步种子快照（含 save_path，用于种子配置页路径选择）
	s.syncSnapshots(ctx, clientUID, torrents)

	torrentMap := make(map[string]*model.TorrentInfo, len(torrents))
	for _, t := range torrents {
		torrentMap[t.Hash] = t
	}

	existingHashes, err := s.repo.FindExistingHashes(ctx, clientUID)
	if err != nil {
		// §59.785 V-2023-01: DB 失败如实上抛〔原 return nil 被 AIMD
		// 当成功——审计复现实证〕。Debug→Warn（DB 失败非噪声）。
		s.logger.Warn("failed to get existing hashes",
			zap.Uint("client_uid", clientUID),
			zap.Error(err))
		return err
	}

	// §59.832 刀D D2: 批量取 task 行（原逐行 First=4.6 万点查/轮——
	// 29 慢 SQL 榜一真身·读反噬大头；500/批 IN≈92 条·Select 只取变化
	// 门三列+id/info_hash——updateTaskProgress 变化门逻辑不动）。
	presentExisting := make([]string, 0, len(torrentMap))
	for hash := range torrentMap {
		if existingHashes[hash] {
			presentExisting = append(presentExisting, hash)
		}
	}
	taskRows, terr := s.repo.FindTaskRowsByClientHashes(ctx, clientUID, presentExisting)
	if terr != nil {
		s.logger.Warn("batch fetch task rows failed",
			zap.Uint("client_uid", clientUID), zap.Error(terr))
		// 部分结果可用（best effort·缺失行 task=nil 下轮自愈）
	}
	for hash, ti := range torrentMap {
		if existingHashes[hash] {
			s.updateTaskProgress(ctx, clientUID, ti, taskRows[hash])
		} else {
			s.importTask(ctx, clientUID, ti)
		}
	}

	for hash := range existingHashes {
		if _, ok := torrentMap[hash]; !ok {
			task, err := s.repo.FindByClientAndHash(ctx, clientUID, hash)
			if err == nil && task != nil && task.Status != model.DownloadStatusDeleted {
				if err := s.repo.MarkDeleted(ctx, task.ID, model.DeleteActionExternal); err != nil {
					s.logger.Warn("MarkDeleted failed", zap.Uint("id", task.ID), zap.Error(err))
				}
				s.logger.Info("task auto-deleted (torrent removed externally)",
					zap.Uint("id", task.ID),
					zap.Uint("client_uid", clientUID),
					zap.String("hash", hash))
			}
		}
	}
	return nil
}

// syncSnapshots 将下载器种子同步到 torrent_snapshots 表（含 save_path）。
// UPSERT by (hash, client_uid)，消失的种子标记 is_hidden=true。
//
// §59.832 刀D 增量化（四轮回归定稿）：原每轮全量重写 45.8k×11 列（实测
// 变化率≈0——242 采样 5.4min 零变化·下载中全库仅 1 颗）改为内存 diff
// 只写变化行；写量 9,200 行/分钟→~128 行/分钟（72 倍：变化行降千倍+
// 6h 心跳占底盘）。语义保持：全量轮（冷启动/24h 基线重建）走现状路径
// 〔含时间戳版 hidden 化——present 行刚刷 last_seen=now·跨重启语义
// §59.144 保持〕；增量轮 hidden 化改 present 差集〔内存判定——
// seenHashes 死变量复位·四轮回归 F3 实锤的历史 presence 化遗骸〕；
// 心跳 6h 行级时间窗保 last_seen 新鲜度〔三消费方审计：present 行时间
// 戳无人消费——纯保数据语义〕。缓存不变式：增量轮缓存可见集==DB 可见
// 集（全量轮收敛后由本函数独占维护——is_hidden 外部零写者实证；观察期
// 物理删除产生 inert 幽灵条目〔is_hidden=true 不写不隐藏〕·24h 重建回收）。
func (s *Syncer) syncSnapshots(ctx context.Context, clientUID uint, torrents []*model.TorrentInfo) {
	// 懒初始化（测试字面构造 &Syncer{db,...} 零值容错——§59.144 先例）
	if s.snapCache == nil {
		s.snapCache = make(map[uint]map[string]snapshotCacheEntry)
	}
	if s.lastFullSyncAt == nil {
		s.lastFullSyncAt = make(map[uint]time.Time)
	}
	if s.lastHeartbeat == nil {
		s.lastHeartbeat = make(map[uint]time.Time)
	}
	now := s.now()
	cached := s.snapCache[clientUID]
	fullRebuild := cached == nil || now.Sub(s.lastFullSyncAt[clientUID]) >= snapshotFullRebuildInterval

	// §59.144: 空≠跳过——下载器清空（0 种子）恰恰意味着全部消失，必须走到
	// 尾部 hidden 标记（原早退致 QB0 清空后残留快照永冻 is_hidden=0，
	// 真人快打2 残留簇混入 ready 计数实锤）。UPSERT 循环对空列表天然无操作。
	// seenHashes §59.832 刀D 复位: present 集。
	seenHashes := make(map[string]bool, len(torrents))
	records := make([]model.TorrentSnapshot, 0, len(torrents))
	wantEntries := make(map[string]snapshotCacheEntry, len(torrents))
	for _, t := range torrents {
		seenHashes[t.Hash] = true
		// §59.44: 路径规范化——TR 上报可能带尾斜杠（"PT6/SSD/" vs "PT6/SSD"），
		// 字符串差异会劈裂三元组资源键，Clean 统一形态
		entry := snapshotCacheEntry{
			name:          t.Name,
			savePath:      filepath.Clean(t.SavePath),
			size:          t.TotalSize,
			state:         t.State,
			progress:      t.Progress,
			uploaded:      t.Uploaded,
			comment:       t.Comment,                                     // §59.61: 簇直达判据凭证
			trackerDomain: firstTrackerHost(t.TrackerURL, t.TrackerURLs), // §59.296: 下载来源站首域
		}
		wantEntries[t.Hash] = entry
		needWrite := fullRebuild
		if !fullRebuild {
			prev, ok := cached[t.Hash]
			// 新行 / 数据变化行 / hidden 复活行（DB hidden 而 present——
			// ON CONFLICT 置 is_hidden=false 复活）
			needWrite = !ok || prev != entry || prev.isHidden
		}
		if needWrite {
			records = append(records, model.TorrentSnapshot{
				Hash:          t.Hash,
				ClientUID:     clientUID,
				Name:          t.Name,
				SavePath:      entry.savePath,
				Size:          t.TotalSize,
				State:         t.State,
				Progress:      t.Progress,
				Uploaded:      t.Uploaded,
				IsHidden:      false,
				LastSeen:      now,
				Comment:       t.Comment,
				TrackerDomain: entry.trackerDomain,
			})
		}
	}

	// §59.657 审计65 V-05: 批量 upsert——批 50（SQLite 999 变量内·50×14）。
	// 批间失败自愈=下一轮重同步（既有设计语义·不引入整轮事务——45k 行
	// 锁全表反伤并发）。
	if len(records) > 0 {
		if err := s.db.WithContext(ctx).Clauses(clause.OnConflict{
			Columns: []clause.Column{
				{Name: "hash"}, {Name: "client_uid"},
			},
			DoUpdates: clause.AssignmentColumns([]string{
				"name", "save_path", "size", "state", "progress", "uploaded",
				"is_hidden", "last_seen", "updated_at", "comment", // §59.61
				"tracker_domain", // §59.296
			}),
		}).CreateInBatches(records, 50).Error; err != nil {
			s.logger.Warn("snapshot upsert failed",
				zap.Uint("client_uid", clientUID),
				zap.Int("records", len(records)), zap.Error(err))
		}
	}

	// hidden 化（§59.603 刀3 钩子保留——hiding 集来源换·钩子不变）。
	// 全量轮：时间戳判定（present 行刚刷 last_seen=now——判定精确；跨重启
	// 冷启动时缓存空，DB 可见行靠此判定隐藏——§59.144 语义保持）。
	// 增量轮：present 差集（缓存不变式〔见函数头〕+hash IN 分块 UPDATE）。
	var hiding []string
	if fullRebuild {
		s.db.WithContext(ctx).Model(&model.TorrentSnapshot{}).
			Where("client_uid = ? AND last_seen < ? AND is_hidden = ?", clientUID, now, false).
			Pluck("hash", &hiding)
		if len(hiding) > 0 {
			s.db.WithContext(ctx).Model(&model.TorrentSnapshot{}).
				Where("client_uid = ? AND last_seen < ? AND is_hidden = ?", clientUID, now, false).
				Update("is_hidden", true)
		}
	} else {
		for hash, prev := range cached {
			if !prev.isHidden && !seenHashes[hash] {
				hiding = append(hiding, hash)
			}
		}
		for i := 0; i < len(hiding); i += snapshotInChunk {
			end := i + snapshotInChunk
			if end > len(hiding) {
				end = len(hiding)
			}
			s.db.WithContext(ctx).Model(&model.TorrentSnapshot{}).
				Where("client_uid = ? AND hash IN ? AND is_hidden = ?", clientUID, hiding[i:end], false).
				Update("is_hidden", true)
		}
	}
	if s.onHiddenReclassify != nil && len(hiding) > 0 {
		s.onHiddenReclassify(ctx, hiding)
	}

	// 心跳 §59.832 刀D: 6h 时间驱动——未变化行（last_seen 停走）批量盖章
	// 保数据新鲜度语义。全量轮天然心跳（全量写已刷全部 present 行）。
	if fullRebuild {
		s.lastHeartbeat[clientUID] = now
	} else if now.Sub(s.lastHeartbeat[clientUID]) >= snapshotHeartbeatInterval {
		s.heartbeatSnapshots(ctx, clientUID, now)
		s.lastHeartbeat[clientUID] = now
	}

	// 缓存收尾：全量轮=present 全集重建；增量轮=合并（present 行新值
	// is_hidden=false〔含复活〕+ hiding 置 hidden）。
	if fullRebuild {
		s.snapCache[clientUID] = wantEntries
		s.lastFullSyncAt[clientUID] = now
	} else {
		for hash, entry := range wantEntries {
			cached[hash] = entry
		}
		for _, hash := range hiding {
			if e, ok := cached[hash]; ok {
				e.isHidden = true
				cached[hash] = e
			}
		}
	}
}

// heartbeatSnapshots §59.832 刀D: 未变化行 last_seen 心跳——子查询 LIMIT
// 分块循环（§59.832 刀A DeleteInBatches 同族形态；外层 client_uid 过滤
// 防 hash 跨客户端误刷〔(client_uid,hash) 唯一索引直达〕）。不含变化行
// 〔upsert 已刷〕与 hidden 行〔时间戳=消失时刻·语义保持〕。块失败 Warn
// 可见（下轮重试）。
func (s *Syncer) heartbeatSnapshots(ctx context.Context, clientUID uint, now time.Time) {
	cutoff := now.Add(-snapshotHeartbeatInterval)
	for {
		// LIMIT 用 Sprintf 常量（sqlcheck 静态校验兼容——§59.832 刀A
		// DeleteInBatches 同款形态；整型常量无注入面）
		res := s.db.WithContext(ctx).Exec(
			fmt.Sprintf(`UPDATE torrent_snapshots SET last_seen = ?, updated_at = ?
			 WHERE client_uid = ? AND hash IN (SELECT hash FROM torrent_snapshots
			 WHERE client_uid = ? AND is_hidden = ? AND last_seen < ?
			 LIMIT %d)`, snapshotInChunk),
			now, now, clientUID, clientUID, false, cutoff)
		if res.Error != nil {
			s.logger.Warn("snapshot heartbeat failed",
				zap.Uint("client_uid", clientUID), zap.Error(res.Error))
			return
		}
		if res.RowsAffected < snapshotInChunk {
			return
		}
	}
}

// torrentStatusOf §59.508 刀1: 种子状态判定单点（updateTaskProgress 与
// importTask 双消费——此前两处各自 IsPaused 优先分支同型缺陷）。
// 完成优先于暂停：qb「完成」态（stoppedUP=进度100%+暂停）判 completed
// ——完成是事实·暂停是临时状态，完成的暂停种应进转移链。
func torrentStatusOf(ti *model.TorrentInfo) (string, float64) {
	progress := ti.Progress * 100
	switch {
	case ti.IsFinished:
		return model.DownloadStatusCompleted, 100
	case ti.IsPaused:
		return model.DownloadStatusPaused, progress
	case ti.Error != "":
		return model.DownloadStatusError, progress
	default:
		return model.DownloadStatusDownloading, progress
	}
}

// updateTaskProgress §59.832 刀D D2: task 行改批量预取传入（原逐行
// First——nil 容忍〔批取与执行间行消失·下轮自愈〕）。
func (s *Syncer) updateTaskProgress(ctx context.Context, clientUID uint, ti *model.TorrentInfo, task *model.DownloadTask) {
	if task == nil {
		return
	}

	status, progress := torrentStatusOf(ti)

	if task.Status == model.DownloadStatusDeleted {
		return
	}

	if task.Status == status && task.Progress == progress && task.UploadSpeed == ti.UploadSpeed {
		return
	}

	updates := map[string]interface{}{
		"status":         status,
		"progress":       progress,
		"error_message":  ti.Error,
		"upload_speed":   ti.UploadSpeed,
		"download_speed": ti.DownloadSpeed,
		"ratio":          ti.Ratio,
		"uploaded":       ti.Uploaded,
		"num_seeds":      ti.NumComplete,
		"num_peers":      ti.NumIncomplete,
	}

	if status == model.DownloadStatusCompleted && task.Status != model.DownloadStatusCompleted {
		updates["completed_at"] = time.Now()
		s.logger.Info("download completed",
			zap.Uint("id", task.ID),
			zap.Uint("client_uid", clientUID),
			zap.String("name", ti.Name))
	}

	if err := s.repo.UpdateProgress(ctx, task.ID, updates); err != nil {
		s.logger.Warn("UpdateProgress failed", zap.Uint("id", task.ID), zap.Error(err))
	}
}

func (s *Syncer) importTask(ctx context.Context, clientUID uint, ti *model.TorrentInfo) {
	// §55.14 阶段4：RSS 推送的种子已由 seedingEngine 管（seeding_torrent_records），
	// 跳过导入避免双轨（record + download_task 重叠）
	var recordCount int64
	s.db.WithContext(ctx).Model(&model.SeedingTorrentRecord{}).
		Where("client_uid = ? AND info_hash = ? AND status NOT IN ?", clientUID, ti.Hash,
			[]string{string(model.SeedingStatusDeleted), string(model.SeedingStatusArchived)}).
		Count(&recordCount)
	if recordCount > 0 {
		return
	}

	task := &model.DownloadTask{
		Source:      "import",
		ClientUID:   clientUID,
		InfoHash:    ti.Hash,
		TorrentName: ti.Name,
		SavePath:    ti.SavePath,
		TotalSize:   ti.TotalSize,
		Category:    ti.Category,
		Status:      model.DownloadStatusDownloading,
		Progress:    ti.Progress * 100,
	}

	if ti.IsFinished {
		task.Status = model.DownloadStatusCompleted
		task.Progress = 100
	} else if ti.IsPaused { // §59.508 刀1: 完成优先于暂停（同 torrentStatusOf 单点语义）
		task.Status = model.DownloadStatusPaused
	}
	if ti.Error != "" {
		task.Status = model.DownloadStatusError
		task.ErrorMessage = ti.Error
	}

	if err := s.repo.Create(ctx, task); err != nil {
		s.logger.Debug("failed to import task",
			zap.Uint("client_uid", clientUID),
			zap.String("hash", ti.Hash),
			zap.Error(err))
		return
	}

	s.logger.Info("task auto-imported",
		zap.Uint("id", task.ID),
		zap.Uint("client_uid", clientUID),
		zap.String("name", ti.Name))
}

func (s *Syncer) processClientTransfers(ctx context.Context, clientUID uint) {
	// §59.508 刀1: 未配转移目标的客户端整体跳过（对齐 record 链纯跳过
	// 语义——旧版查询捞到 completed 任务后经 processTransfer :523 标
	// transferred 假账，配置恢复后存量永不转移；且防空捞每轮白查）。
	if c, gerr := s.clientMgr.Get(clientUID); gerr == nil && c != nil && c.GetTransferTargetUID() == 0 {
		return
	}
	var tasks []model.DownloadTask
	query := s.db.WithContext(ctx).
		Where("status = ? AND transfer_status != ? AND client_uid = ?",
			model.DownloadStatusCompleted,
			model.TransferStatusTransferred,
			clientUID)

	if cooldown := s.runtimeCfg.GetInt(ctx, setting.KeyTransferCooldownSeconds); cooldown > 0 {
		cutoff := time.Now().Add(-time.Duration(cooldown) * time.Second).UTC().Format("2006-01-02 15:04:05")
		query = query.Where("(completed_at IS NULL OR datetime(completed_at) < datetime(?))", cutoff)
	}

	query.Find(&tasks)

	for _, task := range tasks {
		s.processTransfer(ctx, &task)
	}

	// §55.16 修复 §55.14 副作用：role≠seeding 的 RSS 种子走 seeding record（不进 download_task），
	// 补一条 record 转移源，让下载器级 transferTargetId 对这类种子也生效
	s.processRecordTransfers(ctx, clientUID)
}

// processRecordTransfers 处理 role≠seeding 的 seeding record 的下载器级转移（§55.16 修复 §55.14 副作用）。
// §55.14 统一引擎让 role≠seeding 种子走 seeding_torrent_records（不建 download_task），但
// processClientTransfers 原本只查 download_task → 下载器级 transferTargetId 永不触发。
// 此函数补这条链路：对 role≠seeding AND auto_transfer=false（订阅没配转移，由下载器级兜底）
// AND 下载器配了 transferTargetId 的 record，完成后转移到 transferTargetId。
// auto_transfer=true 的由订阅级 transferRecord 处理（§55.11 协调，互斥不重复）。
func (s *Syncer) processRecordTransfers(ctx context.Context, clientUID uint) {
	sourceClient, err := s.clientMgr.Get(clientUID)
	if err != nil || sourceClient == nil {
		return
	}
	if sourceClient.GetRole() == "seeding" {
		return // 下载器级转移是 /downloads 体系职责，不碰刷流
	}
	targetUID := sourceClient.GetTransferTargetUID()
	if targetUID == 0 {
		return // 下载器没配转移目标
	}
	targetClient, err := s.clientMgr.Get(targetUID)
	if err != nil || targetClient == nil {
		s.logger.Warn("record transfer: target client unavailable",
			zap.Uint("source", clientUID), zap.Uint("target", targetUID), zap.Error(err))
		return
	}

	var records []model.SeedingTorrentRecord
	s.db.WithContext(ctx).
		Where("client_uid = ? AND role != ? AND status = ? AND auto_transfer = ?",
			clientUID, "seeding", model.SeedingStatusSeeding, false).
		Find(&records)

	for i := range records {
		rec := &records[i]
		ti, err := sourceClient.GetTorrentByHash(ctx, rec.InfoHash)
		if err != nil || ti == nil {
			continue
		}
		if ti.Progress < 1.0 {
			continue // 未完成，跳过
		}

		// DB 层 CAS seeding→transferring（防 syncer 下轮与订阅级 transferRecord 并发）
		res := s.db.WithContext(ctx).Model(&model.SeedingTorrentRecord{}).
			Where("id = ? AND status = ?", rec.ID, model.SeedingStatusSeeding).
			Update("status", model.SeedingStatusTransferring)
		if res.Error != nil || res.RowsAffected == 0 {
			continue // 已被别处改状态，跳过
		}

		result, transferErr := client.TransferTorrent(ctx, sourceClient, targetClient, rec.InfoHash)
		if transferErr != nil {
			s.logger.Warn("record transfer: failed",
				zap.Uint("source", clientUID), zap.Uint("target", targetUID),
				zap.String("hash", rec.InfoHash), zap.Error(transferErr))
			s.db.WithContext(ctx).Model(&model.SeedingTorrentRecord{}).
				Where("id = ?", rec.ID).Update("status", model.SeedingStatusSeeding)
			continue
		}

		// §59.814: 目标端补建 DownloadTask(source="transfer")
		s.ensureTransferTask(ctx, targetUID, result.InfoHash, rec.SiteName)

		if err := sourceClient.DeleteTorrent(ctx, rec.InfoHash, false); err != nil {
			s.logger.Warn("record transfer: delete source failed (target already added)",
				zap.String("hash", rec.InfoHash), zap.Error(err))
		}

		s.db.WithContext(ctx).Model(&model.SeedingTorrentRecord{}).
			Where("id = ?", rec.ID).Update("status", model.SeedingStatusDeleted)

		s.logger.Info("record transfer: completed",
			zap.Uint("source", clientUID), zap.Uint("target", targetUID),
			zap.String("hash", rec.InfoHash),
			zap.Bool("duplicate", result.IsDuplicate))
	}
}

// ensureTransferTask §59.814: 转移成功后目标端补建 DownloadTask(source="transfer")
// （幂等：同 client 同 hash 已有非删除任务时跳过——对齐 persistManualTask 模式）。
func (s *Syncer) ensureTransferTask(ctx context.Context, clientUID uint, infoHash, name string) {
	if s.db == nil || clientUID == 0 || infoHash == "" {
		return
	}
	var count int64
	s.db.WithContext(ctx).Model(&model.DownloadTask{}).
		Where("client_uid = ? AND info_hash = ? AND status != ?", clientUID, infoHash, model.DownloadStatusDeleted).
		Count(&count)
	if count > 0 {
		return
	}
	s.db.WithContext(ctx).Create(&model.DownloadTask{
		Source:      model.DownloadSourceTransfer,
		ClientUID:   clientUID,
		InfoHash:    infoHash,
		TorrentName: name,
		Status:      model.DownloadStatusCompleted, // 转移的种子数据已到位（做种态）
	})
}

func (s *Syncer) processTransfer(ctx context.Context, task *model.DownloadTask) {
	// §55.11 协调：订阅级转移优先。若该种子被 seeding record 标记 AutoTransfer，由 transferRecord 处理，syncer 跳过。
	var seedingManaged int64
	s.db.WithContext(ctx).Model(&model.SeedingTorrentRecord{}).
		Where("client_uid = ? AND info_hash = ? AND auto_transfer = ? AND status IN ?",
			task.ClientUID, task.InfoHash, true,
			[]string{string(model.SeedingStatusSeeding), string(model.SeedingStatusTransferring)}).
		Count(&seedingManaged)
	if seedingManaged > 0 {
		s.logger.Debug("transfer: skipped (managed by subscription-level transfer)",
			zap.Uint("id", task.ID), zap.String("hash", task.InfoHash))
		return
	}

	sourceClient, err := s.clientMgr.Get(task.ClientUID)
	if err != nil {
		s.logger.Warn("transfer: source client unavailable",
			zap.Uint("id", task.ID), zap.Uint("client_uid", task.ClientUID), zap.Error(err))
		return
	}

	targetUID := sourceClient.GetTransferTargetUID()
	if targetUID == 0 {
		// §59.508 刀2: 对齐 record 链纯跳过语义——未配目标不标记。
		// 旧版此处标 transferred 假账（transfer_client_uid=0 无注入）：
		// 配置恢复后查询条件 transfer_status != 'transferred' 排除
		// → 存量永不转移（65 环境 71 颗卡死案）。正常路径已被
		// processClientTransfers 前置过滤拦截，此处为防御层。
		return
	}

	targetClient, err := s.clientMgr.Get(targetUID)
	if err != nil {
		s.logger.Warn("transfer: target client unavailable",
			zap.Uint("id", task.ID), zap.Uint("target", targetUID), zap.Error(err))
		if uerr := s.repo.UpdateTransfer(ctx, task.ID, model.TransferStatusFailed, targetUID, ""); uerr != nil {
			s.logger.Warn("UpdateTransfer failed", zap.Uint("id", task.ID), zap.Error(uerr))
		}
		return
	}

	if task.TransferStatus != model.TransferStatusPartial {
		if err := s.repo.UpdateTransfer(ctx, task.ID, model.TransferStatusTransferring, targetUID, ""); err != nil {
			s.logger.Warn("UpdateTransfer failed", zap.Uint("id", task.ID), zap.Error(err))
		}

		result, err := client.TransferTorrent(ctx, sourceClient, targetClient, task.InfoHash)
		if err != nil {
			s.logger.Error("transfer: failed",
				zap.Uint("id", task.ID), zap.Uint("target", targetUID), zap.Error(err))
			if uerr := s.repo.UpdateTransfer(ctx, task.ID, model.TransferStatusFailed, targetUID, ""); uerr != nil {
				s.logger.Warn("UpdateTransfer failed", zap.Uint("id", task.ID), zap.Error(uerr))
			}
			return
		}

		// §59.814: 目标端补建 DownloadTask(source="transfer")——scope=managed 判据
		s.ensureTransferTask(ctx, targetUID, result.InfoHash, task.TorrentName)

		if result.IsDuplicate {
			s.logger.Info("transfer: target already has torrent (skip add)",
				zap.Uint("id", task.ID),
				zap.Uint("target", targetUID),
				zap.String("hash", result.InfoHash))
		} else {
			s.logger.Info("transfer: added to target",
				zap.Uint("id", task.ID),
				zap.Uint("target", targetUID),
				zap.String("new_hash", result.InfoHash))
		}

		if err := s.repo.UpdateTransfer(ctx, task.ID, model.TransferStatusTransferring, targetUID, result.InfoHash); err != nil {
			s.logger.Warn("UpdateTransfer failed", zap.Uint("id", task.ID), zap.Error(err))
		}
		task.TransferHash = result.InfoHash
	}

	if err := sourceClient.DeleteTorrent(ctx, task.InfoHash, false); err != nil {
		s.logger.Warn("transfer: delete from source failed (partial)",
			zap.Uint("id", task.ID), zap.Error(err))
		if uerr := s.repo.UpdateTransfer(ctx, task.ID, model.TransferStatusPartial, targetUID, task.TransferHash); uerr != nil {
			s.logger.Warn("UpdateTransfer failed", zap.Uint("id", task.ID), zap.Error(uerr))
		}
		return
	}

	if err := s.repo.UpdateTransfer(ctx, task.ID, model.TransferStatusTransferred, targetUID, task.TransferHash); err != nil {
		s.logger.Warn("UpdateTransfer failed", zap.Uint("id", task.ID), zap.Error(err))
	}
	if err := s.repo.UpdateClientAndHash(ctx, task.ID, targetUID, task.TransferHash); err != nil {
		s.logger.Warn("UpdateClientAndHash failed", zap.Uint("id", task.ID), zap.Error(err))
	}

	s.logger.Info("transfer: completed",
		zap.Uint("id", task.ID),
		zap.Uint("source_uid", task.ClientUID),
		zap.Uint("target", targetUID))
}

// evaluateDueTasks §59.655 刀2：下载域任务化评估入口。
//
// 到期判定 per-任务（taskScheds 水位·任务自带 eval_cron）+同轮聚合
// （一次拉种/一次 siteName+PublishedTime enrich/一次 managed 集合——
// 25k 种背景防 N 倍拉种）+各任务独立过滤链与规则匹配（跨任务后达
// 终态=0b 继承·组内首中即停保留）。任务删除后的孤儿水位键顺清。
func (s *Syncer) evaluateDueTasks(ctx context.Context, c model.DownloaderClient, now time.Time) {
	var tasks []model.RuleTask
	if err := s.db.WithContext(ctx).
		Where("client_uid = ? AND role = ?", c.GetID(), model.RuleTaskRoleDownload).
		Find(&tasks).Error; err != nil {
		// §59.655 刀2 回归补丁：评估静默停不合规（附录A 副作用错误
		// 不静默）——Warn 显性化
		s.logger.Warn("rule_tasks: query failed, skip this round",
			zap.Uint("client_uid", c.GetID()), zap.Error(err))
		return
	}

	var due []*model.RuleTask
	live := make(map[uint]bool, len(tasks))
	for i := range tasks {
		t := &tasks[i]
		live[t.ID] = true
		if !t.Enabled {
			continue
		}
		interval := cronToInterval(t.EvalCron)
		if interval <= 0 {
			interval = 30 * time.Second
		}
		mark, ok := s.taskScheds[t.ID]
		// 首次无水位=立即首评语义（任务新建即首评·不等 cron）
		if !ok || mark.lastEval.IsZero() || now.Sub(mark.lastEval) >= interval {
			s.taskScheds[t.ID] = taskEvalMark{clientUID: c.GetID(), lastEval: now}
			due = append(due, t)
		}
	}
	// 孤儿水位键顺清（任务已删——AUTOINCREMENT 不复用·防 map 无界
	// 增长）——【只清本 client 的键】（刀2 回归缺陷修复：无归属判定
	// 时多 client 互清）
	for id, mark := range s.taskScheds {
		if mark.clientUID == c.GetID() && !live[id] {
			delete(s.taskScheds, id)
		}
	}
	if len(due) == 0 {
		return
	}

	// 聚合层：一次拉种（N 任务共享——25k 种背景防 N 倍拉种）
	torrents, err := c.GetAllTorrents(ctx)
	if err != nil {
		return
	}

	// 聚合层：siteName enrich + PublishedTime enrich + Context 全量构造
	// （§59.631 刀4 缺口②③——一轮一次·各任务共享）
	// §59.799: unregistered 信号单源 enrich（patrol 信号源——record 停写，
	// 下载域 Context 同源取值）
	patrolSvc := patrol.NewService(s.db, s.logger)
	marks, merr := patrolSvc.LoadAllByClient(ctx, c.GetID())
	if merr != nil {
		marks = map[string]model.UnregisteredMark{}
	}
	trackerMatcher := site.NewTrackerMatcher(s.db)
	pubTime := s.loadEarliestPublishTime(ctx, torrents)
	contexts := make([]*rule.Context, 0, len(torrents))
	for _, ti := range torrents {
		rc := rule.ContextFromTorrentInfo(ti, "", 0, now)
		if m, ok := marks[strings.ToLower(ti.Hash)]; ok {
			rc.Unregistered = true
			rc.UnregisteredMsg = m.Msg
		}
		if rc.SiteName == "" && ti.TrackerURL != "" && trackerMatcher != nil {
			if name := trackerMatcher.Match(ti.TrackerURL); name != "" {
				rc.SiteName = name
			}
		}
		rc.PublishedTime = pubTime[ti.Hash]
		contexts = append(contexts, rc)
	}

	// 聚合层：managed 集合一次（scope=managed 的任务共享——
	// §59.814 刀2：「PT-Forward 推送」四表并集判据）
	managedHashes := s.loadManagedHashes(ctx, c.GetID())

	// 聚合清除（刀2 回归 a7 修复）：per-rule 匹配并集一轮一次
	// ClearUnmatched——原 per-task 调用时任务 A 的 Clear(R, A集) 会误清
	// 任务 B 匹配的 R 计时（跨任务互踩·fitTimer 键=rule×hash 共享）
	ruleActiveUnion := make(map[uint]map[string]bool)
	// §59.670 刀2：release 侧并集（同构聚合——releaseFitTimer 独立实例同款防跨任务互踩）
	releaseActiveUnion := make(map[uint]map[string]bool)
	for i := range due {
		outcome := s.evaluateTaskRules(ctx, c, due[i], torrents, contexts, managedHashes, now)
		if outcome == nil {
			continue
		}
		for ruleID, hashes := range outcome.ruleActive {
			if ruleActiveUnion[ruleID] == nil {
				ruleActiveUnion[ruleID] = make(map[string]bool, len(hashes))
			}
			for h := range hashes {
				ruleActiveUnion[ruleID][h] = true
			}
		}
		for ruleID, hashes := range outcome.ruleReleaseActive {
			if releaseActiveUnion[ruleID] == nil {
				releaseActiveUnion[ruleID] = make(map[string]bool, len(hashes))
			}
			for h := range hashes {
				releaseActiveUnion[ruleID][h] = true
			}
		}
	}
	for ruleID, union := range ruleActiveUnion {
		s.fitTimer.ClearUnmatched(ruleID, union)
	}
	// §59.670 刀2：release 侧聚合清理（解除条件停命中即清计时——entry 留存
	// 语义见 evaluateTaskReleases 注释）
	for ruleID, union := range releaseActiveUnion {
		s.releaseFitTimer.ClearUnmatched(ruleID, union)
	}
}

// taskEvalOutcome §59.655 刀2 回归补丁：单任务评估产出（per-rule 匹配
// 集——聚合层合并后统一 ClearUnmatched·防跨任务互踩）。
type taskEvalOutcome struct {
	ruleActive map[uint]map[string]bool // ruleID → 本任务本轮匹配 hash 集（FitTime 前）
	// ruleReleaseActive §59.670 刀2：ruleID → 本任务本轮解除条件命中 hash 集
	// （releaseFitTimer 的 ClearUnmatched 判据——对齐 ruleActive 聚合模式）。
	ruleReleaseActive map[uint]map[string]bool
}

// evaluateTaskRules 单任务评估：过滤链（便宜在前：save_path 内存等值
// →managed 共享集合）→规则匹配（首中即停·priority DESC）→FitTime →
// 分派执行（ActionInput 带 TaskID/TaskName——rule_executions 任务维度）。
func (s *Syncer) evaluateTaskRules(ctx context.Context, c model.DownloaderClient, task *model.RuleTask,
	torrents []*model.TorrentInfo, contexts []*rule.Context, managedHashes map[string]bool, now time.Time) *taskEvalOutcome {
	name := c.GetName()

	ruleIDs := parseJSONRuleIDs(task.RuleIDs)
	if len(ruleIDs) == 0 {
		if task.RuleIDs != "" {
			// §59.655 刀2 回归补丁：脏 rule_ids 静默跳过不合规——Warn
			s.logger.Warn("rule_tasks: rule_ids parse failed, task skipped",
				zap.Uint("task", task.ID), zap.String("rule_ids", task.RuleIDs))
		}
		return nil
	}

	rules, err := s.ruleModule.ListRulesByIDs(ctx, ruleIDs)
	if err != nil || len(rules) == 0 {
		return nil
	}

	var rulePtrs []*model.DeleteRule
	for i := range rules {
		rulePtrs = append(rulePtrs, &rules[i])
	}

	// 过滤链①：save_path（可选·空=全下载器——精确等值+尾斜杠归一：
	// AutoPublishTask save_path 同款语义）
	scopedCtx := contexts
	if task.SavePath != "" {
		scopedCtx = filterContextsByPath(scopedCtx, task.SavePath)
	}
	// 过滤链②：scope=managed（共享集合）
	if task.Scope == "managed" {
		scopedCtx = filterContextsBySet(scopedCtx, managedHashes)
		s.logger.Debug("scope=managed filtered",
			zap.Uint("task", task.ID), zap.Int("total", len(contexts)), zap.Int("managed", len(scopedCtx)))
	}

	activeHashes := make(map[string]bool)
	matchedSet := make(map[string]*model.DeleteRule)
	matchedCtx := make(map[string]*rule.Context)
	for _, rc := range scopedCtx {
		for _, r := range rulePtrs {
			if rule.MatchRule(rc, r) {
				activeHashes[rc.InfoHash] = true
				matchedSet[rc.InfoHash] = r
				matchedCtx[rc.InfoHash] = rc
				break
			}
		}
	}
	// outcome：per-rule 匹配集（聚合层合并用）
	outcome := &taskEvalOutcome{ruleActive: make(map[uint]map[string]bool, len(rulePtrs))}
	for _, r := range rulePtrs {
		outcome.ruleActive[r.ID] = make(map[string]bool)
	}
	for hash, r := range matchedSet {
		outcome.ruleActive[r.ID][hash] = true
	}

	// ClearUnmatched 已上提聚合层（a7：per-rule 并集一轮一次——防跨
	// 任务互踩）·本函数只产出 outcome
	torrentMap := make(map[string]*model.TorrentInfo, len(torrents))
	for _, ti := range torrents {
		torrentMap[ti.Hash] = ti
	}

	// §59.670 刀2：release 方向评估（trigger 未中的种子 × 限速类规则 ×
	// 解除条件——镜像主循环·独立 releaseFitTimer·实态门在 ExecuteRelease 内）。
	outcome.ruleReleaseActive = s.evaluateTaskReleases(ctx, c, task, rulePtrs, scopedCtx, matchedSet, torrentMap, torrents, now)

	for hash, r := range matchedSet {
		ti := torrentMap[hash]
		if ti == nil {
			continue
		}

		if r.FitTime > 0 {
			if !s.fitTimer.IsFit(r.ID, hash, r.FitTime, now) {
				s.fitTimer.MarkMatched(r.ID, hash, now)
				nowCopy := now
				s.db.WithContext(ctx).Model(&model.DownloadTask{}).
					Where("client_uid = ? AND info_hash = ?", c.GetID(), hash).
					Update("first_matched_at", &nowCopy)
				continue
			}
		}

		s.logger.Info("rule matched, executing",
			zap.String("client", name),
			zap.String("hash", hash),
			zap.String("rule", r.Alias),
			zap.Uint("rule_id", r.ID),
			zap.String("action", r.Action))

		// §59.631 刀2：统一动作分派引擎（种子级指令族——delete/pause/
		// limit_speed/七新动作。下载域缺口①修复：pause/limit_speed 规则
		// 在下载域生效〔原仅 delete 一条路——静默失效存量修复〕）。
		if s.actionExecutor == nil {
			s.actionExecutor = rule.NewActionExecutor(s.db, s.logger)
		}
		res, reason := s.actionExecutor.ExecuteAction(ctx, rule.ActionInput{
			Client:      c,
			ClientUID:   c.GetID(),
			InfoHash:    hash,
			Name:        ti.Name,
			SavePath:    ti.SavePath,
			Rule:        r,
			AllTorrents: torrents,
			// §59.803: 删前复核用评估时上下文（信号消失清 mark 后同步清零）
			Context: matchedCtx[hash],
			// §59.655 刀2：任务维度（rule_executions 可观测「哪个任务执行的」）
			TaskID:   task.ID,
			TaskName: task.Name,
		})
		if res == rule.ActionResultFail {
			s.logger.Warn("rule action failed",
				zap.String("hash", hash),
				zap.String("action", r.Action),
				zap.String("reason", reason))
			continue
		}
		if res == rule.ActionResultSkip {
			s.logger.Info("rule action skipped by pre-delete recheck",
				zap.String("hash", hash),
				zap.String("action", r.Action),
				zap.String("rule", r.Alias),
				zap.String("reason", reason))
			continue
		}

		// 域内状态机副作用（保留——引擎只做指令+记录·域状态在域侧）
		if r.Action == "delete" {
			action := model.DeleteActionWithCompanions
			if !r.DeleteCompanions {
				action = model.DeleteActionSiteOnly
			}
			s.db.WithContext(ctx).Model(&model.DownloadTask{}).
				Where("client_uid = ? AND info_hash = ?", c.GetID(), hash).
				Updates(map[string]interface{}{
					"status":           model.DownloadStatusDeleted,
					"deleted_at":       &now,
					"delete_action":    action,
					"first_matched_at": nil,
				})
			s.fitTimer.Remove(hash)
			// §59.670 刀2：种子消失·release 计时同步清（对齐 fitTimer 生命周期）
			s.releaseFitTimer.Remove(hash)
		}
	}

	// §59.631 历史死代码段已删（刀4 清场——activeHashes 与 matchedSet
	// 同轮同写恒等·差集恒空·永不触发：刀2 回归发现·刀4 处理）
	return outcome
}

// evaluateTaskReleases §59.670 刀2：解除方向评估（镜像 matchedSet 主循环）。
//
// per 规则（限速类+解除条件已配+限速值>0）× per 种子（trigger 未中——
// matchedSet 无该 hash：首中即停下触发规则管辖的种子不评估解除·天然减少
// 振荡面〔发现 E〕）：
//
//	MatchReleaseRule 命中 → releaseFitTimer（独立实例防两方向计时互踩——
//	MarkMatched 首记/IsFit 保持门槛）→ ExecuteRelease（实态门在执行器内部：
//	无判据放行/未限 skip 无事发生/被限即清——终态哲学只看现状）。
//
// 返回 per-rule 解除条件命中集（聚合层 releaseFitTimer.ClearUnmatched 用——
// 条件停命中即清计时·对齐 ruleActive 模式）。执行后不 RemoveRule：条件持续
// 命中期间 entry 留存（IsFit 恒真→ExecuteRelease 由实态门去重·无冗余 RPC），
// 语义=「解除条件持续命中 FitTime 后·种子被限即解」。
func (s *Syncer) evaluateTaskReleases(ctx context.Context, c model.DownloaderClient, task *model.RuleTask,
	rulePtrs []*model.DeleteRule, scopedCtx []*rule.Context, matchedSet map[string]*model.DeleteRule,
	torrentMap map[string]*model.TorrentInfo, torrents []*model.TorrentInfo, now time.Time) map[uint]map[string]bool {

	releases := make(map[uint]map[string]bool)
	for _, r := range rulePtrs {
		// 分派边界（Q3 定案）：限速/解限速对等只配对出现——非限速动作或
		// 无限速值/未配解除条件的规则零参与（照配不误·只是不执行）。
		if !rule.IsLimitAction(r.Action) || r.ReleaseConditions == "" {
			continue
		}
		if rule.ResolveRuleLimitBytes(r) <= 0 {
			continue
		}
		if s.actionExecutor == nil {
			s.actionExecutor = rule.NewActionExecutor(s.db, s.logger)
		}
		active := make(map[string]bool)
		for _, rc := range scopedCtx {
			if matchedSet[rc.InfoHash] != nil {
				continue
			}
			if !rule.MatchReleaseRule(rc, r) {
				continue
			}
			active[rc.InfoHash] = true
			if r.FitTime > 0 {
				if !s.releaseFitTimer.IsFit(r.ID, rc.InfoHash, r.FitTime, now) {
					s.releaseFitTimer.MarkMatched(r.ID, rc.InfoHash, now)
					continue
				}
			}
			ti := torrentMap[rc.InfoHash]
			var name, savePath string
			if ti != nil {
				name = ti.Name
				savePath = ti.SavePath
			}
			ok, reason := s.actionExecutor.ExecuteRelease(ctx, rule.ActionInput{
				Client:      c,
				ClientUID:   c.GetID(),
				InfoHash:    rc.InfoHash,
				Name:        name,
				SavePath:    savePath,
				Rule:        r,
				AllTorrents: torrents,
				TaskID:      task.ID,
				TaskName:    task.Name,
			})
			if !ok {
				s.logger.Warn("rule release failed",
					zap.String("hash", rc.InfoHash),
					zap.Uint("rule_id", r.ID),
					zap.String("reason", reason))
			}
		}
		if len(active) > 0 {
			releases[r.ID] = active
		}
	}
	return releases
}

func splitCSV(s string) []string {
	var result []string
	current := ""
	for _, c := range s {
		if c == ',' {
			if current != "" {
				result = append(result, current)
				current = ""
			}
		} else {
			current += string(c)
		}
	}
	if current != "" {
		result = append(result, current)
	}
	return result
}

// parseUint §59.552: 内部委托 util.ParseUint（手写版溢出静默回绕已修正）；
// 哨兵 errInvalidNumber 保留（包内历史错误域·零 errors.Is 外部依赖）。
func parseUint(s string) (uint, error) {
	v, err := util.ParseUint(s)
	if err != nil {
		return 0, errInvalidNumber
	}
	return v, nil
}

var errInvalidNumber = fmt.Errorf("invalid number")

// firstTrackerHost §59.296: tracker URL → 下载来源站首域 host。
// 主 tracker 优先（qb 仅主域；TR 全量取首），均无返回空。
func firstTrackerHost(main string, all []string) string {
	for _, u := range append([]string{main}, all...) {
		if u == "" {
			continue
		}
		if host := trackerHostOf(u); host != "" {
			return host
		}
	}
	return ""
}

func trackerHostOf(u string) string {
	u = strings.TrimSpace(u)
	if u == "" {
		return ""
	}
	if !strings.Contains(u, "://") {
		u = "http://" + u
	}
	if p, err := url.Parse(u); err == nil && p.Hostname() != "" {
		return strings.ToLower(p.Hostname())
	}
	return ""
}

// filterManagedTorrents §59.631 刀4（缺口③）：scope=managed 的在管种子过滤
// （DownloadTask 存在性判据——「仅 PT-Forward 推送」语义：订阅链+转移+发布
// 加种的 hash 并集。DownloadTask 现覆盖 RSS 订阅链——多源 hash 并集实施
// 时对齐〔㉗ 标注〕）。
// loadManagedHashes §59.814 刀2: scope=managed 判据——「PT-Forward 推送」四表并集
// （§59.655 刀2 ㉗标注补齐）。原 DownloadTask 单表存在性语义反了：外部种子被
// importTask 建档成了 managed，RSS 推的被 §55.14 排除反而不在 managed。
// 表 ① source 白名单是关键防线——syncUnmanagedTorrents 导入的外部种子
// source=imported 不在白名单（否则 fnOS 3,937 颗全部污染 managed）。
// 签名按 clientUID 查询（原 IN 子句 29k 种子撑变量上限风险；不在下载器的
// 多余 hash 不匹配 context 无副作用）。
func (s *Syncer) loadManagedHashes(ctx context.Context, clientUID uint) map[string]bool {
	if s.db == nil || clientUID == 0 {
		return map[string]bool{}
	}
	managed := make(map[string]bool)

	// ① seeding_torrent_records：RSS 订阅 / free_wait / flush 推送
	//    （排除 imported=syncUnmanaged 导入的外部种子、deleted/archived=已放弃）
	var seedingHashes []string
	s.db.WithContext(ctx).Model(&model.SeedingTorrentRecord{}).
		Where("client_uid = ? AND status NOT IN ? AND source IN ?",
			clientUID,
			[]string{string(model.SeedingStatusDeleted), string(model.SeedingStatusArchived)},
			[]string{"rss", "free_wait"}).
		Pluck("info_hash", &seedingHashes)

	// ② publish_result_records：发布三页面推种（§59.814 刀1 加列）
	var publishHashes []string
	s.db.WithContext(ctx).Model(&model.PublishResultRecord{}).
		Where("downloader_id = ? AND seeded = ? AND pushed_info_hash != ''",
			clientUID, true).
		Pluck("pushed_info_hash", &publishHashes)

	// ③ reseed_matches：辅种注入
	var reseedHashes []string
	s.db.WithContext(ctx).Model(&model.ReseedMatch{}).
		Where("client_uid = ? AND status = ? AND target_info_hash != ''",
			clientUID, "injected").
		Pluck("target_info_hash", &reseedHashes)

	// ④ DownloadTask：手动添加(manual) + 孤儿恢复(orphan) + 转移(transfer)
	//    （排除 import=importTask 导入的外部种子）
	var taskHashes []string
	s.db.WithContext(ctx).Model(&model.DownloadTask{}).
		Where("client_uid = ? AND source != ? AND status != ?",
			clientUID, model.DownloadSourceImport, model.DownloadStatusDeleted).
		Pluck("info_hash", &taskHashes)

	// 并集 + LOWER 归一（所有 hash 源均小写 hex，防御性归一）
	for _, h := range seedingHashes {
		if h != "" {
			managed[strings.ToLower(h)] = true
		}
	}
	for _, h := range publishHashes {
		if h != "" {
			managed[strings.ToLower(h)] = true
		}
	}
	for _, h := range reseedHashes {
		if h != "" {
			managed[strings.ToLower(h)] = true
		}
	}
	for _, h := range taskHashes {
		if h != "" {
			managed[strings.ToLower(h)] = true
		}
	}
	return managed
}

// parseJSONRuleIDs §59.655 刀2：rule_tasks.rule_ids JSON 数组解析
// （[3,7,13] → [3 7 13]·解析失败返回 nil 保守跳过）。
func parseJSONRuleIDs(raw string) []uint {
	if raw == "" {
		return nil
	}
	var ids []uint
	if err := json.Unmarshal([]byte(raw), &ids); err != nil {
		return nil
	}
	var out []uint
	for _, id := range ids {
		if id > 0 {
			out = append(out, id)
		}
	}
	return out
}

// filterContextsByPath 过滤链①：save_path 精确等值（尾斜杠归一——
// AutoPublishTask save_path 同款语义·防误配前缀）。
func filterContextsByPath(contexts []*rule.Context, savePath string) []*rule.Context {
	norm := strings.TrimRight(savePath, "/")
	if norm == "" {
		return contexts
	}
	out := make([]*rule.Context, 0, len(contexts))
	for _, rc := range contexts {
		if strings.TrimRight(rc.SavePath, "/") == norm {
			out = append(out, rc)
		}
	}
	return out
}

// filterContextsBySet 过滤链②：hash 集合过滤（managed 共享集合）。
func filterContextsBySet(contexts []*rule.Context, set map[string]bool) []*rule.Context {
	if set == nil {
		return nil
	}
	out := make([]*rule.Context, 0, len(contexts))
	for _, rc := range contexts {
		if set[rc.InfoHash] {
			out = append(out, rc)
		}
	}
	return out
}

// §59.814: filterManagedTorrents 已删除（§59.655 刀2 集合形态重构后死代码——
// 生产零调用方，仅 syncer_scope_test.go 引用）。

// loadEarliestPublishTime §59.631 刀4：PublishedTime enrich（批量查每 hash 的
// 最早成功发布时刻——join 形态对齐 covered 面3 先例。一轮一次）。
func (s *Syncer) loadEarliestPublishTime(ctx context.Context, torrents []*model.TorrentInfo) map[string]int64 {
	out := map[string]int64{}
	if s.db == nil || len(torrents) == 0 {
		return out
	}
	now := time.Now()
	hashes := make([]string, 0, len(torrents))
	for _, t := range torrents {
		if t != nil && t.Hash != "" {
			hashes = append(hashes, t.Hash)
		}
	}
	if len(hashes) == 0 {
		return out
	}
	// 注：MIN 聚合列的 *time.Time Scan 零值缺陷（string 实测有值·指针解析
	// 失败——GORM Scan 对聚合列指针 time 的缺陷）——两段式：string 接收再解析。
	var rows []struct {
		InfoHash string
		Earliest string
	}
	s.db.WithContext(ctx).Table("publish_result_records AS prr").
		Select("pc.info_hash AS info_hash, MIN(prr.created_at) AS earliest").
		Joins("JOIN publish_candidates AS pc ON prr.candidate_id = pc.id").
		Where("pc.info_hash IN ? AND prr.status IN ?", hashes, model.PublishSkipStatuses).
		Group("pc.info_hash").
		Scan(&rows)
	for _, r := range rows {
		if t, err := time.Parse("2006-01-02 15:04:05.999999999-07:00", r.Earliest); err == nil {
			out[r.InfoHash] = int64(now.Sub(t).Seconds())
		}
	}
	return out
}
