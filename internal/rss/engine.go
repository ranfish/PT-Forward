package rss

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/ranfish/pt-forward/internal/adapter"
	"github.com/ranfish/pt-forward/internal/cron5"
	"github.com/ranfish/pt-forward/internal/event"
	"github.com/ranfish/pt-forward/internal/filter"
	"github.com/ranfish/pt-forward/internal/metrics"
	"github.com/ranfish/pt-forward/internal/model"
	"github.com/ranfish/pt-forward/internal/pusher"
	"github.com/ranfish/pt-forward/internal/setting"
	sitepkg "github.com/ranfish/pt-forward/internal/site"
	"github.com/ranfish/pt-forward/internal/util"
	"github.com/robfig/cron/v3"
	"go.uber.org/zap"
	"gorm.io/gorm"
)

// §59.726→§59.752/V-1929-01: 自定义正则恢复消费〔原以「死配置零使用」
// 删除——但功能有行为锚且「三环境零配置」≠「功能未生效」：存量启用
// 订阅升级后标题清洗静默消失无迁移无提示。恢复消费段+缓存单点〕。
// regexSubCache 编译缓存（LRU 上限 32——防恶意/大量 pattern 内存增长）。
var (
	regexSubCacheMu sync.RWMutex
	regexSubCache   = map[string]*regexp.Regexp{}
	regexSubKeys    []string
)

const regexSubCacheMax = 32

func getOrCompileRegex(pattern string) (*regexp.Regexp, error) {
	regexSubCacheMu.RLock()
	re, ok := regexSubCache[pattern]
	regexSubCacheMu.RUnlock()
	if ok {
		return re, nil
	}
	regexSubCacheMu.Lock()
	defer regexSubCacheMu.Unlock()
	if re, ok := regexSubCache[pattern]; ok {
		return re, nil
	}
	re, err := regexp.Compile(pattern)
	if err != nil {
		return nil, err
	}
	if len(regexSubCache) >= regexSubCacheMax && len(regexSubKeys) > 0 {
		delete(regexSubCache, regexSubKeys[0])
		regexSubKeys = regexSubKeys[1:]
	}
	regexSubCache[pattern] = re
	regexSubKeys = append(regexSubKeys, pattern)
	return re, nil
}

// defaultCronSpec §59.712: cron 空/兜底默认——「*/5 * * * *」（每 5 分钟）。
const defaultCronSpec = "*/5 * * * *"

// cronParser §59.712: 5 域标准 cron 解析器〔robfig/cron——与 scheduler 包
// 同源既有依赖；RSS 自造 */N 方言（parseCronInterval）废除——完整语义
// 定点/范围/列表/步进全支持·严格按用户配置执行（用户 2026-12-16 定案：
// 不硬编码回退·表达式格式错误才拒保存）〕。
// parseCronSchedule §59.763: 单点委托（scheduler.ValidateCron5 家族——
// 全角容错+5 位唯一）。空串→默认 spec〔rss 业务语义保留侧〕。
func parseCronSchedule(expr string) (cron.Schedule, error) {
	if strings.TrimSpace(expr) == "" {
		// 空默认走单点（defaultCronSpec 恒 5 位合法）
		return cron5.ParseSched(defaultCronSpec)
	}
	return cron5.ParseSched(expr)
}

type detectCacheEntry struct {
	hasHR         bool
	hrSeedTimeH   int
	discountLevel model.DiscountLevel
	isFree        bool
	freeEndAt     *time.Time
	// §55.19 根本修复：缓存 SL（detect 阶段顺便提取，避免评分时重复抓详情页）
	seeders  int
	leechers int
	cachedAt time.Time

	// §59.729: 失败负缓存（classifyDetectFailure 分级退避——404 永久/
	// 超时 30min/403 1h）。failedDetect=true 时本条目即退避标记。
	failedDetect bool
	failBackoff  time.Duration
}

const detectCacheTTL = 5 * time.Minute

// §59.729: detect 失败退避分级〔用户机制定案：PT 站「种在就可访问·不在
// 重发也是换 id」→ 404=同 tid 永久终局；网络瞬态可自愈；403=封控信号〕。
const (
	detectFailPermanent  = 24 * time.Hour   // 404：负缓存长时效（进程生命周期近似）
	detectFailBackoff30m = 30 * time.Minute // 网络瞬态
	detectFailBackoff1h  = time.Hour        // 403/封控
)

// classifyDetectFailure §59.729: 失败错误 → 退避时长分类。
func classifyDetectFailure(err error) time.Duration {
	if err == nil {
		return 0
	}
	var appErr *model.AppError
	if errors.As(err, &appErr) {
		switch appErr.Code {
		case 31006: // ErrAdapterNotFound：种子不存在（详情页 404）——永久终局
			return detectFailPermanent
		case 31001: // ErrAdapterNetwork：超时/连接类——瞬态退避
			return detectFailBackoff30m
		}
	}
	msg := strings.ToLower(err.Error())
	if strings.Contains(msg, "not found") || strings.Contains(msg, "种子不存在") || strings.Contains(msg, "404") {
		return detectFailPermanent
	}
	if strings.Contains(msg, "403") || strings.Contains(msg, "forbidden") {
		return detectFailBackoff1h
	}
	return detectFailBackoff30m
}

// storeDetectFailure §59.729: 失败负缓存写入（退避期内同 tid 零重访——
// 无限重试→分级退避：优堡封控触发源根修）。
func (e *Engine) storeDetectFailure(cacheKey string, err error) {
	e.detectCache.Store(cacheKey, &detectCacheEntry{
		failedDetect: true,
		failBackoff:  classifyDetectFailure(err),
		cachedAt:     time.Now(),
	})
}

type Engine struct {
	fetcher        *Fetcher
	repo           *Repository
	db             *gorm.DB
	logger         *zap.Logger
	filterEng      *filter.Engine
	dispatcher     *event.Dispatcher
	siteProvider   model.SiteInfoProvider
	clientProvider model.DownloaderProvider
	diskBudget     *DiskBudgetManager
	eventBus       *pusher.EventBus
	wsBroadcaster  event.WSBroadcaster
	sideLoadMgr    *SideLoadManager
	pushLimiter    *PushLimiter

	detectCache sync.Map
	// §59.713: 官种判定器〔发布链同源实例注入——main 一行接线〕
	sourceDetector detectorProvider

	mu    sync.RWMutex
	tasks map[uint]context.CancelFunc
	wg    sync.WaitGroup

	fetchMu    map[uint]*sync.Mutex
	fetchMuIdx sync.Mutex
}

func NewEngine(db *gorm.DB, logger *zap.Logger) *Engine {
	logger = logger.With(zap.String("component", "rss"))
	return &Engine{
		fetcher:    NewFetcher(logger),
		repo:       NewRepository(db),
		db:         db,
		logger:     logger,
		diskBudget: NewDiskBudgetManager(logger),
		tasks:      make(map[uint]context.CancelFunc),
		fetchMu:    make(map[uint]*sync.Mutex),
	}
}

func (e *Engine) getFetchMutex(subID uint) *sync.Mutex {
	e.fetchMuIdx.Lock()
	defer e.fetchMuIdx.Unlock()
	if m, ok := e.fetchMu[subID]; ok {
		return m
	}
	m := &sync.Mutex{}
	e.fetchMu[subID] = m
	return m
}

func (e *Engine) siteHRStrategy(ctx context.Context, siteName string) string {
	if e.siteProvider == nil {
		return "protect"
	}
	config, err := e.siteProvider.GetSiteConfig(ctx, siteName)
	if err != nil || config == nil {
		return "protect"
	}
	if config.HRStrategy == "skip" || config.HRStrategy == "ignore" {
		return config.HRStrategy
	}
	return "protect"
}

func (e *Engine) checkDiskGuard(ctx context.Context, sub *model.RSSSubscription) error {
	if !sub.DiskGuardEnabled || sub.ClientUID == 0 {
		return nil
	}

	threshold := int64(sub.DiskGuardThreshold)
	if threshold <= 0 {
		return nil
	}

	if e.clientProvider == nil {
		return rssError(ErrRSSDisk, "磁盘守卫：下载器提供者未注入，拒绝放行（fail-closed）", nil)
	}

	dlClient, err := e.clientProvider.Get(sub.ClientUID)
	if err != nil {
		return rssError(ErrRSSDisk, "磁盘守卫：获取下载器失败", err)
	}

	md, err := dlClient.GetMainData(ctx)
	if err != nil {
		return rssError(ErrRSSDisk, "磁盘守卫：获取下载器空间信息失败", err)
	}

	// §59.655 刀4 终案（甲·用户裁决）：磁盘守卫唯一入口=订阅级——
	// 原「下载器级双闸」判定为冗余（正交性缺失：磁盘紧张是全盘
	// 事实·订阅细分无独立价值；243 实证两处同值 50GB 纯重复；双
	// default true 互压的假绿形态）。下载器级接线整撤（A 定案修正）。

	if md.FreeSpace < threshold {
		return rssError(ErrRSSDisk, fmt.Sprintf("磁盘守卫拦截: 剩余 %d 字节 < 阈值 %d 字节 (%.2f GB)", md.FreeSpace, threshold, float64(threshold)/1073741824), nil)
	}

	return nil
}

func (e *Engine) checkDiskBudget(ctx context.Context, sub *model.RSSSubscription, size int64) error {
	if e.clientProvider == nil {
		return rssError(ErrRSSDisk, "磁盘预算检查：下载器提供者未注入，拒绝放行（fail-closed）", nil)
	}

	dlClient, err := e.clientProvider.Get(sub.ClientUID)
	if err != nil {
		return rssError(ErrRSSDisk, "磁盘预算检查：获取下载器失败", err)
	}

	md, err := dlClient.GetMainData(ctx)
	if err != nil {
		return rssError(ErrRSSDisk, "磁盘预算检查：获取下载器空间信息失败", err)
	}

	freeSpace := md.FreeSpace
	minGB := sub.DiskBudgetMinGB
	minBytes := model.CalcDiskMinBytes(minGB) // §59.735: 换算收口单点
	effectiveFree := freeSpace - minBytes - e.diskBudget.ReservedBytes(sub.ClientUID)

	if effectiveFree < size {
		return rssError(ErrRSSDisk, fmt.Sprintf("磁盘预算不足: 可用 %d 字节, 需要 %d 字节 (保留 %.1fGB)", effectiveFree, size, minGB), nil)
	}

	ticket, err := e.diskBudget.Reserve(sub.ClientUID, size, effectiveFree, 10*time.Minute)
	if err != nil {
		return err
	}

	time.AfterFunc(30*time.Second, func() {
		e.diskBudget.Release(ticket)
	})

	return nil
}

func (e *Engine) SetSiteProvider(sp model.SiteInfoProvider) {
	e.siteProvider = sp
}

func (e *Engine) SetClientProvider(cp model.DownloaderProvider) {
	e.clientProvider = cp
}

func (e *Engine) SetFilterEngine(fe *filter.Engine) {
	e.filterEng = fe
}

func (e *Engine) SetDispatcher(d *event.Dispatcher) {
	e.dispatcher = d
}

func (e *Engine) SetEventBus(bus *pusher.EventBus) {
	e.eventBus = bus
}

func (e *Engine) SetWSBroadcaster(b event.WSBroadcaster) {
	e.wsBroadcaster = b
}

func (e *Engine) SetSideLoadManager(mgr *SideLoadManager) {
	e.sideLoadMgr = mgr
}

func (e *Engine) SetPushLimiter(limiter *PushLimiter) {
	e.pushLimiter = limiter
}

// detectorProvider §59.713: 官种判定的最小依赖面〔SourceSiteDetector 的
// LookupGroup 子集——注入解耦 publish 包〕。
type detectorProvider interface {
	LookupGroup(ctx context.Context, groupName string) string
}

// SetSourceDetector §59.713: 官种判定器注入〔main 接线一行——发布链
// 同源实例〕。
func (e *Engine) SetSourceDetector(d detectorProvider) {
	e.sourceDetector = d
}

// CleanupOldData §59.713: 双表清理〔seen+fetch_logs 同步——天数读全局
// rss_cleanup_days 键〔default 7·0=不清理〕——调度层每日 03:00 调用〕。
func (e *Engine) CleanupOldData(ctx context.Context) (int64, error) {
	days := e.readCleanupDays()
	if days <= 0 {
		return 0, nil
	}
	seenCleaned, err := e.repo.CleanupOldSeen(ctx, days)
	if err != nil {
		return seenCleaned, err
	}
	logCleaned, err := e.repo.CleanupOldFetchLogs(ctx, days)
	return seenCleaned + logCleaned, err
}

// dryRunProbeLimit §59.712: 试运行有界探测——每订阅前 N 颗首见种子真查
// 详情页〔试运行是手动低频操作·真跑本就全量探测——对齐真实链〕。
const dryRunProbeLimit = 10

type DryRunResult struct {
	Total    int          `json:"total"`
	Matched  int          `json:"matched"`
	Rejected int          `json:"rejected"`
	Skipped  int          `json:"skipped"`
	Items    []DryRunItem `json:"items"`
}

type DryRunItem struct {
	Title       string `json:"title"`
	TorrentID   string `json:"torrent_id"`
	InfoHash    string `json:"info_hash"`
	Size        int64  `json:"size"`
	Status      string `json:"status"`
	Reason      string `json:"reason,omitempty"`
	MatchedRule string `json:"matched_rule,omitempty"`
	// §59.712: 免费态三源呈现〔试运行不再把首见免费种误判收费〕
	// free_state: free / not_free / unknown〔需探测〕
	// free_source: feed / cached / probed / unknown
	FreeState  string `json:"free_state,omitempty"`
	FreeSource string `json:"free_source,omitempty"`
	// §59.713: 发布时间展示〔时效门预览配套——RFC1123〕
	PublishedAt *time.Time `json:"published_at,omitempty"`
}

// blockedRetryMaxAge §59.174: blocked 超龄终态——磁盘长期不恢复则放弃（防无限停靠）。
const blockedRetryMaxAge = 7 * 24 * time.Hour

// retryBlocked §59.174: 磁盘守卫 blocked 重推（用户定案）。
// 语义：磁盘守卫拦截 ≠ 终态——blocked 条目在空间恢复后自动重推；
// 重推遵守磁盘守卫（consumer 二次校验+不满足再标 blocked）与抓取选项
// （免费/HR 以【当前 feed】为准——滚出窗口或免费过期 = expired 终态，
// 不能确认免费就不推——"只接受免费种子"订阅条件不因重推放宽）。
// 抗风暴保持：IsSeen 存在性判定不变——feed 通道一次性，重试由本通道独占。
func (e *Engine) retryBlocked(ctx context.Context, sub *model.RSSSubscription, events []*model.RSSTorrentEvent) {
	if sub.ClientUID == 0 || e.eventBus == nil {
		return
	}
	rows, err := e.repo.ListBlocked(ctx, uintToString(sub.ID))
	if err != nil || len(rows) == 0 {
		return
	}
	// 引擎侧磁盘预检（空间仍紧张则本轮跳过，避免空转 republish；consumer 守卫仍二次校验）
	if e.clientProvider != nil {
		if dl, derr := e.clientProvider.Get(sub.ClientUID); derr == nil && dl != nil {
			if md, merr := dl.GetMainData(ctx); merr == nil && md != nil && md.FreeSpace < 10*1024*1024*1024 {
				return
			}
		}
	}
	idx := make(map[string]*model.RSSTorrentEvent, len(events))
	for i := range events {
		idx[events[i].TorrentID] = events[i]
	}
	subID := uintToString(sub.ID)
	republished := 0
	for i := range rows {
		row := &rows[i]
		if time.Since(row.UpdatedAt) > blockedRetryMaxAge {
			e.repo.MarkStatus(ctx, subID, row.SiteName, row.TorrentID, "expired")
			e.logger.Info("blocked retry: over-age expired",
				zap.String("torrent", row.TorrentID))
			continue
		}
		ev := idx[row.TorrentID]
		if ev == nil {
			// 滚出 feed 窗口——免费态无法确认（"只接受免费"不放宽）
			e.repo.MarkStatus(ctx, subID, row.SiteName, row.TorrentID, "expired")
			e.logger.Info("blocked retry: out of feed window, expired",
				zap.String("torrent", row.TorrentID))
			continue
		}
		// §59.212: blocked 项在预分发循环被 seen 门 continue，detectHRAndDiscount
		// 从未运行——原始 RSS 零值致系统性误判 "free expired"（243 四种 3 分钟
		// expired 实证：blocked 状态机生产端到端从未成功）。此处补跑检测
		// （含缓存复用）；检测不可得（API 空返回家族）= 无法确认 → 保持
		// blocked 下轮再试，不判 expired。provider 缺失（测试/降级形态）用
		// ev 既有值（原语义）。
		if e.siteProvider != nil && ev.TorrentID != "" {
			if !e.detectHRAndDiscount(ctx, ev, row.SiteName) {
				e.logger.Warn("blocked retry: discount detect unavailable, keep blocked",
					zap.String("torrent", row.TorrentID))
				continue
			}
		}
		isFree := ev.DiscountLevel == model.DiscountFree || ev.DiscountLevel == model.Discount2xFree ||
			ev.DiscountLevel == model.DiscountAssumeFree || ev.IsFree
		if !isFree {
			e.repo.MarkStatus(ctx, subID, row.SiteName, row.TorrentID, "expired")
			e.logger.Info("blocked retry: free expired",
				zap.String("torrent", row.TorrentID))
			continue
		}
		// 重推：留 blocked 态——成功由 consumer 标 pushed（§55.5 P1 回写链），
		// 磁盘再次不足由 consumer 重标 blocked（幂等循环）
		discount := model.DiscountNone
		if ev.DiscountLevel != "" {
			discount = ev.DiscountLevel
		} else if ev.IsFree {
			discount = model.DiscountFree
		}
		e.eventBus.Publish(&pusher.PushedEvent{
			ClientUID:      sub.ClientUID,
			SiteName:       ev.SiteName,
			TorrentID:      ev.TorrentID,
			InfoHash:       ev.InfoHash,
			Title:          ev.Title,
			Size:           ev.Size,
			Discount:       discount,
			HasHR:          ev.HasHR,
			IsFree:         true,
			FreeEndAt:      ev.FreeEndAt,
			SubscriptionID: subID,
			// §59.752/V-1930-02: blocked 回锅重推补 DownloadURL（直链根修
			// 原仅覆盖首次推送——回锅空 URL 回落模板链对 per-torrent sign
			// 站恒 404）。
			DownloadURL: ev.DownloadURL,
			// §59.752/V-1918-01: AutoTransfer/TransferClientUIDs 断链
			// （UI/API 已删 json:"-"——存量非零值不可见/不可关闭的
			// 自动转移开关——置零值断链+migration 212 清零存量）。
			AutoTransfer:       false,
			TransferClientUIDs: nil,
			PushedAt:           time.Now(),
			Seeders:            ev.Seeders,
			Leechers:           ev.Leechers,
		})
		republished++
	}
	if republished > 0 {
		e.logger.Info("blocked retry: republished",
			zap.String("subscription", sub.Name),
			zap.Int("count", republished))
	}
}

func (e *Engine) DryRun(ctx context.Context, sub *model.RSSSubscription) (*DryRunResult, error) {
	var site model.Site
	if err := e.db.WithContext(ctx).Where("name = ? OR domain = ?", sub.SiteName, sub.SiteName).First(&site).Error; err != nil {
		return nil, fmt.Errorf("site not found: %w", err)
	}

	// §59.713: 有效时效门+DryRunItem 时间展示〔试运行=真实链预览〕
	cleanupDays := e.readCleanupDays()
	gateDays, gateTruncated := effectivePublishGate(sub.PublishedWithinDays, cleanupDays)

	result := &DryRunResult{}

	for _, url := range sub.URLs {
		feed, err := e.fetcher.FetchWithProxy(ctx, url, sitepkg.ResolveSiteProxy(e.db, ctx, &site), site.SkipSSLVerify, site.TLSPretend)
		if err != nil {
			return nil, fmt.Errorf("fetch RSS: %w", err)
		}

		events := e.fetcher.ParseItems(feed, sub, &site)
		result.Total += len(events)

		// §59.712: 有界探测计数〔每订阅重置——上限内首见种子真查详情页〕
		probed := 0

		for _, ev := range events {
			item := DryRunItem{
				Title:       ev.Title,
				TorrentID:   ev.TorrentID,
				InfoHash:    ev.InfoHash,
				Size:        ev.Size,
				PublishedAt: ev.PublishedAt, // §59.713: 发布时间统一展示〔非仅拒分支〕
			}

			seen, err := e.repo.IsSeen(ctx, ev.SiteName, ev.TorrentID, uintToString(sub.ID))
			if err != nil {
				e.logger.Warn("dryrun seen check failed", zap.Error(err))
			}
			if seen {
				item.Status = "skipped"
				item.Reason = "already_seen"
				result.Skipped++
				result.Items = append(result.Items, item)
				continue
			}

			// §59.713 时效门〔DryRun 对齐真实链——§59.712 双管线原则〕
			if reason := gateRejection(ev, gateDays, gateTruncated); reason != "" {
				item.Status = "rejected"
				item.Reason = reason
				result.Rejected++
				result.Items = append(result.Items, item)
				continue
			}

			// §59.713 官种门〔DryRun 对齐真实链〕
			if sub.OfficialOnly {
				if reason := e.officialRejection(ctx, ev, site.Name); reason != "" {
					item.Status = "rejected"
					item.Reason = reason
					result.Rejected++
					result.Items = append(result.Items, item)
					continue
				}
			}

			// §59.712: 免费态三源恢复〔feed 证据→seen 缓存→有界探测→
			// unknown〕——试运行与真实链输入对齐（原「故意不探测」致
			// 首见免费种被当收费——conditions/规则匹配输入失真+ScrapeFree
			// 预览不可用）。
			source := e.dryRunFreeState(ctx, ev, &probed)
			item.FreeState = freeStateOf(ev, source)
			item.FreeSource = source

			// §59.712: ScrapeFree 门〔对齐真实链——试跑预览「哪些会因
			// 不免费被拒」（ScrapeFree 订阅最想看的恰恰是这个）〕
			if sub.ScrapeFree && !ev.IsFree {
				item.Status = "rejected"
				item.Reason = "not_free"
				result.Rejected++
				result.Items = append(result.Items, item)
				continue
			}

			// §59.712: HR 门〔对齐真实链——siteHRStrategy=skip 时拒〕
			if ev.HasHR && e.siteHRStrategy(ctx, sub.SiteName) == "skip" {
				item.Status = "rejected"
				item.Reason = "hr_skip"
				result.Rejected++
				result.Items = append(result.Items, item)
				continue
			}

			discountStr := string(ev.DiscountLevel)
			if discountStr == "" {
				if ev.IsFree {
					discountStr = string(model.DiscountFree)
				} else {
					discountStr = string(model.DiscountNone)
				}
			}

			if len(sub.Conditions) > 0 {
				evalCtx := newEvalCtx(ev, discountStr)
				allMatch := true
				for _, cond := range sub.Conditions {
					// §59.718: free 正向〔value=true/是〕跳过——免费语义归一
					// sub.ScrapeFree（规则 tab 内置行唯一承载）。V-1966-01 修正：
					// free=false（仅收费）**不再跳过**——走 MatchConditionExport
					// 正常评估（filter free 字段 + EvalCtx.Free 已在位；
					// migration208 保留的 legacy 条件自此真正生效）
					if shouldSkipFreeCondition(cond) {
						// V-1978 观察项: Warn→Debug（每颗种每条 free=true 各打一条——
						// 免费种多时刷屏）
						e.logger.Debug("free condition skipped: free semantics unified in scrapeFree gate",
							zap.Uint("subscription_id", sub.ID))
						continue
					}
					if !filter.MatchConditionExport(cond, evalCtx) {
						allMatch = false
						break
					}
				}
				if !allMatch {
					item.Status = "rejected"
					item.Reason = "condition_not_matched"
					result.Rejected++
					result.Items = append(result.Items, item)
					continue
				}
			}

			if e.filterEng != nil && (len(sub.AcceptRuleIDs) > 0 || len(sub.RejectRuleIDs) > 0) {
				evalCtx := newEvalCtx(ev, discountStr)

				if len(sub.RejectRuleIDs) > 0 {
					rejectResult, err := e.filterEng.MatchByIDs(ctx, sub.RejectRuleIDs, evalCtx)
					if err != nil {
						item.Status = "rejected"
						item.Reason = "reject_rule_error"
						result.Rejected++
						result.Items = append(result.Items, item)
						continue
					} else if rejectResult.Matched {
						item.Status = "rejected"
						item.Reason = "rejected_by_rule:" + rejectResult.RuleName
						result.Rejected++
						result.Items = append(result.Items, item)
						continue
					}
				}

				if len(sub.AcceptRuleIDs) > 0 {
					acceptResult, err := e.filterEng.MatchByIDs(ctx, sub.AcceptRuleIDs, evalCtx)
					if err != nil {
						item.Status = "rejected"
						item.Reason = "accept_rule_error"
						result.Rejected++
						result.Items = append(result.Items, item)
						continue
					} else if !acceptResult.Matched {
						item.Status = "rejected"
						item.Reason = "no_accept_rule_matched"
						result.Rejected++
						result.Items = append(result.Items, item)
						continue
					}
				}
			}

			if e.filterEng != nil {
				matchResult, err := e.filterEng.Match(ctx, newEvalCtx(ev, discountStr))
				if err != nil {
					item.Status = "rejected"
					item.Reason = "global_filter_error"
					result.Rejected++
					result.Items = append(result.Items, item)
					continue
				}
				if matchResult.Matched && matchResult.Reject {
					item.Status = "rejected"
					item.Reason = "global_rule_rejected:" + matchResult.RuleName
					result.Rejected++
					result.Items = append(result.Items, item)
					continue
				}
				if matchResult.Matched && !matchResult.Reject {
					item.Status = "matched"
					item.MatchedRule = matchResult.RuleName
					result.Matched++
					result.Items = append(result.Items, item)
					continue
				}
			}

			item.Status = "matched"
			item.Reason = "no_filter_rules"
			result.Matched++
			result.Items = append(result.Items, item)
		}
	}

	return result, nil
}

// dryRunFreeState §59.712: 试运行免费态三源恢复〔按优先级短路〕：
// ①feed 证据〔ParseItems 填的 metadata——零网络〕②seen 缓存〔任意订阅
// 见过的持久探测结果〕③有界探测〔复用引擎 detect——含其内存缓存·
// 写缓存供真跑复用〕。返回 source: feed/cached/probed/probe_failed/
// unprobed；ev 的 IsFree/DiscountLevel/FreeEndAt/HasHR 就地填充。
func (e *Engine) dryRunFreeState(ctx context.Context, ev *model.RSSTorrentEvent, probed *int) string {
	// ① feed 证据〔§59.456 短路同源〕
	if lv, ok := ev.Metadata["rss_discount_level"].(string); ok && lv != "" {
		ev.DiscountLevel = model.DiscountLevel(lv)
		ev.IsFree = ev.DiscountLevel == model.DiscountFree ||
			ev.DiscountLevel == model.Discount2xFree
		if s, ok2 := ev.Metadata["rss_free_end"].(string); ok2 && s != "" {
			if t, err := time.Parse(time.RFC3339, s); err == nil {
				ev.FreeEndAt = &t
			}
		}
		return "feed"
	}
	// ② seen 缓存〔持久层——跨订阅/跨重启〕
	var cached model.RSSTorrentSeen
	if err := e.db.WithContext(ctx).
		Where("site_name = ? AND torrent_id = ?", ev.SiteName, ev.TorrentID).
		First(&cached).Error; err == nil {
		// §59.752/V-1921-03: 旧缓存 IsFree 直采校验——2x50 等历史形态
		// 的 IsFree=true 在新语义（免费=Free/2xFree）下不成立——
		// 非空档校验后置位。
		if cached.IsFree {
			lv := string(cached.Discount)
			if lv == "" {
				lv = cached.FreeLevel
			}
			if lv == "" || lv == string(model.DiscountFree) || lv == string(model.Discount2xFree) {
				ev.IsFree = true
			}
		}
		if cached.Discount != "" {
			ev.DiscountLevel = cached.Discount
		} else if cached.FreeLevel != "" {
			ev.DiscountLevel = model.DiscountLevel(cached.FreeLevel)
		}
		return "cached"
	}
	// ③ 有界探测〔上限内真查——成功时 ev 已由 detect 填充（HR/折扣/SL）〕
	if *probed < dryRunProbeLimit {
		*probed++
		if e.detectHRAndDiscount(ctx, ev, ev.SiteName) {
			return "probed"
		}
		return "probe_failed"
	}
	return "unprobed"
}

// freeStateOf §59.712: 三态判定〔free/not_free/unknown〕——确定性按
// source 分派：feed 有级别/probed 成功=确定〔NONE 亦确定〕；cached 无
// 级别+IsFree=false=不确定〔探测失败默认落 false 同形——诚实 unknown〕。
func freeStateOf(ev *model.RSSTorrentEvent, source string) string {
	isFree := ev.IsFree ||
		ev.DiscountLevel == model.DiscountFree ||
		ev.DiscountLevel == model.Discount2xFree ||
		ev.DiscountLevel == model.DiscountAssumeFree
	if isFree {
		return "free"
	}
	switch source {
	case "feed":
		return "not_free" // feed 证据行必有级别〔含 NONE——peergo 无优惠〕
	case "probed":
		return "not_free" // 探测成功——NONE 也是确定结论
	case "cached":
		if ev.DiscountLevel != "" {
			return "not_free"
		}
		return "unknown" // IsFree=false 无级别——探测失败默认 false 同形
	}
	return "unknown" // probe_failed / unprobed
}

func (e *Engine) needsSideLoading(ctx context.Context, siteName, infoHash string) bool {
	if e.siteProvider == nil {
		return false
	}
	info, err := e.siteProvider.GetSiteInfo(ctx, siteName)
	if err != nil || info == nil {
		return false
	}
	strategy := info.HashStrategy
	if strategy != string(model.HashBencode) && strategy != string(model.HashFakeFromID) {
		return false
	}
	return infoHash == "" || len(infoHash) != 40 || isFakeHash(infoHash)
}

func isFakeHash(h string) bool {
	if len(h) == 0 {
		return false
	}
	if len(h) != 40 {
		return true
	}
	return h[:8] == "fakehash"
}

func (e *Engine) Start(ctx context.Context) error {
	subs, err := e.repo.ListActive(ctx)
	if err != nil {
		return err
	}

	for i := range subs {
		e.startSubscription(ctx, &subs[i])
	}

	e.logger.Info("rss engine started", zap.Int("subscriptions", len(subs)))
	return nil
}

func (e *Engine) Stop() {
	e.mu.Lock()

	stopped := len(e.tasks)
	for id, cancel := range e.tasks {
		cancel()
		delete(e.tasks, id)
	}
	e.mu.Unlock()

	e.wg.Wait()
	e.logger.Info("rss engine stopped", zap.Int("stopped_subscriptions", stopped))
}

func (e *Engine) Trigger(ctx context.Context, subID uint) error {
	sub, err := e.repo.GetByID(ctx, subID)
	if err != nil {
		return &model.AppError{Code: 13002, Message: "订阅不存在"}
	}

	if !sub.Enabled {
		return &model.AppError{Code: 13003, Message: "订阅已禁用"}
	}

	// §59.345: 手动触发脱离请求生命周期——原 WithTimeout(ctx,...) 继承
	// handler 的 r.Context()，响应返回即 cancel → goroutine 里首个 site
	// 查询 err=context canceled 被 "site not found" 误报（243 实测 rows:0
	// 而 cron 链同时正常——同步 API 触发从未真正生效过，历史"成功"是 cron
	// 兜底假象）。§59.51 长任务脱离 HTTP 生命周期教训同族。
	fetchCtx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	e.wg.Add(1)
	go func() {
		defer e.wg.Done()
		defer cancel()
		e.logger.Debug("rss trigger: fetchOnce starting",
			zap.String("subscription", sub.Name),
			zap.Uint("id", sub.ID),
			zap.String("siteName", sub.SiteName),
			zap.Int("urlCount", len(sub.URLs)),
		)
		e.fetchOnce(fetchCtx, sub)
		e.logger.Debug("rss trigger: fetchOnce completed",
			zap.String("subscription", sub.Name),
			zap.Uint("id", sub.ID),
		)
	}()
	return nil
}

func (e *Engine) AddSubscription(ctx context.Context, sub *model.RSSSubscription) {
	e.startSubscription(ctx, sub)
}

func (e *Engine) RemoveSubscription(subID uint) {
	e.mu.Lock()
	defer e.mu.Unlock()

	if cancel, ok := e.tasks[subID]; ok {
		cancel()
		delete(e.tasks, subID)
	}
}

func (e *Engine) startSubscription(parentCtx context.Context, sub *model.RSSSubscription) {
	ctx, cancel := context.WithCancel(parentCtx) //nolint:gosec // cancel stored in e.tasks for later invocation
	e.mu.Lock()
	if old, ok := e.tasks[sub.ID]; ok {
		old()
	}
	e.tasks[sub.ID] = cancel
	e.mu.Unlock()

	// §59.712: 完整 cron 调度〔robfig 5 域——严格按用户配置执行。写入口
	// ValidFetchCron 已拦格式错误——此处 err 兜底默认 5m（DB 被外写的
	// 极端形态·防御非常态）〕
	sched, err := parseCronSchedule(sub.Cron)
	if err != nil {
		e.logger.Warn("invalid cron spec, falling back to default",
			zap.String("subscription", sub.Name),
			zap.String("cron", sub.Cron),
			zap.Error(err))
		sched, _ = parseCronSchedule("")
	}

	e.wg.Add(1)
	go func() {
		defer e.wg.Done()
		e.fetchOnce(ctx, sub)

		for {
			// 算下次触发点→定时等待〔错过不补跑——Next(now) 恒未来〕
			next := sched.Next(time.Now())
			timer := time.NewTimer(time.Until(next))
			select {
			case <-ctx.Done():
				timer.Stop()
				return
			case <-timer.C:
				freshSub, err := e.repo.GetByID(ctx, sub.ID)
				if err != nil {
					continue
				}
				if !freshSub.Enabled || freshSub.Paused {
					continue
				}
				e.fetchOnce(ctx, freshSub)
			}
		}
	}()
}

//===== §59.713 时效门+官种门 =====

// readCleanupDays 读全局清理键〔rss_cleanup_days·default 7·0=不清理〕。
// 每轮 fetchOnce 读一次〔动态生效·无需重启〕。
// 表名=system_settings〔setting.Setting 的 TableName——sqlcheck 拦截后修正〕。
func (e *Engine) readCleanupDays() int {
	var raw string
	if err := e.db.Raw(
		`SELECT value FROM system_settings WHERE key = ? LIMIT 1`,
		setting.KeyRSSCleanupDays,
	).Scan(&raw).Error; err != nil || raw == "" {
		return 7 // §59.713 default
	}
	var d int
	if _, err := fmt.Sscanf(raw, "%d", &d); err != nil {
		return 7
	}
	return d
}

// effectivePublishGate 有效时效门=min(G, C)〔G=0 关·C=0 不清理则 G 全额〕。
// truncated=被清理时限截断〔G>C——拒因文案区分〕。
func effectivePublishGate(g, c int) (effective int, truncated bool) {
	if g <= 0 {
		return 0, false // 关
	}
	if c > 0 && g > c {
		return c, true
	}
	return g, false
}

// gateRejection 时效门判定〔门拦：不推种·不分析·不进探测——每轮纯
// 本地重走零成本。PublishedAt nil=跳门不误杀〕。
func gateRejection(event *model.RSSTorrentEvent, effective int, truncated bool) string {
	if effective <= 0 || event.PublishedAt == nil {
		return ""
	}
	if time.Since(*event.PublishedAt) > time.Duration(effective)*24*time.Hour {
		if truncated {
			return "exceeded_cleanup_bound" // §59.713: 超清理时限〔C 截断文案〕
		}
		return "published_too_old"
	}
	return ""
}

// officialRejection 官种门判定〔本站官种：组名→官组站映射==RSS 源站。
// 比对用 fetchOnce 已解析的 site.Name——不能用 sub.SiteName〔用户可填
// domain 形态致恒 miss〕〕。
func (e *Engine) officialRejection(ctx context.Context, event *model.RSSTorrentEvent, siteName string) string {
	// 官种门在 sub 上——调用方先判 sub.OfficialOnly
	if e.sourceDetector == nil {
		return "official_only_no_detector"
	}
	group := util.ExtractGroupName(event.Title)
	if group == "" {
		// §59.760: 块级兜底——RSS title 的 [..] 块逐块公共提取。朋友站
		// 形态〔副标题组件输出英文资源名+组名，[..] 包裹〕主体提取被
		// §59.64 尾部剥离吞块 miss；块内容干净〔无标记尾〕公共提取完整
		// 工作。兜底只供候选组名——判定仍走 LookupGroup 映射链〔非本站
		// 官组照样 mismatch 拦，零误放〕。
		group = groupFromBracketedTitle(event.Title)
	}
	if group == "" {
		return "official_only_no_group"
	}
	if e.sourceDetector.LookupGroup(ctx, group) != siteName {
		return "official_only_mismatch"
	}
	return ""
}

// groupFromBracketedTitle §59.760: RSS title 的 [..] 块逐块组名提取（官种门
// 主体提取 miss 后的兜底）。
//
// 形态背景：朋友站 RSS 副标题组件输出英文资源名+组名且 [..] 包裹——主体
// 提取的 §59.64 尾部剥离循环把包裹块当促销标记整块吞掉（组名随块消失）。
// 块内容本身干净（无标记尾/无包裹），公共提取对块内容完整工作。
//
// 顺序：Split 左到右——类型块〔中文/非组词→空跳过〕先、英文块命中即返、
// 体积块〔提取空〕尾。零误放保障：返回值仍是候选组名，判定链在调用方。
func groupFromBracketedTitle(title string) string {
	for _, seg := range strings.Split(title, "[") {
		if i := strings.Index(seg, "]"); i > 0 {
			if g := util.ExtractGroupName(seg[:i]); g != "" {
				return g
			}
		}
	}
	return ""
}

func (e *Engine) fetchOnce(ctx context.Context, sub *model.RSSSubscription) {
	fetchMu := e.getFetchMutex(sub.ID)
	if !fetchMu.TryLock() {
		e.logger.Debug("subscription fetch already in progress, skipping",
			zap.String("subscription", sub.Name),
			zap.Uint("id", sub.ID))
		return
	}
	defer fetchMu.Unlock()

	if e.pushLimiter != nil && !e.pushLimiter.Allow(fmt.Sprintf("%d", sub.ID)) {
		e.logger.Debug("subscription push rate limited",
			zap.String("subscription", sub.Name),
			zap.Uint("id", sub.ID))
		return
	}

	// §59.713: 有效时效门=min(G, C)〔每轮一次——G=订阅级·C=全局清理键〕
	cleanupDays := e.readCleanupDays()
	gateDays, gateTruncated := effectivePublishGate(sub.PublishedWithinDays, cleanupDays)

	var site model.Site
	if err := e.db.WithContext(ctx).Where("name = ? OR domain = ?", sub.SiteName, sub.SiteName).First(&site).Error; err != nil {
		e.logger.Warn("site not found for subscription",
			zap.String("subscription", sub.Name),
			zap.String("site", sub.SiteName))
		return
	}

	// §59.742: assume-free 站预载〔fetch :1133 的 ScrapeFree 门补偿〕——
	// assume-free 站〔二〕的 NONE 新种不再被 not_free skip〔进推送链后
	// flush/consumer 既有补偿接管〕——对齐 flush :120-130 先例形态。
	siteAssumeFree := false
	if sub.ScrapeFree {
		var af bool
		if err := e.db.WithContext(ctx).Table("sites").
			Select("COALESCE(assume_free, 0)").
			Where("id = ?", site.ID).Scan(&af).Error; err == nil {
			siteAssumeFree = af
		}
	}

	// Resolve mteam API adapter once (if applicable) so RSS-vs-API branch can
	// reuse the same handle. Empty mtAdapter means "fall back to RSS".
	var mtAdapter *adapter.MTeamAdapter
	var mtConfig *model.SiteConfig
	if site.Framework == "mteam" && e.siteProvider != nil {
		if config, err := e.siteProvider.GetSiteConfig(ctx, site.Domain); err == nil && config.APIKey != "" {
			if ad, err := e.siteProvider.GetAdapter(ctx, site.Domain); err == nil {
				if mt, ok := ad.(*adapter.MTeamAdapter); ok {
					mtAdapter = mt
					mtConfig = config
				}
			}
		}
	}

	for _, url := range sub.URLs {
		var events []*model.RSSTorrentEvent
		var apiMode bool

		// §59.460 附四回归审核: 可乐跳过 API 模拟 feed——XML feed 是站方
		// 官方通道（torrentrss.php passkey 独立配额），API 模式白烧 Key
		// 60/min 共享配额（数字 ID unmarshal 已修但语义上仍应走 XML）。
		if mtAdapter != nil && mtConfig.Framework != "cola" && !strings.Contains(url, "rss.m-team.cc") {
			apiEvents, apiErr := mtAdapter.FetchItemsByAPI(ctx, mtConfig, url, sub.SiteName)
			if apiErr != nil {
				e.logger.Warn("mteam API fetch failed, falling back to RSS",
					zap.String("subscription", sub.Name),
					zap.String("url", url),
					zap.Error(apiErr))
				// Don't save error log here yet; RSS fallback still has a chance.
			} else {
				events = apiEvents
				apiMode = true
				e.logger.Info("mteam API fetch result",
					zap.String("subscription", sub.Name),
					zap.Int("events", len(events)))
			}
		}

		if events == nil {
			feed, err := e.fetcher.FetchWithProxy(ctx, url, sitepkg.ResolveSiteProxy(e.db, ctx, &site), site.SkipSSLVerify, site.TLSPretend)
			if err != nil {
				errMsg := err.Error()
				if strings.Contains(errMsg, "非 XML 内容") || strings.Contains(errMsg, "请求间隔") {
					e.logger.Debug("rss fetch rate-limited, skipping",
						zap.String("subscription", sub.Name),
						zap.String("url", url),
						zap.Error(err))
				} else {
					e.logger.Warn("rss fetch failed",
						zap.String("subscription", sub.Name),
						zap.String("url", url),
						zap.Error(err))
				}
				e.saveFetchLog(ctx, sub.ID, 0, 0, 0, "error", errMsg, 0, 0)
				continue
			}
			events = e.fetcher.ParseItems(feed, sub, &site)
			e.logger.Info("rss parse result",
				zap.String("subscription", sub.Name),
				zap.Int("events", len(events)))
		}

		metrics.RSSTorrentsFetched.WithLabelValues(sub.SiteName).Add(float64(len(events)))

		var torrentEvents []model.TorrentEvent
		newCount := 0

		type detectItem struct {
			event *model.RSSTorrentEvent
			index int
		}
		var detectItems []detectItem
		// §59.368: 本轮 detect 统计（apiMode/无条目时 0/0——健康语义）
		detectCount, detectFailTotal := 0, 0

		for i, event := range events {
			isSeen, seenErr := e.repo.IsSeen(ctx, event.SiteName, event.TorrentID, uintToString(sub.ID))
			if seenErr != nil {
				e.logger.Warn("check seen status failed, skipping torrent",
					zap.String("site", event.SiteName),
					zap.String("torrent", event.TorrentID),
					zap.Error(seenErr),
				)
				continue
			}
			if isSeen {
				e.logger.Debug("torrent already seen, skipping",
					zap.String("site", event.SiteName),
					zap.String("torrent", event.TorrentID))
				metrics.RSSTorrentsFiltered.WithLabelValues(sub.SiteName, "already_seen").Inc()
				continue
			}

			// §59.713 时效门〔IsSeen 后·detect 前——门拦种子永不进探测。
			// 门拦不落 seen〔不膨胀表+每轮纯本地重走零成本〕〕
			if reason := gateRejection(event, gateDays, gateTruncated); reason != "" {
				e.logger.Debug("torrent skipped by publish time gate",
					zap.String("torrent", event.TorrentID),
					zap.String("reason", reason),
					zap.Int("gate_days", gateDays))
				metrics.RSSTorrentsFiltered.WithLabelValues(sub.SiteName, reason).Inc()
				continue
			}

			// §59.713 官种门〔本站官种判定——纯本地先拦省探测〕
			if sub.OfficialOnly {
				if reason := e.officialRejection(ctx, event, site.Name); reason != "" {
					e.logger.Debug("torrent skipped by official-only gate",
						zap.String("torrent", event.TorrentID),
						zap.String("group_check", reason))
					metrics.RSSTorrentsFiltered.WithLabelValues(sub.SiteName, "official_only").Inc()
					continue
				}
			}

			if sub.DiskGuardEnabled && sub.ClientUID != 0 && e.clientProvider != nil {
				if err := e.checkDiskGuard(ctx, sub); err != nil {
					e.logger.Warn("torrent skipped by disk guard",
						zap.String("torrent", event.TorrentID),
						zap.Int64("size", event.Size),
						zap.Error(err))
					metrics.RSSTorrentsFiltered.WithLabelValues(sub.SiteName, "disk_guard").Inc()
					continue
				}
			}

			if sub.DiskBudgetEnabled && sub.ClientUID != 0 && e.clientProvider != nil {
				if err := e.checkDiskBudget(ctx, sub, event.Size); err != nil {
					e.logger.Warn("torrent skipped by disk budget",
						zap.String("torrent", event.TorrentID),
						zap.Int64("size", event.Size),
						zap.Error(err))
					metrics.RSSTorrentsFiltered.WithLabelValues(sub.SiteName, "disk_budget").Inc()
					continue
				}
			}

			detectItems = append(detectItems, detectItem{event: event, index: i})
		}

		if len(detectItems) > 0 && !apiMode {
			const maxConcurrentDetect = 2
			sem := make(chan struct{}, maxConcurrentDetect)
			var wg sync.WaitGroup
			var slowCount int64
			// §59.368: detect 失败计数——落 fetch_log 供订阅状态列反向统计
			// （隐性停摆信号：fetch ok 但 detect 全败 → fail-closed 静默零获取）
			var detectFailures int64

			for _, item := range detectItems {
				wg.Add(1)
				sem <- struct{}{}
				go func(it detectItem) {
					defer wg.Done()
					defer func() { <-sem }()
					t0 := time.Now()
					if !e.detectHRAndDiscount(ctx, it.event, site.Domain) {
						atomic.AddInt64(&detectFailures, 1)
					}
					if dur := time.Since(t0); dur > 2*time.Second {
						atomic.AddInt64(&slowCount, 1)
						e.logger.Warn("detectHRAndDiscount slow",
							zap.String("subscription", sub.Name),
							zap.String("torrent", it.event.TorrentID),
							zap.Duration("duration", dur))
					}
				}(item)
			}
			wg.Wait()
			detectCount = len(detectItems)
			detectFailTotal = int(atomic.LoadInt64(&detectFailures))

			if slowCount > 0 {
				e.logger.Info("detectHRAndDiscount batch summary",
					zap.String("subscription", sub.Name),
					zap.Int("total", len(detectItems)),
					zap.Int64("slow", slowCount))
			}
		} else if len(detectItems) > 0 && apiMode {
			e.logger.Debug("skipping detect for API-mode events",
				zap.String("subscription", sub.Name),
				zap.Int("count", len(detectItems)))
		}

		for _, item := range detectItems {
			event := item.event

			// §59.742: ScrapeFree 门 AssumeFree 补偿——assume-free 站
			// 〔DetectDiscount 不可用形态·设计意图「NONE 视为 Free」〕的
			// NONE 新种放行〔进推送链后 flush/consumer 补偿接管〕。
			if sub.ScrapeFree && !event.IsFree && !siteAssumeFree {
				e.logger.Debug("torrent skipped: not free",
					zap.String("torrent", event.TorrentID),
					zap.Bool("free", event.IsFree))
				metrics.RSSTorrentsFiltered.WithLabelValues(sub.SiteName, "not_free").Inc()
				continue
			}
			if sub.ScrapeFree && !event.IsFree && siteAssumeFree {
				e.logger.Info("assume-free site: NONE torrent admitted",
					zap.String("torrent", event.TorrentID))
			}

			if event.HasHR && e.siteHRStrategy(ctx, sub.SiteName) == "skip" {
				e.logger.Debug("torrent skipped by HR skip strategy",
					zap.String("torrent", event.TorrentID),
					zap.String("site", sub.SiteName))
				metrics.RSSTorrentsFiltered.WithLabelValues(sub.SiteName, "hr_skip").Inc()
				continue
			}

			discountStr := string(event.DiscountLevel)
			if discountStr == "" {
				if event.IsFree {
					discountStr = string(model.DiscountFree)
				} else {
					discountStr = string(model.DiscountNone)
				}
			}

			if len(sub.Conditions) > 0 {
				evalCtx := newEvalCtx(event, discountStr)
				allMatch := true
				for _, cond := range sub.Conditions {
					// §59.718: free 正向跳过〔DryRun 对齐真跑〕·V-1966-01:
					// free=false 不跳过走正常评估（仅收费 legacy 条件生效）
					if shouldSkipFreeCondition(cond) {
						// V-1978 观察项: Warn→Debug（每颗种每条 free=true 各打一条——
						// 免费种多时刷屏）
						e.logger.Debug("free condition skipped: free semantics unified in scrapeFree gate",
							zap.Uint("subscription_id", sub.ID))
						continue
					}
					if !filter.MatchConditionExport(cond, evalCtx) {
						allMatch = false
						break
					}
				}
				if !allMatch {
					e.logger.Debug("torrent skipped by subscription conditions",
						zap.String("torrent", event.TorrentID))
					metrics.RSSTorrentsFiltered.WithLabelValues(sub.SiteName, "subscription_condition").Inc()
					continue
				}
			}

			if e.filterEng != nil && (len(sub.AcceptRuleIDs) > 0 || len(sub.RejectRuleIDs) > 0) {
				evalCtx := newEvalCtx(event, discountStr)
				if len(sub.RejectRuleIDs) > 0 {
					rejectResult, err := e.filterEng.MatchByIDs(ctx, sub.RejectRuleIDs, evalCtx)
					if err != nil {
						e.logger.Warn("reject rule match failed, skipping torrent (fail-closed)",
							zap.String("torrent", event.TorrentID),
							zap.Error(err))
						metrics.RSSTorrentsFiltered.WithLabelValues(sub.SiteName, "reject_rule_error").Inc()
						continue
					} else if rejectResult.Matched {
						e.logger.Debug("torrent rejected by subscription reject rules",
							zap.String("torrent", event.TorrentID),
							zap.String("rule", rejectResult.RuleName))
						metrics.RSSTorrentsFiltered.WithLabelValues(sub.SiteName, "subscription_reject_rule").Inc()
						continue
					}
				}
				if len(sub.AcceptRuleIDs) > 0 {
					acceptResult, err := e.filterEng.MatchByIDs(ctx, sub.AcceptRuleIDs, evalCtx)
					switch {
					case err != nil:
						e.logger.Warn("accept rule match failed, skipping torrent (fail-closed)",
							zap.String("torrent", event.TorrentID),
							zap.Error(err))
						metrics.RSSTorrentsFiltered.WithLabelValues(sub.SiteName, "accept_rule_error").Inc()
						continue
					case !acceptResult.Matched:
						e.logger.Debug("torrent skipped: no accept rule matched",
							zap.String("torrent", event.TorrentID))
						metrics.RSSTorrentsFiltered.WithLabelValues(sub.SiteName, "no_accept_rule").Inc()
						continue
					default:
						if acceptResult.SavePath != "" && sub.SavePath == "" {
							event.Metadata["filter_save_path"] = acceptResult.SavePath
						}
						if acceptResult.Category != "" && sub.Category == "" {
							event.Metadata["filter_category"] = acceptResult.Category
						}
						if acceptResult.Tags != "" && len(sub.Tags) == 0 {
							event.Metadata["filter_tags"] = acceptResult.Tags
						}
					}
				}
			}

			if e.filterEng != nil {
				matchResult, err := e.filterEng.Match(ctx, newEvalCtx(event, discountStr))
				if err != nil {
					e.logger.Warn("global filter match failed, skipping torrent (fail-closed)",
						zap.String("torrent", event.TorrentID),
						zap.Error(err))
					metrics.RSSTorrentsFiltered.WithLabelValues(sub.SiteName, "global_filter_error").Inc()
					continue
				}
				if matchResult.Matched && matchResult.Reject {
					e.logger.Debug("torrent rejected by global exclusion rule",
						zap.String("torrent", event.TorrentID),
						zap.String("rule", matchResult.RuleName))
					metrics.RSSTorrentsFiltered.WithLabelValues(sub.SiteName, "global_rule_reject").Inc()
					continue
				}
			}

			// §59.752/V-1929-01: 自定义正则标题替换恢复（§59.726 误删——
			// 存量启用订阅的标题清洗静默失效）。
			if sub.UseCustomRegex && sub.RegexStr != "" {
				if re, rErr := getOrCompileRegex(sub.RegexStr); rErr != nil {
					e.logger.Warn("invalid custom regex",
						zap.String("subscription", sub.Name),
						zap.String("regex", sub.RegexStr),
						zap.Error(rErr))
				} else {
					event.Title = re.ReplaceAllString(event.Title, sub.ReplaceStr)
				}
			}

			seen := &model.RSSTorrentSeen{
				SiteName:       event.SiteName,
				TorrentID:      event.TorrentID,
				SubscriptionID: uintToString(sub.ID),
				InfoHash:       event.InfoHash,
				IsFakeHash:     isFakeHash(event.InfoHash) || event.InfoHash == "" || len(event.InfoHash) != 40,
				Title:          event.Title,
				Size:           event.Size,
				IsFree:         event.IsFree,
				FreeLevel:      string(event.DiscountLevel),
				Discount:       model.DiscountLevel(discountStr),
				HasHR:          event.HasHR,
				HRSeedTimeH:    event.HRSeedTimeH,
				FreeEndAt:      event.FreeEndAt,
				Status:         "seen",
				SourceCategory: event.Category,
			}
			if err := e.repo.MarkSeen(ctx, seen); err != nil {
				e.logger.Warn("mark seen failed",
					zap.String("torrent", event.TorrentID),
					zap.Error(err))
				continue
			}

			newCount++

			te := model.TorrentEvent{
				SourceID:        uintToString(sub.ID),
				SiteName:        event.SiteName,
				TorrentID:       event.TorrentID,
				Title:           event.Title,
				DownloadURL:     event.DownloadURL,
				Size:            event.Size,
				InfoHash:        event.InfoHash,
				Discount:        model.DiscountNone,
				HasHR:           event.HasHR,
				MatchedRuleName: derefStr(event.MatchedRule),
				Metadata:        event.Metadata,
				Seeders:         event.Seeders,
				Leechers:        event.Leechers,
			}
			if event.DiscountLevel != "" {
				te.Discount = event.DiscountLevel
			} else if event.IsFree {
				te.Discount = model.DiscountFree
			}
			if event.FreeEndAt != nil {
				te.FreeEndAt = event.FreeEndAt
			}
			if event.HasHR {
				te.HRSeedTimeH = event.HRSeedTimeH
				if te.HRSeedTimeH == 0 {
					te.HRSeedTimeH = 72
				}
			}

			if e.needsSideLoading(ctx, event.SiteName, te.InfoHash) {
				te.RequiresSideLoading = true
				te.SideLoadStatus = model.SideLoadPending
				if e.sideLoadMgr != nil {
					if err := e.sideLoadMgr.Enqueue(&te, event.SiteName); err != nil {
						e.logger.Warn("side load enqueue failed, dispatching directly",
							zap.String("site", event.SiteName),
							zap.String("torrent_id", event.TorrentID),
							zap.Error(err))
						torrentEvents = append(torrentEvents, te)
					}
					continue
				}
			}

			torrentEvents = append(torrentEvents, te)

			e.logger.Debug("new torrent from RSS",
				zap.String("subscription", sub.Name),
				zap.String("title", event.Title),
				zap.String("torrentID", event.TorrentID),
				zap.String("matchedRule", derefStr(event.MatchedRule)))
		}

		if sub.Enabled && sub.ClientUID != 0 {
			for i := range torrentEvents {
				ev := &torrentEvents[i]
				isFree := ev.Discount == model.DiscountFree || ev.Discount == model.Discount2xFree || ev.Discount == model.DiscountAssumeFree
				if e.eventBus != nil {
					e.eventBus.Publish(&pusher.PushedEvent{
						ClientUID:      sub.ClientUID,
						SiteName:       ev.SiteName,
						TorrentID:      ev.TorrentID,
						InfoHash:       ev.InfoHash,
						Title:          ev.Title,
						Size:           ev.Size,
						Discount:       ev.Discount,
						HasHR:          ev.HasHR,
						IsFree:         isFree,
						FreeEndAt:      ev.FreeEndAt,
						SubscriptionID: uintToString(sub.ID),
						// §59.752/V-1918-01: 断链同 :420。
						AutoTransfer:       false,
						TransferClientUIDs: nil,
						PushedAt:           time.Now(),
						DownloadURL:        ev.DownloadURL,
						Seeders:            ev.Seeders,
						Leechers:           ev.Leechers,
					})
				}
				// §59.120: 订阅隔离打勾（sub 上下文——原跨订阅污染 B seen 行）
				e.repo.MarkStatus(ctx, uintToString(sub.ID), ev.SiteName, ev.TorrentID, "seen")
			}
		} else if len(torrentEvents) > 0 && e.dispatcher != nil {
			if err := e.dispatcher.Dispatch(ctx, "rss_new", torrentEvents); err != nil {
				e.logger.Warn("dispatch events failed",
					zap.String("subscription", sub.Name),
					zap.Error(err))
			}
		}

		// §59.174: 磁盘守卫 blocked 重推——空间恢复后按当前 feed 重校验免费态再推
		e.retryBlocked(ctx, sub, events)

		if newCount > 0 {
			e.logger.Info("rss fetch completed",
				zap.String("subscription", sub.Name),
				zap.Int("total", len(events)),
				zap.Int("new", newCount),
				zap.Int("dispatched", len(torrentEvents)))
		} else {
			e.logger.Debug("rss fetch completed: no new torrents",
				zap.String("subscription", sub.Name),
				zap.Int("total", len(events)))
		}
		e.saveFetchLog(ctx, sub.ID, len(events), newCount, len(torrentEvents), "ok", "", detectCount, detectFailTotal)
	}
}

func (e *Engine) saveFetchLog(ctx context.Context, subID uint, total, newCount, dispatched int, status, errMsg string, detectCount, detectFailures int) {
	log := &model.RSSFetchLog{
		SubscriptionID: fmt.Sprintf("%d", subID),
		Total:          total,
		NewCount:       newCount,
		Dispatched:     dispatched,
		Status:         status,
		ErrorMsg:       errMsg,
		DetectCount:    detectCount,
		DetectFailures: detectFailures,
	}
	if err := e.db.WithContext(ctx).Create(log).Error; err != nil {
		e.logger.Debug("save fetch log failed", zap.Error(err))
	}
}

func derefStr(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

func newEvalCtx(event *model.RSSTorrentEvent, discountStr string) *filter.EvalContext {
	return &filter.EvalContext{
		Title:         event.Title,
		Size:          event.Size,
		SiteName:      event.SiteName,
		Free:          event.IsFree,
		DiscountLevel: discountStr,
		Uploader:      event.Uploader,
		Category:      event.Category,
		Tags:          event.Tags,
	}
}

// ValidFetchCron §59.712: cron 写入口校验〔robfig 5 域完整语义——格式
// 错误拒绝保存·合法定点/范围/列表/步进全放行。翻转 §59.659 V-04 的
// 方言限制集（「0 8 * * *」每日定点从拒→放·引擎严格按配置执行）〕。
func ValidFetchCron(cronExpr string) bool {
	if strings.TrimSpace(cronExpr) == "" {
		return true
	}
	_, _, err := cron5.ParseCron5(cronExpr)
	return err == nil
}

func uintToString(n uint) string {
	return fmt.Sprintf("%d", n)
}

// perTorrentDetectTimeout 逐种探测超时预算。
// §59.669 支线（243 朋友站案·2026-12-10）：8s → 15s——243 → keepfrds
// 实测详情页响应 3-10s 波动（CDN 路由/站方限速），8s 预算临界导致
// blocked retry 循环（DetectHRAndDiscount 每轮超时 → §59.321 保守
// keep blocked）。15s 覆盖慢站 P99·快站不受影响（成功即返回零等待）。
const perTorrentDetectTimeout = 15 * time.Second

// detectHRAndDiscount 逐种站点检测 HR/折扣/SL（写回 event + 缓存）。
// §59.212: 返回 detected——false=检测不可得（适配器/配置/接口失败，
// event 保持零值），true=检测完成（含确认无折扣）。
func (e *Engine) detectHRAndDiscount(ctx context.Context, event *model.RSSTorrentEvent, siteName string) bool {
	if e.siteProvider == nil || event.TorrentID == "" {
		return false
	}

	cacheKey := siteName + ":" + event.TorrentID
	if cached, ok := e.detectCache.Load(cacheKey); ok {
		entry := cached.(*detectCacheEntry)
		// §59.729: 失败负缓存——退避期内同 tid 零重访〔无限重试根修〕。
		if entry.failedDetect {
			if time.Since(entry.cachedAt) < entry.failBackoff {
				return false
			}
			e.detectCache.Delete(cacheKey)
			// 退避期满回落重试（网络瞬态自愈通道）
		} else if time.Since(entry.cachedAt) < detectCacheTTL {
			event.HasHR = entry.hasHR
			event.HRSeedTimeH = entry.hrSeedTimeH
			event.DiscountLevel = entry.discountLevel
			event.IsFree = entry.isFree
			event.FreeEndAt = entry.freeEndAt
			event.Seeders = entry.seeders
			event.Leechers = entry.leechers
			return true
		} else {
			e.detectCache.Delete(cacheKey)
		}
	}

	// §59.456: RSS 内优惠证据短路（PeerGo 系 feed description 自带
	// 站方权威优惠数据——fetcher 提取；命中即填终态不拉详情页：
	// 肉丝等 SPA 站详情页检测器必 fail，feed 是唯一可靠源。
	// HR 信息 feed 不携带——保持默认 false（PeerGo 站方无 HR 规则记载）。
	if lv, ok := event.Metadata["rss_discount_level"].(string); ok && lv != "" {
		event.DiscountLevel = model.DiscountLevel(lv)
		event.IsFree = event.DiscountLevel == model.DiscountFree ||
			event.DiscountLevel == model.Discount2xFree
		if endStr, ok2 := event.Metadata["rss_free_end"].(string); ok2 && endStr != "" {
			if t, err := time.Parse(time.RFC3339, endStr); err == nil {
				event.FreeEndAt = &t
			}
		}
		e.detectCache.Store(cacheKey, &detectCacheEntry{
			hasHR:         false,
			hrSeedTimeH:   0,
			discountLevel: event.DiscountLevel,
			isFree:        event.IsFree,
			freeEndAt:     event.FreeEndAt,
			cachedAt:      time.Now(),
		})
		return true
	}

	detectCtx, detectCancel := context.WithTimeout(ctx, perTorrentDetectTimeout)
	defer detectCancel()

	adapter, err := e.siteProvider.GetAdapter(detectCtx, siteName)
	if err != nil {
		e.logger.Warn("failed to get adapter, skipping HR/discount check", zap.String("site", siteName), zap.Error(err))
		return false
	}

	config, err := e.siteProvider.GetSiteConfig(detectCtx, siteName)
	if err != nil {
		e.logger.Warn("failed to get site config, skipping HR/discount check", zap.String("site", siteName), zap.Error(err))
		return false
	}

	// §55.19 根本修复：优先尝试 CombinedHRDiscountSLDetector（顺便提取 SL，避免评分重复抓详情页）
	if slDetector, ok := adapter.(model.CombinedHRDiscountSLDetector); ok {
		hrResult, discResult, slResult, err := slDetector.DetectHRDiscountAndSL(detectCtx, config, event.TorrentID)
		if err != nil {
			e.logger.Debug("combined SL detect failed", zap.String("site", siteName), zap.String("torrent", event.TorrentID), zap.Error(err))
			// §59.729: 失败负缓存（分级退避——无限重试根修）
			e.storeDetectFailure(cacheKey, err)
			return false
		}
		if hrResult != nil {
			event.HasHR = hrResult.HasHR
			if event.HasHR {
				event.HRSeedTimeH = hrResult.SeedTimeH
				if event.HRSeedTimeH == 0 {
					event.HRSeedTimeH = 72
				}
			}
		}
		if discResult != nil && discResult.Level != model.DiscountNone {
			event.DiscountLevel = discResult.Level
			// §59.718: IsFree 收紧 {FREE, 2xFree}——2x50 排除〔半价≠免费〕
			event.IsFree = discResult.Level == model.DiscountFree ||
				discResult.Level == model.Discount2xFree
			if discResult.FreeEndAt != nil {
				event.FreeEndAt = discResult.FreeEndAt
			}
		}
		if slResult != nil {
			event.Seeders = slResult.Seeders
			event.Leechers = slResult.Leechers
		}
		e.detectCache.Store(cacheKey, &detectCacheEntry{
			hasHR:         event.HasHR,
			hrSeedTimeH:   event.HRSeedTimeH,
			discountLevel: event.DiscountLevel,
			isFree:        event.IsFree,
			freeEndAt:     event.FreeEndAt,
			seeders:       event.Seeders,
			leechers:      event.Leechers,
			cachedAt:      time.Now(),
		})
		return true
	}

	if combined, ok := adapter.(model.CombinedHRDiscountDetector); ok {
		hrResult, discResult, err := combined.DetectHRAndDiscount(detectCtx, config, event.TorrentID)
		if err != nil {
			e.logger.Debug("combined detect failed", zap.String("site", siteName), zap.String("torrent", event.TorrentID), zap.Error(err))
			// §59.729: 失败负缓存（分级退避——无限重试根修）
			e.storeDetectFailure(cacheKey, err)
			return false
		}
		if hrResult != nil {
			event.HasHR = hrResult.HasHR
			if event.HasHR {
				event.HRSeedTimeH = hrResult.SeedTimeH
				if event.HRSeedTimeH == 0 {
					event.HRSeedTimeH = 72
				}
			}
		}
		if discResult != nil && discResult.Level != model.DiscountNone {
			event.DiscountLevel = discResult.Level
			// §59.718: IsFree 收紧 {FREE, 2xFree}——2x50 排除〔半价≠免费〕
			event.IsFree = discResult.Level == model.DiscountFree ||
				discResult.Level == model.Discount2xFree
			if discResult.FreeEndAt != nil {
				event.FreeEndAt = discResult.FreeEndAt
			}
		}
		e.detectCache.Store(cacheKey, &detectCacheEntry{
			hasHR:         event.HasHR,
			hrSeedTimeH:   event.HRSeedTimeH,
			discountLevel: event.DiscountLevel,
			isFree:        event.IsFree,
			freeEndAt:     event.FreeEndAt,
			seeders:       event.Seeders,
			leechers:      event.Leechers,
			cachedAt:      time.Now(),
		})
		return true
	}

	type hrOut struct {
		result *model.HRResult
		err    error
	}
	type discOut struct {
		result *model.DiscountResult
		err    error
	}

	hrCh := make(chan hrOut, 1)
	discCh := make(chan discOut, 1)

	go func() {
		r, err := adapter.DetectHR(detectCtx, config, event.TorrentID)
		hrCh <- hrOut{result: r, err: err}
	}()

	go func() {
		r, err := adapter.DetectDiscount(detectCtx, config, event.TorrentID)
		discCh <- discOut{result: r, err: err}
	}()

	hr := <-hrCh
	if hr.err == nil && hr.result != nil {
		event.HasHR = hr.result.HasHR
		if event.HasHR {
			event.HRSeedTimeH = hr.result.SeedTimeH
			if event.HRSeedTimeH == 0 {
				event.HRSeedTimeH = 72
			}
		}
	} else if hr.err != nil {
		e.logger.Debug("detect HR failed", zap.String("site", siteName), zap.String("torrent", event.TorrentID), zap.Error(hr.err))
	}

	disc := <-discCh
	detected := disc.err == nil
	if disc.err == nil && disc.result != nil && disc.result.Level != model.DiscountNone {
		event.DiscountLevel = disc.result.Level
		// §59.718: IsFree 收紧 {FREE, 2xFree}——2x50 排除〔半价≠免费〕
		event.IsFree = disc.result.Level == model.DiscountFree ||
			disc.result.Level == model.Discount2xFree
		if disc.result.FreeEndAt != nil {
			event.FreeEndAt = disc.result.FreeEndAt
		}
	}

	// §59.729: fallback 双探测失败——负缓存（分级退避：disc 是 detect 主判据）
	if disc.err != nil {
		e.storeDetectFailure(cacheKey, disc.err)
		return false
	}

	e.detectCache.Store(cacheKey, &detectCacheEntry{
		hasHR:         event.HasHR,
		hrSeedTimeH:   event.HRSeedTimeH,
		discountLevel: event.DiscountLevel,
		isFree:        event.IsFree,
		freeEndAt:     event.FreeEndAt,
		seeders:       event.Seeders,
		leechers:      event.Leechers,
		cachedAt:      time.Now(),
	})
	return detected
}

func (e *Engine) ExpireDiskBudget() {
	if e.diskBudget != nil {
		e.diskBudget.Expire()
	}
}

// ExpireDetectCache §59.733: detectCache 全局淘汰——周期清扫〔1h cron〕。
// 删除「成功条目 TTL 过期」+「失败条目退避期满」——feed 消失种的孤儿
// 失败条目被回收〔原删除只在 Load 时触发·feed 滚走的种永不再 Load→
// 永留 sync.Map 只增不减〕。期满删除语义与 Load 路径一致。
// 返回删除数〔调用方日志可观测〕。
func (e *Engine) ExpireDetectCache() int {
	removed := 0
	e.detectCache.Range(func(key, value any) bool {
		entry, ok := value.(*detectCacheEntry)
		if !ok {
			e.detectCache.Delete(key)
			removed++
			return true
		}
		if entry.failedDetect {
			if time.Since(entry.cachedAt) >= entry.failBackoff {
				e.detectCache.Delete(key)
				removed++
			}
		} else if time.Since(entry.cachedAt) >= detectCacheTTL {
			e.detectCache.Delete(key)
			removed++
		}
		return true
	})
	return removed
}

// shouldSkipFreeCondition V-1976-02: 引擎条件循环的 free 跳过判定单点——
// 抽出供引擎与测试共用〔原测试复刻循环体属锚空转——回退修复不报警〕。
// true=正向免费语义归一 scrapeFree 跳过；false=仅收费走正常评估。
func shouldSkipFreeCondition(cond model.RuleCondition) bool {
	// V-1979-03: compareType 约束 equals——非 equals 的 free 条件
	// （如 not_equals true 语义仅收费）走正常评估不跳过〔防漏筛〕
	return cond.Key == "free" && cond.CompareType == model.CompareEquals && isFreeTrueValue(cond.Value)
}

// isFreeTrueValue V-1966-01: free 条件的 value 是否正向〔true/是——统一
// 由 ScrapeFree 承载〕。false/其余〔仅收费〕走正常评估。大小写不敏感。
func isFreeTrueValue(value string) bool {
	v := strings.ToLower(strings.TrimSpace(value))
	// V-1978 观察项: 纳入 "1"（历史数据可能存的数字形态——防误判
	// free=false 误拒免费种）
	return v == "true" || v == "是" || v == "yes" || v == "1"
}
