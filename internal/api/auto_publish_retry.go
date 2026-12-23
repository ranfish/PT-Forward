package api

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/ranfish/pt-forward/internal/client"
	"github.com/ranfish/pt-forward/internal/model"
	"go.uber.org/zap"
)

// §59.689 自动发布失败自动重试——分类器+R 段+站级过滤+interval 门。
// 设计全案见 docs/31 §59.689（六轮讨论+六轮回归定稿）。

// ---- 失败分类器（白名单制·全环境实证形态）----

// retryableFailurePrefixes §59.689 可重试白名单（网络/瞬态 6 形态——
// 249:6625/243:409/242:174/12:52/fnos:25 全环境实证复盘）。
var retryableFailurePrefixes = []string{
	"获取下载器",        // client not found or not connected（RPC 断连·fd 墙期主力）
	"上传请求失败",       // Post 网络错误
	"读取响应失败",       // http2 response body closed
	"上传超时且站方复查不可用", // 超时=不确定态（种子可能已成功——重试靠 existing 承接）
	"未知响应",         // 二元判定失败——种子可能已在站上（重试撞 existing=设计内收敛）
	"本地导出种子失败",     // qB 导出网络错（TR 无此种子已前置排除）
}

// isRetryablePublishFailure §59.689 发布失败可重试判定。
// 白名单制：前缀/子串命中=可重试；其余（16 不可重试形态+未知新形态）
// =保守不可重试——对站方礼貌优先，新形态人工观察后入白名单。
// 排除项：「TR 无此种子」（下载器侧结构性·与「本地导出种子失败」
// 同前缀冲突——先排除再白名单）。
func isRetryablePublishFailure(msg string) bool {
	if msg == "" {
		return false
	}
	if strings.Contains(msg, "TR 无此种子") {
		return false
	}
	for _, p := range retryableFailurePrefixes {
		if strings.Contains(msg, p) {
			return true
		}
	}
	return false
}

// ---- R 段（回置式·熔断 ≤2/轮）----

// retryQuotaPerCycle 熔断单限：每轮回置 ≤2 簇（failed 复活速率——
// 重试洪流削峰第一道；执行带宽由 A 段 200 limit 管）。
const retryQuotaPerCycle = 2

// maxRetryCount 自动重试次数上限（3=经验起点·业界通行值——
// §59.689 落盘「观察期可调·改常量发版」）。
const maxRetryCount = 3

// dispatchAutoRetries §59.689 R 段：筛选可重试 failed 行 → 回置
// waiting_artifacts + retry_count+1（下轮 A 段消费重走全链——
// 与人工重试同路径=幂等性已验证）。
// 筛选四条件：failed ∧ retryable=1 ∧ retry_count<3 ∧ task.enabled
// （enabled 门：任务停/删→不捞——「重新入途」需任务活跃）。
func (w *AutoPublishWorker) dispatchAutoRetries(ctx context.Context) {
	if ctx.Err() != nil {
		return // 停机语义（对齐 A/B 段模式）
	}
	// §59.785 V-2022-02: 失联任务排除前置进查询——失联记录不占
	// Limit 额〔原 Limit(2) 截断后失联 continue：每轮重选同样 2 条
	// 最老失联记录、健康任务饿死——审计复现实证〕。失联集合内存
	// 预计算（enabled∧池空的任务），SQL NOT IN 干净分配额度。
	unreachableTaskIDs := w.collectUnreachableTaskIDs(ctx)
	retryQuery := w.db.WithContext(ctx).
		Where("status = ? AND retryable = 1 AND retry_count < ? AND task_id IN (SELECT id FROM auto_publish_tasks WHERE enabled = 1)",
			"failed", maxRetryCount)
	if len(unreachableTaskIDs) > 0 {
		retryQuery = retryQuery.Where("task_id NOT IN ?", unreachableTaskIDs)
	}
	var recs []model.AutoPublishRecord
	if err := retryQuery.
		Order("updated_at ASC"). // 最老失败优先（FIFO）
		Limit(retryQuotaPerCycle).
		Find(&recs).Error; err != nil || len(recs) == 0 {
		return
	}
	for i := range recs {
		if ctx.Err() != nil {
			return
		}
		rec := &recs[i]
		// §59.784 刀4: 失联豁免——任务的下载器失联（enabled∧池空）时
		// 跳过本轮回置：不烧 retry_count、不重跑（失联期零请求——恢复
		// 后下一轮 R 段自动续）。与 C2 修正〔无限回置循环〕闭环。
		if w.isTaskClientUnreachable(ctx, rec.TaskID) {
			w.logger.Info("auto retry deferred: task client unreachable",
				zap.Uint("task_id", rec.TaskID), zap.Uint("record_id", rec.ID))
			continue
		}
		// 回置+计数+1（waiting_rounds 不动——统一口径：失败尝试烧
		// retry·条件变化复活不烧〔R 段回置烧 retry〕）。
		if err := w.db.Model(&model.AutoPublishRecord{}).Where("id = ?", rec.ID).
			Updates(map[string]interface{}{
				"status":      "waiting_artifacts",
				"retry_count": rec.RetryCount + 1,
				"updated_at":  time.Now(),
			}).Error; err != nil {
			continue // 回置失败下轮再筛（幂等）
		}
		if w.logger != nil {
			w.logger.Info("auto-publish: auto-retry dispatched",
				zap.Uint("record_id", rec.ID),
				zap.Int("retry", rec.RetryCount+1),
				zap.Int("max", maxRetryCount),
				zap.String("cluster", rec.Name))
		}
	}
}

// ---- 站级过滤（重试轮目标站收缩）----

// filterRetryTargetSites §59.689 站级过滤：任务目标站 − 上次不可重试
// 失败站（读站级 detail 该站最新一行）——只重发「有成功可能的站」
// （防 3 次打扰不可重试站：浓度类失败重发=站方观感灾难）。
// covered 置灰由预判层（⑯a 现有机制）处理——本过滤只管策略层。
// 人工重试不套本过滤（用户意志覆盖策略——浓度升了/换账号了用户自判）。
func filterRetryTargetSites(rec *model.AutoPublishRecord, targetSites []string) []string {
	if rec == nil || rec.Detail == "" || rec.RetryCount == 0 {
		return targetSites // 首次发布（非重试）不过滤
	}
	// detail=累积数组——每站最新一行的 status 判定
	latest := map[string]autoPublishSiteDetail{}
	details := []autoPublishSiteDetail{}
	if err := json.Unmarshal([]byte(rec.Detail), &details); err != nil {
		return targetSites // 解析失败保守放行（全站重试）
	}
	for _, d := range details {
		if d.Site != "" {
			latest[d.Site] = d // 数组顺序遍历=后者覆盖=最新
		}
	}
	out := make([]string, 0, len(targetSites))
	for _, s := range targetSites {
		if d, ok := latest[s]; ok && d.Status == "failed" && !isRetryablePublishFailure(d.Reason) {
			continue // 上次失败且不可重试——跳过（策略层过滤）
		}
		out = append(out, s)
	}
	return out
}

// ---- interval 门（站点配置唯一源·跳过式）----

// sitePublishIntervalSeconds §59.689 读取站点发布间隔配置
// （站点详情→发布配置→发布间隔——手动/自动链直接使用·链路零自造规则）。
func (w *AutoPublishWorker) sitePublishIntervalSeconds(ctx context.Context, siteName string) int {
	var sec int
	if err := w.db.WithContext(ctx).Table("sites").
		Select("COALESCE(publish_interval_seconds, 0)").
		Where("name = ?", siteName).Scan(&sec).Error; err != nil {
		return 0
	}
	if sec < 0 {
		return 0
	}
	if sec > 60 {
		return 60 // clamp（对齐手动批量链 1-60 语义）
	}
	return sec
}

// siteIntervalBlocked §59.689 门判定：站点配置间隔>0 且该站最近一条
// **任何状态**发布记录（含失败——失败尝试也是对站方的打扰）距今
// <间隔 → 本轮跳过该站（不 sleep——后台链一个站拖住全轮是本末倒置）。
// 手动/自动共享同一道门（「最近发布」全局口径=站方契约本义）。
func (w *AutoPublishWorker) siteIntervalBlocked(ctx context.Context, siteName string) bool {
	sec := w.sitePublishIntervalSeconds(ctx, siteName)
	if sec == 0 {
		return false // 未配置=用户选择不间隔（手动链同语义）
	}
	// SQLite MAX(created_at) 返回 string 形态（driver 不自动转 time）——
	// 字符串中转后解析（null=从未发布）。
	var lastStr *string
	if err := w.db.WithContext(ctx).Table("publish_result_records").
		Select("MAX(created_at)").Where("target_site = ?", siteName).Scan(&lastStr).Error; err != nil {
		return false
	}
	if lastStr == nil || *lastStr == "" {
		return false // 该站从未发布过——门直通
	}
	// 兼容 SQLite datetime 两形态（"2006-01-02 15:04:05[.fraction][+zone]"）
	last, err := parseSQLiteTime(*lastStr)
	if err != nil {
		return false // 时间形态异常——保守直通（间隔门失效优于误拦）
	}
	return time.Since(last).Seconds() < float64(sec)
}

// parseSQLiteTime SQLite datetime 字符串解析（GORM 落库形态
// "2006-01-02 15:04:05.999999999+08:00" 及无 zone 变体）。
func parseSQLiteTime(s string) (time.Time, error) {
	layouts := []string{
		"2006-01-02 15:04:05.999999999-07:00",
		"2006-01-02 15:04:05.999999999",
		"2006-01-02 15:04:05",
		time.RFC3339Nano,
	}
	for _, l := range layouts {
		if t, err := time.Parse(l, s); err == nil {
			// 无 zone 形态按本地时区（GORM SQLite 写入本地时间）
			return t, nil
		}
	}
	return time.Time{}, errUnparseableTime
}

var errUnparseableTime = errors.New("unparseable sqlite time")

// ---- 瞬态自愈计数（waiting_rounds 唯一计数点）----

// maxWaitingRounds 瞬态自愈上限（次数语义非时间——每轮时长不固定）。
const maxWaitingRounds = 20

// isTaskClientUnreachable §59.784 刀4: 任务绑定下载器的失联态判定
// 〔Manager.Get 三分离语义——ErrClientUnreachable=enabled∧池空〕。
// 接口约束（MFClientProvider 只有 Get）——用 Get 错误码判定，
// 禁用/不存在/Get 成功均非失联（返回 false——走常规路径）。
func (w *AutoPublishWorker) isTaskClientUnreachable(ctx context.Context, taskID uint) bool {
	var task model.AutoPublishTask
	if err := w.db.WithContext(ctx).Select("client_uid").First(&task, taskID).Error; err != nil {
		return false
	}
	if task.ClientUID == 0 || w.h == nil || w.h.clientMgr == nil {
		return false
	}
	_, err := w.h.clientMgr.Get(task.ClientUID)
	if err == nil {
		return false
	}
	var appErr *model.AppError
	if errors.As(err, &appErr) {
		return appErr.Code == client.ErrClientUnreachable
	}
	return false
}

// collectUnreachableTaskIDs §59.785 V-2022-02: 失联任务集合预计算
// 〔enabled∧下载器失联〕——R 段查询排除用。全任务扫描轻量
// 〔任务数级〕；循环内 continue 保留兜底〔集合与回置间竞态〕。
func (w *AutoPublishWorker) collectUnreachableTaskIDs(ctx context.Context) []uint {
	var tasks []model.AutoPublishTask
	if err := w.db.WithContext(ctx).Select("id, client_uid").
		Where("enabled = ?", true).Find(&tasks).Error; err != nil {
		return nil
	}
	var ids []uint
	for i := range tasks {
		if tasks[i].ClientUID != 0 && w.isTaskClientUnreachable(ctx, tasks[i].ID) {
			ids = append(ids, tasks[i].ID)
		}
	}
	return ids
}
