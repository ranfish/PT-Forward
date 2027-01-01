package api

// §59.630 刀2：AutoPublishWorker——全系统第一个自动发布执行器。
//
// 双节拍主循环（30s 主轮+5min 评估轮留位——§59.631 未实施先不上）：
//   30s 主轮 = A. waiting 复查段（⑱a：异步产物族/瞬态失败——复查=重新
//              classify·字段全→盖章发布）+ B. 新簇段（遍历 enabled 任务）
//   30s = 节流非硬节拍（一轮处理完全部才 sleep——背压天然·定案 9/18）
//
// 新簇段 B = 查询面三件套（定案 18）：
//   unfetched 簇聚合（幸存行 MAX(id) 口径·与列表页同源）× task.client ×
//   task.path（精确等值·定案 13）× 簇内存在快照 created_at > enabled_at
//   （水位线·定案 3）× progress>=1.0（§59.537 完成度边界）× 域内自愈前置
//   （§59.598：syncer 落新快照不做 classify·Status 留空——worker 是新簇
//   第一消费者·selfHeal 补算·闸门+上限双控对齐列表页）。
//
// 流程：登记→fetchSingleTorrent（全语义继承：五层选择/烙印/瞬态/双层超时）
//   → classify 分流（pending 主链盖章→预判五态→Execute；incomplete 细分
//   ⑱a：异步族→waiting_artifacts 复查/同步族→pending_human；瞬态失败→
//   waiting；forbidden/unsupported→skipped）→ 站级 ResultRecord（零簇级
//   成败汇总·站级分行定案）。
//
// ⑰ 进度分离：worker 触发获取标记 source="worker"——进度 API 只报 manual。
// 17 重启恢复：非终态行重入队列整簇重走（预判层幂等只补没做完的）。

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"go.uber.org/zap"
	"gorm.io/gorm"

	clientapi "github.com/ranfish/pt-forward/internal/client"
	dbpkg "github.com/ranfish/pt-forward/internal/db"
	"github.com/ranfish/pt-forward/internal/metadata"
	"github.com/ranfish/pt-forward/internal/model"
	"github.com/ranfish/pt-forward/internal/publish"
	rulepkg "github.com/ranfish/pt-forward/internal/rule"
	"github.com/ranfish/pt-forward/internal/site"
	"github.com/ranfish/pt-forward/internal/util"
)

const (
	// 主轮周期（节流非硬节拍——一轮处理完才 sleep）。
	autoPublishPollInterval = 30 * time.Second
	// §59.631 刀4：任务级规则评估轮周期（B 定案·默认 5min 可配——
	// 规则条件实时值变化慢·评估成本轻·与 30s 新簇节奏分离）。
	autoPublishEvalInterval = 5 * time.Minute
	// 单簇发布批次超时（§59.568 先例：手动批量 10min/批次）。
	autoPublishBatchTimeout = 10 * time.Minute
)

// AutoPublishWorker 自动发布工作器（住 api 包——同包复用 handler 全部能力
// 含私有方法·CompletionWatcher 持 pipeline 先例对齐）。
type AutoPublishWorker struct {
	h          *PublishTorrentsHandler
	db         *gorm.DB
	logger     *zap.Logger
	baseCtx    context.Context // §59.562 刀3：service ctx——停机总闸
	source     string          // batchFetch 进度来源标记（⑰：worker 触发的获取标 worker）
	stopOnce   sync.Once
	actionExec *rulepkg.ActionExecutor // §59.631 刀4：规则执行引擎（lazy）
}

// NewAutoPublishWorker 构造（main 装配：router.PublishTorrents() 传入）。
func NewAutoPublishWorker(h *PublishTorrentsHandler, logger *zap.Logger) *AutoPublishWorker {
	return &AutoPublishWorker{
		h:      h,
		db:     h.db,
		logger: logger,
		source: "worker",
	}
}

// SetBaseCtx 停机总闸注入（main 装配期——闭包桥先例同款）。
func (w *AutoPublishWorker) SetBaseCtx(ctx context.Context) { w.baseCtx = ctx }

// Start 启动（main：go w.Start(ctx)）。
func (w *AutoPublishWorker) Start(ctx context.Context) {
	if w.baseCtx == nil {
		w.baseCtx = ctx
	}
	// 17：重启恢复——非终态行重入处理（整簇重走·预判幂等只补没做完的）。
	w.recoverPending()
	w.logger.Info("auto-publish worker started")

	ticker := time.NewTicker(autoPublishPollInterval)
	defer ticker.Stop()
	evalTicker := time.NewTicker(autoPublishEvalInterval) // §59.631 刀4：规则评估轮
	defer evalTicker.Stop()
	for {
		select {
		case <-ctx.Done():
			w.logger.Info("auto-publish worker stopped")
			return
		case <-ticker.C:
			w.runOnce(ctx)
		case <-evalTicker.C:
			w.runRuleEvaluation(ctx) // §59.631：任务级规则评估（RuleIDs×登记 hash 集）
		}
	}
}

// runRuleEvaluation §59.631 刀4：任务级规则评估——遍历 enabled 任务×
// RuleIDs 绑定规则×任务域登记表 hash 集（圈定=任务发的种·不评估全下载器
// 种子）→ rule 匹配判定 → ActionExecutor 执行（种子级·与 631 引擎对接）。
func (w *AutoPublishWorker) runRuleEvaluation(ctx context.Context) {
	defer func() {
		if r := recover(); r != nil {
			w.logger.Error("auto-publish rule evaluation panic", zap.Any("panic", r))
		}
	}()
	if w.h == nil || w.h.db == nil {
		return
	}
	var tasks []model.AutoPublishTask
	w.db.WithContext(ctx).Where("enabled = ?", true).Find(&tasks)
	for i := range tasks {
		if ctx.Err() != nil {
			return
		}
		w.evalTaskRules(ctx, &tasks[i])
	}
}

// evalTaskRules 单任务的规则评估（任务域 hash 集合×绑定规则）。
func (w *AutoPublishWorker) evalTaskRules(ctx context.Context, task *model.AutoPublishTask) {
	var ruleIDs []uint
	_ = json.Unmarshal([]byte(task.RuleIDs), &ruleIDs)
	if len(ruleIDs) == 0 {
		return // 无规则绑定
	}
	// 任务域 hash 集（登记表全部态的行——done/skipped/failed 全算：规则对象=任务发的种
	// 不论发布成败——设计「哪颗种子达到条件就对哪颗执行」）。
	var recs []model.AutoPublishRecord
	w.db.WithContext(ctx).Where("task_id = ?", task.ID).Find(&recs)
	if len(recs) == 0 {
		return
	}
	// 规则加载（enabled 的）
	rules, err := rulepkg.NewModule(w.db).ListRulesByIDs(ctx, ruleIDs)
	if err != nil || len(rules) == 0 {
		return
	}
	// 下载器与种子实时数据
	// §59.784 刀4: Get 三分离语义——失联态 Info 级（暂停等待·可观测）；
	// 禁用/不存在 Debug 级（配置事实·跳过）。
	client, err := w.h.clientMgr.Get(task.ClientUID)
	if err != nil {
		var appErr *model.AppError
		if errors.As(err, &appErr) && appErr.Code == clientapi.ErrClientUnreachable {
			w.logger.Info("task deferred: downloader unreachable (will resume on recovery)",
				zap.Uint("client_uid", task.ClientUID), zap.Uint("task_id", task.ID))
		} else {
			w.logger.Debug("rule eval: client unavailable", zap.Uint("client_uid", task.ClientUID))
		}
		return
	}
	torrents, err := client.GetAllTorrents(ctx)
	if err != nil {
		return
	}
	torrentMap := map[string]*model.TorrentInfo{}
	for _, t := range torrents {
		if t != nil {
			torrentMap[t.Hash] = t
		}
	}
	// PublishedTime enrich（任务 hash 集批量）
	pubTime := w.loadTaskPublishTime(ctx, recs, torrents)

	// 构造 Context（种子级——下载域补齐同款：siteName tracker 归一+PublishedTime）
	tm := site.NewTrackerMatcher(w.db)
	contexts := make([]*rulepkg.Context, 0, len(recs))
	recByHash := map[string]*model.AutoPublishRecord{}
	for i := range recs {
		rec := &recs[i]
		ti := torrentMap[rec.InfoHash]
		if ti == nil {
			continue // 种子已不在下载器（删除终态——天然跳过）
		}
		rc := rulepkg.ContextFromTorrentInfo(ti, "", 0, time.Now())
		if rc.SiteName == "" && ti.TrackerURL != "" && tm != nil {
			if name := tm.Match(ti.TrackerURL); name != "" {
				rc.SiteName = name
			}
		}
		rc.PublishedTime = pubTime[rec.InfoHash]
		contexts = append(contexts, rc)
		recByHash[rec.InfoHash] = rec
	}
	// 匹配+执行（FitTime 门——hash 键·rule 公共 FitTimer 复用？worker 无
	// fitTimer——评估轮内简单判定〔持续匹配门属周期自愈语义·任务级初版
	// 免 FitTime·设计「实施时对齐」标注〕）
	for _, rc := range contexts {
		for j := range rules {
			if rulepkg.MatchRule(rc, &rules[j]) {
				w.executeTaskRule(ctx, task, client, recByHash[rc.InfoHash], &rules[j], torrents, rc)
				break // 首中即停（单绑定方内 Priority 序——0b）
			}
		}
	}
}

// executeTaskRule 执行（ActionExecutor 统一分派——与 631 引擎对接）。
func (w *AutoPublishWorker) executeTaskRule(ctx context.Context, task *model.AutoPublishTask, client model.DownloaderClient, rec *model.AutoPublishRecord, r *model.DeleteRule, torrents []*model.TorrentInfo, rc *rulepkg.Context) {
	if w.actionExec == nil {
		w.actionExec = rulepkg.NewActionExecutor(w.db, w.logger)
	}
	ti := &model.TorrentInfo{}
	for _, t := range torrents {
		if t != nil && t.Hash == rec.InfoHash {
			ti = t
			break
		}
	}
	res, reason := w.actionExec.ExecuteAction(ctx, rulepkg.ActionInput{
		Client:      client,
		ClientUID:   task.ClientUID,
		InfoHash:    rec.InfoHash,
		Name:        ti.Name,
		SavePath:    rec.SavePath,
		Rule:        r,
		AllTorrents: torrents,
		Context:     rc,
	})
	if res == rulepkg.ActionResultFail {
		w.logger.Warn("task rule action failed",
			zap.String("hash", rec.InfoHash[:min(10, len(rec.InfoHash))]),
			zap.String("action", r.Action),
			zap.String("reason", reason))
	} else if res == rulepkg.ActionResultSkip {
		w.logger.Info("task rule action skipped by pre-delete recheck",
			zap.String("hash", rec.InfoHash[:min(10, len(rec.InfoHash))]),
			zap.String("action", r.Action),
			zap.String("reason", reason))
	}
}

// loadTaskPublishTime 任务 hash 集的发布锚 enrich（对齐 syncer 同款——单任务批量）。
func (w *AutoPublishWorker) loadTaskPublishTime(ctx context.Context, recs []model.AutoPublishRecord, torrents []*model.TorrentInfo) map[string]int64 {
	out := map[string]int64{}
	if w.db == nil {
		return out
	}
	hashes := make([]string, 0, len(recs))
	for i := range recs {
		if recs[i].InfoHash != "" {
			hashes = append(hashes, recs[i].InfoHash)
		}
	}
	if len(hashes) == 0 {
		return out
	}
	now := time.Now()
	// 两段式（同 syncer 注：MIN 聚合指针 time Scan 零值缺陷——string 接收再解析）
	var rows []struct {
		InfoHash string
		Earliest string
	}
	w.db.WithContext(ctx).Table("publish_result_records AS prr").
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

// runOnce 单轮主循环：A. waiting 复查段 + B. 新簇段。
func (w *AutoPublishWorker) runOnce(ctx context.Context) {
	defer func() {
		if r := recover(); r != nil {
			w.logger.Error("auto-publish worker panic", zap.Any("panic", r))
		}
	}()

	// A. waiting 复查段（⑱a——复查成本轻·每轮顺带）。
	w.reviewWaiting(ctx)

	// B. 新簇段（遍历 enabled 任务消费查询面）。
	var tasks []model.AutoPublishTask
	w.db.WithContext(ctx).Where("enabled = ?", true).Find(&tasks)
	for i := range tasks {
		if ctx.Err() != nil {
			return // 停机信号：不再开始新任务（§59.495 graceful）
		}
		w.processTask(ctx, &tasks[i])
	}

	// R. §59.689 重试段（排轮尾——新簇〔B 段〕永远先处理·重试只吃轮的
	// 剩余时间）：回置式——筛选可重试 failed → 回置 waiting+计数+1
	//（熔断 ≤2/轮·下轮 A 段消费重走全链）。
	w.dispatchAutoRetries(ctx)
}

// recoverPending 17：重启恢复——非终态行（discovered/fetching/waiting/
// classified/publishing）重走链。终态（done/pending_human/skipped/failed/
// pending_human）不动。
func (w *AutoPublishWorker) recoverPending() {
	if w.db == nil {
		return
	}
	var recs []model.AutoPublishRecord
	w.db.Where("status IN ?", []string{
		"discovered", "fetching", "waiting_artifacts", "classified", "publishing",
	}).Find(&recs)
	if len(recs) == 0 {
		return
	}
	// 回置 waiting_artifacts：复查轮重新分流（获取幂等/盖章幂等/预判幂等——
	// 整簇重走链零副作用·recoverPendingWatches 先例形态）。
	for i := range recs {
		w.db.Model(&model.AutoPublishRecord{}).Where("id = ?", recs[i].ID).
			Update("status", "waiting_artifacts")
	}
	w.logger.Info("auto-publish worker: recovered pending records", zap.Int("count", len(recs)))
}

// reviewWaiting ⑱a 复查段：waiting_artifacts 行重走 fetchAndRoute。
// 三来源统一入口（获取幂等〔§59.61 簇内已有→跳过〕）：a.获取后异步族缺
// （获取跳过→route 重判 classify）；b.busy 未获取（重获）；c.瞬态失败
// （重获=周期自愈·⑱a 定案「复查轮重获」）。走 routeCluster 会致 b/c
// 无 meta 死循环 unfetched（回归审核缺陷②修正）。
func (w *AutoPublishWorker) reviewWaiting(ctx context.Context) {
	var recs []model.AutoPublishRecord
	w.db.WithContext(ctx).Where("status = ?", "waiting_artifacts").
		Limit(200).Find(&recs)
	for i := range recs {
		if ctx.Err() != nil {
			return
		}
		w.fetchAndRoute(ctx, &recs[i])
	}
}

// newClusterRow 查询面结果行（幸存行=簇代表）。
type newClusterRow struct {
	ID        uint
	ClientUID uint
	SavePath  string
	Name      string
	Hash      string
}

// processTask B 段：单任务的查询面三件套+逐簇处理（簇间串行·定案 15）。
func (w *AutoPublishWorker) processTask(ctx context.Context, task *model.AutoPublishTask) {
	if task == nil || task.EnabledAt == nil || task.EnabledAt.IsZero() {
		return // 未启用或无水位线（防御——Enabled 必有 enabled_at）
	}

	// ② 自愈前置（§59.598：worker 是新簇第一消费者·域内空值行补算）。
	w.h.selfHealPending(ctx, listSeedsQuery{clientUID: task.ClientUID, savePath: task.SavePath})

	// ①③ 查询面：幸存行簇集（MAX(id) 口径·progress 门内置）× status unfetched
	// × 簇内存在 created_at > 水位线（EXISTS 子查询——簇内任何新行算新簇信号·
	// 含非幸存新副本）。
	var rows []newClusterRow
	w.db.WithContext(ctx).
		Table("torrent_snapshots AS s").
		Select("s.id, s.client_uid, s.save_path, s.name, s.hash").
		Where("s.id IN (?)",
			w.db.Table("torrent_snapshots").
				Select("MAX(id) AS id").
				Where("is_hidden = ? AND progress >= ?", false, 1.0).
				Where("client_uid = ? AND save_path = ?", task.ClientUID, task.SavePath).
				Group("client_uid, save_path, name")).
		Where("s.status IN ?", []string{"unfetched", ""}).
		Where("EXISTS (SELECT 1 FROM torrent_snapshots n WHERE n.client_uid = s.client_uid AND n.save_path = s.save_path AND n.name = s.name AND n.created_at > ?)",
			task.EnabledAt).
		// §59.719 刀A: anti-join——已登记簇〔任意状态〕不再进新簇段。
		// 根因：「已登记≠已处理」——登记后链路中断〔重启/产物失败〕种子
		// status 留 unfetched→三条件恒真→每轮 Create 撞 UNIQUE→写事务风暴
		// 〔242 实证 1074 次/3h→SQLite 锁窒息全链〕。已登记非终态行归既有
		// 管道〔A 段 waiting 复查/R 段重试/recoverPending/人工〕。
		Where("NOT EXISTS (SELECT 1 FROM auto_publish_records r WHERE r.task_id = ? AND r.client_uid = s.client_uid AND r.save_path = s.save_path AND r.name = s.name)",
			task.ID).
		Scan(&rows)

	for _, row := range rows {
		if ctx.Err() != nil {
			return
		}
		w.processNewCluster(ctx, task, row)
	}
}

// processNewCluster 新簇处理：登记→获取→分流（waterline 首见处理）。
func (w *AutoPublishWorker) processNewCluster(ctx context.Context, task *model.AutoPublishTask, row newClusterRow) {
	// 登记表簇键去重（ UNIQUE 兜底——Create 失败=已处理·跳过）。
	rec := &model.AutoPublishRecord{
		TaskID:    task.ID,
		ClientUID: row.ClientUID,
		SavePath:  row.SavePath,
		Name:      row.Name,
		InfoHash:  row.Hash,
		Status:    "discovered",
	}
	if err := w.db.WithContext(ctx).Create(rec).Error; err != nil {
		return // 簇键 hit（已处理/在途）——唯一约束拒绝
	}

	// ⑫ 获取并发互斥：batchFetch.active 忙则回置 waiting（下轮复查重试——
	// 用户手动批量优先）。
	w.h.batchFetch.mu.Lock()
	busy := w.h.batchFetch.active
	w.h.batchFetch.mu.Unlock()
	if busy {
		// §59.671 审计73 V-03：reason code 前缀规范化（busy 专用 code——
		// 与产物缺失/瞬态失败同状态可区分·统计可 LIKE）。
		w.updateStatus(rec, "waiting_artifacts", "busy_deferred: batch-fetch busy·deferred to next cycle")
		return
	}

	w.fetchAndRoute(ctx, rec)
}

// fetchAndRoute 获取+分流（waiting 复查与首次处理共用——瞬态/异步复查同入口）。
// 颗内 Background（§59.562 刀3 惯例：service ctx 只做循环顶停机检查·正在执行
// 的颗完整跑完——对齐 runBatchFetch；停机在途簇不因 ctx cancel 误判结构性
// 失败而烙印〔"context canceled" 不在瞬态清单〕）。
func (w *AutoPublishWorker) fetchAndRoute(ctx context.Context, rec *model.AutoPublishRecord) {
	_ = ctx // 循环顶已检查——颗内 Background
	w.updateStatus(rec, "fetching", "")

	// 修①：size=幸存行 Size（搜索链〔音乐兜底/主搜索〕的 size 匹配判据——
	// 原传 0 断链）。幸存行快照查（复查场景行可能更新）。
	size := w.survivorSize(rec)
	if err := w.h.fetchSingleTorrent(context.Background(), rec.ClientUID, rec.InfoHash, rec.Name, size, rec.SavePath, w.isClientLocal(rec.ClientUID)); err != nil {
		if isTransientFetchErr(err) {
			// 瞬态→waiting（⑱a 统一：复查轮重获=周期自愈·对齐 deferred 语义·
			// 防登记表簇键 hit 拦死瞬态簇）。
			// §59.671 审计73 V-03：reason code 前缀规范化（busy_deferred/
			// transient_fetch/missing_async——统计可 LIKE·UI 可读·状态机零改动）。
			// §59.689：瞬态自愈计数（waiting_rounds 唯一计数点——堵现状
			// 无限自愈·20 次封顶；满后不再回 waiting 转 failed——R 段 3 次
			// 快速失败封顶·总尝试 ≤23 无死循环）。
			if rec.WaitingRounds >= maxWaitingRounds {
				w.updateStatus(rec, "failed", fmt.Sprintf(
					"瞬态自愈已 %d 次未成功: %s", maxWaitingRounds, err.Error()))
				return
			}
			rec.WaitingRounds++
			// 计数落库失败容忍（极端形态：计数丢失=多一轮自愈·无害方向）——
			// 不阻塞回 waiting（自愈优先于计数精确）。
			_ = w.db.Model(&model.AutoPublishRecord{}).Where("id = ?", rec.ID).
				Update("waiting_rounds", rec.WaitingRounds).Error
			w.updateStatus(rec, "waiting_artifacts", "transient_fetch: "+err.Error())
		} else {
			// 结构性失败：烙印已落（§59.578）→ classify 会给 unsupported → 走 route。
			w.routeCluster(ctx, rec)
		}
		return
	}
	w.routeCluster(ctx, rec)
}

// routeCluster classify 分流（复查与首次共用·颗内 Background）。
func (w *AutoPublishWorker) routeCluster(ctx context.Context, rec *model.AutoPublishRecord) {
	ctx = context.Background() // 颗内语义（fetchAndRoute 同款）——保留签名兼容

	// 重新拉簇幸存行（复查场景下行可能更新）。
	var survivorID uint
	w.db.WithContext(ctx).Table("torrent_snapshots").
		Select("MAX(id)").Where("client_uid = ? AND save_path = ? AND name = ? AND is_hidden = ?",
		rec.ClientUID, rec.SavePath, rec.Name, false).Scan(&survivorID)
	var snap model.TorrentSnapshot
	if survivorID == 0 || w.db.WithContext(ctx).First(&snap, survivorID).Error != nil {
		w.updateStatus(rec, "skipped", "snapshot gone")
		return
	}

	// 簇 metas→best（轻量口径：完整口径由 Execute 内 ResourceResolver 权威）。
	meta := w.resolveClusterMeta(ctx, snap.Hash)
	st := w.h.classifySeedStatusLite(ctx, snap.Name, meta, w.isMusicCluster(ctx, meta), snap.FetchFailedAt != nil)

	// §59.860 BI 守门（仅本地下载器）：原盘 BDInfo 扫描在途（队列簇键
	// pending/running ∧ 簇无 BI ∧ 无失败标记）→ 拦回 waiting（零计数·⑱a
	// 家族·30s 复查轮接手）——65 案根因（source_media_info 满足 mediainfo
	// 字段 → 2 秒后发布 → BI 12 分钟后落地）。判据=队列在途镜像（同轮
	// preFetch 先 Enqueue 后 classify——InFlight 即「扫描真的在做」·零盘
	// 探测重复/零毒簇死等）。reviewed（人抢审）与 pending（主链）两态都拦
	// （盖章保留·BI 落地后下轮 reviewed→正常发布——incomplete 分支经
	// biMissing 追加走 missing_async 统一语径）。
	biMissing := w.biScanInFlightMissing(ctx, rec, meta)
	if len(biMissing) > 0 && (st == "reviewed" || st == "pending") {
		w.updateStatus(rec, "waiting_artifacts", "missing_async: bdinfo（BDInfo 扫描在途·下轮再查）")
		return
	}

	switch st {
	case "reviewed":
		// 竞态兜底（人抢审）+复查场景已审：直接发布。
		w.publishCluster(ctx, rec, meta)
	case "pending":
		// 主链（定案 11）：盖章四件套（域内唯一入口）→发布。
		if err := w.h.stampReviewed(ctx, meta.InfoHash, w.logger); err != nil {
			w.updateStatus(rec, "failed", "stamp: "+err.Error())
			return
		}
		w.publishCluster(ctx, rec, meta)
	case "incomplete":
		// ⑱a 细分：异步产物族缺（screenshots/BDInfo→mediainfo）→waiting 复查；
		// 同步产物族缺（title/poster 等）→pending_human。
		missing := w.h.checkRequiredFields(meta, w.isMusicCluster(ctx, meta))
		missing = append(missing, biMissing...) // §59.860：BI 在途视同异步族缺
		if onlyAsyncMissing(missing) {
			// §59.671 审计73 V-03：reason code 前缀规范化（同上）。
			w.updateStatus(rec, "waiting_artifacts", "missing_async: "+strings.Join(missing, ","))
		} else {
			w.updateStatus(rec, "pending_human", "missing: "+strings.Join(missing, ","))
		}
	case "forbidden":
		w.updateStatus(rec, "skipped", "forbidden")
	case "unsupported":
		w.updateStatus(rec, "skipped", "unsupported（烙印）")
	case "group_banned":
		// §59.692 刀2 补：黑名单组终态分流〔回归审核发现——原落 default
		// waiting_artifacts 死循环复查·语义错位〕。与 forbidden 同款 skipped。
		// 双保险：stampReviewed 审核门同样拒〔default 分支 publishCluster
		// 不可达——本 case 先行短路〕。
		w.updateStatus(rec, "skipped", "group_banned（全局劣质黑名单）")
	default:
		// unfetched（复查场景获取又没成？/空 meta）→回 waiting 下轮再获。
		// §59.671 审计73 V-03：归 missing_async 族（复查轮统一 reason code 口径）。
		w.updateStatus(rec, "waiting_artifacts", "missing_async: still unfetched")
	}
}

// onlyAsyncMissing 异步产物族判定（⑱a）：missing ⊆ {screenshots, mediainfo, bdinfo}。
// （screenshots=mpv/源站策略异步·mediainfo=BDInfo 队列异步〔原盘〕或 MI 同步
// 预取失败可重试——两者复查轮可到·其余同步字段缺=人工域。bdinfo §59.860：
// BI 扫描在途——队列串行消费·复查轮可到〔BI 落地即清〕）。
func onlyAsyncMissing(missing []string) bool {
	if len(missing) == 0 {
		return false
	}
	for _, m := range missing {
		if m != "screenshots" && m != "mediainfo" && m != "bdinfo" {
			return false
		}
	}
	return true
}

// biScanInFlightMissing §59.860: BI 扫描在途判定——返回 ["bdinfo"] 表示
// 发布应等待；nil 表示无需等待（放行）。四条件全镜像 enqueue 语义：
// 本地下载器（remote 无本地链·维持现状）∧ 簇无 BI（BDInfo 空）∧ 无失败
// 标记（bd_scan_failed_at 非空=扫描失败终态→放行·desc 无 BI 段=现状语义）
// ∧ 队列簇键在途（pending/running）。队列未配/盘探测 miss（标题误标
// remux）→InFlight 恒 false→放行——零毒簇死等。
func (w *AutoPublishWorker) biScanInFlightMissing(ctx context.Context, rec *model.AutoPublishRecord, meta *model.TorrentMetadata) []string {
	if w.h == nil || w.h.bdinfoQueue == nil || rec == nil || meta == nil {
		return nil
	}
	if !w.isClientLocal(rec.ClientUID) {
		return nil
	}
	if meta.BDInfo != "" || meta.BDScanFailedAt != nil {
		return nil
	}
	if !w.h.bdinfoQueue.InFlight(rec.ClientUID, rec.SavePath, rec.Name) {
		return nil
	}
	return []string{"bdinfo"}
}

// publishCluster 预判五态+站级发布编排（簇内站并行·对齐手动批量形态）。
func (w *AutoPublishWorker) publishCluster(ctx context.Context, rec *model.AutoPublishRecord, meta *model.TorrentMetadata) {
	if meta == nil {
		w.updateStatus(rec, "failed", "meta nil at publish")
		return
	}
	if w.h == nil || w.h.executor == nil {
		w.updateStatus(rec, "failed", "executor 未注入")
		return
	}
	// §59.858 B: 发布守门（仅 local_upload——用户定案「配置本地截图→必须等本地
	// 截图到位」；其余策略链秒级或永不产本地图〔source_direct〕不空等）。三查
	// （registry 单锁原子 snapshot）：①在途→零计数回置 waiting_artifacts
	// （interval 顺延先例同型——不烧 waiting_rounds·30s 复查轮自动接手·在途不
	// 烧轮）；②尝试未耗尽且图非全可信域→回置等下轮自动重试（复查轮重 spawn）；
	// ③attempts≥cap（链死无本地图）→放行兜底（投列现状·刀二 B'' §59.859 收口
	// 投递面）。图全可信域→正常放行（落空到此不拦）。
	if w.h.screenshotStrategyFor(ctx) == "local_upload" {
		if inflight, attempts := w.h.shotFlight.snapshot(rec.InfoHash); inflight {
			w.updateStatus(rec, "waiting_artifacts", "local_shots_pending: 截图链在途·下轮再查（在途不烧轮）")
			return
		} else if attempts < screenshotMaxAttempts &&
			!publish.AllScreenshotsTrusted(model.ParseScreenshotColumn(meta.Screenshots)) {
			w.updateStatus(rec, "waiting_artifacts", fmt.Sprintf(
				"local_shots_pending: 截图未就绪（已失败 %d/%d 次·下轮自动重试）", attempts, screenshotMaxAttempts))
			return
		}
	}
	w.updateStatus(rec, "classified", "")

	var task model.AutoPublishTask
	if err := w.db.WithContext(ctx).First(&task, rec.TaskID).Error; err != nil {
		w.updateStatus(rec, "failed", "task gone")
		return
	}
	var targetSites []string
	_ = json.Unmarshal([]byte(task.TargetSites), &targetSites)
	if len(targetSites) == 0 {
		w.updateStatus(rec, "pending_human", "no target sites")
		return
	}

	w.updateStatus(rec, "publishing", "")

	// 预判层（四态置灰——①banned_group ②exclusion ③covered〔⑯a 单次三面
	// 统一置灰+来源面〕④其余执行〕。§59.693: 原⑤disabled 态改集合过滤
	// 〔配置态零记账——静默收缩在 disabledSites 判定后〕）。
	bannedGroup := util.ExtractGroupName(meta.Title)
	bannedSites := map[string]bool{}
	if bannedGroup != "" {
		for _, s := range targetSites {
			if site.GroupBannedOnSite(bannedGroup, s) {
				bannedSites[s] = true
			}
		}
	}
	// ⑯a：CoveredSitesOfCluster 单次三面（来源面记 detail reason）。
	covered := publish.CoveredSitesOfCluster(ctx, w.db, w.newTrackerMatcher(), rec.InfoHash)
	// disabled：站未启用发布配置。
	// §59.693（用户定案：关闭目标站=未配置=零动作零日志）：disabled 是
	// 配置态〔站级静态·与簇无关·每轮恒真〕——与其余四态运行时判据〔簇级
	// 动态·每次不同·记账=可解释性〕语义分野——静默收缩集合〔filterRetry
	// TargetSites 先例同构〕——不记 site_detail。弹窗已过滤该站〔handle
	// Targets〕——执行层同口径：未配置的站不进循环。
	disabledSites := w.disabledSites(ctx, targetSites)
	targetSites = filterDisabledSites(disabledSites, targetSites)
	if len(targetSites) == 0 {
		// §59.693: 全关/全不存在=任务当前无有效配置——簇 skipped 终态
		// 〔非 done：零成败是「发完了」语义——全关是「无配置」语义〕。
		// 非空转 waiting：用户模型下未配置=无动作〔waiting 会每轮重查
		// +盖章链空跑〕。
		w.updateStatus(rec, "skipped", "no enabled target sites（目标站全关/不存在）")
		return
	}

	// §59.689 站级过滤：重试轮（retry_count>0）目标站收缩——上次不可
	// 重试失败的站跳过（策略层——防 3 次打扰不可重试站）。covered 置灰
	// 由下方预判层（⑯a 客观判据）处理·本过滤只管策略层。
	targetSites = filterRetryTargetSites(rec, targetSites)

	var wg sync.WaitGroup
	// §59.689 siteOutcome 加 reason——簇终态分流（failed 聚合透传文案）
	// 的数据源（res.Message/panic 文案）。
	type siteOutcome struct {
		site   string
		status string
		reason string
	}
	outcomes := make([]siteOutcome, len(targetSites))
	intervalDeferred := false // §59.689 interval 顺延标记（空目标分流）
	batchCtx, cancel := context.WithTimeout(context.Background(), autoPublishBatchTimeout)
	defer cancel()

	for i, site := range targetSites {
		// 预判置灰（不执行）。
		switch {
		case bannedSites[site]:
			recordSiteDetail(w.db, rec, autoPublishSiteDetail{Site: site, Status: "skipped_banned_group",
				Reason: fmt.Sprintf("小组 %s 黑名单", bannedGroup)}, w.logger)
			outcomes[i] = siteOutcome{site, "skipped_banned_group", ""}
			continue
		case w.exclusionBlocked(batchCtx, meta, site):
			recordSiteDetail(w.db, rec, autoPublishSiteDetail{Site: site, Status: "skipped_exclusion"}, w.logger)
			outcomes[i] = siteOutcome{site, "skipped_exclusion", ""}
			continue
		case covered[site]:
			recordSiteDetail(w.db, rec, autoPublishSiteDetail{Site: site, Status: "skipped_covered",
				Reason: "已有（三面：做种/缓存/发布史）"}, w.logger)
			outcomes[i] = siteOutcome{site, "skipped_covered", ""}
			continue
		}
		// §59.689 interval 门：站点配置间隔（手动/自动链直接使用·唯一源）
		// +该站最近任何状态发布记录距今 <间隔 → 本轮跳过（跳过式·
		// 顺延回 waiting 零计数——间隔等待≠失败尝试）。与重试洪流天然
		// 削峰互动（站 X 的 N 失败簇重试=串行消化 interval×N）。
		if w.siteIntervalBlocked(batchCtx, site) {
			recordSiteDetail(w.db, rec, autoPublishSiteDetail{Site: site, Status: "deferred_interval",
				Reason: "发布间隔未到（站点配置·下轮再查）"}, w.logger)
			outcomes[i] = siteOutcome{site, "deferred_interval", ""}
			intervalDeferred = true
			continue
		}

		// 执行（站级并行·BatchGroupID 分组——手动批量同款）。
		wg.Add(1)
		go func(idx int, siteName string) {
			defer wg.Done()
			defer func() {
				if r := recover(); r != nil {
					outcomes[idx] = siteOutcome{siteName, "failed", fmt.Sprintf("panic: %v", r)}
					recordSiteDetail(w.db, rec, autoPublishSiteDetail{Site: siteName, Status: "failed",
						Reason: fmt.Sprintf("panic: %v", r)}, w.logger)
				}
			}()
			// 站点前置检查（§59.176：不可发布仅跳过该站·隔离语义）。
			if pf := w.h.preflightSite(batchCtx, siteName); pf != nil && !pf.Allowed {
				recordSiteDetail(w.db, rec, autoPublishSiteDetail{Site: siteName, Status: "preflight_blocked",
					Reason: pf.Reason}, w.logger)
				outcomes[idx] = siteOutcome{siteName, "preflight_blocked", ""}
				return
			}
			res := w.h.executor.Execute(batchCtx, publish.ExecuteInput{
				InfoHash:     rec.InfoHash,
				TargetSite:   siteName,
				BatchGroupID: fmt.Sprintf("auto-%d", rec.ID),
				// §59.728: 任务级推种分类/标签（该任务全簇生效）
				PushCategory: task.PushCategory,
				PushTags:     parseRecordPushTags(task.PushTags),
				// §59.747: 自动链触发来源（原 executor 写死 manual 全误标）
				Trigger: "auto",
			})
			recordSiteDetail(w.db, rec, autoPublishSiteDetail{Site: siteName, Status: res.Status,
				Reason: res.Message}, w.logger)
			outcomes[idx] = siteOutcome{siteName, res.Status, res.Message}
		}(i, site)
	}
	wg.Wait()

	// §59.689 簇终态分流（原恒 done——发布失败簇不进 failed 池的查证
	// 发现改造）：任一站 failed → 簇 failed+聚合透传文案（分类器输入·
	// updateStatus 前置判定 retryable）；否则 done（全成功/全跳过/混合
	// 无失败）。聚合文案=「站 X: 失败原文；…」（Contains 任一命中=簇
	// 可重试）。
	failureParts := []string{}
	hasFailed := false
	for _, o := range outcomes {
		if o.status == "failed" {
			hasFailed = true
			failureParts = append(failureParts, o.site+": "+o.reason)
		}
	}
	if hasFailed {
		w.updateStatus(rec, "failed", strings.Join(failureParts, "；"))
		return
	}
	// §59.695（千王案·方案 A）：全站禁转族拦截——outcomes 全 skipped_
	// exclusion〔互斥〔站对〕/定向〔名单〕数学上不可能全拦——全拦=种子级
	// 禁转残留的充分判据〕→簇记 skipped(forbidden) 而非 done：「全被禁转
	// 拦」≠「处理完毕」。禁转解除传导时 §59.633 reactivate 命中此形态二次
	// 复活——竞态单调收敛〔解除单向传导+每站 cleared 触发复活+复查轮 30s
	// 扫描重获干净数据→发布〕。detail 簇级行直写〔与 routeCluster 分流同
	// 形态——reactivate 的 reason=="forbidden" 判定零改动命中〕——不走
	// updateStatus note 机制〔detail 已有站级行时 note 不 append 的限制〕。
	allExcluded := len(outcomes) > 0
	for _, o := range outcomes {
		if o.status != "skipped_exclusion" {
			allExcluded = false
			break
		}
	}
	if allExcluded {
		w.updateStatus(rec, "skipped", "")
		recordSiteDetail(w.db, rec, autoPublishSiteDetail{Site: "", Status: "skipped",
			Reason: "forbidden"}, w.logger)
		return
	}
	// §59.689 空目标集形态：站级过滤后无站可发（全 covered/全间隔顺延/
	// 全过滤）——interval 顺延回 waiting 零计数（下轮重查门）；纯过滤
	// 形态转 done（站级失败留档——「能发的都发完了」终态）。
	if intervalDeferred {
		w.updateStatus(rec, "waiting_artifacts", "deferred_interval: 全站间隔未到·下轮再查")
		return
	}
	// 簇行 done（零成败汇总——站级事实在 ResultRecord+detail）。
	w.updateStatus(rec, "done", "")
}

// ---- 辅助（handler 能力的 worker 侧包装）----

func (w *AutoPublishWorker) updateStatus(rec *model.AutoPublishRecord, status, note string) {
	if rec == nil {
		return
	}
	rec.Status = status
	updates := map[string]interface{}{"status": status, "updated_at": time.Now()}
	// §59.689：failed 落库前置判定 retryable（白名单分类器·簇级=聚合
	// 文案任一站可重试）——R 段 SQL 直筛的数据根基。非 failed 状态不动。
	if status == "failed" {
		r := 0
		if isRetryablePublishFailure(note) {
			r = 1
		}
		updates["retryable"] = r
		rec.Retryable = r
	}
	if note != "" && status != "done" && status != "publishing" {
		// 备注性 note 落 detail 简单形态（waiting/failed 原因可溯）。
		details := []autoPublishSiteDetail{}
		if rec.Detail != "" {
			_ = json.Unmarshal([]byte(rec.Detail), &details)
		}
		if len(details) == 0 {
			details = append(details, autoPublishSiteDetail{Site: "", Status: status, Reason: note})
			if b, err := json.Marshal(details); err == nil {
				updates["detail"] = string(b)
			}
		}
	}
	// §59.671 审计73 V-04：状态写入错误闭环（原 Updates 错误静默——记录
	// 状态与真实执行结果漂移时不可发现。Warn 显性化·不改变流程语义）。
	// §59.691（242 实证锁面五处之一）→§59.832 刀B：dbpkg.RetryOnce 收敛
	// （§59.653 fetch 链同款 200ms 退避——14:07 三连实证 updateStatus
	// 5015ms 超时丢状态更新）。重试成功=状态收敛；仍败保 Warn（rec 内存
	// 态与 DB 暂漂移——下一轮 worker Find 重读自愈+§59.689 失败行落库
	// 丢失场景由 recoverPending 重启兜底——重试把丢失窗从「常态」压到
	// 「重试也锁的极端窗」）。
	if rerr := dbpkg.RetryOnce(func() error {
		return w.db.Model(&model.AutoPublishRecord{}).Where("id = ?", rec.ID).Updates(updates).Error
	}); rerr != nil {
		if w.logger != nil {
			w.logger.Warn("auto-publish: updateStatus failed (retry exhausted)",
				zap.Uint("record_id", rec.ID), zap.String("status", status), zap.Error(rerr))
		}
	}
}

// survivorSize 幸存行 Size（搜索链 size 判据——修①：fetchAndRoute 传幸存行
// 真实 size 而非 0）。
func (w *AutoPublishWorker) survivorSize(rec *model.AutoPublishRecord) int64 {
	var size int64
	w.db.WithContext(context.Background()).Table("torrent_snapshots").
		Select("COALESCE(MAX(size), 0)").
		Where("client_uid = ? AND save_path = ? AND name = ? AND is_hidden = ?",
			rec.ClientUID, rec.SavePath, rec.Name, false).
		Scan(&size)
	return size
}

func (w *AutoPublishWorker) isClientLocal(clientUID uint) bool {
	var c model.ClientConfig
	if err := w.db.Where("id = ?", clientUID).First(&c).Error; err != nil {
		return false
	}
	return c.IsLocal
}

// resolveClusterMeta 簇口径 meta best（ResourceResolver 同款：hash→快照行
// →资源键〔client+path+name〕扩簇全 hash→AllMetas→best——设计定案 15。
// 回归审核缺陷①修正：原单 hash 查询漏簇内主种 metadata）。
func (w *AutoPublishWorker) resolveClusterMeta(ctx context.Context, hash string) *model.TorrentMetadata {
	var snap model.TorrentSnapshot
	if err := w.db.WithContext(ctx).Where("hash = ?", hash).First(&snap).Error; err != nil {
		// 快照 miss（hidden/异常）→单 hash 直查兜底（resolver 同款兜底）。
		var metas []model.TorrentMetadata
		w.db.WithContext(ctx).Where("info_hash = ?", hash).Find(&metas)
		if len(metas) == 0 {
			return nil
		}
		best := pickBestMeta(metas)
		return best
	}
	var hashes []string
	w.db.WithContext(ctx).Model(&model.TorrentSnapshot{}).
		Where("client_uid = ? AND save_path = ? AND name = ? AND is_hidden = ?",
			snap.ClientUID, snap.SavePath, snap.Name, false).
		Pluck("hash", &hashes)
	if len(hashes) == 0 {
		hashes = []string{hash}
	}
	var metas []model.TorrentMetadata
	w.db.WithContext(ctx).Where("info_hash IN ?", hashes).Find(&metas)
	if len(metas) == 0 {
		return nil
	}
	return pickBestMeta(metas)
}

// pickBestMeta 簇 best 选择（优先 reviewed·其次 title 最长——selectSourceMeta
// 同族语义·Execute 内 resolver 权威兜底）。
func pickBestMeta(metas []model.TorrentMetadata) *model.TorrentMetadata {
	best := &metas[0]
	for i := range metas[1:] {
		m := &metas[i+1]
		if (m.Reviewed && !best.Reviewed) || (m.Reviewed == best.Reviewed && len(m.Title) > len(best.Title)) {
			best = m
		}
	}
	return best
}

func (w *AutoPublishWorker) isMusicCluster(_ context.Context, meta *model.TorrentMetadata) bool {
	if meta == nil {
		return false
	}
	return metadata.HasMusic(meta.DetailSourceJSON)
}

func (w *AutoPublishWorker) newTrackerMatcher() *site.TrackerMatcher {
	return site.NewTrackerMatcher(w.db)
}

func (w *AutoPublishWorker) disabledSites(ctx context.Context, targetSites []string) map[string]bool {
	out := map[string]bool{}
	for _, s := range targetSites {
		var site model.Site
		if err := w.db.WithContext(ctx).Where("name = ?", s).First(&site).Error; err != nil {
			out[s] = true // 站不存在=不可发
			continue
		}
		cfg := model.ParseFormConfig(site.PublishFormConfig)
		if cfg == nil || !cfg.Enabled {
			out[s] = true
		}
	}
	return out
}

// filterDisabledSites §59.693: disabled 配置态静默收缩〔filterRetryTarget
// Sites 先例同构——集合过滤不记账〕。关闭目标站=未配置=零动作零日志
// 〔用户定案〕——弹窗过滤与执行过滤同口径。
func filterDisabledSites(disabled map[string]bool, targetSites []string) []string {
	if len(disabled) == 0 {
		return targetSites
	}
	out := make([]string, 0, len(targetSites))
	for _, s := range targetSites {
		if !disabled[s] {
			out = append(out, s)
		}
	}
	return out
}

// exclusionBlocked 预判②：互斥/禁转/排除（executor 公共包装——五重门纯判定）。
func (w *AutoPublishWorker) exclusionBlocked(ctx context.Context, meta *model.TorrentMetadata, targetSite string) bool {
	if w.h == nil || w.h.executor == nil {
		return false
	}
	blocked, _ := w.h.executor.PreflightBlocked(ctx, meta, targetSite)
	return blocked
}
