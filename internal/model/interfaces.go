package model

import (
	"context"
	"strings"
)

// PublishPreflightResult §59.176: 发布前置检查结果。
// Allowed=false 时 Reason 为站方拒绝文案原文（引导用户打开发布页查看）。
type PublishPreflightResult struct {
	Allowed bool
	Reason  string
}

// PublishPreflighter §59.176: 发布前置检查能力接口（可选实现——
// NP 族默认实现，其它框架按需覆写；消费方 type-assert 判定）。
// 语义：GET 发布表单页（NP: upload.php）——表单存在=允许；
// 登录墙/无表单+文案=不可发布（文案即原因）。
type PublishPreflighter interface {
	PreflightPublish(ctx context.Context, config *SiteConfig) (*PublishPreflightResult, error)
}

// CuhashScraper §59.185 ②: 可选能力——cuhash 模板站（如城市 hdcity）从首页
// 任意下载链接提取当前 cuhash（轮换值，非静态凭证）。适配器可选实现，
// 消费方以接口断言探测（无此能力的站不受影响）。
type CuhashScraper interface {
	ScrapeCuhash(ctx context.Context, config *SiteConfig) string
}

type SiteAdapter interface {
	Framework() string
	ParseRSS(ctx context.Context, feedURL string, config *SiteConfig) ([]*RSSTorrentEvent, error)
	DownloadTorrent(ctx context.Context, config *SiteConfig, torrentID string) ([]byte, error)
	GetTorrentDetail(ctx context.Context, config *SiteConfig, torrentID string) (*TorrentDetail, error)
	GetBatchSLData(ctx context.Context, config *SiteConfig, torrentIDs []string) (map[string]*SLData, error)
	GetPreciseSLData(ctx context.Context, config *SiteConfig, torrentID string) (*SLData, error)
	DetectDiscount(ctx context.Context, config *SiteConfig, torrentID string) (*DiscountResult, error)
	DetectHR(ctx context.Context, config *SiteConfig, torrentID string) (*HRResult, error)
	UploadTorrent(ctx context.Context, config *SiteConfig, req *PublishRequest) (*PublishResponse, error)
	SearchTorrents(ctx context.Context, config *SiteConfig, query string, opts *SearchOptions) ([]*SeedingSearchResult, error)
	GetTorrentInfoHash(ctx context.Context, config *SiteConfig, torrentID string) (string, error)
	SupportsSearchByPiecesHash() bool
	VerifyExists(ctx context.Context, config *SiteConfig, torrentID string) (bool, error)
	FetchUserStats(ctx context.Context, config *SiteConfig) (*UserStatsResult, error)
}

type CombinedHRDiscountDetector interface {
	DetectHRAndDiscount(ctx context.Context, config *SiteConfig, torrentID string) (*HRResult, *DiscountResult, error)
}

// §55.19 根本修复：扩展 CombinedHRDiscountDetector，detect 时顺便提取 SL 数据。
// 避免评分阶段 GetBatchSLData 重复抓取同一个详情页（detect 已抓 HTML，但只提取 HR/Discount 扔掉 SL）。
// 实现方按需提供（如 NexusPHPAdapter）；未实现的 adapter 通过类型断言 fallback 到老接口。
type CombinedHRDiscountSLDetector interface {
	DetectHRDiscountAndSL(ctx context.Context, config *SiteConfig, torrentID string) (*HRResult, *DiscountResult, *SLData, error)
}

type UserStatsResult struct {
	Username      string
	UserClass     string
	UploadBytes   int64
	DownloadBytes int64
	Ratio         float64
	BonusPoints   float64
	SeedingPoints float64
	SeedingSize   int64
	SeedingCount  int
	Passkey       string
	RSSKey        string
	AuthKey       string
}

type EventHandler interface {
	OnTorrents(ctx context.Context, events []TorrentEvent) error
}

type SiteInfoProvider interface {
	GetSiteInfo(ctx context.Context, siteName string) (*SiteInfo, error)
	GetSiteConfig(ctx context.Context, domain string) (*SiteConfig, error)
	GetSiteDefault(ctx context.Context, domain string) (*SiteDefault, error)
	GetAdapter(ctx context.Context, domain string) (SiteAdapter, error)
	ListSites(ctx context.Context) ([]*SiteInfo, error)
	GetSiteInfoByURL(ctx context.Context, baseURL string) (*SiteInfo, error)
	DetectFramework(ctx context.Context, domain string) (*DetectResult, error)
}

type CompletionWatcher interface {
	Start(ctx context.Context) error
	Stop()
	Watch(ctx context.Context, clientUID uint, infoHash string, candidateID uint) error
	SubmitCandidate(ctx context.Context, candidate PublishCandidate) error
}

type IYUUService interface {
	QueryReseed(ctx context.Context, infoHashes []string) ([]*IYUUReseedResult, error)
	GetSeededSites(ctx context.Context, infoHash string) ([]string, error)
	GetSiteList(ctx context.Context) ([]IYUUSite, error)
	ReportExisting(ctx context.Context, sidList []int) error
	Ping(ctx context.Context) error
	SendNotification(ctx context.Context, text, desp string) error
}

type GlobalTransferStats struct {
	AllTimeUpload   int64
	AllTimeDownload int64
}

type DownloaderClient interface {
	GetName() string
	GetRole() string
	GetTransferTargetUID() uint
	GetID() uint
	GetSharedPaths() []SharedPathMapping
	GetTorrentDir() string

	GetTorrentByHash(ctx context.Context, hash string) (*TorrentInfo, error)
	// IsStorageMoving §59.635: 存储（缓存→保存）移动中判定——主辅分离门
	// （移动窗口内禁止转移：B 校验需数据就位）。err=保守等待（非放行）。
	IsStorageMoving(ctx context.Context, torrent *TorrentInfo) (bool, error)
	GetSeedingTorrents(ctx context.Context) ([]*TorrentInfo, error)
	GetAllTorrents(ctx context.Context) ([]*TorrentInfo, error)
	GetTorrentsByPath(ctx context.Context, savePath string) ([]*TorrentInfo, error)
	GetMainData(ctx context.Context) (*Maindata, error)
	GetMainDataIncremental(ctx context.Context, rid int) (*Maindata, int, error)

	AddFromFile(ctx context.Context, data []byte, opts AddTorrentOptions) (*AddResult, error)
	ExportTorrent(ctx context.Context, hash string) ([]byte, error)

	DeleteTorrent(ctx context.Context, hash string, deleteFiles bool) error
	BatchDeleteTorrents(ctx context.Context, hashes []string, deleteFiles bool) error
	PauseTorrent(ctx context.Context, hash string) error
	ResumeTorrent(ctx context.Context, hash string) error
	Reannounce(ctx context.Context, hash string) error
	Recheck(ctx context.Context, hash string) error

	SetTorrentTags(ctx context.Context, hash string, tags []string) error
	RemoveTorrentTags(ctx context.Context, hash string, tags []string) error
	SetCategory(ctx context.Context, hash string, category string) error
	SetSavePath(ctx context.Context, hash string, savePath string) error
	SetSuperSeeding(ctx context.Context, hash string, enable bool) error
	SetUploadLimit(ctx context.Context, infoHash string, limitBytesPerSec int64) error
	// ClearUploadLimit §59.670 刀1: 解除种子上传限速（实态门 release 方向的指令面）。
	// qB: setUploadLimit limit=0（qB 内部转 -1=无限制）；tr: torrent-set uploadLimited=false
	// （注意与 SetUploadLimit(0) 语义分叉——tr 侧 0+uploadLimited:true=限 0 字节/秒非解除）。
	ClearUploadLimit(ctx context.Context, infoHash string) error

	PauseAllDownloads(ctx context.Context) error
	ResumeAllDownloads(ctx context.Context) error
	GetFreeSpace(ctx context.Context) (int64, error)

	CheckExists(ctx context.Context, infoHash string) (bool, error)
	GetGlobalTransferStats(ctx context.Context) (*GlobalTransferStats, error)
	// GetTrackerMessagesAll §59.31: 返回种子全部 tracker 的消息（URL+Msg）。
	// 幽灵种子巡检用：逐条过关键词表，任一命中即标记（PT 无跨站多 tracker，
	// 多 tracker 必同站官方镜像，任一命中=站点删种）。
	GetTrackerMessagesAll(ctx context.Context, hash string) ([]TrackerMessage, error)
	GetTrackers(ctx context.Context, hash string) ([]string, error)

	Close()
}

// TrackerMessage §59.31: 单个 tracker 的消息（幽灵种子巡检诊断/匹配用）。
type TrackerMessage struct {
	URL string `json:"url"` // tracker URL（同站官方镜像；标记时按域名脱敏存储）
	Msg string `json:"msg"` // tracker 返回文本
}

// TrackerDomain 提取 tracker URL 的域名（诊断存储用，剥离 passkey 等敏感参数）。
func (t TrackerMessage) TrackerDomain() string {
	u := t.URL
	if idx := strings.Index(u, "://"); idx >= 0 {
		u = u[idx+3:]
	}
	if idx := strings.IndexAny(u, "/:?#"); idx >= 0 {
		u = u[:idx]
	}
	return u
}

type DownloaderProvider interface {
	Get(clientUID uint) (DownloaderClient, error)
	ListClients() []uint
}

type AuthRepository interface {
	GetByUsername(ctx context.Context, username string) (*User, error)
	GetFirst(ctx context.Context) (*User, error)
	Create(ctx context.Context, user *User) error
	Update(ctx context.Context, user *User) error
	UpdatePassword(ctx context.Context, userID uint, hash string) error
}

type SeedingEngine interface {
	Start(ctx context.Context) error
	Stop(ctx context.Context) error
	AddSeedingRecord(ctx context.Context, record *SeedingTorrentRecord) error
	RemoveSeedingRecord(ctx context.Context, clientID, infoHash string) error
	GetActiveCount(clientID string) int
}

type ContentFingerprintRepository interface {
	GetByInfoHashAndSite(ctx context.Context, infoHash, siteName string) (*ContentFingerprint, error)
	Save(ctx context.Context, fp *ContentFingerprint) error
}

type SeedingCollector interface {
	Add(ctx context.Context, clientID string, event *TorrentEvent) error
	Flush(ctx context.Context, subscriptionID string) ([]*SeedingCandidate, error)
	Clear(ctx context.Context, subscriptionID string) error
}

type ChannelNotifier interface {
	Send(ctx context.Context, msg FormattedMessage) error
	Test(ctx context.Context) error
}

type FingerprintRepository interface {
	GetByInfoHash(ctx context.Context, infoHash string) (*ContentFingerprint, error)
	Save(ctx context.Context, fp *ContentFingerprint) error
	GetSearchCache(ctx context.Context, site, cleanTitle string, totalSize int64) (*SearchCache, error)
	SaveSearchCache(ctx context.Context, site, cleanTitle string, totalSize int64, results []Candidate) error
	BatchSave(ctx context.Context, fps []*ContentFingerprint) error
}

type ReseedTaskRepository interface {
	GetTask(ctx context.Context, id uint) (*ReseedTask, error)
	ListTasks(ctx context.Context) ([]ReseedTask, error)
	ListByClientID(ctx context.Context, clientID string) ([]ReseedTask, error)
	ListEnabled(ctx context.Context) ([]ReseedTask, error)
	CreateTask(ctx context.Context, task *ReseedTask) error
	UpdateTask(ctx context.Context, task *ReseedTask) error
	DeleteTask(ctx context.Context, id uint) error
}

type ReseedMatchRepository interface {
	BatchSaveMatches(ctx context.Context, matches []*ReseedMatch) error
	FindMatchesByInfoHash(ctx context.Context, infoHash string) ([]ReseedMatch, error)
	UpdateMatchStatus(ctx context.Context, id uint, status string, failReason string) error
}

type SeedingRuleRepository interface {
	ListConfigs(ctx context.Context) ([]*SeedingClientConfig, error)
	GetConfigByID(ctx context.Context, id uint) (*SeedingClientConfig, error)
	CreateConfig(ctx context.Context, cfg *SeedingClientConfig) error
	UpdateConfig(ctx context.Context, cfg *SeedingClientConfig) error
	DeleteConfig(ctx context.Context, id uint) error
}

type PublishTaskRepository interface {
	ListTasks(ctx context.Context, offset, limit int) ([]PublishTask, int64, error)
	GetTask(ctx context.Context, id uint) (*PublishTask, error)
	CreateTask(ctx context.Context, task *PublishTask) error
	Update(ctx context.Context, task *PublishTask) error
	UpdateTaskStatus(ctx context.Context, id uint, status PublishTaskStatus) error
}

type CloudFPService interface {
	IsEnabled() bool
	BatchLookup(ctx context.Context, piecesHashes []string, targetSites []string) (map[string][]CloudFPMatch, error)
	ReportDeleted(ctx context.Context, reports []CloudFPDeleteReport) error
	UploadRecords(ctx context.Context, records []CloudFPContribute) error
	TestConnection(ctx context.Context) error
}
