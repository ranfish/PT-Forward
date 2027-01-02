package site

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"

	"github.com/ranfish/pt-forward/internal/adapter"
	"github.com/ranfish/pt-forward/internal/model"
	"go.uber.org/zap"
	"gorm.io/gorm"
)

type Provider struct {
	db      *gorm.DB
	repo    *Repository
	factory *adapter.Factory
	doer    *adapter.HTTPDoer
	logger  *zap.Logger

	mu       sync.RWMutex
	adapters map[string]model.SiteAdapter
}

func NewProvider(db *gorm.DB, factory *adapter.Factory, logger *zap.Logger) *Provider {
	return &Provider{
		db:       db,
		repo:     NewRepository(db),
		factory:  factory,
		doer:     adapter.NewHTTPDoer(),
		logger:   logger,
		adapters: make(map[string]model.SiteAdapter),
	}
}

func (p *Provider) GetSiteInfo(ctx context.Context, siteName string) (*model.SiteInfo, error) {
	site, err := p.repo.GetByName(ctx, siteName)
	if err != nil {
		return nil, &model.AppError{Code: 12001, Message: "站点不存在: " + siteName}
	}
	info := siteToInfo(site)
	p.applyOverridesToInfo(ctx, siteName, info)
	return info, nil
}

func (p *Provider) applyOverridesToInfo(ctx context.Context, siteName string, info *model.SiteInfo) {
	var overrides []model.SiteConfigOverride
	if err := p.db.WithContext(ctx).
		Where("site_name = ?", siteName).
		Find(&overrides).Error; err != nil {
		p.logger.Warn("query site config overrides failed, using defaults",
			zap.String("site", siteName), zap.Error(err))
		return
	}

	for _, o := range overrides {
		switch o.FieldPath {
		case "cookie":
			info.Cookie = o.FieldValue
		case "passkey":
			info.Passkey = o.FieldValue
		case "api_key":
			info.APIKey = o.FieldValue
		case "auth_key":
			info.AuthKey = o.FieldValue
		case "auth_hash":
			info.AuthHash = o.FieldValue
		case "rss_key":
			info.RSSKey = o.FieldValue
		case "bearer_token":
			info.BearerToken = o.FieldValue
		case "user_id":
			var uid int
			if _, err := fmt.Sscanf(o.FieldValue, "%d", &uid); err == nil {
				info.UserID = uid
			}
		case "download_url_template":
			info.DownloadURLTemplate = o.FieldValue
		case "hash_strategy":
			info.HashStrategy = o.FieldValue
		case "size_strategy":
			info.SizeStrategy = o.FieldValue
		case "id_strategy":
			info.IDStrategy = o.FieldValue
		case "id_pattern":
			info.IDPattern = o.FieldValue
		}
	}
}

func (p *Provider) GetSiteConfig(ctx context.Context, domain string) (*model.SiteConfig, error) {
	site, gerr := p.repo.GetByDomain(ctx, domain)
	if gerr != nil {
		return nil, fmt.Errorf("query site %s: %w", domain, gerr)
	}
	if site == nil {
		return nil, &model.AppError{Code: 12001, Message: "站点不存在: " + domain}
	}
	config := siteToConfig(site)
	// §59.735: 代理解析单点前移——ProxyURL 语义原始→resolved
	// 〔5 运行时消费方 piggo fallback+search_download×4 自动获得
	// 完整解析链：site 专属→全局→直连——原主路 doer 不受影响〕
	config.ProxyURL = ResolveSiteProxy(p.db, ctx, site)
	p.applyOverrides(ctx, site.Name, config)
	return config, nil
}

func (p *Provider) applyOverrides(ctx context.Context, siteName string, config *model.SiteConfig) {
	var overrides []model.SiteConfigOverride
	if err := p.db.WithContext(ctx).
		Where("site_name = ?", siteName).
		Find(&overrides).Error; err != nil {
		p.logger.Warn("query site config overrides failed, using defaults",
			zap.String("site", siteName), zap.Error(err))
		return
	}

	for _, o := range overrides {
		switch o.FieldPath {
		case "cookie":
			config.Cookie = o.FieldValue
		case "passkey":
			config.Passkey = o.FieldValue
		case "api_key":
			config.APIKey = o.FieldValue
		case "auth_key":
			config.AuthKey = o.FieldValue
		case "auth_hash":
			config.AuthHash = o.FieldValue
		case "rss_key":
			config.RSSKey = o.FieldValue
		case "bearer_token":
			config.BearerToken = o.FieldValue
		case "user_id":
			var uid int
			if _, err := fmt.Sscanf(o.FieldValue, "%d", &uid); err == nil {
				config.UserID = uid
			}
		case "download_url_template":
			config.RSS.URLTemplate = o.FieldValue
			config.DownloadURLTemplate = o.FieldValue
		case "hash_strategy":
			config.RSS.HashStrategy = model.HashStrategy(o.FieldValue)
		case "size_strategy":
			config.RSS.SizeStrategy = model.SizeStrategy(o.FieldValue)
		case "id_strategy":
			config.RSS.IDStrategy = model.IDStrategy(o.FieldValue)
		case "id_pattern":
			config.RSS.IDPattern = o.FieldValue
		case "paths.upload":
			config.Paths.Upload = o.FieldValue
		case "paths.takeupload":
			config.Paths.TakeUpload = o.FieldValue
		case "paths.browse":
			config.Paths.Browse = o.FieldValue
		case "paths.search_param":
			config.Paths.SearchParam = o.FieldValue
		case "paths.detail":
			config.Paths.Detail = o.FieldValue
		default:
			if strings.HasPrefix(o.FieldPath, "publish.form_fields.") {
				key := strings.TrimPrefix(o.FieldPath, "publish.form_fields.")
				if config.Publish.FormFields == nil {
					config.Publish.FormFields = make(map[string]string)
				}
				config.Publish.FormFields[key] = o.FieldValue
			}
		}
	}
}

func (p *Provider) GetSiteDefault(ctx context.Context, domain string) (*model.SiteDefault, error) {
	site, gerr := p.repo.GetByDomain(ctx, domain)
	if gerr != nil {
		return nil, fmt.Errorf("query site %s: %w", domain, gerr)
	}
	if site == nil {
		return nil, &model.AppError{Code: 12001, Message: "站点不存在: " + domain}
	}

	defs, ok := adapter.FrameworkDefaults[site.Framework]
	if !ok {
		defs = adapter.FrameworkDefaults["generic"]
	}

	rssCfg := model.SiteRSSConfig{
		HashStrategy: model.HashStrategy(defs.HashStrategy),
		SizeStrategy: model.SizeStrategy(defs.SizeStrategy),
		IDStrategy:   model.IDStrategy(defs.IDStrategy),
		IDPattern:    defs.IDPattern,
		URLTemplate:  defs.DownloadURLTemplate,
	}

	return &model.SiteDefault{
		Domain:    site.Domain,
		Framework: site.Framework,
		RSS:       rssCfg,
	}, nil
}

func (p *Provider) GetAdapter(ctx context.Context, domain string) (model.SiteAdapter, error) {
	p.mu.RLock()
	if a, ok := p.adapters[domain]; ok {
		p.mu.RUnlock()
		return a, nil
	}
	p.mu.RUnlock()

	site, gerr := p.repo.GetByDomain(ctx, domain)
	if gerr != nil {
		return nil, fmt.Errorf("query site %s: %w", domain, gerr)
	}
	if site == nil {
		return nil, &model.AppError{Code: 12001, Message: "站点不存在: " + domain}
	}

	a := p.factory.Create(site.Framework, adapter.NewHTTPDoerWithSite(p.resolveProxy(ctx, site), site.SkipSSLVerify, site.TLSPretend))
	// §59.340 C: 站点级获取 RPS 注册（一处接线五链全受益——GlobalLimiter
	// 单例全局共享；幂等重复注册无害）。keepfrds 特调 0.0667=4/min（§59.340
	// 流控探究五阶段定案：安全 2/min/惩罚带 4/min/封锁 8/min）。
	if site.FetchRPS > 0 {
		adapter.RegisterSiteRateLimit(site.Domain, site.FetchRPS)
	}

	p.mu.Lock()
	p.adapters[domain] = a
	p.mu.Unlock()

	return a, nil
}

func (p *Provider) ListSites(ctx context.Context) ([]*model.SiteInfo, error) {
	sites, err := p.repo.List(ctx)
	if err != nil {
		return nil, err
	}

	result := make([]*model.SiteInfo, 0, len(sites))
	for i := range sites {
		result = append(result, siteToInfo(&sites[i]))
	}
	return result, nil
}

type SiteResources struct {
	Configs  map[string]*model.SiteConfig
	Adapters map[string]model.SiteAdapter
}

func (p *Provider) BatchLoadSiteResources(ctx context.Context, domains []string) (*SiteResources, error) {
	var sites []model.Site
	if err := p.db.WithContext(ctx).Where("base_url IN ?", domains).Find(&sites).Error; err != nil {
		return nil, &model.AppError{Code: 12001, Message: "批量查询站点失败"}
	}

	siteNames := make([]string, len(sites))
	for i, s := range sites {
		siteNames[i] = s.Name
	}

	var allOverrides []model.SiteConfigOverride
	if len(siteNames) > 0 {
		if err := p.db.WithContext(ctx).Where("site_name IN ?", siteNames).Find(&allOverrides).Error; err != nil {
			p.logger.Warn("batch load site overrides failed", zap.Error(err))
			allOverrides = nil
		}
	}

	overridesBySite := make(map[string][]model.SiteConfigOverride)
	for _, o := range allOverrides {
		overridesBySite[o.SiteName] = append(overridesBySite[o.SiteName], o)
	}

	configs := make(map[string]*model.SiteConfig, len(sites))
	adapters := make(map[string]model.SiteAdapter, len(sites))

	for i := range sites {
		s := &sites[i]
		config := siteToConfig(s)
		// §59.735: 同 GetSiteConfig——单点前移 resolved
		config.ProxyURL = ResolveSiteProxy(p.db, ctx, s)
		if ov, ok := overridesBySite[s.Name]; ok {
			p.applyOverridesFromList(config, ov)
		}
		configs[s.BaseURL] = config

		p.mu.RLock()
		if a, ok := p.adapters[s.BaseURL]; ok {
			p.mu.RUnlock()
			adapters[s.BaseURL] = a
		} else {
			p.mu.RUnlock()
			a := p.factory.Create(s.Framework, adapter.NewHTTPDoerWithSite(p.resolveProxy(ctx, s), s.SkipSSLVerify, s.TLSPretend))
			p.mu.Lock()
			p.adapters[s.BaseURL] = a
			p.mu.Unlock()
			adapters[s.BaseURL] = a
		}
	}

	return &SiteResources{Configs: configs, Adapters: adapters}, nil
}

func (p *Provider) applyOverridesFromList(config *model.SiteConfig, overrides []model.SiteConfigOverride) {
	for _, o := range overrides {
		switch o.FieldPath {
		case "cookie":
			config.Cookie = o.FieldValue
		case "passkey":
			config.Passkey = o.FieldValue
		case "api_key":
			config.APIKey = o.FieldValue
		case "auth_key":
			config.AuthKey = o.FieldValue
		case "auth_hash":
			config.AuthHash = o.FieldValue
		case "rss_key":
			config.RSSKey = o.FieldValue
		case "bearer_token":
			config.BearerToken = o.FieldValue
		case "user_id":
			var uid int
			if _, err := fmt.Sscanf(o.FieldValue, "%d", &uid); err == nil {
				config.UserID = uid
			}
		case "download_url_template":
			config.RSS.URLTemplate = o.FieldValue
			config.DownloadURLTemplate = o.FieldValue
		case "hash_strategy":
			config.RSS.HashStrategy = model.HashStrategy(o.FieldValue)
		case "size_strategy":
			config.RSS.SizeStrategy = model.SizeStrategy(o.FieldValue)
		case "id_strategy":
			config.RSS.IDStrategy = model.IDStrategy(o.FieldValue)
		case "id_pattern":
			config.RSS.IDPattern = o.FieldValue
		case "paths.upload":
			config.Paths.Upload = o.FieldValue
		case "paths.takeupload":
			config.Paths.TakeUpload = o.FieldValue
		case "paths.browse":
			config.Paths.Browse = o.FieldValue
		case "paths.search_param":
			config.Paths.SearchParam = o.FieldValue
		case "paths.detail":
			config.Paths.Detail = o.FieldValue
		default:
			if strings.HasPrefix(o.FieldPath, "publish.form_fields.") {
				key := strings.TrimPrefix(o.FieldPath, "publish.form_fields.")
				if config.Publish.FormFields == nil {
					config.Publish.FormFields = make(map[string]string)
				}
				config.Publish.FormFields[key] = o.FieldValue
			}
		}
	}
}

func (p *Provider) GetSiteInfoByURL(ctx context.Context, baseURL string) (*model.SiteInfo, error) {
	var site model.Site
	if err := p.db.WithContext(ctx).Where("base_url = ?", baseURL).First(&site).Error; err != nil {
		return nil, &model.AppError{Code: 12001, Message: "站点不存在: " + baseURL}
	}
	return siteToInfo(&site), nil
}

func (p *Provider) DetectFramework(ctx context.Context, domain string) (*model.DetectResult, error) {
	site, gerr := p.repo.GetByDomain(ctx, domain)
	if gerr != nil {
		return nil, fmt.Errorf("query site %s: %w", domain, gerr)
	}
	if site == nil {
		return nil, &model.AppError{Code: 12001, Message: "站点不存在: " + domain}
	}

	defs, ok := adapter.FrameworkDefaults[site.Framework]
	if !ok {
		defs = adapter.FrameworkDefaults["generic"]
	}

	return &model.DetectResult{
		Framework:       site.Framework,
		Confidence:      1.0,
		DetectionDetail: "使用已配置的框架",
		Defaults: model.FrameworkDefaults{
			HashStrategy:        defs.HashStrategy,
			SizeStrategy:        defs.SizeStrategy,
			IDStrategy:          defs.IDStrategy,
			IDPattern:           defs.IDPattern,
			DownloadURLTemplate: defs.DownloadURLTemplate,
		},
	}, nil
}

// InvalidateAdapter §59.367 附二: 站点配置变更后失效 adapter 缓存。
// 缓存键可能是站名（RSS detect 链 GetAdapter(siteName)）或域名（其它链
// GetAdapter(domain)）——同站双副本，调用方传 name+domain 双键全删。
func (p *Provider) InvalidateAdapter(keys ...string) {
	p.mu.Lock()
	for _, k := range keys {
		delete(p.adapters, k)
	}
	p.mu.Unlock()
}

func siteToInfo(s *model.Site) *model.SiteInfo {
	info := &model.SiteInfo{
		Name:                s.Name,
		BaseURL:             s.BaseURL,
		Framework:           s.Framework,
		Enabled:             s.Enabled,
		ContentType:         lookupContentType(s.Domain),
		Passkey:             s.Passkey,
		Cookie:              s.Cookie,
		UploadAuth:          s.UploadAuth,
		APIKey:              s.APIKey,
		BearerToken:         s.BearerToken,
		AuthKey:             s.AuthKey,
		AuthHash:            s.AuthHash,
		UserID:              s.UserID,
		HashStrategy:        s.HashStrategy,
		SizeStrategy:        s.SizeStrategy,
		IDStrategy:          s.IDStrategy,
		IDPattern:           s.IDPattern,
		RSSKey:              s.RSSKey,
		HashXMLTagName:      s.HashXMLTagName,
		SizeXMLTagName:      s.SizeXMLTagName,
		HashURLParamName:    s.HashURLParamName,
		SizeDescRegex:       s.SizeDescRegex,
		SizeTitleRegex:      s.SizeTitleRegex,
		SizeBaseUnit:        s.SizeBaseUnit,
		DownloadMode:        s.DownloadMode,
		DownloadURLTemplate: s.DownloadURLTemplate,
		DetailsURLTemplate:  s.DetailsURLTemplate,
		DownloadPagePattern: s.DownloadPagePattern,
		ProxyURL:            s.ProxyURL,
		SkipSSLVerify:       s.SkipSSLVerify,
		TLSPretend:          s.TLSPretend,      // §59.333
		BrowserFallback:     s.BrowserFallback, // §59.336
		AssumeFree:          s.AssumeFree,
	}
	return info
}

// lookupContentType 从内置 seed data 查找站点内容类型。
func lookupContentType(domain string) string {
	for _, s := range seedSites() {
		if s.Domain == domain {
			return s.ContentType
		}
	}
	return ""
}

func siteToConfig(s *model.Site) *model.SiteConfig {
	defs, ok := adapter.FrameworkDefaults[s.Framework]
	if !ok {
		defs = adapter.FrameworkDefaults["generic"]
	}

	paths := defaultPaths(s.Framework)
	pub := defaultPublishConfig(s.Framework)

	cfg := &model.SiteConfig{
		SiteDefault: model.SiteDefault{
			Domain:    s.Domain,
			Framework: s.Framework,
			Auth: model.SiteAuthConfig{
				DownloadMode: s.DownloadMode,
			},
			Paths:   paths,
			Publish: pub,
			RSS: model.SiteRSSConfig{
				HashStrategy: model.HashStrategy(defs.HashStrategy),
				SizeStrategy: model.SizeStrategy(defs.SizeStrategy),
				IDStrategy:   model.IDStrategy(defs.IDStrategy),
				IDPattern:    defs.IDPattern,
				URLTemplate:  defs.DownloadURLTemplate,
			},
		},
		Domain:      s.Domain,
		BaseURL:     s.BaseURL,
		Enabled:     s.Enabled,
		IsSource:    s.IsSource,
		IsTarget:    s.IsTarget,
		Passkey:     s.Passkey,
		Cookie:      s.Cookie,
		UploadAuth:  s.UploadAuth, // §59.501 发布链消费（siteToConfig）
		APIKey:      s.APIKey,
		AuthKey:     s.AuthKey,
		AuthHash:    s.AuthHash,
		UserID:      s.UserID,
		RSSKey:      s.RSSKey,
		BearerToken: s.BearerToken,

		ProxyURL:        s.ProxyURL,
		SkipSSLVerify:   s.SkipSSLVerify,
		TLSPretend:      s.TLSPretend,      // §59.333
		BrowserFallback: s.BrowserFallback, // §59.336
		HRStrategy:      s.HRStrategy,

		DownloadHourlyLimit:   s.DownloadHourlyLimit,
		DownloadURLTemplate:   s.DownloadURLTemplate,
		DetailsURLTemplate:    s.DetailsURLTemplate,
		DownloadMode:          s.DownloadMode,
		SupportsPiecesHashAPI: s.SupportsPiecesHashAPI,
		AssumeFree:            s.AssumeFree,
		APIDomain:             s.APIDomain,
	}

	if s.AlternativeDomains != "" {
		var alts []string
		if json.Unmarshal([]byte(s.AlternativeDomains), &alts) == nil {
			cfg.AlternativeDomains = alts
		}
	}

	return cfg
}

func defaultPaths(framework string) model.SitePathsConfig {
	switch framework {
	case "nexusphp":
		return model.SitePathsConfig{
			Browse:     "/browse.php",
			Detail:     "/details.php",
			Upload:     "/upload.php",
			TakeUpload: "/takeupload.php",
			RSS:        "/torrss.php",
		}
	case "unit3d":
		return model.SitePathsConfig{
			Browse: "/torrents",
			Detail: "/torrents/{id}",
			Upload: "/upload",
			RSS:    "/rss",
		}
	case "gazelle":
		return model.SitePathsConfig{
			Browse: "/torrents.php",
			Detail: "/torrents.php?torrentid={id}",
			Upload: "/upload.php",
			RSS:    "/feeds.php",
		}
	case "tnode":
		return model.SitePathsConfig{
			Browse: "/torrent/list",
			Detail: "/torrent/info/{id}",
			Upload: "/api/torrent/upload",
			RSS:    "/rss",
		}
	case "mteam":
		return model.SitePathsConfig{
			Browse:     "/browse",
			Detail:     "/detail/{id}",
			Upload:     "/upload.php",
			TakeUpload: "/upload_music.php",
			RSS:        "/api/rss",
		}
	// §59.868 附: cangbao——藏宝阁 JSON API 站（SPA 详情路由 #/torrents/{id}）。
	// Browse/Upload 走 SPA 路由（前端导航用）；Detail 供 GenericAdapter 兜底
	// HTML 抓取（SPA 渲染·需浏览器 fallback）；RSS 路径站方提供 /rss。
	case "cangbao":
		return model.SitePathsConfig{
			Browse: "/api/torrents",
			Detail: "/#/torrents/{id}",
			Upload: "/#/upload",
			RSS:    "/rss",
		}
	// §59.841: 可乐独立路径（automation 三步 REST——原与 mteam 共用值
	// 是迁移期占位，发布链迁官方 open API 后拆分；获取链 adapter 恒走
	// config.Domain 直拼，此表供站点管理展示/兜底）
	case "cola":
		return model.SitePathsConfig{
			Browse: "/api/v1/media",
			Detail: "/api/v1/torrents/{id}",
			Upload: "/api/v1/automation/torrents",
			RSS:    "/rss",
		}
	case "rousi":
		return model.SitePathsConfig{
			Browse: "/api/v1/torrents",
			Detail: "/api/v1/torrents/{uuid}",
			Upload: "/api/v1/torrents",
			RSS:    "/rss",
		}
	case "yemapt":
		return model.SitePathsConfig{
			Browse: "/torrent/list",
			Detail: "/torrent/detail/{id}",
			Upload: "/api/torrent/upload",
			RSS:    "/rss",
		}
	default:
		return model.SitePathsConfig{
			Browse: "/browse.php",
			Detail: "/details.php?id={id}", // §59.851: 加 {id} 占位符——原 "/details.php" 无占位符 → buildGenericURL 替换无效 → 详情页 URL 缺种子 ID 参数（三个 generic 站全踩）
			Upload: "/upload.php",
			RSS:    "/rss",
		}
	}
}

func defaultPublishConfig(framework string) model.SitePublishFullConfig {
	switch framework {
	case "mteam":
		return model.SitePublishFullConfig{
			FormFields: map[string]string{
				"category": "category",
				"source":   "source",
				"medium":   "medium",
				"standard": "standard",
				"codec":    "videoCodec",
				"team":     "team",
			},
		}
	// §59.841: 可乐独立发布配置（automation 三步 REST——七域与
	// migration241/242 form_config 同源〔§59.841 附二：无 screenshots 域=
	// assembleDescription 内嵌 [img]·04 步零地址+05 步内容含图——Web
	// 口径"内容简介已包含图片时不再强制三张截图"〕；值=站方枚举直投
	// 〔metadata 契约字段名〕）
	case "cola":
		return model.SitePublishFullConfig{
			FormFields: map[string]string{
				"type":           "category",
				"medium":         "source",
				"standard":       "resolution",
				"codec":          "video_codec",
				"small_descr":    "subtitle",
				"description":    "description",
				"technical_info": "media_info",
			},
		}
	// §59.869: cangbao——藏宝阁 JSON API 表单域（migration244 同源六键）。
	// 第 6 注册面收口（§59.868 案系统性遗漏的最后一处）。
	case "cangbao":
		return model.SitePublishFullConfig{
			FormFields: map[string]string{
				"category":   "type",
				"medium":     "medium",
				"codec":      "codec",
				"audioCodec": "audiocodec",
				"resolution": "standard",
				"team":       "team",
			},
		}
	case "unit3d":
		return model.SitePublishFullConfig{
			FormFields: map[string]string{
				"category":   "category_id",
				"resolution": "resolution_id",
				"source":     "type_id",
				"codec":      "codec_id",
			},
		}
	case "nexusphp":
		return model.SitePublishFullConfig{
			FormFields: map[string]string{
				"category":      "type",
				"source":        "source_sel",
				"resolution":    "standard_sel",
				"codec":         "codec_sel",
				"audioCodec":    "audiocodec_sel",
				"medium":        "medium_sel",
				"team":          "team_sel",
				"processing":    "processing_sel",
				"music_artist":  "artists",
				"music_album":   "album",
				"music_year":    "year",
				"music_format":  "format_type",
				"music_medium":  "medium_type",
				"music_publish": "publish_type",
			},
		}
	case "gazelle":
		return model.SitePublishFullConfig{
			FormFields: map[string]string{
				"category":   "releasetype",
				"medium":     "media",
				"codec":      "format",
				"audioCodec": "bitrate",
			},
		}
	case "rousi":
		return model.SitePublishFullConfig{
			Description: model.SiteDescConfig{
				Format: "markdown",
			},
		}
	default:
		return model.SitePublishFullConfig{}
	}
}

// resolveProxy resolves the proxy URL for a site:
// 1. Site's own proxy_url (highest priority)
// 2. Global proxy from /settings (if use_global_proxy=true)
// 3. Empty (direct connection)
func (p *Provider) resolveProxy(ctx context.Context, site *model.Site) string {
	return ResolveSiteProxy(p.db, ctx, site)
}

// ResolveSiteProxy §59.156: 站点代理解析公共单点——"尊重站点配置而非强制代理"：
// site.proxy_url 优先 → use_global_proxy 读 settings httpProxy → 空=直连。
// 站点维度 HTTP（adapter 上传/发布预检/后续站点 API）统一走此，禁止各处裸 client。
func ResolveSiteProxy(db *gorm.DB, ctx context.Context, site *model.Site) string {
	if site.ProxyURL != "" {
		return site.ProxyURL
	}
	if site.UseGlobalProxy {
		var val string
		db.WithContext(ctx).Raw("SELECT value FROM system_settings WHERE key = 'httpProxy' LIMIT 1").Scan(&val)
		return val
	}
	return ""
}

// overrideFieldWhitelist §59.646 V-7: override fieldPath 白名单=Provider
// applyOverrides 消费键全集（provider 加新 case 时同步本表——同包近
// 消费面漂移防线）。未知键 upsert 拒绝（脏数据/配置墓地防线——历史
// 未知键静默入库·未来 Provider 新增消费逻辑时突然生效的隐患）。
var overrideFieldWhitelist = map[string]bool{
	"cookie": true, "passkey": true, "api_key": true, "auth_key": true,
	"auth_hash": true, "rss_key": true, "bearer_token": true,
	"user_id": true, "download_url_template": true,
	"hash_strategy": true, "size_strategy": true, "id_strategy": true, "id_pattern": true,
	"paths.browse": true, "paths.detail": true, "paths.search_param": true,
	"paths.takeupload": true, "paths.upload": true,
}

// overrideSensitiveFields §59.646 V-4: override 凭据类键集（脱敏判定——
// 列表回显 masked+hasValue·对齐站点详情 CookieMasked/PasskeyMasked 先例）。
var overrideSensitiveFields = map[string]bool{
	"cookie": true, "passkey": true, "api_key": true, "auth_key": true,
	"auth_hash": true, "rss_key": true, "bearer_token": true,
}

// OverrideFieldAllowed §59.646 V-7: fieldPath 白名单判定（api 层消费）。
// 白名单=Provider applyOverrides 消费键全集+前缀族（publish.form_fields.*
// 任意域键——provider :159/:344 HasPrefix 通配消费·家园/天空 douban 域
// 29 实证在用）。
func OverrideFieldAllowed(fieldPath string) bool {
	if overrideFieldWhitelist[fieldPath] {
		return true
	}
	return strings.HasPrefix(fieldPath, "publish.form_fields.")
}

// OverrideFieldSensitive §59.646 V-4: fieldPath 敏感判定（api 层消费）。
func OverrideFieldSensitive(fieldPath string) bool {
	return overrideSensitiveFields[fieldPath]
}

// GetSeedBaseURL §59.646 V-1: seed 官方 BaseURL（data/sites.json 权威载体
// ——SupportedSite 无 BaseURL 字段·supported_sites.json 不含此数据）。
// 空串=seed 无该站或 base_url 为空（调用方回落用户值/合法集 domain 兜底）。
func GetSeedBaseURL(domain string) string {
	for _, s := range seedSites() {
		if s.Domain == domain {
			return s.BaseURL
		}
	}
	return ""
}
