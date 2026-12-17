package model

import (
	"time"

	"gorm.io/gorm"
)

// §33.1.1 — TorrentEvent: RSS → 系统核心事件载体（Sprint 91）
type TorrentEvent struct {
	ID        uint      `json:"id" gorm:"primaryKey;autoIncrement"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`

	SourceID string `json:"source_id" gorm:"size:36;index"`
	SiteName string `json:"site_name" gorm:"size:50;not null;index"`

	TorrentID   string `json:"torrent_id" gorm:"size:50;not null"`
	Title       string `json:"title" gorm:"size:500"`
	DownloadURL string `json:"download_url" gorm:"size:512"`
	Size        int64  `json:"size"`

	InfoHash      string              `json:"info_hash" gorm:"size:40;index"`
	TorrentData   []byte              `json:"torrent_data" gorm:"type:blob"`
	FileTree      []FileInfo          `json:"file_tree" gorm:"type:json;serializer:json"`
	Fingerprint   *ContentFingerprint `json:"fingerprint" gorm:"foreignKey:FingerprintID"`
	FingerprintID *uint               `json:"fingerprint_id" gorm:"index"`

	Discount    DiscountLevel `json:"discount" gorm:"size:20;not null;default:'NONE'"`
	FreeEndAt   *time.Time    `json:"free_end_at"`
	HasHR       bool          `json:"has_hr" gorm:"default:false"`
	HRSeedTimeH int           `json:"hr_seed_time_h" gorm:"default:0"`

	MatchedRuleID   uint   `json:"matched_rule_id"`
	MatchedRuleName string `json:"matched_rule_name" gorm:"size:100"`

	Metadata map[string]any `json:"metadata" gorm:"type:json;serializer:json"`

	RequiresSideLoading bool           `json:"requires_side_loading" gorm:"default:false"`
	SideLoadStatus      SideLoadStatus `json:"side_load_status" gorm:"size:20;default:'not_required'"`
	SideLoadStartedAt   *time.Time     `json:"side_load_started_at"`
	SideLoadFinishedAt  *time.Time     `json:"side_load_finished_at"`

	// §55.19 根本修复：detect 阶段顺便提取的 SL（不入库，只在内存 event 流通）。
	// 评分时优先用这俩字段，避免评分阶段再次抓详情页。
	Seeders  int `json:"seeders" gorm:"-"`
	Leechers int `json:"leechers" gorm:"-"`
}

func (TorrentEvent) TableName() string { return "torrent_events" }

// FileInfo — 文件树信息节点
type FileInfo struct {
	Path     string `json:"path"`
	Size     int64  `json:"size"`
	Priority int    `json:"priority"`
}

// §33.1.39 — RSSTorrentEvent: RSS 引擎简化视图
type RSSTorrentEvent struct {
	SourceRSS     string         `json:"source_rss"`
	SiteName      string         `json:"site_name"`
	TorrentID     string         `json:"torrent_id"`
	Title         string         `json:"title"`
	DownloadURL   string         `json:"download_url"`
	Size          int64          `json:"size"`
	InfoHash      string         `json:"info_hash"`
	IsFree        bool           `json:"is_free"`
	DiscountLevel DiscountLevel  `json:"discount_level"`
	FreeEndAt     *time.Time     `json:"free_end_at"`
	HasHR         bool           `json:"has_hr"`
	HRSeedTimeH   int            `json:"hr_seed_time_h"`
	MatchedRule   *string        `json:"matched_rule"`
	TorrentData   []byte         `json:"-"`
	Metadata      map[string]any `json:"metadata"`
	Category      string         `json:"category"`
	Tags          []string       `json:"tags"`
	Uploader      string         `json:"uploader"`
	// §55.19 根本修复：detect 阶段顺便提取 SL（如果 adapter 支持 DetectHRDiscountAndSL）。
	// 评分时优先用这俩字段，避免评分阶段再次抓取详情页。
	Seeders  int `json:"seeders"`
	Leechers int `json:"leechers"`
	// §59.713: 站点发布时间〔feed pubDate 解析——时效门判定源。nil=feed 无
	// pubDate〔跳门不误杀——时效门对该 feed 无效〕〕
	PublishedAt *time.Time `json:"published_at,omitempty"`
}

// §33.1.3 — RSSSubscription: 订阅配置（Sprint 89, 7 处合并）
type RSSSubscription struct {
	ID        uint           `json:"id" gorm:"primaryKey;autoIncrement"`
	CreatedAt time.Time      `json:"created_at"`
	UpdatedAt time.Time      `json:"updated_at"`
	DeletedAt gorm.DeletedAt `json:"deleted_at" gorm:"index"`
	Name      string         `json:"name" gorm:"size:100;not null"`
	Enabled   bool           `json:"enabled" gorm:"default:true"`

	URLs     []string `json:"urls" gorm:"type:json;size:2048;serializer:json"`
	SiteName string   `json:"site_name" gorm:"size:50;not null;index"`
	Cron     string   `json:"cron" gorm:"size:100;default:'*/5 * * * *'"`

	AcceptRuleIDs []uint          `json:"accept_rule_ids" gorm:"type:json;serializer:json"`
	RejectRuleIDs []uint          `json:"reject_rule_ids" gorm:"type:json;serializer:json"`
	Conditions    []RuleCondition `json:"conditions" gorm:"type:text;serializer:json"`

	ClientUID uint   `json:"client_uid" gorm:"index"`
	SavePath  string `json:"save_path" gorm:"size:500"`
	Category  string `json:"category" gorm:"size:100"`
	// §59.716 弃用〔表单瘦身刀 3〕：addPaused 归列表启用开关语义·autoTmm 归
	// 下载器侧·限速归下载规则 limit_speed〔§59.631〕——三环境零配置·DB 列
	// 保留·引擎链〔pusher opts〕保留零值静默。
	AddPaused bool `json:"-" gorm:"default:false"` // Deprecated: §59.716
	AutoTMM   bool `json:"-" gorm:"default:false"` // Deprecated: §59.716

	// §59.716 弃用〔下载规则 limit_speed 承载〕
	UploadLimitKB   int64 `json:"-"` // Deprecated: §59.716
	DownloadLimitKB int64 `json:"-"` // Deprecated: §59.716

	ScrapeFree bool `json:"scrape_free" gorm:"default:false"`
	ScrapeHR   bool `json:"scrape_hr" gorm:"default:false"`

	// §59.726 弃用〔速率与过滤卡片删——引擎零消费〕：DB 列保留兼容存量。
	SkipSameSize    bool `json:"skip_same_size" gorm:"default:false"`       // Deprecated: §59.726
	AddCountPerHour int  `json:"add_count_per_hour" gorm:"default:0"`       // Deprecated: §59.726

	Tags []string `json:"tags" gorm:"type:json;size:512;serializer:json"`

	// §59.726 弃用〔自定义正则卡片删——影响面≈0·三环境零使用〕：DB 列保留兼容存量。
	UseCustomRegex bool   `json:"use_custom_regex" gorm:"default:false"` // Deprecated: §59.726
	RegexStr       string `json:"regex_str" gorm:"size:256"`             // Deprecated: §59.726
	ReplaceStr     string `json:"replace_str" gorm:"size:256"`           // Deprecated: §59.726

	// §59.715 弃用〔自动化卡片删除〕：自动发布归发布管理〔§59.630〕·
	// 推送通知后续开发·自动转移归下载器配置〔ClientConfig.TransferTargetUID
	// ——下载器配置的转移目标保留不动〕。三环境零配置·DB 列保留兼容存量·
	// 引擎链代码保留〔fetchOnce 塞 PushedEvent 两处不动——字段零值自然静默〕。
	AutoTransfer       bool   `json:"-" gorm:"column:auto_transfer;default:false"`                      // Deprecated: §59.715
	TransferClientUIDs []uint `json:"-" gorm:"column:transfer_client_uids;type:json;serializer:json"` // Deprecated: §59.715

	// §59.715 弃用〔自动化卡片删除·同 AutoTransfer 批〕
	PublishEnabled bool     `json:"-" gorm:"default:false"`                         // Deprecated: §59.715
	PublishTargets []string `json:"-" gorm:"type:json;serializer:json"`            // Deprecated: §59.715

	// §59.715 弃用〔推送通知后续开发——卡片删除同批〕
	PushNotify bool   `json:"-" gorm:"default:false"`     // Deprecated: §59.715
	NotifyID   string `json:"-" gorm:"size:50"`           // Deprecated: §59.715

	FreeWaitEnabled    bool `json:"free_wait_enabled" gorm:"default:false"`
	FreeWaitMaxWaitSec int  `json:"free_wait_max_wait_sec" gorm:"default:7200"`
	FreeWaitRecheckSec int  `json:"free_wait_recheck_sec" gorm:"default:600"`
	FreeWaitMinRemain  int  `json:"free_wait_min_remain" gorm:"default:30"`

	RecheckEnabled   bool `json:"-" gorm:"default:false"` // Deprecated: NonFreeRecheck 设计已废弃，字段保留仅用于 DB 兼容
	RecheckIntervalH int  `json:"-" gorm:"default:6"`     // Deprecated: 同上
	RecheckMaxCount  int  `json:"-" gorm:"default:5"`     // Deprecated: 同上
	RecheckMaxAgeH   int  `json:"-" gorm:"default:72"`    // Deprecated: 同上

	// §59.726 弃用〔可行性评估卡片删——§17.4 设计从未实施〕：DB 列保留兼容存量。
	FeasibilityEnabled    bool    `json:"feasibility_enabled" gorm:"default:false"`    // Deprecated: §59.726
	FeasibilitySpeedLimit float64 `json:"feasibility_speed_limit"`                    // Deprecated: §59.726
	FeasibilitySizeLimit  float64 `json:"feasibility_size_limit"`                     // Deprecated: §59.726
	FeasibilitySafety     float64 `json:"feasibility_safety" gorm:"default:0.8"`      // Deprecated: §59.726

	// §59.726 弃用〔速率与过滤卡片删〕：DB 列保留兼容存量。
	SkipSameSizeWindowMin int  `json:"skip_same_size_window_min" gorm:"default:30"` // Deprecated: §59.726
	SkipSameSizeStrict    bool `json:"skip_same_size_strict" gorm:"default:false"`  // Deprecated: §59.726

	DiskBudgetEnabled bool    `json:"disk_budget_enabled" gorm:"default:false"`
	DiskBudgetMinGB   float64 `json:"disk_budget_min_gb" gorm:"default:10"`

	// §59.726 弃用〔客户端选择卡片删——dispatcher 半成品未接线〕：DB 列保留兼容存量。
	CandidateClients []uint              `json:"candidate_clients" gorm:"type:json;serializer:json"` // Deprecated: §59.726
	ClientSelection  ClientSelectionMode `json:"client_selection" gorm:"size:20;default:'fixed'"`    // Deprecated: §59.726

	ScoringConfig SeedingScoringConfig `json:"scoring_config" gorm:"embedded"`

	// §59.713: 时效门〔站点发布时效——门拦：不推种·不分析·不重复探测免费〕。
	// 单位天·default 3·0=关闭。有效门=min(G, rss_cleanup_days)〔超清理时限截断+文案〕。
	PublishedWithinDays int `json:"published_within_days" gorm:"default:3"`
	// §59.713: 仅订阅官种〔本站官种判定：组名→官组站映射==RSS 源站〕。
	OfficialOnly bool `json:"official_only" gorm:"default:false"`

	DiskGuardEnabled   bool       `json:"disk_guard_enabled" gorm:"default:true"`
	DiskGuardThreshold float64    `json:"disk_guard_threshold" gorm:"default:1073741824"`
	Paused             bool       `json:"paused" gorm:"default:false"`
	PauseReason        string     `json:"pause_reason" gorm:"size:50"`
	PausedAt           *time.Time `json:"paused_at"`

	// §59.714 弃用〔生命周期归下载规则 /rules——§59.631 0f RSS 绑定方挂账
	// 后续按需〕：三字段引擎零消费〔死配置〕——DB 列保留兼容存量·API 面
	// 不再暴露〔json:"-"〕·UI 卡片已删。
	LifecyclePauseSeeders    int `json:"-" gorm:"default:0"` // Deprecated: §59.714
	LifecycleDeleteSeeders   int `json:"-" gorm:"default:0"` // Deprecated: §59.714
	LifecycleDeleteSeedHours int `json:"-" gorm:"default:0"` // Deprecated: §59.714
}

func (RSSSubscription) TableName() string { return "rss_subscriptions" }

// §33.1.7 — SLData: S/L 数据
type SLData struct {
	Seeders   int        `json:"seeders"`
	Leechers  int        `json:"leechers"`
	FreeEndAt *time.Time `json:"free_end_at,omitempty"`
}

// §33.1.8 — PendingScoringEntry: 免费等待→评分管道
// v2: reserved — 待实现时激活
type PendingScoringEntry struct {
	SubscriptionID string        `json:"subscription_id"`
	TorrentID      string        `json:"torrent_id"`
	SiteName       string        `json:"site_name"`
	Discount       DiscountLevel `json:"discount"`
	BecameFreeAt   time.Time     `json:"became_free_at"`
	HasHR          bool          `json:"has_hr"`
	HRSeedTimeH    int           `json:"hr_seed_time_h"`
	FreeEndAt      *time.Time    `json:"free_end_at"`
	Size           int64         `json:"size"`
	Title          string        `json:"title"`
	DownloadURL    string        `json:"download_url"`
	InfoHash       string        `json:"info_hash"`
}

// §33.1.13 — ScoredCandidate: 刷流管道评分增强候选
// v2: reserved — 待实现时激活
type ScoredCandidate struct {
	SubscriptionID    string        `json:"subscription_id"`
	ClientUID         uint          `json:"client_uid"`
	Event             *TorrentEvent `json:"event"`
	Seeders           int           `json:"seeders"`
	Leechers          int           `json:"leechers"`
	FreeEndAt         *time.Time    `json:"free_end_at"`
	Score             float64       `json:"score"`
	Rank              int           `json:"rank"`
	SeedersConfirmed  int           `json:"seeders_confirmed"`
	LeechersConfirmed int           `json:"leechers_confirmed"`
}

// §33.1.44 — RSSTorrentSeen: RSS 种子去重记录（每订阅独立）
type RSSTorrentSeen struct {
	ID             uint          `json:"id" gorm:"primaryKey;autoIncrement"`
	SiteName       string        `json:"site_name" gorm:"size:100;not null;uniqueIndex:idx_site_torrent_sub"`
	TorrentID      string        `json:"torrent_id" gorm:"size:100;not null;uniqueIndex:idx_site_torrent_sub"`
	SubscriptionID string        `json:"subscription_id" gorm:"size:100;not null;uniqueIndex:idx_site_torrent_sub;index"`
	InfoHash       string        `json:"info_hash" gorm:"size:40;index:idx_torrent_seen_info_hash"`
	IsFakeHash     bool          `json:"is_fake_hash" gorm:"default:false"`
	Title          string        `json:"title" gorm:"size:500"`
	Size           int64         `json:"size"`
	IsFree         bool          `json:"is_free" gorm:"default:false"`
	FreeEndAt      *time.Time    `json:"free_end_at"`
	FreeLevel      string        `json:"free_level" gorm:"size:20"`
	Discount       DiscountLevel `json:"discount" gorm:"size:20;default:'NONE'"`
	HasHR          bool          `json:"has_hr" gorm:"default:false"`
	HRSeedTimeH    int           `json:"hr_seed_time_h"`
	Status         string        `json:"status" gorm:"size:20;not null;default:'seen';index:idx_torrent_seen_status"`
	SourceCategory string        `json:"source_category" gorm:"size:100"`
	MatchedRule    string        `json:"matched_rule" gorm:"size:100"`
	SkipCount      int           `json:"skip_count" gorm:"not null;default:0"`
	LastCheckTime  *time.Time    `json:"last_check_time" gorm:"index:idx_torrent_seen_last_check"`
	PushTime       *time.Time    `json:"push_time"`
	CreatedAt      time.Time     `json:"created_at"`
	UpdatedAt      time.Time     `json:"updated_at"`
}

func (RSSTorrentSeen) TableName() string { return "rss_torrent_seen" }

// §59.656 刀4：RSSFetchLog 已退役〔migration200 drop〕

// §33.1.45 — RSSSubscriptionRule: 订阅-规则关联
type RSSSubscriptionRule struct {
	ID             uint      `json:"id" gorm:"primaryKey;autoIncrement"`
	SubscriptionID string    `json:"subscription_id" gorm:"size:100;not null;uniqueIndex:idx_sub_rule,composite:subscription_id;index"`
	RuleID         uint      `json:"rule_id" gorm:"not null;default:0;uniqueIndex:idx_sub_rule,composite:rule_id"`
	CreatedAt      time.Time `json:"created_at"`
	UpdatedAt      time.Time `json:"updated_at"`
}

func (RSSSubscriptionRule) TableName() string { return "rss_subscription_rules" }


// RSSFetchLog §59.368: RSS 拉取日志
type RSSFetchLog struct {
	ID             uint   `json:"id" gorm:"primaryKey;autoIncrement"`
	SubscriptionID string `json:"subscription_id" gorm:"size:100;not null;index:idx_fetch_log_sub"`
	Total          int    `json:"total" gorm:"default:0"`
	NewCount       int    `json:"new_count" gorm:"default:0"`
	Dispatched     int    `json:"dispatched" gorm:"default:0"`
	Status         string `json:"status" gorm:"size:20;not null;default:'ok'"`
	ErrorMsg       string `json:"error_msg" gorm:"size:500"`
	DetectCount    int       `json:"detect_count" gorm:"default:0"`
	DetectFailures int       `json:"detect_failures" gorm:"default:0"`
	CreatedAt      time.Time `json:"created_at"`
}

func (RSSFetchLog) TableName() string { return "rss_fetch_logs" }
