package main

import (
	"compress/gzip"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	_ "net/http/pprof" // §59.319 附六：DefaultServeMux 注册 pprof handler（§59.279 基建修复）
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"sync/atomic"

	"github.com/ranfish/pt-forward/internal/ota"
	"strconv"
	"strings"
	"syscall"
	"time"

	"sync"

	"github.com/ranfish/pt-forward/frontend"
	"github.com/ranfish/pt-forward/internal/adapter"
	"github.com/ranfish/pt-forward/internal/api"
	"github.com/ranfish/pt-forward/internal/audit"
	"github.com/ranfish/pt-forward/internal/auth"
	"github.com/ranfish/pt-forward/internal/blocklist"
	"github.com/ranfish/pt-forward/internal/browser"
	"github.com/ranfish/pt-forward/internal/client"
	"github.com/ranfish/pt-forward/internal/compliance"
	"github.com/ranfish/pt-forward/internal/config"
	"github.com/ranfish/pt-forward/internal/cookiecloud"
	"github.com/ranfish/pt-forward/internal/coverage"
	"github.com/ranfish/pt-forward/internal/cron5"
	"github.com/ranfish/pt-forward/internal/crypto"
	dbpkg "github.com/ranfish/pt-forward/internal/db"
	"github.com/ranfish/pt-forward/internal/description"
	"github.com/ranfish/pt-forward/internal/dispatcher"
	"github.com/ranfish/pt-forward/internal/download"
	"github.com/ranfish/pt-forward/internal/event"
	"github.com/ranfish/pt-forward/internal/filter"
	"github.com/ranfish/pt-forward/internal/fingerprint"
	"github.com/ranfish/pt-forward/internal/health"
	"github.com/ranfish/pt-forward/internal/httpclient"
	"github.com/ranfish/pt-forward/internal/imagehost"
	"github.com/ranfish/pt-forward/internal/iyuu"
	"github.com/ranfish/pt-forward/internal/metadata"
	"github.com/ranfish/pt-forward/internal/metadata/extract"
	"github.com/ranfish/pt-forward/internal/metrics"
	"github.com/ranfish/pt-forward/internal/middleware"
	"github.com/ranfish/pt-forward/internal/model"
	"github.com/ranfish/pt-forward/internal/notification"
	"github.com/ranfish/pt-forward/internal/orphan"
	"github.com/ranfish/pt-forward/internal/publish"
	"github.com/ranfish/pt-forward/internal/pusher"
	"github.com/ranfish/pt-forward/internal/reseed"
	"github.com/ranfish/pt-forward/internal/rss"
	"github.com/ranfish/pt-forward/internal/scheduler"
	"github.com/ranfish/pt-forward/internal/screenshot"
	"github.com/ranfish/pt-forward/internal/seeding"
	"github.com/ranfish/pt-forward/internal/setting"
	"github.com/ranfish/pt-forward/internal/site"
	"github.com/ranfish/pt-forward/internal/stats"
	"github.com/ranfish/pt-forward/internal/titleparser"
	"github.com/ranfish/pt-forward/internal/util"
	"github.com/ranfish/pt-forward/internal/watcher"

	"github.com/prometheus/client_golang/prometheus/promhttp"

	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"gorm.io/driver/mysql"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
	stdlog "log"
)

var version = "dev"

func main() {
	configPath := flag.String("config", "", "path to config file")
	showVersion := flag.Bool("version", false, "print version and exit")
	resetPassword := flag.String("reset-password", "", "reset admin password to the given value")
	rotateKey := flag.Bool("rotate-key", false, "rotate encryption key (emergency; STOP the service first \u2014 running instance keeps writing with the old key)")
	flag.Parse()

	if *showVersion {
		fmt.Println("pt-forward", version)
		return
	}

	log := newDefaultLogger()

	log.Info("starting pt-forward", zap.String("version", version))

	cfg, err := config.Load(*configPath, log)
	if err != nil {
		log.Error("failed to load config", zap.Error(err))
		_ = log.Sync()
		os.Exit(1) //nolint:gocritic // defers intentionally skipped on fatal config error
	}

	defer func() { _ = log.Sync() }()

	// §59.759 刀D2: OTA 启动验证自检——**必须在 migration 之前**（§59.167
	// v0.0.844 崩点在 AutoMigrate：自检晚于它则失败计数永远走不到）。
	// 三态：无 pending/死标记→放行；验证中→计数+1 放行；attempts≥3→
	// 自动回滚 bbak+黑名单→退出（拉起旧版本服务）。
	if exePath, err := os.Executable(); err == nil {
		if exePath, err = filepath.EvalSymlinks(exePath); err == nil {
			if g := ota.StartupGuard(exePath, version); g.RolledBack {
				log.Error("OTA startup guard: rolled back", zap.String("detail", g.Message))
				_ = log.Sync()
				os.Exit(1) //nolint:gocritic // 启动早期裸退安全：无在途任务/无半写状态（migration 崩点事务已回滚）
			}
		}
	}

	logBroadcaster := api.NewLogBroadcaster()
	log = reconfigureLogger(cfg.Log, logBroadcaster)
	defer func() { _ = log.Sync() }()

	// §59.279: pprof 诊断基建（config debug.pprof 开关——容器内 localhost:6060；
	// docker exec <容器> curl localhost:6060/debug/pprof/goroutine?debug=1 即得全协程栈）
	// §59.319 附六修复：此前缺 net/http/pprof import——DefaultServeMux 无 handler
	// 恒 404（§59.279 基建自建成从未真正可用；243 截图调查中实证）
	if cfg.Debug.Pprof {
		go func() {
			_ = http.ListenAndServe("localhost:6060", nil)
		}()
	}

	db, err := initDB(cfg, log, context.Background())
	if err != nil {
		log.Error("failed to init database", zap.Error(err))
		os.Exit(1) //nolint:gocritic
	}

	// §59.810 刀2: 启动自检三态分层——SchemaProbe（阻塞·秒级·schema 区
	// 探测——12/249 损坏页 3/37 形态覆盖）+ QuickCheckAsync（后台 goroutine
	// 全库扫描——HDD 大库 3.7GB 随机 IO 理论 1.5h，28 实证阻塞式不可接受）
	if err := dbpkg.SchemaProbe(db, log); err != nil {
		log.Error("数据库 schema 探测未通过，启动中止", zap.Error(err))
		os.Exit(1) //nolint:gocritic
	}
	dbpkg.QuickCheckAsync(db, log)

	if err := model.AutoMigrate(db); err != nil {
		log.Error("failed to run auto migration", zap.Error(err))
		os.Exit(1) //nolint:gocritic
	}

	// §59.571: IsPublishSupported 双源——注入 DB form_config 查询闭包
	// （site 包零 DB 依赖·闭包桥接；migration 交付即生效）。
	// 解析走 json.Unmarshal→cfg.Enabled（migration40/45/46/63 同款惯例）——
	// 禁用 strings.Contains 匹配（带空格形态静默漏判+嵌套 enabled 键伪命中）。
	site.SetFormConfigChecker(func(domain string) bool {
		var s model.Site
		if err := db.Where("domain = ?", domain).First(&s).Error; err != nil {
			return false
		}
		var cfg model.PublishFormConfig
		if err := json.Unmarshal([]byte(s.PublishFormConfig), &cfg); err != nil {
			return false
		}
		return cfg.Enabled
	})

	if err := syncStandardKeys(db, log); err != nil {
		log.Error("failed to sync standard keys", zap.Error(err))
		os.Exit(1) //nolint:gocritic
	}

	// §56.21: 同步合规规则到 DB
	if err := compliance.SyncComplianceRulesToDB(db); err != nil {
		log.Error("failed to sync compliance rules", zap.Error(err))
		os.Exit(1) //nolint:gocritic
	}

	// §56.19: 同步标题校验规则到 DB
	if err := titleparser.SyncTitleRulesToDB(db); err != nil {
		log.Error("failed to sync title rules", zap.Error(err))
		os.Exit(1) //nolint:gocritic
	}

	// §59.378: RunMigrations 移至 seed goroutine 内（SeedSites 之后）——
	// 新装链交付缺口修复：原序 AutoMigrate→RunMigrations（sites 空表）→seed
	// 异步建行——sites 表数据类 migration（发布配置 27/33/42/60/61/64/65 等）
	// 全部 miss 却被记录已执行（永不重跑）→ 新装环境 publish_form_config
	// 永远空（用户只能 Diff 工具松查次优接入）。挪至 seed 后：新装链站行
	// 先建→migration 命中精配；老环境已执行全跳过（幂等无感）。

	// §仓库安全-3 第四刀：应急密钥轮换——在 initEncryption 之前执行
	// （不注册 GORM 加密回调，全程 raw 读写防旧密钥回调二次加密）
	if *rotateKey {
		if err := runRotateKey(cfg, *configPath, db, log); err != nil {
			log.Error("rotate-key failed", zap.Error(err))
			_ = log.Sync()
			os.Exit(1) //nolint:gocritic
		}
		return
	}

	if err := initEncryption(cfg, *configPath, db, log); err != nil {
		log.Error("failed to init encryption", zap.Error(err))
		os.Exit(1) //nolint:gocritic
	}

	memMonitor := dbpkg.NewMemoryMonitor(dbpkg.MemoryConfig{
		MaxTotalMB:  int(cfg.Memory.MaxTotalMB),
		WarnPercent: cfg.Memory.WarnPercent,
	}, log)

	if *resetPassword != "" {
		if err := resetAdminPassword(db, *resetPassword, log); err != nil {
			log.Error("failed to reset password", zap.Error(err))
			os.Exit(1) //nolint:gocritic
		}
		// §59.645 V-2: 显著审计提示（stdout 直告——§59.167 同款「必须在
		// 任何日志级别下可见」语义）+1523 事故防复发三层之一（谁/何时
		// 动的密码可感知）。
		fmt.Println("============================")
		fmt.Println("管理员密码已重置")
		fmt.Println("所有会话已失效（JWT signing key 已轮换 + refresh token 已吊销）")
		fmt.Println("Web 登录需使用新密码；运行中的服务需重启后新会话策略生效")
		fmt.Println("============================")
		log.Info("admin password reset successfully")
		return
	}

	httpclient.Init(log)
	if httpclient.GlobalEmitter != nil {
		httpclient.GlobalEmitter.SetDB(db)
	}
	metrics.Init(version)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	memMonitor.Start(ctx)

	// §59.864: 磁盘空间预警 watchdog（启动首查+每小时）——log 目录+DB
	// 目录双路径·<5GB 或 <10% 双门槛·error 级（error 文件一眼可见——99
	// SQLite 拒写崩溃循环实证：预警先于崩塌）。Directory 空相对路径（99
	// 型）回落 cwd。
	logDir := cfg.Log.Directory
	if logDir == "" {
		logDir = "."
	}
	go util.StartDiskSpaceWatchdog(ctx, log, logDir, filepath.Dir(cfg.Database.SQLitePath))

	settingsRepo := setting.NewRepository(db)
	authRepo := auth.NewGormAuthRepository(db)
	authManager, err := auth.NewAuthManagerWithSettings(authRepo, settingsRepo, log)
	if err != nil {
		log.Error("failed to init auth manager", zap.Error(err))
		os.Exit(1) //nolint:gocritic
	}
	defer authManager.Stop()

	// §59.542 追记八: 运维 API token（可选·空=禁用）——Agent 调 API 的专用
	// 凭证·与登录密码分离（历史：复用密码导致 Agent reset 与用户改密互相
	// 覆盖）。吊销=清空/修改变量重启。恒定时间比对·不落 DB 不落日志。
	if opsToken := os.Getenv("PTF_OPS_TOKEN"); opsToken != "" {
		authManager.SetOpsToken(opsToken)
		log.Info("ops token auth enabled (PTF_OPS_TOKEN)")
	}

	if err := auth.EnsureAdminUser(ctx, authRepo, log); err != nil {
		log.Error("failed to ensure admin user", zap.Error(err))
		os.Exit(1) //nolint:gocritic
	}

	setting.SeedDefaults(ctx, settingsRepo, setting.DefaultSeeds, log)

	auditLogger := audit.NewLogger(db, log)
	auditLogger.Start(ctx)
	audit.SetDefault(auditLogger)

	// §59.233/§59.360 附: 组名映射资产词表注入（ExtractGroupName v2 资产
	// 扫描层；词表=release_group_mappings 全词条）。§59.343: 单点注册
	// （titleparser 收敛到 util——双注册废止）。
	// §59.360 附: 定义置于 seed goroutine 之前——seed 补行后必须再刷
	//（启动竞态修复：本闭包同步执行跑在异步 seed 完成前，首次 OTA 环境
	// 表里还没新词条 → 词表缓存缺 → 提取层 miss → Tab1 制作组 "—"，
	// 且获取链不触发刷新则失明直到重启；pt31 英雄本色 GREENOTEA 案）。
	loadAndSyncGroupLexicon := func() {
		var words []string
		db.WithContext(context.Background()).
			Model(&model.ReleaseGroupMapping{}).
			Pluck("group_name", &words)
		util.SetGroupLexicon(words)
	}
	loadAndSyncGroupLexicon()

	// §59.601: data migrations 完成信号——BackfillClassifyStatus 须在
	// RunMigrations 之后（migration187 清空物化三列后 count>0 驱动全量
	// 重算；原 646 行独立 goroutine 与本 goroutine 竞态抢跑——29 实证：
	// backfill 12:37:30 先跑完 pending=22 → migration187 12:37:33 后清空
	// 全列 → 22 万空值行滞留无重算）。失败路径 os.Exit 进程死——channel
	// 永不 close，backfill 阻塞无害。
	migrationsDone := make(chan struct{})
	go func() {
		if err := site.SeedSites(db); err != nil {
			log.Warn("site seed warning", zap.Error(err))
		}
		if err := site.SyncSiteTemplates(db); err != nil {
			log.Warn("sync site templates warning", zap.Error(err))
		}
		if err := site.SeedFieldMappings(db); err != nil {
			log.Warn("field mapping seed warning", zap.Error(err))
		}
		if err := site.SeedExclusions(db); err != nil {
			log.Warn("exclusion seed warning", zap.Error(err))
		}
		if err := site.SeedFormFieldOverrides(db); err != nil {
			log.Warn("form override seed warning", zap.Error(err))
		}
		if err := site.SeedGroupMappings(db); err != nil {
			log.Warn("group mapping seed warning", zap.Error(err))
		}
		// §59.378: data migrations 在 seed 建行之后执行（新装链 sites 表
		// 数据类 migration 依赖站行存在——详见启动序列注释）。失败=致命
		// （与原 L147 语义一致——配置资产交付不完整不可降级运行）。
		if err := dbpkg.RunMigrations(db, log); err != nil {
			log.Error("failed to run data migrations", zap.Error(err))
			os.Exit(1) //nolint:gocritic
		}
		close(migrationsDone) // §59.601: 放行 backfill（清空后 count 驱动全量重算）
		// §59.360 附: seed 补行后刷新词表（消启动竞态——见闭包注释）
		loadAndSyncGroupLexicon()
		log.Info("site seed completed", zap.Int("group_lexicon_words", func() int {
			var words []string
			db.Model(&model.ReleaseGroupMapping{}).Pluck("group_name", &words)
			return len(words)
		}()))
	}()

	var allSites []model.Site
	if err := db.Find(&allSites).Error; err == nil {
		for _, s := range allSites {
			if s.MaxConcurrent > 0 {
				// Scale MaxReqs with MaxConcurrent (default 30 reqs/60s for
				// maxConcurrent=2). See applySiteMaxConcurrent for rationale.
				// 12 刀1（v0.0.1654）: 删手拼 "https://"+domain——
				// DomainRateLimiter 入口统一 OriginKey 规范化。
				const defaultMaxConcurrent = 2
				const defaultMaxReqs = 30
				httpclient.GlobalLimiter.SetDomainConfig(s.Domain, httpclient.DomainLimitConfig{
					MaxConcurrent: s.MaxConcurrent,
					MaxReqs:       defaultMaxReqs * s.MaxConcurrent / defaultMaxConcurrent,
					WindowSecs:    60,
				})
			}
		}
		log.Info("domain rate limiter initialized from site configs", zap.Int("sites", len(allSites)))

		// §59.187 ①: 组名同族 resolver 注入——验证层组名反驳经 release_group_mappings
		// 判同族豁免（UBbits/UBits 同映射优堡官方等拼写变体；仅反驳路径触发，罕见路径）
		reseed.GroupFamilyResolver = func(group string) string {
			lookup := group
			if util.OfficialGroupKey(group) != group {
				var probe []string
				db.WithContext(context.Background()).
					Model(&model.ReleaseGroupMapping{}).
					Where("LOWER(group_name) = LOWER(?) AND is_official = ?", group, true).
					Limit(1).Pluck("domain", &probe)
				if len(probe) == 0 {
					lookup = util.OfficialGroupKey(group) // §59.211: @子组署名官方键回退
				}
			}
			var domains []string
			db.WithContext(context.Background()).
				Model(&model.ReleaseGroupMapping{}).
				Where("LOWER(group_name) = LOWER(?) AND is_official = ?", lookup, true).
				Limit(1).Pluck("domain", &domains)
			if len(domains) == 0 {
				// §59.550: 前缀回退退役（用户定案「官组必须显式映射·系统不推导」）
				// ——CMCTf 类变体由映射表显式收编·此处 miss 即 miss（诚实空）。
			}
			if len(domains) == 0 {
				return ""
			}
			return domains[0]
		}
	}

	eventDispatcher := event.NewDispatcher(log)

	// §56.13 方案 B: 先创建 Engine，再传给 adapter.Factory（NexusPHP/Unit3D 内部用 Engine）
	// v0.0.254: 不再注入特殊提取器（sites 包已删），所有站点走 PublicExtractor + 站点配置
	publicExtractor := extract.NewPublicExtractor("", "")
	extractEngine := extract.NewEngine(publicExtractor, nil)
	adapterFactory := adapter.NewFactory(log, extractEngine)
	// §59.336: 浏览器 fallback——容器内置 Chromium 时注入（29 裸机无
	// Chromium 自动跳过；mpv 同模式）。keepfrds 案：CF 详情页检测严于
	// 首页/RSS，真实浏览器 + Cookie 实测通过，azuretls 不足。
	if _, err := exec.LookPath("chromium"); err == nil {
		adapterFactory.SetBrowserFetcher(browser.NewFetcher(log))
		log.Info("browser fallback enabled (chromium found)")
	} else if _, err := exec.LookPath("chromium-browser"); err == nil {
		adapterFactory.SetBrowserFetcher(browser.NewFetcher(log))
		log.Info("browser fallback enabled (chromium-browser found)")
	} else {
		log.Info("browser fallback disabled (no chromium in PATH)")
	}
	siteProvider := site.NewProvider(db, adapterFactory, log)

	clientManager := client.NewManager(db, log)
	// §59.651 刀B: 池自愈 loop（30s 周期补池——reload 失败/闪断掉池
	// 下轮自愈·ctx 停机联动）
	clientManager.StartSelfHeal(ctx)

	notifyService := notification.NewService(db, log)

	rssEngine := rss.NewEngine(db, log)

	filterEngine := filter.NewEngine(filter.NewRepository(db), log)

	reseedEngine := reseed.NewEngine(db, log)

	publishPipeline := publish.NewPipeline(db, log, settingsRepo)

	seedingEngine := seeding.NewEngine(db, log)

	imageHostMgr := imagehost.NewManager(log)
	imageHostMgr.Register(imagehost.NewPixhostHost(log))
	if email, err := settingsRepo.Get(ctx, setting.KeyAGSVPTEmail); err == nil && email != "" {
		if pass, err := settingsRepo.Get(ctx, setting.KeyAGSVPTPassword); err == nil {
			imageHostMgr.Register(imagehost.NewAGSVPTHost(email, pass, log))
		}
	}
	if defaultHost, err := settingsRepo.Get(ctx, setting.KeyImageHostDefault); err == nil && defaultHost != "" {
		if err := imageHostMgr.SetDefault(defaultHost); err != nil {
			log.Warn("failed to set default image host", zap.String("host", defaultHost), zap.Error(err))
		}
	}
	// §59.699: pixhost 域名偏好启动加载（重启后已存偏好生效）
	if pref, err := settingsRepo.Get(ctx, setting.KeyImageHostPixhostDomain); err == nil && pref != "" {
		imageHostMgr.SetPixhostDomainPreference(pref)
	}
	// v0.0.256: 图床代理开关（复用系统 HTTP 代理地址）
	if useProxy, err := settingsRepo.Get(ctx, "image_host_use_proxy"); err == nil && useProxy == "true" {
		if proxyURL, err := settingsRepo.Get(ctx, "httpProxy"); err == nil && proxyURL != "" {
			imageHostMgr.SetProxy(proxyURL)
		}
	}
	if endpoints, err := settingsRepo.Get(ctx, setting.KeyPTGenEndpoints); err == nil && endpoints != "" {
		publishPipeline.SetPTGenEndpoints(endpoints)
	}
	if apiKey, err := settingsRepo.Get(ctx, "ptgen_api_key"); err == nil && apiKey != "" {
		publishPipeline.SetPTGenAPIKey(apiKey)
	}

	iyuuService := iyuu.NewService(db, log)
	go iyuuService.StartSyncLoop(ctx, 24*time.Hour)

	// §59.498: CookieCloud 周期同步循环（IYUU 同款——替代旧 cookiecloud_sync
	// 调度任务·"每 interval 分钟一次"语义·根治 off-by-epsilon）
	go cookiecloud.NewSyncService(db, log).StartSyncLoop(ctx)

	fpRepo := fingerprint.NewRepository(db, log)

	completionWatcher := watcher.NewCompletionWatcher(db, clientManager, publishPipeline, log)

	wsHub := api.NewHub()
	stopCh := make(chan struct{})
	go wsHub.Run(stopCh)

	eventDispatcher.SetWSBroadcaster(wsHub)

	freezeCh := make(chan httpclient.FreezeEvent, 16)
	httpclient.GlobalEmitter.Subscribe(freezeCh)
	go func() {
		var lastCookieSync time.Time
		for ev := range freezeCh {
			wsHub.BroadcastWS("system.site.frozen", map[string]interface{}{
				"domain":   ev.Domain,
				"reason":   ev.Reason,
				"duration": ev.Duration.String(),
				"at":       ev.At.Format(time.RFC3339),
			})

			if ev.Reason == "login_redirect" {
				if time.Since(lastCookieSync) < 30*time.Second {
					continue
				}
				lastCookieSync = time.Now()
				go func(ev httpclient.FreezeEvent) {
					syncSvc := cookiecloud.NewSyncService(db, log)
					history, err := syncSvc.SyncAll(ctx)
					if err != nil {
						log.Warn("cookiecloud event-triggered sync failed",
							zap.String("domain", ev.Domain),
							zap.Error(err))
					} else {
						log.Info("cookiecloud event-triggered sync completed (login_redirect)",
							zap.String("domain", ev.Domain),
							zap.Int("synced", history.SyncedSites))
					}
				}(ev)
			}
		}
	}()

	rssEngine.SetFilterEngine(filterEngine)
	rssEngine.SetDispatcher(eventDispatcher)
	rssEngine.SetSiteProvider(siteProvider)
	rssEngine.SetClientProvider(clientManager)

	torrentPusher := pusher.NewPusher(db, log)
	torrentPusher.SetSiteProvider(siteProvider)
	torrentPusher.SetClientProvider(clientManager)
	// §59.562 刀2: baseCtx=根 ctx（停机 cancel 传播到消费者派生 ctx）
	eventBus := pusher.NewEventBus(ctx, log, 256)
	rssEngine.SetEventBus(eventBus)

	rssEngine.SetWSBroadcaster(wsHub)

	sideLoadEmitter := rss.NewSideLoadEventEmitter()
	sideLoadMgr := rss.NewSideLoadManager(siteProvider, sideLoadEmitter, log)
	rssEngine.SetSideLoadManager(sideLoadMgr)
	configEventBus := rss.NewConfigEventBus()
	go func() {
		ch := configEventBus.Subscribe()
		for {
			select {
			case <-ctx.Done():
				return
			case ev, ok := <-ch:
				if !ok {
					return
				}
				setting.InvalidateAll()
				// v0.0.256: 图床代理热更新（不重启）
				for _, key := range ev.ChangedKeys {
					if key == "image_host_use_proxy" || key == "httpProxy" {
						reloadImageHostProxy(ctx, settingsRepo, imageHostMgr, log)
						break
					}
				}
				// §59.792: blocklist_sync_cron 变更热生效（Reschedule）。
				for _, key := range ev.ChangedKeys {
					if key == "blocklist_sync_cron" {
						// §59.796 V-2031-06: cron5 域统一（原 download.ValidCron 错域
						// ——6 字段/全角容忍差异）。cleaned 传 Reschedule（Registry 同款）。
						if v, err := settingsRepo.Get(ctx, "blocklist_sync_cron"); err == nil && v != "" {
							if cleaned, verr := cron5.ValidateCron5(v); verr == nil {
								if err := globalTaskRegistry.Reschedule("blocklist_sync", cleaned); err != nil {
									log.Warn("blocklist cron reschedule failed", zap.String("cron", cleaned), zap.Error(err))
								} else {
									log.Info("blocklist cron rescheduled", zap.String("cron", cleaned))
								}
							}
						}
						break
					}
				}
			}
		}
	}()
	rssEngine.SetPushLimiter(rss.NewPushLimiter(0))
	sideLoadEventCh := sideLoadEmitter.Subscribe()
	rss.StartSideLoadRepeater(ctx, sideLoadEventCh, func(ctx context.Context, events []model.TorrentEvent) error {
		return eventDispatcher.Dispatch(ctx, "rss_new", events)
	}, log)

	reseedEngine.SetSiteProvider(siteProvider)
	reseedEngine.SetFingerprintRepo(fpRepo)
	reseedEngine.SetClientProvider(clientManager)
	reseedEngine.SetIYUUService(iyuuService)

	trackerResolver := reseed.NewTrackerSiteResolver()
	var siteRecords []*model.Site
	if err := db.Find(&siteRecords).Error; err != nil {
		log.Warn("加载站点列表用于 tracker 解析失败", zap.Error(err))
	} else {
		trackerResolver.BuildIndex(siteRecords)
		log.Info("tracker→站点映射索引已构建", zap.Int("sites", len(siteRecords)))
	}
	reseedEngine.SetTrackerResolver(trackerResolver)

	publishPipeline.SetSiteProvider(siteProvider)
	publishPipeline.SetClientProvider(clientManager)
	publishPipeline.SetCompletionWatcher(completionWatcher)
	publishPipeline.SetNotifyService(notifyService)
	cacheDir := filepath.Join(filepath.Dir(cfg.Database.SQLitePath), "cache")
	_ = os.MkdirAll(filepath.Join(cacheDir, "artifacts"), 0o750)
	_ = os.MkdirAll(filepath.Join(cacheDir, "torrents"), 0o750)

	publishPipeline.SetWSBroadcaster(wsHub)

	seedingEngine.SetClientProvider(clientManager)
	seedingEngine.SetSiteProvider(siteProvider)
	seedingEngine.SetWSBroadcaster(wsHub)
	seedingEngine.SetPusher(torrentPusher)

	freeWaitMonitor := seeding.NewFreeWaitMonitor(db, log)
	freeWaitMonitor.SetEngine(seedingEngine)

	torrentDispatcher := dispatcher.NewTorrentDispatcher(db, clientManager, log)
	torrentDispatcher.SetCircuitBreaker(dispatcher.NewCircuitBreaker(log, notifyService))
	torrentDispatcher.RegisterHandler(dispatcher.RoleSeeding, seedingEngine)
	torrentDispatcher.RegisterHandler(dispatcher.RoleDownload, publishPipeline)
	torrentDispatcher.RegisterHandler(dispatcher.RoleSource, publishPipeline)

	eventDispatcher.Register("rss_new", torrentDispatcher)

	taskRegistry := scheduler.NewRegistry(log)
	globalTaskRegistry = taskRegistry
	reseedEngine.SetScheduler(taskRegistry)

	router := api.NewRouter(
		ctx,
		authManager,
		db,
		rssEngine,
		notifyService,
		reseedEngine,
		publishPipeline,
		seedingEngine,
		clientManager,
		taskRegistry,
		iyuuService,
		version,
		wsHub,
		imageHostMgr,
		logBroadcaster,
		log,
	)
	router.SetSiteProvider(siteProvider)
	declFilter := publish.NewDeclarationFilter(setting.NewRepository(db), log)
	publishPipeline.SetDeclarationFilter(declFilter)
	complianceChecker := compliance.NewChecker(db, log)
	publishPipeline.SetComplianceChecker(complianceChecker)
	publishPipeline.SetPusher(torrentPusher)
	reseedEngine.SetComplianceChecker(complianceChecker)
	metadataFetcher := metadata.NewFetcher(db, log, siteProvider, settingsRepo)
	// §59.485: 音乐封面转存图床注入（获取链资产固化）
	metadataFetcher.SetImageHostManager(imageHostMgr)
	// §59.746: 副标题过滤实例（rules UI+backfill 消费——Fetcher 内部
	// 另有一实例·无状态多实例安全）。
	subtitleFilter := metadata.NewSubtitleFilter(settingsRepo, log)
	// §56.13 方案 B: Engine 已在前面注入到 adapter.Factory（line 244），
	// fetcher 不再需要 SetEngine（adapter 内部已用 Engine 提取）。
	publishPipeline.SetMetadataFetcher(metadataFetcher)
	if strategy, err := settingsRepo.Get(ctx, setting.KeyImageHostStrategy); err == nil && strategy != "" {
		publishPipeline.SetImageHostStrategy(strategy)
		publishPipeline.SetImageHostManager(imageHostMgr)
	}
	// §59.858 A: §59.254 动态读接线收尾——SetSettingsRepository 此前全库零
	// 调用（Pipeline 动态读分支永久短路·改配置需重启才生效）。恒注入不嵌
	// strategy 非空 if（repo 与策略取值无关·空策略时动态读仍生效）。
	publishPipeline.SetSettingsRepository(settingsRepo)
	bdinfoScanner := publish.NewBDInfoScanner(log)
	// §59.319 回归清理：pipeline.bdinfoScanner 死字段删除（Set 后零消费）——
	// scanner 消费方为 api 层（router.SetBDInfoQueue 注入 publishTorrents/
	// manualForward 两 handler）
	// §59.319 P1: 原盘 BDInfo 扫描队列（全局单例串行+簇去重）——装配期
	// Start() 启动消费 goroutine（§59.573 附显式生命周期·原 Enqueue 懒启动
	// 已撤）；onDone 落库回调由 router.SetBDInfoQueue 注册
	bdinfoQueue := publish.NewBDInfoScanQueue(bdinfoScanner, log)
	bdinfoQueue.Start()
	coverageSvc := coverage.NewService(db, iyuuService, trackerResolver, log)
	sourceDetector := publish.NewSourceSiteDetector(db, log)
	// §59.713: RSS 官种门判定器注入〔发布链同源实例——LookupGroup 映射
	// miss 缓存+@子组形态链复用〕
	rssEngine.SetSourceDetector(sourceDetector)
	// §59.593: 发布门禁转 gate 组映射注入（pipeline 聚合读消费）
	publishPipeline.SetSourceDetector(sourceDetector)
	// §59.577 刀2: 组身份三辨闭包注入（description 包零 DB 依赖——
	// §59.571 SetFormConfigChecker 先例；mappings 命中=官组·
	// external_release_groups 命中=外站组·双 miss=未知不合成声明）
	description.SetGroupKindChecker(func(group string) description.GroupKind {
		if group == "" {
			return description.GroupKindUnknown
		}
		var cnt int64
		db.Table("release_group_mappings").Where("LOWER(group_name) = LOWER(?)", group).Count(&cnt)
		if cnt > 0 {
			return description.GroupKindOfficial
		}
		db.Table("external_release_groups").Where("LOWER(group_name) = LOWER(?)", group).Count(&cnt)
		if cnt > 0 {
			return description.GroupKindExternal
		}
		return description.GroupKindUnknown
	})
	sourceDetector.RefreshCache(context.Background())
	router.SetupManualForward(publishPipeline, siteProvider, clientManager, declFilter, bdinfoScanner, metadataFetcher, coverageSvc, sourceDetector, complianceChecker, imageHostMgr)
	// §59.746: 副标题过滤注入（rules UI+backfill）。
	router.SetSubtitleFilter(subtitleFilter)
	router.SetConfigEventBus(configEventBus)

	ccSyncSvc := cookiecloud.NewSyncService(db, log)
	ccServer := cookiecloud.NewServer(ccSyncSvc, db, log)
	ccServer.RestoreFromDB(context.Background())
	router.SetCookieCloudServer(ccServer)

	router.SetupPublishTorrents(coverageSvc, clientManager, sourceDetector)
	router.SetBDInfoQueue(bdinfoQueue, bdinfoScanner)
	router.SetupCompliance(complianceChecker)

	// §59.598（migration 首算·用户裁决④）: classify 六态物化 backfill——
	// 启动检测式（count(status='')>0 → 后台 goroutine 预热跑·不阻塞启动）。
	// detector 缓存预热：先 Pluck distinct 组名→逐个 LookupGroup→行循环
	// （避开 N×LOWER 全表扫·§59.598 O4）。幂等（零标记：算完写回后
	// count=0 自然跳过）。大环境（22 66444 行）首次冷轮数十秒~分钟级·
	// 日志进度可见。
	// §59.601: 先等 data migrations 完成（migration187 清空三列——竞态
	// 抢跑则清空后无重算·29 实证 22 万空值滞留）。
	go func() {
		<-migrationsDone
		router.PublishTorrents().BackfillClassifyStatus(ctx, sourceDetector, log)
		// §59.603 刀1: 周期兜底 sweep——全量重算纠偏陈旧物化（「仅变更时写」
		// 零写放大幂等）。backfill（未物化空值）之后立即首扫一次+每 24h。
		// 盖触发链漏网事件（组映射变化/meta 删除/hidden 化/资产后补）·
		// 最大滞后=1 周期。
		router.PublishTorrents().SweepMaterialization(ctx, sourceDetector, log)
		ticker := time.NewTicker(24 * time.Hour)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				router.PublishTorrents().SweepMaterialization(ctx, sourceDetector, log)
			}
		}
	}()

	orphanScanner := orphan.NewScanner(clientManager, db, log)
	orphanRecovery := orphan.NewRecovery(db, siteProvider, clientManager, log)
	orphanRecovery.SetCoverageService(coverageSvc) // §59.196: 恢复链 tid 回写
	router.SetupOrphan(orphanScanner, orphanRecovery, db)
	router.SetupDebug(siteProvider)
	// §59.535 刀3: IYUU 覆盖定时任务——配置驱动（开关默认停+cron 可配·
	// 替代旧无条件每 12h 增量刷新）。任务体=全量轮询 100% 完成 hash 走共享
	// 查询层（窗口=调度周期·窗口内零请求=断点续跑）。
	syncCoverageSchedule := func() {
		const covTask = "iyuu-coverage-sync"
		_ = taskRegistry.Unregister(covTask) // 幂等注销（配置变化重注册）
		enabled, schedule, err := iyuuService.CoverageTaskConfig(context.Background())
		if err != nil {
			log.Warn("coverage schedule: read config failed", zap.Error(err))
			return
		}
		if !enabled {
			log.Info("IYUU 覆盖任务未启用（iyuu 配置 coverage_enabled=false）")
			return
		}
		window := model.CoverageWindow(schedule)
		if err := taskRegistry.Register(covTask, "coverage", schedule, func(ctx context.Context) error {
			return coverageSvc.RunCoverageSync(ctx, window)
		}); err != nil {
			log.Warn("coverage schedule register failed", zap.Error(err))
			return
		}
		log.Info("IYUU 覆盖任务已注册", zap.String("schedule", schedule), zap.Duration("window", window))
	}
	router.SetIyuuCoverageSync(syncCoverageSchedule)
	syncCoverageSchedule()

	// §59.539: 禁转标记定时复检——配置驱动（开关默认停+cron 可配·标记跟随：
	// 消失→放行/还在→滚动续期/变化→跟随/失败→原样）。
	syncNoTransferRecheck := func() {
		const task = "no-transfer-recheck"
		_ = taskRegistry.Unregister(task) // 幂等注销（配置变化重注册）
		enabled, schedule := router.PublishTorrents().NoTransferRecheckTaskConfig(context.Background())
		if !enabled {
			log.Info("禁转复检任务未启用（no_transfer_recheck_enabled=false）")
			return
		}
		if err := taskRegistry.Register(task, "publish", schedule, func(ctx context.Context) error {
			router.PublishTorrents().RunNoTransferRecheck(ctx)
			return nil
		}); err != nil {
			log.Warn("禁转复检任务注册失败", zap.Error(err))
			return
		}
		log.Info("禁转复检任务已注册", zap.String("schedule", schedule))
	}
	router.PublishTorrents().SetNoTransferRecheckSync(syncNoTransferRecheck)
	syncNoTransferRecheck()

	mux := http.NewServeMux()
	runtimeCfg := setting.NewRuntimeConfig(settingsRepo, log)

	// v0.0.255: 无条件创建 artifactGenerator（MediaInfo 提取不依赖 screenshot 开关）
	// screenshot_enabled=false 时 MpvPath="" → screenshotEngine=nil → 不截图但 MediaInfo 正常提取
	ssCfg := screenshot.Config{}
	if runtimeCfg.GetBool(ctx, setting.KeyScreenshotEnabled) {
		ssCfg.MpvPath = runtimeCfg.GetString(ctx, setting.KeyScreenshotMpvPath)
		ssCfg.Count = runtimeCfg.GetInt(ctx, setting.KeyScreenshotCount)
		ssCfg.MinInterval = runtimeCfg.GetInt(ctx, setting.KeyScreenshotMinInterval)
		ssCfg.JPEGQuality = runtimeCfg.GetInt(ctx, setting.KeyScreenshotJPEGQuality)
		ssCfg.Format = runtimeCfg.GetString(ctx, setting.KeyScreenshotFormat)
		if ssCfg.MpvPath == "" {
			ssCfg.MpvPath = "mpv"
		}
		if ssCfg.Count == 0 {
			ssCfg.Count = 6
		}
		log.Info("screenshot engine enabled for publish", zap.String("mpv_path", ssCfg.MpvPath), zap.Int("count", ssCfg.Count))
	} else {
		log.Info("screenshot disabled, but MediaInfo extraction still active")
	}
	publishPipeline.SetScreenshotConfig(ssCfg)
	publishPipeline.SetArtifactRuntimeConfig(runtimeCfg) // §59.255: 截图参数运行时动态读
	// §59.63: 截图链接缓存观察期（settings 可配，默认 30 天；<=0 关闭）——批量链 + 手动链同配
	router.SetScreenshotCacheDays(runtimeCfg.GetInt(ctx, setting.KeyScreenshotCacheDays))

	rateLimitEnabled := runtimeCfg.GetBool(ctx, setting.KeyRateLimitEnabled)
	rateLimitGlobal := runtimeCfg.GetInt(ctx, setting.KeyRateLimitGlobal)
	rateLimitWrite := runtimeCfg.GetInt(ctx, setting.KeyRateLimitWrite)
	rateLimitDownload := runtimeCfg.GetInt(ctx, setting.KeyRateLimitDownload)
	if rateLimitGlobal <= 0 {
		rateLimitGlobal = 600
	}
	if rateLimitWrite <= 0 {
		rateLimitWrite = 200
	}
	if rateLimitDownload <= 0 {
		rateLimitDownload = 50
	}
	log.Info("rate limit config",
		zap.Bool("enabled", rateLimitEnabled),
		zap.Int("global", rateLimitGlobal),
		zap.Int("write", rateLimitWrite),
		zap.Int("download", rateLimitDownload),
	)
	// §56.36: 注入动态限流配置回调（热更新）
	router.SetRateLimitConfig(func() (bool, int) {
		enabled := runtimeCfg.GetBool(ctx, setting.KeyRateLimitEnabled)
		limit := runtimeCfg.GetInt(ctx, setting.KeyRateLimitGlobal)
		if limit <= 0 {
			limit = 600
		}
		return enabled, limit
	})
	// §59.666 审计71 V-01: 背压控制器接线——发布批次槽位+生命周期面板真状态/热更新

	router.RegisterWithEndpointLimits(mux, cfg.Server.CORSOrigins, rateLimitEnabled, rateLimitGlobal, rateLimitWrite, rateLimitDownload)

	healthChecker := health.NewHealthChecker(version)
	if sqlDB, err := db.DB(); err == nil {
		healthChecker.SetDBPinger(health.NewSQLPinger(sqlDB))
	}
	mux.HandleFunc("/healthz", healthChecker.Handler)
	mux.Handle("/metrics", promhttp.Handler())

	spaHandler := frontend.SPAHandler()
	finalHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if isAPIOrWS(r.URL.Path) {
			mux.ServeHTTP(w, r)
			return
		}
		spaHandler.ServeHTTP(w, r)
	})

	var handler http.Handler = finalHandler
	handler = middleware.Metrics()(handler)
	handler = middleware.RequestLogger(log)(handler)

	if len(cfg.Security.TrustedProxies) > 0 {
		if err := middleware.SetTrustedProxies(cfg.Security.TrustedProxies); err != nil {
			log.Warn("failed to set trusted proxies", zap.Error(err))
		}
	} else {
		// §59.645 V-8: 未配置 trusted proxies 的语义提示——默认不信任
		// 代理头（偏安全）；反代部署下登录锁定/IP 审计退化成代理 IP
		// （可能锁定误伤/审计粒度变粗）——部署文档强调反代场景必配。
		log.Info("trusted proxies not configured: proxy headers (X-Forwarded-For/X-Real-IP) will be ignored; login lockout/IP audit will see proxy IP behind a reverse proxy")
	}

	addr := fmt.Sprintf("%s:%d", cfg.Server.Host, cfg.Server.Port)
	srv := &http.Server{
		Addr:              addr,
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      60 * time.Second,
		IdleTimeout:       120 * time.Second,
		MaxHeaderBytes:    1 << 20,
	}

	syncManager := scheduler.NewSyncManager(setting.NewRuntimeConfig(settingsRepo, log), log)
	statsSyncSvc := site.NewStatsSyncService(ctx, db, adapterFactory, log)
	registerSchedulerTasks(taskRegistry, syncManager, router.SystemHandler(), siteProvider, clientManager, rssEngine, seedingEngine, publishPipeline, freeWaitMonitor, statsSyncSvc, notifyService, settingsRepo, db, log)
	// §59.792: TR 黑名单服务注入（registerSchedulerTasks 构造后——
	// 静态端点+开关指令+baseURL）。
	// §59.796 V-2031-07: 端点地址由 cfg.Server 单点推导（原
	// blocklistPublicURL 读 PTF_HOST/PORT 与监听配置脱钩）；settings
	// handler 注入同值（前端 placeholder 同源）。
	if blocklistSvc != nil {
		blocklistEndpoint = publicEndpointBaseURL(cfg) + blocklist.EndpointPath
		router.SetPublicBaseURL(publicEndpointBaseURL(cfg))
		router.SetBlocklistService(blocklistSvc)
		router.Settings().SetBlocklistAutoURL(blocklistEndpoint)
	}
	reseedEngine.RegisterAllTaskSchedules(ctx)
	reseedEngine.StartInjectionConsumer(ctx)
	api.ApplySchedulerOverrides(ctx, db, taskRegistry, log)

	if err := clientManager.LoadClients(ctx); err != nil {
		log.Warn("some clients failed to connect", zap.Error(err))
	}

	// §59.796 V-2031-03: 首启黑名单同步移到 LoadClients 之后（原在
	// registerSchedulerTasks 内早于客户端加载与 HTTP 监听）。
	if blocklistSvc != nil {
		go blocklistStartupSync(ctx, blocklistSvc, blocklistEndpoint, log)
	}

	if err := seedingEngine.Start(ctx); err != nil {
		log.Warn("seeding engine start warning", zap.Error(err))
	}

	eventBus.Register(seedingEngine)
	eventBus.Register(publishPipeline)

	if err := rssEngine.Start(ctx); err != nil {
		log.Warn("rss engine start warning", zap.Error(err))
	}

	if err := reseedEngine.Start(ctx); err != nil {
		log.Warn("reseed engine start warning", zap.Error(err))
	}

	if err := completionWatcher.Start(ctx); err != nil {
		log.Warn("completion watcher start warning", zap.Error(err))
	}

	downloadSyncer := download.NewSyncer(db, clientManager, runtimeCfg, log)
	// §59.603 刀3: hidden 化重算钩注入（syncer→api 层闭包桥——§59.578 先例）
	downloadSyncer.SetOnHiddenReclassify(func(ctx context.Context, hashes []string) {
		if err := router.PublishTorrents().ReclassifyByHashes(ctx, hashes); err != nil {
			log.Warn("reclassify after hidden failed", zap.Int("hashes", len(hashes)), zap.Error(err))
		}
	})
	// §59.605 刀3f: 手动链（Tab3 重截）截图落地+簇级覆盖后物化重算桥
	// （跨 handler 闭包——SetOnHiddenReclassify 同款先例）
	router.ManualForward().SetOnShotsLanded(func(ctx context.Context, hashes []string) {
		if err := router.PublishTorrents().ReclassifyByHashes(ctx, hashes); err != nil {
			log.Warn("reclassify after manual shots failed", zap.Int("hashes", len(hashes)), zap.Error(err))
		}
	})
	go downloadSyncer.Run(ctx)

	// §59.630 刀2：自动发布 worker（全系统第一个自动发布执行器——双节拍
	// 30s 主轮〔waiting 复查+新簇〕·5min 评估轮 §59.631 留位）。装配对齐
	// Syncer/CompletionWatcher 先例（go Run+service ctx 停机总闸）。
	//
	// §59.658 审计66 V-05: 编排两类对象声明——①Registry 调度任务（上
	// 面 register 注册·Scheduler 页面可见可管理）②常驻 worker（本
	// downloadSyncer/autoPublishWorker/rssEngine 等·go Run+ctx 取消
	// 退出契约〔select ctx.Done〕·不在 Scheduler 页面）。停机链 :911
	// 的显式 Stop 顺序只覆盖①与有界引擎·②类靠 service ctx 取消异步
	// 退出（srv.Shutdown 后 cancel——已核查两 worker 均有 ctx.Done
	// return 分支）。「调度器正常≠后台全部正常」——排障须两类分开看。
	autoPublishWorker := api.NewAutoPublishWorker(router.PublishTorrents(), log)
	autoPublishWorker.SetBaseCtx(ctx)
	go autoPublishWorker.Start(ctx)

	if err := taskRegistry.Start(ctx); err != nil {
		log.Error("failed to start task registry", zap.Error(err))
	}
	syncManager.Start(ctx)
	sideLoadMgr.Start(ctx)

	go func() {
		sigCh := make(chan os.Signal, 1)
		signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
		sig := <-sigCh
		log.Info("received shutdown signal", zap.String("signal", sig.String()))
		cancel()

		shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer shutdownCancel()

		_ = taskRegistry.Stop()
		syncManager.Stop()
		rssEngine.Stop()
		sideLoadMgr.Stop()
		_ = seedingEngine.Stop(ctx)
		reseedEngine.Stop()
		completionWatcher.Stop()
		router.Stop()
		authManager.Stop()
		memMonitor.Stop()
		close(stopCh)

		if err := srv.Shutdown(shutdownCtx); err != nil {
			log.Error("server shutdown error", zap.Error(err))
		}

		// §59.563 刀B: EventBus 停机排空——srv.Shutdown 后（HTTP 停·各引擎
		// 已在上方 Stop·新 Publish 源头枯竭）Close 拒新+排空缓冲；限时 join
		// dispatch 作停机观测（超时放行——进程退出兜底）。补齐 Stop 链最后
		// 一块缺位（审计 02 §3.1 P1）。
		eventBus.Close()
		select {
		case <-eventBus.Done():
			log.Info("event bus drained")
		case <-time.After(pusher.EventBusDrainTimeout):
			log.Warn("event bus drain timeout, exiting")
		}

		// 审计 50 刀4 回归审核修④：通知聚合缓冲停机 flush（#425 防丢——
		// Close 零调用方=死挂点·batch/digest 缓冲随进程退出丢失）。
		// 短超时（Finalize 形态：Background+限时——附录A context 四类约定）。
		flushCtx, flushCancel := context.WithTimeout(context.Background(), 10*time.Second)
		notifyService.Close(flushCtx)
		flushCancel()
	}()

	// §59.759 刀D2: OTA 健康点确认——启动链末端（全部组件 Start+server
	// 即将监听=§59.167 崩点全链覆盖）。删 pending+清黑名单 target 条目
	// （O2 防死条目）。startup guard 读到 pending 时才有动作——常态无文件
	// 幂等零成本。
	if exePath, err := os.Executable(); err == nil {
		if exePath, err = filepath.EvalSymlinks(exePath); err == nil {
			ota.RemovePending(filepath.Dir(exePath))
			ota.ClearBlacklistEntry(filepath.Dir(exePath), version)
		}
	}

	log.Info("server listening", zap.String("addr", addr))
	if cfg.Server.TLSEnabled {
		log.Info("TLS enabled", zap.String("cert", cfg.Server.TLSCert))
		if err := srv.ListenAndServeTLS(cfg.Server.TLSCert, cfg.Server.TLSKey); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Error("server error", zap.Error(err))
			os.Exit(1) //nolint:gocritic
		}
	} else {
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Error("server error", zap.Error(err))
			os.Exit(1) //nolint:gocritic
		}
	}

	log.Info("pt-forward stopped")
}

type broadcasterWriter struct {
	b *api.LogBroadcaster
}

func (bw *broadcasterWriter) Write(p []byte) (int, error) {
	line := strings.TrimRight(string(p), "\n")
	if line != "" {
		bw.b.Broadcast(line)
	}
	return len(p), nil
}

func (bw *broadcasterWriter) Sync() error { return nil }

func newDefaultLogger() *zap.Logger {
	encCfg := zap.NewProductionEncoderConfig()
	encCfg.TimeKey = "ts"
	encCfg.EncodeTime = zapcore.ISO8601TimeEncoder
	core := zapcore.NewCore(
		zapcore.NewJSONEncoder(encCfg),
		zapcore.AddSync(os.Stdout),
		zapcore.InfoLevel,
	)
	return zap.New(util.NewSanitizerCore(core), zap.AddCaller(), zap.AddStacktrace(zapcore.ErrorLevel))
}

// logCompressEnabled §59.864: Compress 指针消费（nil=未设→true 兜底·
// 与 loader 兜底同语义——config 直构路径〔测试/默认〕防御）。
func logCompressEnabled(cfg model.LogConfig) bool {
	return cfg.Compress == nil || *cfg.Compress
}

type dateRotatingWriter struct {
	mu         sync.Mutex
	dir        string
	prefix     string
	current    *os.File
	curDate    string
	compress   bool
	retainDays int // §59.656 刀1：过期删除天数（0=永久保留）
}

func newDateRotatingWriter(dir, prefix string, compress bool) *dateRotatingWriter {
	return &dateRotatingWriter{dir: dir, prefix: prefix, compress: compress, retainDays: 30}
}

// setRetainDays §59.656 刀1：文件日志过期删除天数（0=永久保留）
func (w *dateRotatingWriter) setRetainDays(days int) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if days >= 0 {
		w.retainDays = days
	}
}

func (w *dateRotatingWriter) todayFile() string {
	return filepath.Join(w.dir, w.prefix+"-"+time.Now().Format("2006-01-02")+".log")
}

func (w *dateRotatingWriter) Write(p []byte) (int, error) {
	today := time.Now().Format("2006-01-02")
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.curDate != today {
		if w.current != nil {
			oldName := w.current.Name()
			_ = w.current.Close()
			if w.compress {
				compressFile(oldName)
			}
		}
		// §59.656 刀1：rollover 时惰性清旧文件（一天首次写触发）
		w.cleanupOldFiles(today)
		f, err := os.OpenFile(w.todayFile(), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
		if err != nil {
			return 0, err
		}
		w.current = f
		w.curDate = today
	}
	return w.current.Write(p)
}

// compressStale §59.873: 启动补偿压缩——跨重启遗留的旧裸文件收编。
// 翻转时压缩只挂 Write 分支（curDate != today 且 current != nil）；Close
// 只关不压+新进程 curDate 空 → 跨重启的旧文件（error-only 稀疏写入面高
// 概率：99 案 01-01 error 735M 裸·同日主日志正常 gz）永无压缩机会（裸
// 体量存留 30 天）。启动扫描一遍：本 prefix·非今天·日期命名的裸 .log
// 补压缩。幂等双门：.gz 已存在跳过（防重写）；compress=false（用户显式
// 语义）直接返回。失败静默合理：logger 构造中不可打日志；下次启动重试
// +30 天清理兜底。
func (w *dateRotatingWriter) compressStale(today string) {
	if !w.compress {
		return
	}
	entries, err := os.ReadDir(w.dir)
	if err != nil {
		return
	}
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name := e.Name()
		if !strings.HasPrefix(name, w.prefix+"-") || !strings.HasSuffix(name, ".log") {
			continue
		}
		// 从文件名提取日期（复用 cleanupOldFiles 解析模式）
		datePart := strings.TrimSuffix(strings.TrimPrefix(name, w.prefix+"-"), ".log")
		if len(datePart) != 10 || datePart >= today {
			continue // 今日活跃文件（字典序同格式可比）或非日期命名
		}
		if _, err := os.Stat(filepath.Join(w.dir, name+".gz")); err == nil {
			continue // 幂等——已有 gz（防重写）
		}
		compressFile(filepath.Join(w.dir, name))
	}
}

// cleanupOldFiles §59.656 刀1：过期日志文件惰性清理（rollover 时调用·零新调度）
func (w *dateRotatingWriter) cleanupOldFiles(today string) {
	if w.retainDays <= 0 {
		return // 0=永久保留
	}
	cutoff, err := time.Parse("2006-01-02", today)
	if err != nil {
		return
	}
	cutoff = cutoff.AddDate(0, 0, -w.retainDays)
	entries, err := os.ReadDir(w.dir)
	if err != nil {
		return
	}
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name := e.Name()
		if !strings.HasPrefix(name, w.prefix+"-") {
			continue
		}
		// 从文件名提取日期（prefix-YYYY-MM-DD.log[.gz]）
		datePart := strings.TrimPrefix(name, w.prefix+"-")
		datePart = strings.TrimSuffix(datePart, ".log")
		datePart = strings.TrimSuffix(datePart, ".gz")
		if len(datePart) != 10 {
			continue
		}
		fileDate, err := time.Parse("2006-01-02", datePart)
		if err != nil {
			continue
		}
		if fileDate.Before(cutoff) {
			os.Remove(filepath.Join(w.dir, name))
		}
	}
}

func (w *dateRotatingWriter) Sync() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.current != nil {
		return w.current.Sync()
	}
	return nil
}

func (w *dateRotatingWriter) Close() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.current != nil {
		err := w.current.Close()
		w.current = nil
		return err
	}
	return nil
}

func reconfigureLogger(cfg model.LogConfig, broadcaster *api.LogBroadcaster) *zap.Logger {
	var level zapcore.Level
	if err := level.Set(cfg.Level); err != nil {
		level = zapcore.InfoLevel
	}

	_ = os.MkdirAll(cfg.Directory, 0o750)

	encCfg := zap.NewProductionEncoderConfig()
	encCfg.TimeKey = "ts"
	encCfg.EncodeTime = zapcore.ISO8601TimeEncoder

	var encoder zapcore.Encoder
	if cfg.Format == "console" {
		encoder = zapcore.NewConsoleEncoder(encCfg)
	} else {
		encoder = zapcore.NewJSONEncoder(encCfg)
	}

	cores := []zapcore.Core{
		zapcore.NewCore(encoder, zapcore.AddSync(os.Stdout), level),
	}

	w := newDateRotatingWriter(cfg.Directory, "pt-forward", logCompressEnabled(cfg))
	// §59.864: writer 轨天数接线（config 域统一）——§59.656 rollover 惰性
	// 清理轨与 startup 轨（cleanupOldLogs）双轨同语义（loader 已兜底 30）。
	w.setRetainDays(cfg.MaxAgeDays)
	w.compressStale(time.Now().Format("2006-01-02")) // §59.873: 启动补偿压缩（跨重启遗留）
	cores = append(cores, zapcore.NewCore(encoder, zapcore.AddSync(w), level))

	// error 级别独立文件，方便快速排查
	errW := newDateRotatingWriter(cfg.Directory, "pt-forward-error", logCompressEnabled(cfg))
	errW.setRetainDays(cfg.MaxAgeDays) // §59.864 同接
	errW.compressStale(time.Now().Format("2006-01-02")) // §59.873 同上
	errLevel := zapcore.ErrorLevel
	cores = append(cores, zapcore.NewCore(encoder, zapcore.AddSync(errW), errLevel))

	// SSE 实时推送 core
	if broadcaster != nil {
		sseSyncer := &broadcasterWriter{b: broadcaster}
		cores = append(cores, zapcore.NewCore(encoder, zapcore.AddSync(sseSyncer), level))
	}

	cleanupOldLogs(cfg)

	// §59.863: sanitize 逐 sink 后 tee——恢复逐 sink 级别语义。原「sanitizer
	// 包裹 tee」组合旁路：SanitizerCore.Check 用 tee 的 OR-Enabled AddCore
	// 自身，Write 直接 tee.Write 无条件下沉全部子核——绕过每子核级别过滤
	// → error 文件（ErrorLevel 独立流）实收 cfg.Level 起全部日志（99 风暴日
	// 14G+14G 孪生·29 实测 info 灌入 error 文件·全舰队磁盘写量翻倍）。
	// 逐 sink 包裹后：Check 流经每 sink 的 sanitizer（s.Core.Enabled=该
	// sink 自身级别）→ 级别正确·净化语义全保留（含 SSE 流）。
	for i := range cores {
		cores[i] = util.NewSanitizerCore(cores[i])
	}
	// §59.865: 限频聚合 core（最外层）——同键高频重复抑制+5 分钟汇总。
	// Check 放行则委托 tee per-sink Check（级别语义完整保留）；全 sink
	// 统一受保护（真失败风暴 242 syncer:851 2.7 万条/天→前 10/分钟+
	// 汇总行）。flush goroutine 生命周期=进程（§59.865 架构边界）。
	limited := util.NewRateLimitCore(zapcore.NewTee(cores...))
	return zap.New(limited, zap.AddCaller(), zap.AddStacktrace(zapcore.ErrorLevel))
}

func cleanupOldLogs(cfg model.LogConfig) {
	if cfg.MaxAgeDays <= 0 {
		return
	}
	cutoff := time.Now().AddDate(0, 0, -cfg.MaxAgeDays)
	entries, err := os.ReadDir(cfg.Directory)
	if err != nil {
		return
	}
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			continue
		}
		if info.ModTime().Before(cutoff) {
			_ = os.Remove(filepath.Join(cfg.Directory, entry.Name()))
		}
	}
}

func compressFile(path string) {
	src, err := os.Open(path) //nolint:gosec
	if err != nil {
		return
	}

	dst, err := os.Create(path + ".gz") //nolint:gosec
	if err != nil {
		_ = src.Close()
		return
	}

	gw := gzip.NewWriter(dst)

	_, copyErr := io.Copy(gw, src)

	_ = gw.Close()
	_ = dst.Close()
	_ = src.Close()

	if copyErr != nil {
		_ = os.Remove(path + ".gz")
		return
	}
	_ = os.Remove(path)
}

func initDB(cfg *config.Config, log *zap.Logger, ctx context.Context) (*gorm.DB, error) {
	var logLevel logger.LogLevel
	switch cfg.Database.LogLevel {
	case "silent":
		logLevel = logger.Silent
	case "error":
		logLevel = logger.Error
	case "warn":
		logLevel = logger.Warn
	case "info":
		logLevel = logger.Info
	default:
		logLevel = logger.Warn
	}

	gormCfg := &gorm.Config{
		// §59.167 PT31 实战：Default logger 把 ErrRecordNotFound 也按 Error 染色
		// 打印（site_config_overrides/migration 幂等查空/首次 admin 流——全是正常
		// 业务噪音刷屏）。定制 logger 忽略 RecordNotFound——真 SQL 错误仍打。
		Logger: logger.New(
			stdlog.New(os.Stdout, "\r\n", stdlog.LstdFlags),
			logger.Config{
				SlowThreshold:             200 * time.Millisecond,
				LogLevel:                  logLevel,
				IgnoreRecordNotFoundError: true,
				Colorful:                  true,
			},
		),
	}

	var db *gorm.DB
	var err error

	switch cfg.Database.Driver {
	case "mysql":
		db, err = gorm.Open(mysql.Open(cfg.Database.MySQLDSN), gormCfg)
	case "sqlite":
		dbDir := filepath.Dir(cfg.Database.SQLitePath)
		if dbDir != "" && dbDir != "." {
			_ = os.MkdirAll(dbDir, 0o750)
		}
		// §59.37: _wal_autocheckpoint=4000（16MB）——默认 1000 页在有持续读事务 +
		// 长事务 DELETE 的负载下 checkpoint 长期被阻塞，WAL 无限增长（243 实证 4.5GB）
		// §59.832 刀B: _busy_timeout 从硬编码 5000 改配置化（默认 15000——28 弥散
		// 锁的 busy 等待窗扩三倍「报错丢失→排队等待」；≤0 用默认）。
		busyTimeout := cfg.Database.BusyTimeout
		if busyTimeout <= 0 {
			busyTimeout = 15000
		}
		dsn := cfg.Database.SQLitePath + fmt.Sprintf(
			"?_journal_mode=WAL&_busy_timeout=%d&_synchronous=NORMAL&_wal_autocheckpoint=4000", busyTimeout)
		db, err = gorm.Open(sqlite.Open(dsn), gormCfg)
	default:
		return nil, fmt.Errorf("unsupported database driver: %s", cfg.Database.Driver)
	}

	if err != nil {
		return nil, fmt.Errorf("open database: %w", err)
	}

	sqlDB, err := db.DB()
	if err != nil {
		return nil, fmt.Errorf("get underlying sql.DB: %w", err)
	}

	sqlDB.SetMaxOpenConns(cfg.Database.MaxOpenConns)
	sqlDB.SetMaxIdleConns(cfg.Database.MaxIdleConns)
	sqlDB.SetConnMaxLifetime(30 * time.Minute)
	sqlDB.SetConnMaxIdleTime(5 * time.Minute)

	if cfg.Database.Driver == "sqlite" {
		// §59.832 刀A-A3: 启动 TRUNCATE（原 FULL——只同步不收缩文件）。TRUNCATE
		// = FULL + 物理归零：每次 OTA/手动重启即收缩 WAL 高水位（28 实测 393M），
		// 把「重启重置周期计时器」的原病根反转为「重启即治疗」（发版日 11 次重启
		// 使 6h 周期任务存活不足——C3 修正）。原 6h TRUNCATE goroutine 删除
		// （C2 合并——周期 TRUNCATE 由 wal_checkpoint scheduler 任务同刀升级
		// 承载，单一机制单点）。三值（busy/log/checkpointed）可观测：busy>0=有
		// 读者未跟进（正常形态·不报错）。
		var ckBusy, ckLog, ckDone int64
		if err := sqlDB.QueryRowContext(ctx, "PRAGMA wal_checkpoint(TRUNCATE)").Scan(&ckBusy, &ckLog, &ckDone); err != nil {
			log.Warn("failed to truncate-checkpoint WAL on startup", zap.Error(err))
		} else {
			log.Info("sqlite WAL truncate checkpoint on startup",
				zap.Int64("busy", ckBusy), zap.Int64("wal_pages", ckLog), zap.Int64("checkpointed", ckDone))
		}
	}

	return db, nil
}

func initEncryption(cfg *config.Config, configPath string, db *gorm.DB, log *zap.Logger) error {
	key := cfg.Security.EncryptionKey
	keyFromDB := false
	if key == "" {
		settingsRepo := setting.NewRepository(db)
		ctx := context.Background()
		stored, err := settingsRepo.Get(ctx, "encryption_key")
		if err == nil && stored != "" {
			key = stored
			keyFromDB = true
		}
	}
	if key == "" {
		// Auto-generate on first run
		generated, err := crypto.GenerateRandomKey()
		if err != nil {
			return fmt.Errorf("generate encryption key: %w", err)
		}
		key = generated

		// Write to config.yaml (preferred: key separated from DB)
		if configPath != "" {
			if err := writeEncryptionKeyToConfig(configPath, key); err != nil {
				log.Warn("failed to write encryption_key to config, falling back to DB", zap.Error(err))
				// Fallback: store in DB
				settingsRepo := setting.NewRepository(db)
				if err := settingsRepo.Set(context.Background(), "encryption_key", key); err != nil {
					return fmt.Errorf("save generated encryption key: %w", err)
				}
			} else {
				log.Info("encryption_key auto-generated and written to config file", zap.String("path", configPath))
			}
		} else {
			// No config path, store in DB
			settingsRepo := setting.NewRepository(db)
			if err := settingsRepo.Set(context.Background(), "encryption_key", key); err != nil {
				return fmt.Errorf("save generated encryption key: %w", err)
			}
			log.Info("encryption_key auto-generated and stored in database")
		}
	}
	// §仓库安全-3（R-02 定案）：密钥永不进 DB——自动迁移与残留清理
	// a) key 来自 config：DB 若有旧版同步的残留行（stored==key）→ 清理
	// b) key 来自 DB fallback：config 可写则迁移（写 config 成功后删 DB 行）
	syncRepo := setting.NewRepository(db)
	if stored, _ := syncRepo.Get(context.Background(), "encryption_key"); stored != "" {
		if stored == key && keyFromDB && configPath != "" {
			// §仓库安全-12 回归审核修：替换式（追加式在 config 已有 security 段时产生双段）
			if err := replaceEncryptionKeyInConfig(configPath, key); err == nil {
				// §59.564 刀C: 清理失败 Warn（不影响迁移结果·下次启动重清）
				if err := syncRepo.Delete(context.Background(), "encryption_key"); err != nil {
					log.Warn("clear migrated encryption_key row failed (next startup retries)", zap.Error(err))
				}
				log.Info("encryption_key migrated from DB to config file (\u00a7\u4ed3\u5e93\u5b89\u5168-3)", zap.String("path", configPath))
			} else {
				log.Warn("config not writable, key temporarily stays in DB", zap.Error(err))
			}
		} else {
			// §59.564 刀C: 同上
			if err := syncRepo.Delete(context.Background(), "encryption_key"); err != nil {
				log.Warn("clear legacy encryption_key row failed (next startup retries)", zap.Error(err))
			}
			log.Info("cleared legacy encryption_key row in DB (\u00a7\u4ed3\u5e93\u5b89\u5168-3: key never in DB)")
		}
	}
	enc, err := crypto.NewCredentialEncryptor(key)
	if err != nil {
		return fmt.Errorf("init credential encryptor: %w", err)
	}
	if err := crypto.RegisterCallbacks(db, enc, log); err != nil {
		return fmt.Errorf("register crypto callbacks: %w", err)
	}
	if err := crypto.MigratePlaintext(db, enc, log); err != nil {
		log.Warn("plaintext migration warning", zap.Error(err))
	}
	log.Info("credential encryption initialized")
	return nil
}

func writeEncryptionKeyToConfig(configPath, key string) error {
	content, err := os.ReadFile(configPath)
	if err != nil {
		if os.IsNotExist(err) {
			// Create new config file
			return os.WriteFile(configPath, []byte("security:\n  encryption_key: "+key+"\n"), 0640)
		}
		return err
	}

	// Append security section to existing config
	trimmed := strings.TrimSpace(string(content))
	if trimmed == "" {
		return os.WriteFile(configPath, []byte("security:\n  encryption_key: "+key+"\n"), 0640)
	}
	return os.WriteFile(configPath, []byte(trimmed+"\n\nsecurity:\n  encryption_key: "+key+"\n"), 0640)
}

func resetAdminPassword(db *gorm.DB, newPassword string, log *zap.Logger) error {
	if err := auth.ValidatePasswordStrength(newPassword); err != nil {
		return fmt.Errorf("密码强度不足: %w", err)
	}
	repo := auth.NewGormAuthRepository(db)
	ctx := context.Background()
	user, err := repo.GetByUsername(ctx, "admin")
	if err != nil {
		return fmt.Errorf("find admin user: %w", err)
	}
	hash, err := auth.HashPassword(newPassword)
	if err != nil {
		return fmt.Errorf("hash password: %w", err)
	}
	user.PasswordHash = hash
	if err := repo.Update(ctx, user); err != nil {
		return fmt.Errorf("update admin user: %w", err)
	}
	// §59.645 V-2: 补齐吊销语义（原仅改哈希——refresh token 继续有效+
	// 运行实例无感知·与 Web 改密〔换锁〕语义不一致）。离线进程直接写
	// settings：①轮换 jwt_signing_key（旧 access+refresh 全失效——与
	// HandlePassword 的 RotateSigningKey 同效〔Web 通道走内存热替换·
	// CLI 通道靠重启加载新 key——忘密码场景本就是停机处理好时机〕）
	// ②清 refresh_tokens（持久化凭证记录——旧 key 下天然失效·清除
	// 兼顾干净性）。威胁模型定位（用户定案）：CLI 可执行=OS 级沦陷已
	// 是死局——本补齐的真实价值=用户 reset 自救时顺手踢网络层偷
	// token 的早期小偷（场景 B·非防 OS 级攻击者）。
	settingsRepo := setting.NewRepository(db)
	if err := rotateSigningKeyOffline(ctx, settingsRepo, log); err != nil {
		return fmt.Errorf("rotate signing key: %w", err)
	}
	if err := settingsRepo.Delete(ctx, "refresh_tokens"); err != nil {
		log.Warn("clear refresh_tokens setting failed", zap.Error(err))
	}
	return nil
}

// rotateSigningKeyOffline §59.645 V-2: CLI 离线换锁——生成新 32 字节
// key 持久化 settings.jwt_signing_key（base64·与 NewAuthManagerWithSettings
// 的加载形态对齐）。运行中实例重启后加载新 key——旧 token 全失效。
func rotateSigningKeyOffline(ctx context.Context, settingsRepo *setting.Repository, log *zap.Logger) error {
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		return fmt.Errorf("generate key: %w", err)
	}
	encoded := base64.StdEncoding.EncodeToString(key)
	if err := settingsRepo.Set(ctx, "jwt_signing_key", encoded); err != nil {
		return fmt.Errorf("persist key: %w", err)
	}
	log.Info("JWT signing key rotated (offline)", zap.String("new_key_prefix", encoded[:8]))
	return nil
}

func isAPIOrWS(path string) bool {
	return path == "/healthz" ||
		path == "/metrics" ||
		len(path) >= 5 && path[:5] == "/api/" ||
		len(path) >= 3 && path[:3] == "/ws" ||
		len(path) >= 13 && path[:13] == "/cookiecloud/"
}

func registerSchedulerTasks(
	registry *scheduler.Registry,
	syncMgr *scheduler.SyncManager,
	sysHandler *api.SystemHandler,
	siteProvider *site.Provider,
	clientMgr *client.Manager,
	rssEngine *rss.Engine,
	seedingEngine *seeding.Engine,
	publishPipeline *publish.Pipeline,
	freeWaitMonitor *seeding.FreeWaitMonitor,
	statsSync *site.StatsSyncService,
	notifyService *notification.Service,
	settingsRepo *setting.Repository,
	db *gorm.DB,
	log *zap.Logger,
) {
	_ = syncMgr
	_ = siteProvider

	// §59.658 审计66 V-06: 注册失败收集汇总（原逐条 log.Error 分散——
	// 静默缺失风险面：关键任务缺位服务看似正常·一条汇总 ERROR 使
	// 「注册有失败」这个事实在启动日志可一眼定位。不阻断启动：维护
	// 任务缺失≠服务不可用·受保护环境下阻断反而制造不可用）
	var registerFailures []string
	register := func(name, taskType, schedule string, handler scheduler.TaskFunc) {
		if err := registry.Register(name, taskType, schedule, handler); err != nil {
			log.Error("failed to register scheduler task", zap.String("name", name), zap.Error(err))
			registerFailures = append(registerFailures, name)
		}
	}

	register("client_ping", "maintenance", "*/5 * * * *", func(ctx context.Context) error {
		clientMgr.HealthCheck(ctx)
		return nil
	})

	register("seeding_cleanup", "seeding", "0 */6 * * *", func(ctx context.Context) error {
		cleaned, err := seedingEngine.CleanupStale(ctx)
		if err != nil {
			return err
		}
		if cleaned > 0 {
			log.Info("seeding cleanup removed stale records", zap.Int64("count", cleaned))
		}
		return nil
	})

	// §59.759 刀E: 自动更新任务〔scheduler 全套白拿：调度/Reschedule 热重载
	// /Trigger 手动触发/任务列表 UI/停机链〕。默认 cron 每 5min〔用户定案
	// 2026-12-22——强制更新语义下快速发现新版；GitHub fresh=1 12 次/h 远低
	// 60/h 匿名限额〕；用户可在任务列表改排期；enabled=settings 键
	// auto_update_enabled〔默认 false——handler 开头门，Trigger 同尊重 S4〕。
	register("auto_update", "update", "*/5 * * * *", func(ctx context.Context) error {
		return sysHandler.AutoUpdateTask(ctx)
	})

	// §59.670 刀3：刷流域评估节奏 per-任务化——两入口分工：
	// ·seeding_auto_delete（30min·行为不变）：配置级共享阶段（磁盘保护/
	//   折扣刷新/pending 清理/评分清理——EvaluateSharedPhases）
	// ·seeding_rule_tasks（1min tick）：per-任务 due（任务自带 eval_cron
	//   只对任务本身生效——对齐下载域 evaluateDueTasks 模式〔含刀2 解除〕）
	register("seeding_auto_delete", "seeding", "*/30 * * * *", func(ctx context.Context) error {
		configs, err := seedingEngine.ListConfigs(ctx)
		if err != nil {
			return err
		}
		for _, cfg := range configs {
			result, evalErr := seedingEngine.EvaluateSharedPhases(ctx, cfg.ClientUID, cfg)
			if evalErr != nil {
				log.Warn("seeding auto-delete evaluate failed", zap.Uint("client_uid", cfg.ClientUID), zap.Error(evalErr))
				continue
			}
			if result.Paused > 0 || result.Deleted > 0 {
				log.Info("seeding auto-delete",
					zap.Uint("client_uid", cfg.ClientUID),
					zap.Int("evaluated", result.Evaluated),
					zap.Int("paused", result.Paused),
					zap.Int("deleted", result.Deleted),
				)
			}
		}
		return nil
	})

	// §59.670 刀3：per-任务评估 tick（到期判定+水位+孤儿清理在引擎内——
	// 未到期零成本〔仅查任务表·不拉种子不建 context〕）
	register("seeding_rule_tasks", "seeding", "* * * * *", func(ctx context.Context) error {
		return seedingEngine.EvaluateDueTasks(ctx)
	})

	register("seeding_traffic_stats", "seeding", "*/10 * * * *", func(ctx context.Context) error {
		return seedingEngine.CollectTrafficStats(ctx)
	})

	register("rss_disk_budget_expire", "rss", "*/5 * * * *", func(_ context.Context) error {
		rssEngine.ExpireDiskBudget()
		return nil
	})

	// §59.733: detectCache 全局淘汰（失败条目孤儿回收——feed 消失种的
	// 负缓存条目周期清扫·1h 周期对齐搜索缓存清理 §59.679 先例）
	register("rss_detect_cache_expire", "rss", "0 * * * *", func(_ context.Context) error {
		removed := rssEngine.ExpireDetectCache()
		if removed > 0 {
			log.Info("detect cache expired", zap.Int("removed", removed))
		}
		return nil
	})

	// §59.679 审计81 V-05：过期搜索缓存自动清理（原仅读取 TTL 过滤·
	// 过期行永不删——6h 周期删除已过期行〔expires_at < now〕）。
	register("search_cache_cleanup", "maintenance", "0 */6 * * *", func(ctx context.Context) error {
		deleted, err := fingerprint.NewRepository(db, log).CleanExpiredSearchCache(ctx)
		if err != nil {
			return err
		}
		if deleted > 0 {
			log.Info("search cache cleanup", zap.Int64("deleted", deleted))
		}
		return nil
	})

	register("rss_cleanup_old_seen", "maintenance", "0 3 * * *", func(ctx context.Context) error {
		cleaned, err := rssEngine.CleanupOldData(ctx)
		if err != nil {
			return err
		}
		if cleaned > 0 {
			log.Info("cleaned old RSS seen records", zap.Int64("count", cleaned))
		}
		return nil
	})

	register("traffic_data_cleanup", "maintenance", "0 3 * * *", func(ctx context.Context) error {
		// §59.229: 守卫 d>=7 曾把 §59.152 定案的默认 "1" 静默拒绝——实际永远
		// 30 天保留，fnos 环境 1.018 亿行/23G 实证（fnos DB 治理案）。放宽 d>=1。
		retentionDays := 30
		if v, err := settingsRepo.Get(ctx, setting.KeyTorrentTrafficRetentionDays); err == nil && v != "" {
			if d, pErr := strconv.Atoi(v); pErr == nil {
				if d == 0 {
					// §59.656 刀1：0=永不清（用户主权否决）
					log.Info("traffic cleanup: skipped (0=永不清)")
					return nil
				}
				if d >= 1 {
					retentionDays = d
				}
			}
		}
		cutoff := time.Now().AddDate(0, 0, -retentionDays)
		// §59.832 刀A-A2: 分批 DELETE——单事务巨删持锁分钟级（fnos 364 万行/天
		// 2.5min 持锁·03:00 风暴实证；28 同款 2.7~28min；243 静音同款）。批间
		// 释放写锁给并发写方与 checkpoint。§59.37 scoring 模板单点化；错误
		// 如实上抛（原单事务版吞错——空态三问 Q3 修复）。聚合表 7 天保留
		// （Vertex tracker_flow 模式）。
		tc, tcErr := dbpkg.DeleteInBatches(ctx, db, "torrent_traffic", "recorded_at < ?", 0, cutoff)
		sc, scErr := dbpkg.DeleteInBatches(ctx, db, "downloader_speed_snapshots", "recorded_at < ?", 0, cutoff)
		sf, sfErr := dbpkg.DeleteInBatches(ctx, db, "site_traffic_flows", "recorded_at < ?", 0, time.Now().AddDate(0, 0, -7))
		if tc > 0 || sc > 0 || sf > 0 {
			log.Info("cleaned old traffic data",
				zap.Int64("torrent_traffic", tc),
				zap.Int64("speed_snapshots", sc),
				zap.Int64("site_traffic_flows", sf),
				zap.Int("retention_days", retentionDays))
		}
		return errors.Join(tcErr, scErr, sfErr)
	})

	// §59.153: VACUUM 30 天一次（删除后 SQLite 空闲页不归还 OS——243 实测 3400 万行
	// 删除后文件仍 8.9GB 需手动 VACUUM 收缩至 1.5GB；定时化后不再需要手动干预）
	register("db_vacuum", "maintenance", "0 5 1 * *", func(ctx context.Context) error {
		if sqlDB, err := db.DB(); err == nil {
			if _, err := sqlDB.ExecContext(ctx, "VACUUM"); err != nil {
				log.Warn("db vacuum failed", zap.Error(err))
			} else {
				log.Info("db vacuum done")
			}
		}
		return nil
	})

	// §59.152→§59.832 刀A-A3: WAL 周期 TRUNCATE checkpoint（原 PASSIVE——只落盘
	// 不收缩文件；TRUNCATE=落盘+物理归零。周期承载长存活窗口，重启兜底由启动
	// TRUNCATE 承载——goroutine 版已删·C2 单机制合并）。busy>0（有读者未跟进）
	// 属正常形态不报错——三值日志可观测。
	register("wal_checkpoint", "maintenance", "0 */6 * * *", func(ctx context.Context) error {
		if sqlDB, err := db.DB(); err == nil {
			var ckBusy, ckLog, ckDone int64
			if qerr := sqlDB.QueryRowContext(ctx, "PRAGMA wal_checkpoint(TRUNCATE)").Scan(&ckBusy, &ckLog, &ckDone); qerr != nil {
				log.Warn("wal checkpoint failed", zap.Error(qerr))
			} else {
				log.Info("wal truncate checkpoint done",
					zap.Int64("busy", ckBusy), zap.Int64("wal_pages", ckLog), zap.Int64("checkpointed", ckDone))
			}
		}
		return nil
	})

	register("notification_cleanup_history", "maintenance", "0 4 * * *", func(ctx context.Context) error {
		// §59.656 刀1：键驱动化（原硬编码 30 天——改读键+0=永不清）
		days := 30
		if v, err := settingsRepo.Get(ctx, setting.KeyDataCleanupNotificationDays); err == nil && v != "" {
			if d, pErr := strconv.Atoi(v); pErr == nil {
				if d == 0 {
					return nil // 0=永不清
				}
				if d >= 1 {
					days = d
				}
			}
		}
		return notifyService.CleanupHistory(ctx, days)
	})

	// §59.656 刀2：新增清理任务（错峰 3:15/3:30/3:45——避免与现有 3:00/4:00 潮同时）
	// 缓存清理任务（读键·0=永不清·分批 DELETE 模板〔scoring 先例〕）
	register("coverage_cache_cleanup", "maintenance", "15 3 * * *", func(ctx context.Context) error {
		days := 7
		if v, err := settingsRepo.Get(ctx, setting.KeyDataCleanupCoverageCacheDays); err == nil && v != "" {
			if d, pErr := strconv.Atoi(v); pErr == nil {
				if d == 0 {
					return nil
				}
				if d >= 1 {
					days = d
				}
			}
		}
		cutoff := time.Now().AddDate(0, 0, -days)
		// §59.656 刀2 回归修复：按 queried_at 清〔不是 expires_at〕
		// —— expires_at=queried_at+365d·按 expires_at<now-Nd 只删 365+N 天前的
		// 极老行——与「缓存 N 天保留」语义不符。改按 queried_at<now-Nd
		// = 所有 N 天前的行都删——正确语义。
		tc := db.Where("queried_at < ?", cutoff).Delete(&model.SiteCoverageCache{})
		if tc.RowsAffected > 0 {
			log.Info("coverage cache cleanup", zap.Int64("rows", tc.RowsAffected), zap.Int("days", days))
		}
		return nil
	})

	// §59.656 刀2：轨迹清理（rule_executions + audit_logs——错峰 3:30）
	register("rule_executions_cleanup", "maintenance", "30 3 * * *", func(ctx context.Context) error {
		days := 30
		if v, err := settingsRepo.Get(ctx, setting.KeyDataCleanupRuleExecutionsDays); err == nil && v != "" {
			if d, pErr := strconv.Atoi(v); pErr == nil {
				if d == 0 {
					return nil
				}
				if d >= 1 {
					days = d
				}
			}
		}
		cutoff := time.Now().AddDate(0, 0, -days)
		// §59.656 刀2 回归修复：query_state 从 coverage 任务迁入
		// 〔原与 coverage 共用 7 天键——归类 L3 轨迹 30 天〕
		qsDays := 30
		if v, err := settingsRepo.Get(ctx, setting.KeyDataCleanupQueryStateDays); err == nil && v != "" {
			if d, pErr := strconv.Atoi(v); pErr == nil && d >= 1 {
				qsDays = d
			}
		}
		qsCutoff := time.Now().AddDate(0, 0, -qsDays)
		// §59.809: 清理谓词用模型真实列 queried_at（原误写 created_at——
		// 模型无该字段→每日 03:30 no such column 空转+轨迹永不清理）
		qc := db.Where("queried_at < ?", qsCutoff).Delete(&model.CoverageQueryState{})
		if qc.RowsAffected > 0 {
			log.Info("query state cleanup", zap.Int64("rows", qc.RowsAffected), zap.Int("days", qsDays))
		}
		// 分批 DELETE（scoring 先例模板——LIMIT 50000）
		const batch = 50000
		var totalDeleted int64
		for {
			res := db.Where("id IN (SELECT id FROM rule_executions WHERE created_at < ? LIMIT ?)", cutoff, batch).
				Delete(&model.RuleExecution{})
			if res.Error != nil {
				return res.Error
			}
			totalDeleted += res.RowsAffected
			if res.RowsAffected < batch {
				break
			}
		}
		// audit_logs 同窗
		auditDays := 30
		if v, err := settingsRepo.Get(ctx, setting.KeyDataCleanupAuditLogDays); err == nil && v != "" {
			if d, pErr := strconv.Atoi(v); pErr == nil && d >= 1 {
				auditDays = d
			}
		}
		auditCutoff := time.Now().AddDate(0, 0, -auditDays)
		ac := db.Where("created_at < ?", auditCutoff).Delete(&model.OperationAuditLog{})
		if totalDeleted > 0 || ac.RowsAffected > 0 {
			log.Info("rule executions + audit cleanup",
				zap.Int64("rule_exec", totalDeleted), zap.Int64("audit", ac.RowsAffected),
				zap.Int("days", days), zap.Int("audit_days", auditDays))
		}
		return nil
	})

	// §59.656 刀2：ptgen_cache 清理（错峰 3:45——函数已有零挂载修复）
	register("ptgen_cache_cleanup", "maintenance", "45 3 * * *", func(ctx context.Context) error {
		days := 30
		if v, err := settingsRepo.Get(ctx, setting.KeyDataCleanupPTGenCacheDays); err == nil && v != "" {
			if d, pErr := strconv.Atoi(v); pErr == nil {
				if d == 0 {
					return nil
				}
				if d >= 1 {
					days = d
				}
			}
		}
		cutoff := time.Now().AddDate(0, 0, -days)
		result := db.Where("updated_at < ?", cutoff).Delete(&model.PTGenCache{})
		if result.RowsAffected > 0 {
			log.Info("ptgen cache cleanup", zap.Int64("rows", result.RowsAffected), zap.Int("days", days))
		}
		return nil
	})

	if statsSync != nil {
		register("site_stats_sync", "maintenance", "0 */6 * * *", func(ctx context.Context) error {
			synced, failedSites := statsSync.SyncAllSites(ctx)
			if synced > 0 || len(failedSites) > 0 {
				log.Info("site stats sync completed", zap.Int("synced", synced), zap.Int("failed", len(failedSites)), zap.Strings("failedSites", failedSites))
			}
			return nil
		})
	}
	// §59.792: TR 屏蔽PCDN黑名单——cron 键可配置（默认 6h）。
	// §59.796 V-2031-06: cron5 域校验（原 download.ValidCron 错域）。
	// §59.796 V-2031-04: Fetch/PushAll 失败上抛（scheduler 记录）+
	// blocklistPushFailed 标记——失败后 cron 重试推（hash 未变也推）。
	{
		blocklistSvc = blocklist.NewService(settingsRepo, db, clientMgr, log)
		cronExpr := "0 */6 * * *"
		if v, err := settingsRepo.Get(context.Background(), "blocklist_sync_cron"); err == nil && v != "" {
			if cleaned, verr := cron5.ValidateCron5(v); verr == nil {
				cronExpr = cleaned
			}
		}
		register("blocklist_sync", "maintenance", cronExpr, func(ctx context.Context) error {
			changed, err := blocklistSvc.Fetch(ctx)
			if err != nil {
				log.Warn("blocklist fetch failed", zap.Error(err))
				return err // §59.796 V-2031-04: 上抛（原 return nil 吞错）
			}
			if changed || blocklistPushFailed.Load() {
				if perr := blocklistSvc.PushAllWithSummary(ctx, blocklistEndpoint); perr != nil {
					blocklistPushFailed.Store(true)
					return perr
				}
				blocklistPushFailed.Store(false)
			}
			return nil
		})
	}

	if freeWaitMonitor != nil && siteProvider != nil {
		register("seeding_free_wait_check", "seeding", "* * * * *", func(ctx context.Context) error {
			processed := seedingEngine.FreeWaitCheckOnce(ctx)
			if processed > 0 {
				log.Info("free wait check completed", zap.Int("processed", processed))
			}
			return nil
		})
	}

	trafficAggregator := stats.NewTrafficAggregator(db, log)
	register("traffic_hourly_aggregate", "stats", "0 * * * *", func(ctx context.Context) error {
		return trafficAggregator.AggregateHourly(ctx)
	})

	// §59.658 审计66 V-06: 注册失败汇总告警（逐条 Error 之上加一条
	// 汇总——「本进程有任务缺位」的事实聚合可见·不阻断启动：维护任务
	// 缺失≠服务不可用·受保护环境下阻断反而制造不可用）
	if len(registerFailures) > 0 {
		log.Error("scheduler tasks registration INCOMPLETE",
			zap.Strings("failed_tasks", registerFailures),
			zap.Int("count", len(registerFailures)))
	}
}

// syncStandardKeys §56.1: 启动时从 embed JSON 同步标准化键到 DB。
// builtin 记录自动更新，user 记录跳过（保留用户自定义）。
func syncStandardKeys(db *gorm.DB, log *zap.Logger) error {
	keys, err := titleparser.LoadStandardKeys()
	if err != nil {
		return fmt.Errorf("load standard keys: %w", err)
	}

	var created, updated, skipped int
	for _, k := range keys {
		aliasesJSON, _ := json.Marshal(k.Aliases)

		var existing model.StandardKey
		result := db.Where("category = ? AND key = ?", k.Category, k.Key).First(&existing)

		if result.Error != nil {
			// 不存在 → 创建
			if err := db.Create(&model.StandardKey{
				Category:     k.Category,
				Key:          k.Key,
				StandardCode: k.Code,
				AliasesJSON:  string(aliasesJSON),
				IsProtected:  k.IsProtected,
				Source:       "builtin",
			}).Error; err != nil {
				log.Warn("failed to create standard key",
					zap.String("category", k.Category),
					zap.String("key", k.Key),
					zap.Error(err))
			}
			created++
		} else if existing.Source == "builtin" {
			// builtin → 更新
			if err := db.Model(&existing).Updates(map[string]interface{}{
				"standard_code": k.Code,
				"aliases_json":  string(aliasesJSON),
				"is_protected":  k.IsProtected,
			}).Error; err != nil {
				log.Warn("failed to update standard key",
					zap.String("category", k.Category),
					zap.String("key", k.Key),
					zap.Error(err))
			}
			updated++
		} else {
			// user → 跳过
			skipped++
		}
	}

	log.Info("standard keys synced",
		zap.Int("total", len(keys)),
		zap.Int("created", created),
		zap.Int("updated", updated),
		zap.Int("skipped", skipped))
	return nil
}

// reloadImageHostProxy 从 DB 读最新配置，热更新图床代理（v0.0.256）。
// 无需重启服务，settings 变更后立即生效。
func reloadImageHostProxy(ctx context.Context, repo *setting.Repository, mgr *imagehost.Manager, log *zap.Logger) {
	useProxy, _ := repo.Get(ctx, "image_host_use_proxy")
	if useProxy == "true" {
		proxyURL, err := repo.Get(ctx, "httpProxy")
		if err == nil && proxyURL != "" {
			mgr.SetProxy(proxyURL)
			log.Info("image host proxy reloaded", zap.String("proxy", proxyURL))
		}
	} else {
		mgr.SetProxy("")
		log.Info("image host proxy disabled (hot reload)")
	}
}

// blocklistSvc §59.792: 全局引用〔registerSchedulerTasks 构造+main 注入 router〕。
var blocklistSvc *blocklist.Service

// blocklistEndpoint §59.796 V-2031-07: 黑名单本地端点完整地址
// （cfg.Server 单点推导——run() 装配段赋值，cron/startup 消费）。
var blocklistEndpoint string

// blocklistPushFailed §59.796 V-2031-04: 上轮推送失败标记——cron 在
// hash 未变时也重推（原「changed 才推」使首次失败后永不重推）。
var blocklistPushFailed atomic.Bool

// publicEndpointBaseURL §59.796 V-2031-07: 本机对外地址单点——
// cfg.Server.Host/Port/TLSEnabled 推导（原 PTF_HOST/PTF_PORT 环境
// 变量路径删除：与实际监听配置脱钩的假地址根除）。
func publicEndpointBaseURL(cfg *config.Config) string {
	scheme := "http"
	if cfg.Server.TLSEnabled {
		scheme = "https"
	}
	host := cfg.Server.Host
	if host == "" || host == "0.0.0.0" {
		host = "localhost"
	}
	return fmt.Sprintf("%s://%s:%d", scheme, host, cfg.Server.Port)
}

// blocklistStartupSync §59.796 V-2031-03: 首启同步——等服务监听就绪
// （waitHTTPReady 轮询 /healthz）+客户端已加载（调用点在 LoadClients
// 之后）才推；本地无文件先拉；推为无条件（hash 未变也推——防首次
// 推送失败后同 hash 永不重推）；失败 Error 可见+标记重推。
func blocklistStartupSync(ctx context.Context, svc *blocklist.Service, endpoint string, log *zap.Logger) {
	defer func() {
		if p := recover(); p != nil {
			log.Error("blocklist startup sync panic", zap.Any("panic", p))
		}
	}()
	base := strings.TrimSuffix(endpoint, blocklist.EndpointPath)
	if !waitHTTPReady(ctx, base+"/healthz", 60*time.Second) {
		log.Error("blocklist startup sync aborted: HTTP endpoint not ready", zap.String("base", base))
		return
	}
	if _, err := os.Stat(filepath.Join("data", "cache", "blocklist", blocklist.FileName)); err != nil {
		fctx, cancel := context.WithTimeout(ctx, 60*time.Second)
		if _, err := svc.Fetch(fctx); err != nil {
			cancel()
			log.Error("blocklist startup fetch failed", zap.Error(err))
			return
		}
		cancel()
	}
	sctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	if err := svc.PushAllWithSummary(sctx, endpoint); err != nil {
		log.Error("blocklist startup push failed", zap.Error(err))
		blocklistPushFailed.Store(true)
	}
}

// waitHTTPReady §59.796 V-2031-03: 轮询健康端点直至 200 或超时。
func waitHTTPReady(ctx context.Context, healthzURL string, timeout time.Duration) bool {
	deadline := time.Now().Add(timeout)
	client := &http.Client{Timeout: 2 * time.Second}
	for time.Now().Before(deadline) {
		select {
		case <-ctx.Done():
			return false
		default:
		}
		resp, err := client.Get(healthzURL)
		if err == nil {
			_ = resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				return true
			}
		}
		time.Sleep(500 * time.Millisecond)
	}
	return false
}

// globalTaskRegistry §59.792: configEventBus 热更新闭包引用（声明序解耦）。
var globalTaskRegistry *scheduler.Registry
