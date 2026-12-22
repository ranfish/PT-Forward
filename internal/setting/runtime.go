package setting

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"go.uber.org/zap"
	"gorm.io/gorm"
)

const (
	KeyLoginLockoutEnabled = "login_lockout_enabled"
	KeyLoginMaxRetries     = "login_max_retries"
	KeyLoginLockoutMin     = "login_lockout_min"

	KeyRateLimitEnabled  = "rate_limit_enabled"
	KeyRateLimitGlobal   = "rate_limit_global"
	KeyRateLimitWrite    = "rate_limit_write"
	KeyRateLimitDownload = "rate_limit_download"

	KeyScreenshotEnabled     = "screenshot_enabled"
	KeyScreenshotMpvPath     = "screenshot_mpv_path"
	KeyScreenshotCount       = "screenshot_count"
	KeyScreenshotMinInterval = "screenshot_min_interval"
	KeyScreenshotJPEGQuality = "screenshot_jpeg_quality"
	// KeyAutoUpdateEnabled §59.759 刀E: 自动更新总开关（默认 false——用户
	// 显式开启才启用；scheduler auto_update 任务 handler 消费）。
	KeyAutoUpdateEnabled = "auto_update_enabled"
	// §59.768 SiteCircuit: 发布域站点熔断配置
	KeyPublishCircuitThreshold = "publish_circuit_threshold" // 连败阈值（默认 3·0=禁用）
	KeyPublishCircuitCooldown  = "publish_circuit_cooldown"  // 冷却分钟（默认 30）
	// KeyScreenshotFormat §59.462: 截图格式（jpeg|png——默认 jpeg 存量
	// 零变化；海豹站规要 PNG 截图，用户按需切换）
	KeyScreenshotFormat    = "screenshot_format"
	KeyScreenshotCacheDays = "screenshot_cache_days" // §59.63: 截图链接缓存观察期（天，<=0 关闭）
	// §59.137: 源站截图不可信站点（逗号分隔）——朋友站详情图为"资源原图 vs 站点压制"
	// 对比图，非资源真实画面；特化站点采集层不落 screenshots 列，只走本地 mpv
	KeyScreenshotSourceExcludedSites = "screenshot_source_excluded_sites"

	// §59.146: TagApplier 灰度站点（逗号分隔，空=全关）。命中站发布链从
	// sites_source_keys form_value_mappings.tag 静态构造 TagConfig 填 tag 表单

	KeyDataCleanupTorrentEventDays   = "data_cleanup_torrent_event_days"
	KeyDataCleanupPublishResultDays  = "data_cleanup_publish_result_days"
	KeyDataCleanupSeenRecordDays     = "data_cleanup_seen_record_days"
	KeyDataCleanupNotificationDays   = "data_cleanup_notification_days"
	KeyDataCleanupPublishTaskDays    = "data_cleanup_publish_task_days"
	KeyDataCleanupReseedMatchDays    = "data_cleanup_reseed_match_days"
	KeyDataCleanupPTGenCacheDays     = "data_cleanup_ptgen_cache_days"
	KeyDataCleanupSeedingArchiveDays = "data_cleanup_seeding_archive_days"
	KeyDataCleanupAuditLogDays       = "data_cleanup_audit_log_days"
	KeyTorrentTrafficRetentionDays   = "torrent_traffic_retention_days"
	KeyRSSCleanupDays                = "rss_cleanup_days" // §59.713: RSS seen+fetch_logs 双表清理（default 7·0=不清）
	// §59.656 刀1：新增清理键（DefaultSeeds 注册·0=永不清）
	KeyDataCleanupRuleExecutionsDays = "data_cleanup_rule_executions_days"
	KeyDataCleanupQueryStateDays     = "data_cleanup_query_state_days"
	KeyDataCleanupCoverageCacheDays  = "data_cleanup_coverage_cache_days"
	KeyDataCoverageMaxRows           = "data_coverage_max_rows"

	KeySeedingDeleteRulesGlobal = "seeding_delete_rules_global"

	KeyTransferCooldownSeconds = "transfer_cooldown_seconds"

	KeyImageHostDefault  = "image_host_default"
	KeyImageHostStrategy = "image_host_strategy"
	// §59.699: pixhost 域名偏好——值域 {auto, to, cc, st, to-only, cc-only,
	// st-only}（auto=硬编码序；X=优先；X-only=锁定）。
	KeyImageHostPixhostDomain = "image_host_pixhost_domain"
	KeyAGSVPTEmail            = "agsvpt_email"
	KeyAGSVPTPassword         = "agsvpt_password"
	KeyPTGenEndpoints         = "ptgen_endpoints"
)

var DefaultSeeds = map[string]string{
	KeyLoginLockoutEnabled: "false",
	KeyLoginMaxRetries:     "5",
	KeyLoginLockoutMin:     "5",

	KeyRateLimitEnabled:  "true",
	KeyRateLimitGlobal:   "600",
	KeyRateLimitWrite:    "200",
	KeyRateLimitDownload: "50",

	KeyScreenshotEnabled:             "false",
	KeyScreenshotMpvPath:             "mpv",
	KeyScreenshotCount:               "6",
	KeyScreenshotMinInterval:         "60",
	KeyScreenshotJPEGQuality:         "85",
	KeyScreenshotFormat:              "jpeg",
	KeyScreenshotCacheDays:           "30",
	KeyScreenshotSourceExcludedSites: "朋友",

	KeyDataCleanupTorrentEventDays:   "30",
	KeyDataCleanupPublishResultDays:  "30",
	KeyDataCleanupSeenRecordDays:     "30",
	KeyDataCleanupNotificationDays:   "30",
	KeyDataCleanupPublishTaskDays:    "30",
	KeyDataCleanupReseedMatchDays:    "30",
	KeyDataCleanupPTGenCacheDays:     "30", // §59.656 刀2：90→30〔用户定案例外〕
	KeyDataCleanupSeedingArchiveDays: "90",
	KeyDataCleanupAuditLogDays:       "90",
	KeyTorrentTrafficRetentionDays:   "7", // §59.656 定案：7 天（原 1 天——§59.152 定案被升维覆盖·raw 数据 7 天兜底）
	KeyRSSCleanupDays:                "7", // §59.713: default 7（0=不清）
	// §59.656 刀1：新清理键默认值
	KeyDataCleanupRuleExecutionsDays: "30",      // L3 轨迹 30 天
	KeyDataCleanupQueryStateDays:     "30",      // L3 轨迹（名实修正归轨迹）30 天
	KeyDataCleanupCoverageCacheDays:  "7",       // L6 缓存 7 天
	KeyDataCoverageMaxRows:           "1000000", // L6 上限门 100 万〔防御性〕

	KeySeedingDeleteRulesGlobal: "false",

	KeyTransferCooldownSeconds: "30",

	KeyImageHostDefault: "pixhost",
	// §59.699: 域名偏好默认 auto〔零行为变化——存量无感〕
	KeyImageHostPixhostDomain: "auto",
	KeyImageHostStrategy:      "auto",
	KeyAGSVPTEmail:            "",
	KeyAGSVPTPassword:         "",
	KeyPTGenEndpoints:         "",
}

func SeedDefaults(ctx context.Context, repo *Repository, seeds map[string]string, logger *zap.Logger) {
	for key, value := range seeds {
		_, err := repo.Get(ctx, key)
		if err != nil {
			if !errors.Is(err, gorm.ErrRecordNotFound) {
				logger.Warn("seed setting check failed", zap.String("key", key), zap.Error(err))
				continue
			}
			if err := repo.Set(ctx, key, value); err != nil {
				logger.Warn("seed setting failed", zap.String("key", key), zap.Error(err))
			}
		}
	}
}

type RuntimeConfig struct {
	repo          *Repository
	logger        *zap.Logger
	mu            sync.RWMutex
	cache         map[string]string
	expiry        time.Time
	ttl           time.Duration
	loadedVersion int64
}

var globalConfigVersion atomic.Int64

func InvalidateAll() {
	globalConfigVersion.Add(1)
}

func NewRuntimeConfig(repo *Repository, logger *zap.Logger) *RuntimeConfig {
	return &RuntimeConfig{
		repo:   repo,
		logger: logger,
		cache:  make(map[string]string),
		ttl:    30 * time.Second,
	}
}

func (rc *RuntimeConfig) Reload(ctx context.Context) error {
	all, err := rc.repo.ListAll(ctx)
	if err != nil {
		return err
	}
	rc.mu.Lock()
	rc.cache = all
	rc.expiry = time.Now().Add(rc.ttl)
	rc.loadedVersion = globalConfigVersion.Load()
	rc.mu.Unlock()
	return nil
}

func (rc *RuntimeConfig) get(ctx context.Context, key string) string {
	rc.mu.RLock()
	if time.Now().Before(rc.expiry) && rc.loadedVersion == globalConfigVersion.Load() {
		v, ok := rc.cache[key]
		rc.mu.RUnlock()
		if ok {
			return v
		}
		return ""
	}
	rc.mu.RUnlock()

	rc.mu.Lock()
	defer rc.mu.Unlock()
	if time.Now().Before(rc.expiry) && rc.loadedVersion == globalConfigVersion.Load() {
		v, ok := rc.cache[key]
		if ok {
			return v
		}
		return ""
	}

	all, err := rc.repo.ListAll(ctx)
	if err != nil {
		rc.logger.Warn("runtime config reload failed", zap.Error(err))
		v := rc.cache[key]
		return v
	}
	rc.cache = all
	rc.expiry = time.Now().Add(rc.ttl)
	rc.loadedVersion = globalConfigVersion.Load()
	v := rc.cache[key]
	return v
}

func (rc *RuntimeConfig) GetString(ctx context.Context, key string) string {
	return rc.get(ctx, key)
}

// GetIntDefault §59.568 刀4: 带默认/范围的读取（07 §2.5 P3）——解析失败或
// 越界回退默认并 Warn（GetInt 对非法值静默 0 会掩盖配置错误成"关闭/无限制"）。
func (rc *RuntimeConfig) GetIntDefault(ctx context.Context, key string, def, min, max int) int {
	v := rc.get(ctx, key)
	if v == "" {
		return def
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		if rc.logger != nil { // 附录A §2.5 nil 兜底
			rc.logger.Warn("setting parse failed, fallback to default",
				zap.String("key", key), zap.String("value", v), zap.Int("default", def), zap.Error(err))
		}
		return def
	}
	if n < min || (max > 0 && n > max) {
		if rc.logger != nil {
			rc.logger.Warn("setting out of range, fallback to default",
				zap.String("key", key), zap.Int("value", n), zap.Int("min", min), zap.Int("max", max), zap.Int("default", def))
		}
		return def
	}
	return n
}

func (rc *RuntimeConfig) GetInt(ctx context.Context, key string) int {
	v := rc.get(ctx, key)
	if v == "" {
		return 0
	}
	n, _ := strconv.Atoi(v)
	return n
}

func (rc *RuntimeConfig) GetBool(ctx context.Context, key string) bool {
	v := strings.ToLower(rc.get(ctx, key))
	return v == "true" || v == "1" || v == "yes" || v == "on"
}
