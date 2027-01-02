package site

import (
	"context"
	"encoding/json"
	"sync"
	"time"

	"github.com/ranfish/pt-forward/internal/adapter"
	"github.com/ranfish/pt-forward/internal/httpclient"
	"github.com/ranfish/pt-forward/internal/model"
	"go.uber.org/zap"
	"gorm.io/gorm"
)

type StatsSyncService struct {
	baseCtx context.Context // §59.562 刀3: service ctx——同步 goroutine 停机信号
	db      *gorm.DB
	factory *adapter.Factory
	logger  *zap.Logger

	syncing     bool
	synced      int
	failedSites []string
	syncMu      sync.Mutex
}

// NewStatsSyncService §59.562 刀3: ctx=service ctx（main 根 ctx）——StartSyncAll
// 后台 goroutine 派生源；nil 兜底 Background（附录A §2.5）。
func NewStatsSyncService(ctx context.Context, db *gorm.DB, factory *adapter.Factory, logger *zap.Logger) *StatsSyncService {
	if ctx == nil {
		ctx = context.Background()
	}
	return &StatsSyncService{baseCtx: ctx, db: db, factory: factory, logger: logger}
}

type SyncAllResult struct {
	Running     bool     `json:"running"`
	Synced      int      `json:"synced"`
	Failed      int      `json:"failed"`
	FailedSites []string `json:"failedSites"`
}

func (s *StatsSyncService) GetSyncAllStatus() SyncAllResult {
	s.syncMu.Lock()
	defer s.syncMu.Unlock()
	return SyncAllResult{
		Running:     s.syncing,
		Synced:      s.synced,
		Failed:      len(s.failedSites),
		FailedSites: s.failedSites,
	}
}

func (s *StatsSyncService) StartSyncAll() bool {
	s.syncMu.Lock()
	if s.syncing {
		s.syncMu.Unlock()
		return false
	}
	s.syncing = true
	s.synced = 0
	s.failedSites = nil
	s.syncMu.Unlock()

	go func() {
		// §59.562 刀3: 派生自 service ctx——停机 cancel 中止同步（站点统计
		// 刷新幂等·下次触发重查·最终一致可接受）。
		synced, failedSites := s.SyncAllSites(s.baseCtx)
		s.syncMu.Lock()
		s.synced = synced
		s.failedSites = failedSites
		s.syncing = false
		s.syncMu.Unlock()
	}()
	return true
}

func (s *StatsSyncService) SyncSiteStats(ctx context.Context, siteID uint) error {
	var site model.Site
	if err := s.db.WithContext(ctx).First(&site, siteID).Error; err != nil {
		return err
	}

	return s.syncSingleSite(ctx, &site)
}

func (s *StatsSyncService) SyncSelectedSites(ctx context.Context, ids []uint) (synced int, failedSites []string) {
	var sites []model.Site
	if err := s.db.WithContext(ctx).Where("id IN ?", ids).Find(&sites).Error; err != nil {
		s.logger.Warn("query selected sites for sync", zap.Error(err))
		return 0, nil
	}

	var mu sync.Mutex
	var wg sync.WaitGroup
	sem := make(chan struct{}, 5)

	for i := range sites {
		site := &sites[i]
		creds := siteCreds(site)
		if !hasCreds(creds, site.AuthType) {
			mu.Lock()
			failedSites = append(failedSites, site.Name)
			mu.Unlock()
			continue
		}

		wg.Add(1)
		sem <- struct{}{}
		go func() {
			defer wg.Done()
			defer func() { <-sem }()

			siteCtx, cancel := context.WithTimeout(ctx, 50*time.Second)
			defer cancel()

			if err := s.syncSingleSite(siteCtx, site); err != nil {
				s.logger.Warn("site stats sync failed",
					zap.String("site", site.Name),
					zap.Error(err))
				mu.Lock()
				failedSites = append(failedSites, site.Name)
				mu.Unlock()
			} else {
				mu.Lock()
				synced++
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	return
}

func (s *StatsSyncService) SyncAllSites(ctx context.Context) (synced int, failedSites []string) {
	var sites []model.Site
	if err := s.db.WithContext(ctx).Where("enabled = ?", true).Find(&sites).Error; err != nil {
		s.logger.Warn("query enabled sites for sync", zap.Error(err))
		return 0, nil
	}

	var mu sync.Mutex
	var wg sync.WaitGroup
	sem := make(chan struct{}, 10)

	for i := range sites {
		site := &sites[i]
		creds := siteCreds(site)
		if !hasCreds(creds, site.AuthType) {
			continue
		}

		wg.Add(1)
		sem <- struct{}{}
		go func() {
			defer wg.Done()
			defer func() { <-sem }()

			siteCtx, cancel := context.WithTimeout(ctx, 50*time.Second)
			defer cancel()

			if err := s.syncSingleSite(siteCtx, site); err != nil {
				s.logger.Warn("site stats sync failed",
					zap.String("site", site.Name),
					zap.Error(err))
				mu.Lock()
				failedSites = append(failedSites, site.Name)
				mu.Unlock()
			} else {
				mu.Lock()
				synced++
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	return
}

func (s *StatsSyncService) syncSingleSite(ctx context.Context, site *model.Site) error {
	// §59.734: 代理解析收口公共单点（原 6 行手搓副本——proxy_url→
	// use_global_proxy→全局键 SQL inline 重实现·§59.156 单点违规·同文件
	// §59.574 手搓副本断链前科——语义漂移源根除）
	effectiveProxy := ResolveSiteProxy(s.db, ctx, site)
	// 使用 NewSiteHTTPClient（经过 GlobalLimiter 流控 + 断路器 + WAF 检测）
	doer := &adapter.HTTPDoer{Client: httpclient.NewSiteHTTPClient(httpclient.SiteHTTPConfig{
		Domain: site.Domain,
		// §59.332: keepfrds 慢网络+新版页面——20s 三连超时实证（40-46s
		// 才完成）；45s 覆盖（走全局代理路径时往返更慢）
		Timeout:             45 * time.Second,
		ProxyURL:            effectiveProxy,
		SkipSSLVerify:       site.SkipSSLVerify,
		MaxIdleConnsPerHost: 5,
		TLSPretend:          site.TLSPretend, // §59.333
	})}
	a := s.factory.Create(site.Framework, doer)

	config := &model.SiteConfig{
		Domain:      site.BaseURL,
		Enabled:     site.Enabled,
		Cookie:      site.Cookie,
		APIKey:      site.APIKey,
		Passkey:     site.Passkey,
		BearerToken: site.BearerToken,
		AuthKey:     site.AuthKey,
		AuthHash:    site.AuthHash,
		UserID:      site.UserID,
		ProxyURL:    effectiveProxy,
		// §59.574（cuhash 同步断链根修）：模板/mode 必带——cuhashEnabled
		// 判「mode 显式或模板含 cuhash=」·此前手搓副本漏带两字段 → 门恒
		// false → scrapeCuhash 在统计同步链永不执行（§59.185② 设计脱节点：
		// 门修了但输入没接上——城市 passkey stale 实证 8b71≠9458）。
		DownloadMode:        site.DownloadMode,
		DownloadURLTemplate: site.DownloadURLTemplate,
		SkipSSLVerify:       site.SkipSSLVerify,
	}

	var alts []string
	if site.AlternativeDomains != "" {
		_ = json.Unmarshal([]byte(site.AlternativeDomains), &alts) // 非法 JSON → 空列表回退
		config.AlternativeDomains = alts
	}

	stats, err := a.FetchUserStats(ctx, config)
	if err != nil && len(alts) > 0 {
		config.Domain = alts[0]
		stats, err = a.FetchUserStats(ctx, config)
	}
	if err != nil {
		return err
	}

	now := time.Now()
	updates := map[string]interface{}{
		"username":        stats.Username,
		"user_class":      stats.UserClass,
		"upload_bytes":    stats.UploadBytes,
		"download_bytes":  stats.DownloadBytes,
		"ratio":           stats.Ratio,
		"bonus_points":    stats.BonusPoints,
		"seeding_points":  stats.SeedingPoints,
		"seeding_size":    stats.SeedingSize,
		"seeding_count":   stats.SeedingCount,
		"stats_synced_at": now,
	}
	if stats.Passkey != "" {
		updates["passkey"] = stats.Passkey
	}
	if stats.RSSKey != "" {
		updates["rss_key"] = stats.RSSKey
	}
	if stats.AuthKey != "" {
		updates["auth_key"] = stats.AuthKey
	}

	// §59.870: 签到顺路（stats 同步完成后——能力探测·仅实现 CheckInCapable
	// 的 adapter 触发·藏宝阁唯一）。幂等（已签到返回非硬错·Debug 日志）。
	if ci, ok := a.(model.CheckInCapable); ok {
		if err := ci.CheckIn(ctx, config); err != nil {
			s.logger.Debug("checkin skipped", zap.String("site", site.Name), zap.Error(err))
		}
	}

	return s.db.WithContext(ctx).Model(site).Updates(updates).Error
}

func siteCreds(site *model.Site) *model.SiteConfig {
	return &model.SiteConfig{
		Cookie:      site.Cookie,
		APIKey:      site.APIKey,
		Passkey:     site.Passkey,
		BearerToken: site.BearerToken,
	}
}

func hasCreds(config *model.SiteConfig, authType string) bool {
	switch authType {
	case "cookie":
		return config.Cookie != ""
	case "apikey":
		return config.APIKey != ""
	case "passkey":
		return config.Passkey != ""
	default:
		return config.Cookie != ""
	}
}
