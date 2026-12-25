package api

import (
	"context"
	"net/http"

	"github.com/ranfish/pt-forward/internal/adapter"
	"github.com/ranfish/pt-forward/internal/auth"
	"github.com/ranfish/pt-forward/internal/blocklist"
	"github.com/ranfish/pt-forward/internal/client"
	"github.com/ranfish/pt-forward/internal/compliance"
	"github.com/ranfish/pt-forward/internal/coverage"
	"github.com/ranfish/pt-forward/internal/filter"
	"github.com/ranfish/pt-forward/internal/imagehost"
	"github.com/ranfish/pt-forward/internal/metadata"
	"github.com/ranfish/pt-forward/internal/middleware"
	"github.com/ranfish/pt-forward/internal/model"
	"github.com/ranfish/pt-forward/internal/notification"
	"github.com/ranfish/pt-forward/internal/orphan"
	"github.com/ranfish/pt-forward/internal/publish"
	"github.com/ranfish/pt-forward/internal/reseed"
	"github.com/ranfish/pt-forward/internal/rss"
	"github.com/ranfish/pt-forward/internal/scheduler"
	"github.com/ranfish/pt-forward/internal/seeding"
	"github.com/ranfish/pt-forward/internal/setting"
	"github.com/ranfish/pt-forward/internal/site"
	"go.uber.org/zap"
	"gorm.io/gorm"
)

type Router struct {
	authHandler            *AuthHandler
	clientHandler          *ClientHandler
	siteHandler            *SiteHandler
	rssHandler             *RSSHandler
	filterHandler          *FilterHandler
	notifyHandler          *NotifyHandler
	cookiecloudServer      http.Handler
	settingsHandler        *SettingsHandler
	seedingHandler         *SeedingHandler
	deleteRuleHandler      *DeleteRuleHandler
	ruleTaskHandler        *RuleTaskHandler
	autoPublishHandler     *AutoPublishHandler
	reseedHandler          *ReseedHandler
	publishHandler         *PublishHandler
	manualForwardHandler   *ManualForwardHandler
	publishTorrentsHandler *PublishTorrentsHandler
	formConfigHandler      *FormConfigHandler
	complianceHandler      *ComplianceHandler
	dashboardHandler       *DashboardHandler
	systemHandler          *SystemHandler
	iyuuHandler            *IYUUHandler
	fingerprintHandler     *FingerprintHandler
	cookiecloudHandler     *CookieCloudHandler
	ptgenHandler           *PTGenHandler
	schedulerHandler       *SchedulerHandler
	// §59.792: TR 黑名单服务（静态文件端点+开关指令）。
	blocklistSvc          *blocklist.Service
	publicBaseURL         string
	supportedSitesHandler *SupportedSitesHandler
	downloadHandler       *DownloadHandler
	publishLimitHandler   *PublishLimitHandler
	imageHostHandler      *ImageHostHandler
	metadataHandler       *MetadataHandler
	sseLogHandler         *SSELogHandler
	sseNotifyHandler      *SSENotifyHandler
	orphanHandler         *OrphanHandler
	debugSiteProvider     *site.Provider
	logBroadcaster        *LogBroadcaster
	torrentExportHandler  *TorrentExportHandler
	wsHandler             *WSHandler
	hub                   *Hub
	authManager           *auth.AuthManager
	logger                *zap.Logger
	corsMW                func(http.Handler) http.Handler
	recoveryMW            func(http.Handler) http.Handler
	secMW                 func(http.Handler) http.Handler
	authMW                func(http.Handler) http.Handler
	rateLimitMW           func(http.Handler) http.Handler
	publicRateLimitMW     func(http.Handler) http.Handler
	rateLimitCfg          middleware.RateLimitConfigFunc
}

func NewRouter(ctx context.Context, authManager *auth.AuthManager, db *gorm.DB, rssEngine *rss.Engine, notifyService *notification.Service, reseedEngine *reseed.Engine, publishPipeline *publish.Pipeline, seedingEngine *seeding.Engine, clientMgr *client.Manager, taskRegistry *scheduler.Registry, iyuuSvc IYUUQueryService, appVersion string, hub *Hub, imageHostMgr *imagehost.Manager, logBroadcaster *LogBroadcaster, logger *zap.Logger) *Router {
	if ctx == nil { // 附录A §2.5 边界防御
		ctx = context.Background()
	}
	siteRepo := site.NewRepository(db)
	rssRepo := rss.NewRepository(db)
	filterRepo := filter.NewRepository(db)
	filterEng := filter.NewEngine(filterRepo, logger)
	notifyRepo := notification.NewRepository(db)
	// 审计 50 刀4（D-4·U-P1-9）：通知流广播器——router 内部构造+注入
	// notifyService（接线单点·零 NewRouter 签名变化）。
	notifyBroadcaster := notification.NewNotificationBroadcaster()
	notifyService.SetBroadcaster(notifyBroadcaster)
	settingsRepo := setting.NewRepository(db)
	if hub == nil {
		hub = NewHub()
	}
	var dashChecker clientOnlineChecker
	if clientMgr != nil {
		dashChecker = clientMgr
	}
	adapterFactory := adapter.NewFactory(logger, nil) // router 内部用于 StatsSync，不需要 Engine
	siteHandler := NewSiteHandler(siteRepo, logger, db)
	siteHandler.SetStatsSync(site.NewStatsSyncService(ctx, db, adapterFactory, logger))
	var clientMgrIface ClientManager
	if clientMgr != nil {
		clientMgrIface = clientMgr
	}
	dashHandler := NewDashboardHandler(db, logger, appVersion, dashChecker)
	sysHandler := NewSystemHandler(appVersion, db, clientMgr, logger)
	// §59.759 刀E: 通知服务注入（auto_update handler 的 stale/回滚/黑名单通知）。
	sysHandler.SetNotifyService(notifyService)

	// §59.710: 种子导出——TrackerResolver〔独立实例·BuildIndex 启动时〕
	// + TorrentExporter〔siteProvider 后注入——SetSiteProvider 注入链〕
	// + handler。RecoverOrphans: 重启孤儿任务显性恢复。
	torrentExportRes := reseed.NewTrackerSiteResolver()
	var siteRecs []model.Site
	if err := db.Where("enabled = ?", true).Find(&siteRecs).Error; err == nil {
		sitePtrs := make([]*model.Site, len(siteRecs))
		for i := range siteRecs {
			sitePtrs[i] = &siteRecs[i]
		}
		torrentExportRes.BuildIndex(sitePtrs)
	}
	torrentExporter := NewTorrentExporter(db, clientMgr, torrentExportRes, nil, logger)
	torrentExporter.RecoverOrphans()
	torrentExportHandler := NewTorrentExportHandler(torrentExporter, logger)
	if seedingEngine != nil {
		dashHandler.SetSeedingEngine(seedingEngine)
		sysHandler.SetSeedingEngine(seedingEngine)
	}
	manualForwardHandler := NewManualForwardHandler(ctx, db, logger)
	if seedingEngine != nil {
		manualForwardHandler.SetSeedingCache(seedingEngine)
	}
	rt := &Router{
		authHandler:            NewAuthHandler(authManager),
		clientHandler:          NewClientHandler(db, logger, clientMgrIface),
		siteHandler:            siteHandler,
		rssHandler:             NewRSSHandler(rssRepo, rssEngine, db, logger),
		filterHandler:          NewFilterHandler(filterRepo, filterEng, db, logger),
		notifyHandler:          NewNotifyHandler(notifyRepo, notifyService, logger),
		settingsHandler:        NewSettingsHandler(settingsRepo, logger),
		seedingHandler:         NewSeedingHandler(db, logger, seedingEngine),
		deleteRuleHandler:      NewDeleteRuleHandler(db, logger, clientMgrIface),
		ruleTaskHandler:        NewRuleTaskHandler(db, logger),
		autoPublishHandler:     NewAutoPublishHandler(db, logger),
		reseedHandler:          NewReseedHandler(reseedEngine, logger),
		publishHandler:         NewPublishHandler(publishPipeline, logger, db),
		manualForwardHandler:   manualForwardHandler,
		publishTorrentsHandler: NewPublishTorrentsHandler(ctx, db, logger, publishPipeline),
		formConfigHandler:      NewFormConfigHandler(db),
		complianceHandler:      NewComplianceHandler(db, logger), publishLimitHandler: NewPublishLimitHandler(db, logger),
		imageHostHandler:      NewImageHostHandler(imageHostMgr, settingsRepo, logger),
		metadataHandler:       NewMetadataHandler(db, logger),
		logBroadcaster:        logBroadcaster,
		torrentExportHandler:  torrentExportHandler,
		sseLogHandler:         NewSSELogHandler(logBroadcaster, logger),
		sseNotifyHandler:      NewSSENotifyHandler(notifyBroadcaster, logger),
		dashboardHandler:      dashHandler,
		systemHandler:         sysHandler,
		iyuuHandler:           NewIYUUHandler(db, logger, iyuuSvc),
		fingerprintHandler:    NewFingerprintHandler(db, logger),
		cookiecloudHandler:    NewCookieCloudHandler(db, logger),
		ptgenHandler:          NewPTGenHandler(db, logger, settingsRepo),
		schedulerHandler:      NewSchedulerHandler(taskRegistry, db, logger),
		supportedSitesHandler: NewSupportedSitesHandler(logger),
		downloadHandler:       NewDownloadHandler(db, clientMgr, logger),
		wsHandler:             NewWSHandler(hub, authManager, nil),
		hub:                   hub,
		authManager:           authManager,
		logger:                logger,
	}
	rt.publishTorrentsHandler.SetReseedEngine(reseedEngine)
	// §59.281: OTA 任务门控接线——批量获取/发布活跃态（os.Exit 前防腰斩）
	sysHandler.SetBusyChecker(func() string {
		if b := rt.publishTorrentsHandler; b != nil {
			if desc := b.BusyTaskDesc(); desc != "" {
				return desc
			}
		}
		return ""
	})
	return rt
}

func (rt *Router) Register(mux *http.ServeMux, corsOrigins []string, rateLimitEnabled bool, rateLimitGlobal int) {
	rt.RegisterWithEndpointLimits(mux, corsOrigins, rateLimitEnabled, rateLimitGlobal, 0, 0)
}

func (rt *Router) Start(_ context.Context) {}

func (rt *Router) Stop() {}

// SystemHandler §59.759 刀E: 暴露给 main——auto_update scheduler 任务注册
// 消费（AutoUpdateTask 方法；Lifecycle 暴露同模式）。
func (rt *Router) SystemHandler() *SystemHandler { return rt.systemHandler }

// SetRateLimitConfig 注入动态限流配置回调（§56.36 热更新）。
// 必须在 Register 之前调用。
func (rt *Router) SetRateLimitConfig(cfg middleware.RateLimitConfigFunc) {
	rt.rateLimitCfg = cfg
}

// SetupManualForward 注入手动转发向导所需的依赖
func (rt *Router) SetupManualForward(pipeline *publish.Pipeline, siteProvider *site.Provider, clientMgr *client.Manager, declFilter *publish.DeclarationFilter, bdinfoScanner *publish.BDInfoScanner, metadataFetcher *metadata.Fetcher, coverageSvc *coverage.Service, sourceDetector *publish.SourceSiteDetector, complianceChecker *compliance.Checker, imageHostMgr *imagehost.Manager) {
	rt.manualForwardHandler.SetPipeline(pipeline)
	rt.manualForwardHandler.SetSiteManager(siteProvider)
	rt.manualForwardHandler.SetClientProvider(clientMgr)
	rt.manualForwardHandler.SetDeclarationFilter(declFilter)
	rt.manualForwardHandler.SetBDInfoScanner(bdinfoScanner)
	if metadataFetcher != nil {
		rt.manualForwardHandler.SetMetadataFetcher(metadataFetcher)
	}
	if coverageSvc != nil {
		rt.manualForwardHandler.SetCoverageService(coverageSvc)
	}
	if sourceDetector != nil {
		rt.manualForwardHandler.SetSourceDetector(sourceDetector)
	}
	if complianceChecker != nil {
		rt.manualForwardHandler.SetComplianceChecker(complianceChecker)
	}
	if imageHostMgr != nil {
		rt.manualForwardHandler.SetImageHostManager(imageHostMgr)
	}
	rt.publishTorrentsHandler.SetClientProvider(clientMgr)
	rt.publishTorrentsHandler.SetSiteProvider(siteProvider)
	// §59.38: 观察期定时清理（日级，7 天滞后期；ctx 自管理，进程退出即止）
	rt.publishTorrentsHandler.StartObservingCleanup()
	rt.publishTorrentsHandler.SetDeclarationFilter(declFilter)
	if metadataFetcher != nil {
		rt.publishTorrentsHandler.SetMetadataFetcher(metadataFetcher)
		// §59.341 ②（方案 a）: Fetcher 的 IYUU 候选循环接入 PTGen 可行性
		// 判定（与 handler 簇循环同函数——装配点单点注入）。
		metadataFetcher.PTGenViable = rt.publishTorrentsHandler.ptgenViable
		// §59.542 刀3 补: 获取链声明过滤装配——FetchAndStore 直落库路径的
		// statement 回流剥除（与发布 handler 3105 同源词表·单点注入）。
		metadataFetcher.DeclFilter = rt.publishTorrentsHandler.filterStatementForFetch
	}
	if complianceChecker != nil {
		rt.publishTorrentsHandler.SetComplianceChecker(complianceChecker)
	}
	if pipeline != nil {
		rt.publishTorrentsHandler.SetSeedPipeline(pipeline)
		// §59.53: 采集链截图策略
		rt.publishTorrentsHandler.SetScreenshotStrategyRunner(pipeline)
		// §59.42: PTGen 海报 fallback 链
		rt.publishTorrentsHandler.SetPTGenAnalyzer(pipeline)
	}
}

// SetSubtitleFilter §59.746: 副标题过滤注入（rules UI+backfill 消费——
// 与 Fetcher 内部实例同 settings 源·无状态多实例安全）。
func (rt *Router) SetSubtitleFilter(f *metadata.SubtitleFilter) {
	rt.publishTorrentsHandler.SetSubtitleFilter(f)
}

// SetScreenshotCacheDays §59.63: 截图链接缓存观察期（天，<=0 关闭）——批量链与手动链同配。
func (rt *Router) SetScreenshotCacheDays(days int) {
	rt.publishTorrentsHandler.SetScreenshotCacheDays(days)
	if rt.manualForwardHandler != nil {
		rt.manualForwardHandler.SetScreenshotCacheDays(days)
	}
}

func (rt *Router) SetCookieCloudServer(srv http.Handler) {
	rt.cookiecloudServer = srv
}

func (rt *Router) SetupOrphan(scanner *orphan.Scanner, recovery *orphan.Recovery, db *gorm.DB) {
	rt.orphanHandler = NewOrphanHandler(scanner, recovery, db, rt.authManager, rt.logger)
}

func (rt *Router) SetupDebug(siteProvider *site.Provider) {
	rt.debugSiteProvider = siteProvider
}

// SetupCompliance §56.39: 注入 compliance.Checker（用于 CRUD 后 InvalidateCache）。
func (rt *Router) SetupCompliance(checker *compliance.Checker) {
	if rt.complianceHandler != nil && checker != nil {
		rt.complianceHandler.SetChecker(checker)
	}
}

// PublishTorrents §59.539: handler 暴露（main 注册禁转复检 cron 用）。
func (rt *Router) PublishTorrents() *PublishTorrentsHandler { return rt.publishTorrentsHandler }

// ManualForward §59.605 刀3f: 手动链物化重算桥装配入口（main 注入用）。
func (rt *Router) ManualForward() *ManualForwardHandler { return rt.manualForwardHandler }

func (rt *Router) SetupPublishTorrents(coverageSvc *coverage.Service, clientMgr *client.Manager, sourceDetector *publish.SourceSiteDetector) {
	rt.publishTorrentsHandler.SetCoverageService(coverageSvc)
	rt.publishTorrentsHandler.SetClientProvider(clientMgr)
	rt.publishTorrentsHandler.SetSourceDetector(sourceDetector)
	rt.siteHandler.SetSourceDetector(sourceDetector)
	// §59.598 钩②: metadataHandler 审核→重算物化状态回调（闭包注入——
	// §59.577 SetGroupKindChecker 先例·handler 间无直接依赖）
	rt.metadataHandler.SetOnMetaChanged(func(ctx context.Context, infoHashes []string) {
		if err := rt.publishTorrentsHandler.reclassifySnapshots(ctx, "hash IN ?", infoHashes); err != nil {
			rt.publishTorrentsHandler.logger.Warn("reclassify after metadata review failed", zap.Error(err))
		}
	})
}

// SetBDInfoQueue §59.319 P1: 注入原盘扫描队列+识别器（main 装配，
// onBDInfoScanDone 落库回调在 Set 内注册）。
func (rt *Router) SetBDInfoQueue(q *publish.BDInfoScanQueue, s *publish.BDInfoScanner) {
	rt.publishTorrentsHandler.SetBDInfoQueue(q, s)
	rt.manualForwardHandler.SetBDInfoScanner(s)
	rt.manualForwardHandler.SetBDInfoQueue(q)
}

// SetIyuuCoverageSync §59.535 刀3: main 注入调度同步闭包（iyuu 配置保存后
// 立即生效）。
func (rt *Router) SetIyuuCoverageSync(fn func()) {
	rt.iyuuHandler.SetCoverageScheduleSync(fn)
}

func (rt *Router) SetSiteProvider(p interface {
	GetAdapter(ctx context.Context, domain string) (model.SiteAdapter, error)
	GetSiteConfig(ctx context.Context, domain string) (*model.SiteConfig, error)
	InvalidateAdapter(keys ...string)
}) {
	rt.siteHandler.SetProvider(p)
	// §59.710: 导出服务的 siteProvider 同步注入〔L2 归属站重拉依赖〕
	if h := rt.torrentExportHandler; h != nil && h.exporter != nil {
		h.exporter.SetSiteProvider(p)
	}
}

func (rt *Router) SetConfigEventBus(bus *rss.ConfigEventBus) {
	rt.settingsHandler.SetConfigEventBus(bus)
}

func (rt *Router) RegisterWithEndpointLimits(mux *http.ServeMux, corsOrigins []string, rateLimitEnabled bool, rateLimitGlobal, rateLimitWrite, rateLimitDownload int) {
	rt.corsMW = middleware.CORS(corsOrigins)
	rt.recoveryMW = middleware.Recovery(rt.logger)
	rt.secMW = middleware.SecurityHeaders
	rt.authMW = middleware.JWTAuth(rt.authManager)

	if rateLimitEnabled && rateLimitGlobal > 0 {
		defaultGlobal := rateLimitGlobal
		if defaultGlobal <= 0 {
			defaultGlobal = 600
		}
		// §56.36: DynamicRateLimit 热更新——修改 system_settings 后立即生效
		if rt.rateLimitCfg != nil {
			rt.rateLimitMW = middleware.DynamicRateLimit(rt.rateLimitCfg, defaultGlobal, 60)
		} else {
			rt.rateLimitMW = middleware.RateLimit(defaultGlobal, 60)
		}
	} else {
		rt.rateLimitMW = func(next http.Handler) http.Handler { return next }
	}

	var publicRateLimitMW func(http.Handler) http.Handler
	if rateLimitEnabled {
		publicRL := rateLimitGlobal
		if publicRL <= 0 || publicRL > 30 {
			publicRL = 30
		}
		publicRateLimitMW = middleware.RateLimit(publicRL, 60)
	} else {
		publicRateLimitMW = func(next http.Handler) http.Handler { return next }
	}
	rt.publicRateLimitMW = publicRateLimitMW

	var writeLimitMW func(http.Handler) http.Handler
	if rateLimitEnabled && rateLimitWrite > 0 {
		writeLimitMW = middleware.RateLimit(rateLimitWrite, 60)
	} else {
		writeLimitMW = rt.rateLimitMW
	}

	var downloadLimitMW func(http.Handler) http.Handler
	if rateLimitEnabled && rateLimitDownload > 0 {
		downloadLimitMW = middleware.RateLimit(rateLimitDownload, 60)
	} else {
		downloadLimitMW = rt.rateLimitMW
	}

	rt.wsHandler = NewWSHandler(rt.hub, rt.authManager, corsOrigins)

	mux.HandleFunc("/api/v1/ws", rt.wsHandler.ServeHTTP)

	mux.HandleFunc("/api/v1/auth/login", rt.public(rt.authHandler.HandleLogin))
	mux.HandleFunc("/api/v1/auth/setup", rt.public(rt.authHandler.HandleSetup))
	mux.HandleFunc("/api/v1/auth/status", rt.public(rt.authHandler.HandleStatus))
	mux.HandleFunc("/api/v1/auth/refresh", rt.public(rt.authHandler.HandleRefresh))
	mux.HandleFunc("/api/v1/system/ping", rt.public(rt.systemHandler.HandlePing))

	mux.Handle("/api/v1/auth/password", rt.protected(rt.authHandler.HandlePassword))
	mux.Handle("/api/v1/auth/profile", rt.protected(rt.authHandler.HandleProfile))

	dlHandler := rt.chain(downloadLimitMW, rt.clientHandler.ServeHTTP)
	mux.Handle("/api/v1/downloaders", dlHandler)
	mux.Handle("/api/v1/downloaders/", dlHandler)

	// §59.710: 种子导出〔构造期注入——Register 注册 route·标准 chain
	// 含 auth/CORS/限流/MaxBodySize——与 siteHandler/rssHandler 同款〕
	if rt.torrentExportHandler != nil {
		exportHandler := rt.chain(rt.rateLimitMW, rt.torrentExportHandler.ServeHTTP)
		mux.Handle("/api/v1/torrents/export", exportHandler)
		mux.Handle("/api/v1/torrents/export/", exportHandler)
	}

	publishTargetHandler := rt.chain(rt.rateLimitMW, rt.clientHandler.handlePublishTargets)
	mux.Handle("/api/v1/downloaders/publish-targets", publishTargetHandler)

	siteHandler := rt.chain(rt.rateLimitMW, rt.siteHandler.ServeHTTP)
	mux.Handle("/api/v1/sites", siteHandler)
	mux.Handle("/api/v1/sites/", siteHandler)

	freezeStatusHandler := rt.chain(rt.rateLimitMW, rt.siteHandler.handleFreezeStatus)
	// §59.792: TR 黑名单静态端点（无条件挂载——handler 运行时判
	// svc nil → 404〔SetBlocklistService 注入后可服务——构造期注入
	// 时序晚于本方法〕〕。
	mux.Handle("/api/v1/public/blocklist.gz", publicRateLimitMW(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if rt.blocklistSvc == nil {
			http.NotFound(w, r)
			return
		}
		rt.blocklistSvc.ServeFile(w, r)
	})))
	mux.Handle("/api/v1/httpclient/freeze-status", freezeStatusHandler)

	circuitStatusHandler := rt.chain(rt.rateLimitMW, rt.siteHandler.handleCircuitStatus)
	mux.Handle("/api/v1/httpclient/circuit-status", circuitStatusHandler)

	exclusionHandler := rt.chain(rt.rateLimitMW, rt.siteHandler.handleExclusions)
	mux.Handle("/api/v1/publish/exclusions", exclusionHandler)

	complianceHandler := rt.chain(rt.rateLimitMW, rt.complianceHandler.ServeHTTP)
	mux.Handle("/api/v1/compliance/rules", complianceHandler)
	mux.Handle("/api/v1/compliance/rules/", complianceHandler)
	mux.Handle("/api/v1/compliance/test", complianceHandler)

	publishLimitHandler := rt.chain(rt.rateLimitMW, rt.publishLimitHandler.ServeHTTP)
	mux.Handle("/api/v1/publish/limits", publishLimitHandler)
	mux.Handle("/api/v1/publish/limits/", publishLimitHandler)

	// §59.678 审计80 V-01：图床设置=高副作用写链（凭据写入+默认切换
	// 驱动发布/截图链）——从 rateLimitMW 对齐 writeLimitMW（第十一族）。
	imageHostHandler := rt.chain(writeLimitMW, rt.imageHostHandler.ServeHTTP)
	mux.Handle("/api/v1/settings/image-host", imageHostHandler)
	mux.Handle("/api/v1/settings/image-host/", imageHostHandler)

	metadataHandler := rt.chain(rt.rateLimitMW, rt.metadataHandler.ServeHTTP)
	mux.Handle("/api/v1/metadata", metadataHandler)
	mux.Handle("/api/v1/metadata/", metadataHandler)

	rssHandler := rt.chain(rt.rateLimitMW, rt.rssHandler.ServeHTTP)
	mux.Handle("/api/v1/rss/subscriptions", rssHandler)
	mux.Handle("/api/v1/rss/subscriptions/", rssHandler)

	filterHandler := rt.chain(rt.rateLimitMW, rt.filterHandler.ServeHTTP)
	mux.Handle("/api/v1/filters/rules", filterHandler)
	mux.Handle("/api/v1/filters/rules/", filterHandler)

	// §59.681 审计82 V-01：通知管理=高副作用写链（凭据写入+真实外发
	// 测试+通道删除）——从 rateLimitMW 对齐 writeLimitMW（第十二族）。
	// SSE stream 保持 rateLimitMW（只读流·非写操作——审计建议纳入鉴权
	// 即可·authMW 已在外层）。
	notifyHandler := rt.chain(writeLimitMW, rt.notifyHandler.ServeHTTP)
	mux.Handle("/api/v1/notifications/channels", notifyHandler)
	mux.Handle("/api/v1/notifications/channels/", notifyHandler)

	sseNotifyHandler := rt.chain(rt.rateLimitMW, rt.sseNotifyHandler.ServeHTTP)
	mux.Handle("/api/v1/notifications/stream", sseNotifyHandler)

	// §59.688 审计85 V-01：设置域全挂 writeLimitMW（含读——list/backup/
	// get 低频管理操作 60/min 足够）。原计划 method pattern 拆挂与
	// image-host（第十一族·已在 writeLimit）纯 pattern 注册冲突
	// （ServeMux 方法模式不可与纯模式在重叠路径共存）——全域收紧
	// 是零冲突的保守解：restore（V-04 批量改写）/单键 PUT/DELETE
	// （写）全在 write 限速·读顺带收紧无伤。
	settingsHandler := rt.chain(writeLimitMW, rt.settingsHandler.ServeHTTP)
	mux.Handle("/api/v1/settings", settingsHandler)
	mux.Handle("/api/v1/settings/", settingsHandler)

	// §59.797 V-2035-01: 黑名单手动更新端点（auth 链+写限速）——
	// Fetch + 强制 PushAllWithSummary（不看 changed/pushFailed——
	// 「拉取完成即推送」手动语义；cron 通道保持省推+失败重推）。
	blocklistUpdate := rt.chain(writeLimitMW, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var svc blocklistManualService
		if rt.blocklistSvc != nil {
			svc = rt.blocklistSvc
		}
		HandleBlocklistManualUpdate(w, r, svc, rt.publicBaseURL+blocklist.EndpointPath)
	}))
	mux.Handle("/api/v1/blocklist/update", blocklistUpdate)

	// §59.673 审计75 V-01：做种管理/删种规则=高副作用写链（暂停/恢复/触发/
	// 规则驱动删种限速）——从 rateLimitMW 对齐 writeLimitMW（发布链/自动发布/
	// 辅种同族惯例；测试/dryrun 实时扫描型接口同时获得写级频控=V-04 频控面）。
	seedingHandler := rt.chain(writeLimitMW, rt.seedingHandler.ServeHTTP)
	mux.Handle("/api/v1/seeding/configs", seedingHandler)
	mux.Handle("/api/v1/seeding/configs/", seedingHandler)
	mux.Handle("/api/v1/seeding/records", seedingHandler)
	mux.Handle("/api/v1/seeding/records/", seedingHandler)
	mux.Handle("/api/v1/seeding/stats", seedingHandler)
	mux.Handle("/api/v1/seeding/stats/", seedingHandler)
	mux.Handle("/api/v1/seeding/scoring-dryrun", seedingHandler)
	mux.Handle("/api/v1/seeding/scoring-dryrun/", seedingHandler)
	mux.Handle("/api/v1/seeding/status", seedingHandler)
	mux.Handle("/api/v1/seeding/status/", seedingHandler)
	mux.Handle("/api/v1/seeding/free-wait-queue", seedingHandler)
	mux.Handle("/api/v1/seeding/free-wait-queue/", seedingHandler)
	mux.Handle("/api/v1/seeding/torrents", seedingHandler)
	mux.Handle("/api/v1/seeding/torrents/", seedingHandler)
	mux.Handle("/api/v1/seeding/clients", seedingHandler)
	mux.Handle("/api/v1/seeding/clients/", seedingHandler)
	mux.Handle("/api/v1/seeding/history", seedingHandler)
	mux.Handle("/api/v1/seeding/history/", seedingHandler)
	mux.Handle("/api/v1/seeding/scoring-config", seedingHandler)
	mux.Handle("/api/v1/seeding/scoring-config/", seedingHandler)
	mux.Handle("/api/v1/seeding/scoring-logs", seedingHandler)
	mux.Handle("/api/v1/seeding/scoring-logs/", seedingHandler)
	mux.Handle("/api/v1/seeding/unregistered-keywords", seedingHandler)
	mux.Handle("/api/v1/seeding/unregistered-keywords/", seedingHandler)
	mux.Handle("/api/v1/seeding/unregistered-marks", seedingHandler)
	mux.Handle("/api/v1/seeding/unregistered-marks/", seedingHandler)
	mux.Handle("/api/v1/seeding/dryrun", seedingHandler)
	mux.Handle("/api/v1/seeding/dryrun/", seedingHandler)

	// §59.673 审计75 V-01：同上（规则 CRUD/测试实时扫描——写链路保护）。
	deleteRuleHandler := rt.chain(writeLimitMW, rt.deleteRuleHandler.ServeHTTP)
	mux.Handle("/api/v1/seeding/delete-rules", deleteRuleHandler)
	mux.Handle("/api/v1/seeding/delete-rules/", deleteRuleHandler)
	// §59.630 刀3：自动发布任务 CRUD+记录+重试。
	// §59.671 审计73 V-01：自动发布=高副作用写链（触发抓取/盖章/实际发种）——
	// 从 rateLimitMW 对齐 writeLimitMW（发布链三 handler 同族惯例 :479/:487/:520）。
	autoPublishAPI := rt.chain(writeLimitMW, rt.autoPublishHandler.ServeHTTP)
	mux.Handle("/api/v1/publish/auto-publish/tasks", autoPublishAPI)
	mux.Handle("/api/v1/publish/auto-publish/tasks/", autoPublishAPI)
	mux.Handle("/api/v1/publish/auto-publish/records", autoPublishAPI)
	mux.Handle("/api/v1/publish/auto-publish/records/", autoPublishAPI)
	mux.Handle("/api/v1/seeding/rules", deleteRuleHandler)
	mux.Handle("/api/v1/seeding/rules/", deleteRuleHandler)

	ruleTaskAPI := rt.chain(rt.rateLimitMW, rt.ruleTaskHandler.ServeHTTP)
	mux.Handle("/api/v1/rule-tasks", ruleTaskAPI)
	mux.Handle("/api/v1/rule-tasks/", ruleTaskAPI)

	// §59.672 审计74 V-01：辅种=高副作用写链（查询站点/下载种子/注入下载器）——
	// 从 rateLimitMW 对齐 writeLimitMW（发布链/自动发布同族惯例）。
	reseedHandler := rt.chain(writeLimitMW, rt.reseedHandler.ServeHTTP)
	mux.Handle("/api/v1/reseed/tasks", reseedHandler)
	mux.Handle("/api/v1/reseed/tasks/", reseedHandler)

	publishHandler := rt.chain(writeLimitMW, rt.publishHandler.ServeHTTP)
	mux.Handle("/api/v1/publish/tasks", publishHandler)
	mux.Handle("/api/v1/publish/tasks/", publishHandler)
	mux.Handle("/api/v1/publish/candidates", publishHandler)
	mux.Handle("/api/v1/publish/candidates/", publishHandler)
	mux.Handle("/api/v1/publish/results", publishHandler)
	mux.Handle("/api/v1/publish/results/", publishHandler)

	mfHandler := rt.chain(writeLimitMW, rt.manualForwardHandler.ServeHTTP)
	mux.Handle("/api/v1/manual-forward/seeded-torrents", mfHandler)
	mux.Handle("/api/v1/manual-forward/seeded-torrents/", mfHandler)
	mux.Handle("/api/v1/manual-forward/analyze", mfHandler)
	mux.Handle("/api/v1/manual-forward/analyze/", mfHandler)
	mux.Handle("/api/v1/manual-forward/eligible-targets", mfHandler)
	mux.Handle("/api/v1/manual-forward/eligible-targets/", mfHandler)
	mux.Handle("/api/v1/manual-forward/submit", mfHandler)
	mux.Handle("/api/v1/manual-forward/submit/", mfHandler)
	mux.Handle("/api/v1/manual-forward/batch-submit", mfHandler)
	mux.Handle("/api/v1/manual-forward/batch-submit/", mfHandler)
	mux.Handle("/api/v1/manual-forward/merge", mfHandler)
	mux.Handle("/api/v1/manual-forward/merge/", mfHandler)
	mux.Handle("/api/v1/manual-forward/preview", mfHandler)
	mux.Handle("/api/v1/manual-forward/preview/", mfHandler)
	mux.Handle("/api/v1/manual-forward/refresh", mfHandler)
	mux.Handle("/api/v1/manual-forward/refresh/", mfHandler)
	// §59.51: 后台截图任务 + 轮询（长任务脱离 HTTP 请求生命周期）
	mux.Handle("/api/v1/manual-forward/screenshot-capture", mfHandler)
	mux.Handle("/api/v1/manual-forward/screenshot-capture-progress", mfHandler)
	mux.Handle("/api/v1/manual-forward/parse-title", mfHandler)

	if rt.orphanHandler != nil {
		orphanH := rt.chain(rt.rateLimitMW, rt.orphanHandler.ServeHTTP)
		mux.Handle("/api/v1/orphans", orphanH)
		mux.Handle("/api/v1/orphans/", orphanH)
		// §59.685 审计84 V-01：孤儿写链（扫描/恢复/忽略/删除/配置增删）
		// method pattern 精确挂 writeLimitMW（第十四族·Go 1.22+ ServeMux
		// 方法模式——POST/DELETE+精确路径优先于 /orphans/ 前缀匹配）。
		// 读端点（列表/轮询/忽略列表/配置列表）保持 rateLimitMW
		// （authMW 已在 chain 内层——同 83 篇 V-01 修正口径）。
		orphanW := rt.chain(writeLimitMW, rt.orphanHandler.ServeHTTP)
		mux.Handle("POST /api/v1/orphans/scan", orphanW)
		mux.Handle("POST /api/v1/orphans/recover", orphanW)
		mux.Handle("POST /api/v1/orphans/ignore", orphanW)
		mux.Handle("POST /api/v1/orphans/delete", orphanW)
		mux.Handle("DELETE /api/v1/orphans/ignored", orphanW)
		mux.Handle("POST /api/v1/orphans/scan-configs", orphanW)
		mux.Handle("DELETE /api/v1/orphans/scan-configs", orphanW)
	}

	if rt.debugSiteProvider != nil {
		debugH := rt.protected(NewDebugSearchHandler(rt.debugSiteProvider))
		mux.Handle("/api/v1/debug/search", debugH)
	}

	ptHandler := rt.chain(writeLimitMW, rt.publishTorrentsHandler.ServeHTTP)
	mux.Handle("/api/v1/publish/torrents", ptHandler)
	mux.Handle("/api/v1/publish/torrents/", ptHandler)
	mux.Handle("/api/v1/publish/seed-data", ptHandler)
	mux.Handle("/api/v1/publish/seed-data/", ptHandler)
	mux.Handle("/api/v1/publish/stats", ptHandler)
	mux.Handle("/api/v1/publish/stats/", ptHandler)
	mux.Handle("/api/v1/publish/bdinfo", ptHandler)  // §59.319 P3
	mux.Handle("/api/v1/publish/bdinfo/", ptHandler) // §59.319 P3
	mux.Handle("/api/v1/publish/coverage-cache", ptHandler)
	mux.Handle("/api/v1/publish/coverage-cache/", ptHandler)
	mux.Handle("/api/v1/publish/source-priority", ptHandler)
	mux.Handle("/api/v1/publish/fetch-priority", ptHandler)
	mux.Handle("/api/v1/publish/seeds", ptHandler)
	mux.Handle("/api/v1/publish/seeds/", ptHandler)
	// §59.768: 熔断状态/重置端点〔handler 的 ServeHTTP case——需独立 mux 挂载
	// （原只挂 seeds 前缀——/publish/circuit 404 实证）〕
	mux.Handle("/api/v1/publish/circuit/status", ptHandler)
	mux.Handle("/api/v1/publish/circuit/reset", ptHandler)
	// §59.156 切片 3: 站点发布配置中心（HTML 上传半自动）
	mux.Handle("/api/v1/publish/form-config/", rt.chain(rt.rateLimitMW, rt.formConfigHandler.ServeHTTP))

	dashboardHandler := rt.chain(rt.rateLimitMW, rt.dashboardHandler.ServeHTTP)
	mux.Handle("/api/v1/dashboard/overview", dashboardHandler)
	mux.Handle("/api/v1/dashboard/overview/", dashboardHandler)
	mux.Handle("/api/v1/dashboard/activities", dashboardHandler)
	mux.Handle("/api/v1/dashboard/activities/", dashboardHandler)
	mux.Handle("/api/v1/dashboard/trends", dashboardHandler)
	mux.Handle("/api/v1/dashboard/trends/", dashboardHandler)
	mux.Handle("/api/v1/system/dashboard", dashboardHandler)
	mux.Handle("/api/v1/stats/traffic/hourly", dashboardHandler)
	mux.Handle("/api/v1/seeding/monitor", dashboardHandler)
	mux.Handle("/api/v1/reseed/monitor", dashboardHandler)
	mux.Handle("/api/v1/publish/monitor", dashboardHandler)
	// §59.683 审计83 V-01：任务动作=状态改写（completed/done 落库）——
	// 从 rateLimitMW 对齐 writeLimitMW（第十三族）。读端点保持 rateLimitMW
	// （鉴权已在 chain 内层 authMW——审计「未鉴权」判断不成立·修正记录）。
	mux.Handle("/api/v1/system/tasks/action", rt.chain(writeLimitMW, rt.dashboardHandler.ServeHTTP))

	systemHandler := rt.chain(rt.rateLimitMW, rt.systemHandler.ServeHTTP)
	publicSystemHandler := rt.public(rt.systemHandler.ServeHTTP)
	mux.Handle("/api/v1/system/info", systemHandler)
	mux.Handle("/api/v1/system/info/", systemHandler)
	mux.Handle("/api/v1/system/logs", systemHandler)
	mux.Handle("/api/v1/system/logs/", systemHandler)
	sseLogHandler := rt.chain(rt.rateLimitMW, rt.sseLogHandler.ServeHTTP)
	mux.Handle("/api/v1/system/logs/stream", sseLogHandler)
	mux.Handle("/api/v1/system/audit-logs", systemHandler)
	mux.Handle("/api/v1/system/audit-logs/", systemHandler)
	mux.Handle("/api/v1/system/check-update", systemHandler)
	mux.Handle("/api/v1/system/check-update/", systemHandler)
	mux.Handle("/api/v1/system/update", systemHandler)
	mux.Handle("/api/v1/system/update/", systemHandler)
	mux.Handle("/api/v1/system/encryption-key", systemHandler)
	mux.Handle("/api/v1/system/encryption-key/", systemHandler)
	mux.Handle("/api/v1/system/health", publicSystemHandler)
	mux.Handle("/api/v1/system/health/", publicSystemHandler)
	// §59.688 审计85 V-01：系统运维高危写链 method pattern 精确挂
	// writeLimitMW（第十五族）——OTA 替换重启/密钥读写（明文读=高危）/
	// 日志清理。读端点（info/logs 列表/audit-logs/check-update/health）
	// 保持原挂载（authMW 已在 chain 内层·83 篇修正口径）。
	systemWriteH := rt.chain(writeLimitMW, rt.systemHandler.ServeHTTP)
	mux.Handle("POST /api/v1/system/update", systemWriteH)
	mux.Handle("GET /api/v1/system/encryption-key", systemWriteH)
	mux.Handle("POST /api/v1/system/encryption-key", systemWriteH)
	mux.Handle("DELETE /api/v1/system/logs", systemWriteH)

	if rt.cookiecloudServer != nil {
		// §59.674 审计76 V-01：内置端点挂公共限流（协议兼容权衡：浏览器插件
		// 无 token——CookieCloud 协议的认证=password 加密本身〔密文不可解〕
		// ·写侧已有配置绑定+UUID 匹配〔§ 复核已修〕；限流=防爆破/滥用面
		// 的基础层——不破坏插件 push/get）。
		mux.Handle("/cookiecloud/update", rt.publicRateLimitMW(rt.cookiecloudServer))
		mux.Handle("/cookiecloud/update/", rt.publicRateLimitMW(rt.cookiecloudServer))
		mux.Handle("/cookiecloud/get/", rt.publicRateLimitMW(rt.cookiecloudServer))
		mux.Handle("/cookiecloud/get", rt.cookiecloudServer)
	}

	// §59.675 审计77 V-01：IYUU=高副作用写链（凭据/启停/覆盖调度变更+触发
	// 外部查询/同步/覆盖）——从 rateLimitMW 对齐 writeLimitMW（第八族收官）。
	iyuuHandler := rt.chain(writeLimitMW, rt.iyuuHandler.ServeHTTP)
	mux.Handle("/api/v1/iyuu/config", iyuuHandler)
	mux.Handle("/api/v1/iyuu/config/", iyuuHandler)
	mux.Handle("/api/v1/iyuu/coverage/run", iyuuHandler)
	mux.Handle("/api/v1/iyuu/coverage/status", iyuuHandler)
	mux.Handle("/api/v1/iyuu/sites", iyuuHandler)
	mux.Handle("/api/v1/iyuu/sites/", iyuuHandler)
	mux.Handle("/api/v1/iyuu/query", iyuuHandler)
	mux.Handle("/api/v1/iyuu/query/", iyuuHandler)
	mux.Handle("/api/v1/iyuu/test", iyuuHandler)
	mux.Handle("/api/v1/iyuu/test/", iyuuHandler)
	mux.Handle("/api/v1/iyuu/status", iyuuHandler)
	mux.Handle("/api/v1/iyuu/status/", iyuuHandler)
	mux.Handle("/api/v1/iyuu/supported-targets", iyuuHandler)
	mux.Handle("/api/v1/iyuu/supported-targets/", iyuuHandler)

	// §59.676 审计78 V-04：指纹删除/缓存清理=数据资产销毁型操作——
	// 从 rateLimitMW 对齐 writeLimitMW。
	fingerprintHandler := rt.chain(writeLimitMW, rt.fingerprintHandler.ServeHTTP)
	mux.Handle("/api/v1/fingerprints", fingerprintHandler)
	mux.Handle("/api/v1/fingerprints/", fingerprintHandler)

	// §59.674 审计76 V-02：CookieCloud 管理=高敏感凭据写链（密码/UUID/同步
	// 配置变更）——从 rateLimitMW 对齐 writeLimitMW（第七族收官）。
	cookiecloudHandler := rt.chain(writeLimitMW, rt.cookiecloudHandler.ServeHTTP)
	mux.Handle("/api/v1/cookiecloud/config", cookiecloudHandler)
	mux.Handle("/api/v1/cookiecloud/config/", cookiecloudHandler)
	mux.Handle("/api/v1/cookiecloud/sync", cookiecloudHandler)
	mux.Handle("/api/v1/cookiecloud/sync/", cookiecloudHandler)
	mux.Handle("/api/v1/cookiecloud/history", cookiecloudHandler)
	mux.Handle("/api/v1/cookiecloud/history/", cookiecloudHandler)
	mux.Handle("/api/v1/cookiecloud/test", cookiecloudHandler)
	mux.Handle("/api/v1/cookiecloud/test/", cookiecloudHandler)

	// §59.677 审计79 V-01：PTGen query=外部请求触发器〔逐端点外发+写
	// 缓存〕·cache 清理=数据销毁——从 rateLimitMW 对齐 writeLimitMW
	// （第十族）。
	ptgenHandler := rt.chain(writeLimitMW, rt.ptgenHandler.ServeHTTP)
	mux.Handle("/api/v1/ptgen/query", ptgenHandler)
	mux.Handle("/api/v1/ptgen/query/", ptgenHandler)
	mux.Handle("/api/v1/ptgen/cache", ptgenHandler)
	mux.Handle("/api/v1/ptgen/cache/", ptgenHandler)

	schedulerHandler := rt.chain(rt.rateLimitMW, rt.schedulerHandler.ServeHTTP)
	mux.Handle("/api/v1/scheduler/tasks", schedulerHandler)
	mux.Handle("/api/v1/scheduler/tasks/", schedulerHandler)

	supportedSitesHandler := rt.chain(rt.rateLimitMW, rt.supportedSitesHandler.ServeHTTP)
	mux.Handle("/api/v1/supported-sites", supportedSitesHandler)
	mux.Handle("/api/v1/supported-sites/", supportedSitesHandler)

	downloadHandler := rt.chain(rt.rateLimitMW, rt.downloadHandler.ServeHTTP)
	mux.Handle("/api/v1/downloads", downloadHandler)
	mux.Handle("/api/v1/downloads/", downloadHandler)
}

func (rt *Router) public(fn http.HandlerFunc) http.HandlerFunc {
	chain := rt.corsMW(rt.recoveryMW(rt.secMW(middleware.MaxBodySize(rt.publicRateLimitMW(fn)))))
	return chain.ServeHTTP
}

func (rt *Router) protected(fn http.HandlerFunc) http.Handler {
	return rt.corsMW(rt.recoveryMW(rt.rateLimitMW(rt.authMW(rt.secMW(middleware.MaxBodySize(fn))))))
}

func (rt *Router) chain(rlMW func(http.Handler) http.Handler, fn http.HandlerFunc) http.Handler {
	return rt.corsMW(rt.recoveryMW(rlMW(rt.authMW(rt.secMW(middleware.MaxBodySize(fn))))))
}

func (rt *Router) Hub() *Hub {
	return rt.hub
}

// SetBlocklistService §59.792: TR 黑名单服务注入（ClientHandler
// 开关指令 baseURL）。静态端点在 RegisterWithEndpointLimits 无条件
// 挂载——handler 运行时判 svc〔注入前 404——注入后可服务〕。
func (rt *Router) SetBlocklistService(svc *blocklist.Service) {
	rt.blocklistSvc = svc
	if rt.clientHandler != nil && rt.publicBaseURL != "" {
		// §59.793: 传 service 本体〔DownloadURL 单点——settings 优先〕
		rt.clientHandler.SetBlocklistPusher(svc, rt.publicBaseURL)
	}
}

// SetPublicBaseURL §59.792: 本机对外地址（TR 拉取目标前缀）。
func (rt *Router) SetPublicBaseURL(u string) {
	rt.publicBaseURL = u
}

// Settings §59.796 V-2031-07: settings handler 访问器（main 注入
// 黑名单自动地址用——同 SystemHandler/PublishTorrents 先例）。
func (rt *Router) Settings() *SettingsHandler {
	return rt.settingsHandler
}
