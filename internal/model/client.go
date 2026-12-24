package model

import (
	"time"

	"gorm.io/gorm"
)

// §33.1.41 — ClientConfig: 下载器配置（Sprint 78 DB-2）
type ClientConfig struct {
	ID        uint   `json:"id" gorm:"primaryKey;autoIncrement"`
	Name      string `json:"name" gorm:"size:100;not null;uniqueIndex"`
	Type      string `json:"type" gorm:"size:50;not null"`
	URL       string `json:"url" gorm:"size:500;not null"`
	Username  string `json:"username" gorm:"size:100"`
	Password  string `json:"password" gorm:"size:100" encrypted:"true"`
	Config    string `json:"config" gorm:"type:text"`
	Enabled   bool   `json:"enabled" gorm:"default:true"`
	IsDefault bool   `json:"is_default" gorm:"default:false"`
	Role      string `json:"role" gorm:"size:20;default:'seeding'"`
	IsLocal   bool   `json:"is_local" gorm:"default:false"` // §59.21: 媒体文件是否在本机可访问（本地发布 vs 转种上盒）
	// §59.650: qb 跳过校验开关（qb 专属——qb 每次推种全量校验 IO 极重；
	// 开启后推种带 skip_checking〔lt seed_mode〕·配 state 门防线防虚假
	// 做种〔锚定种做种态=资源完整硬证据〕·tr 天然忽略〔4.x 内建嗅探
	// is_new_torrent_a_seed 快校验〕）
	SkipChecking      bool           `json:"skip_checking" gorm:"default:false"`
	// §59.792: TR 屏蔽PCDN黑名单开关（TR 专属——qB 由第三方项目承载）。
	TRBlocklistEnabled bool          `json:"tr_blocklist_enabled" gorm:"default:false"`
	TransferTargetUID uint           `json:"transfer_target_uid,omitempty" gorm:"column:reseed_target_uid"` // §59.251: 目标下载器恒定 ID（名字废弃）
	LastPingAt        *time.Time     `json:"last_ping_at"`
	CreatedAt         time.Time      `json:"created_at"`
	UpdatedAt         time.Time      `json:"updated_at"`
	DeletedAt         gorm.DeletedAt `json:"deleted_at" gorm:"index"`
}

func (ClientConfig) TableName() string { return "clients" }

// §33.1.42 — ClientPathMapping: 客户端路径映射
type ClientPathMapping struct {
	ID             uint      `json:"id" gorm:"primaryKey;autoIncrement"`
	SourceClientID uint      `json:"source_client_id" gorm:"not null;default:0;index:idx_path_mapping,composite:source_client_id"`
	ReseedClientID uint      `json:"reseed_client_id" gorm:"not null;default:0;index:idx_path_mapping,composite:reseed_client_id"`
	SourcePath     string    `json:"source_path" gorm:"size:512;not null;index:idx_path_mapping,composite:source_path"`
	ReseedPath     string    `json:"reseed_path" gorm:"size:512;not null"`
	CreatedAt      time.Time `json:"created_at"`
	UpdatedAt      time.Time `json:"updated_at"`
}

func (ClientPathMapping) TableName() string { return "client_path_mappings" }

// §33.1.43 — ClientPublishTarget: 客户端发布目标配置
type ClientPublishTarget struct {
	ID              uint      `json:"id" gorm:"primaryKey;autoIncrement"`
	ClientUID       uint      `json:"client_uid" gorm:"not null;default:0;uniqueIndex:idx_client_site"`
	SiteName        string    `json:"site_name" gorm:"size:100;not null;uniqueIndex:idx_client_site"`
	CategoryMapping string    `json:"category_mapping" gorm:"type:text"`
	SourceMapping   string    `json:"source_mapping" gorm:"type:text"`
	CodecMapping    string    `json:"codec_mapping" gorm:"type:text"`
	AutoPublish     bool      `json:"auto_publish" gorm:"default:false"`
	NotifyOnPublish bool      `json:"notify_on_publish" gorm:"default:true"`
	Enabled         bool      `json:"enabled" gorm:"default:true"`
	CreatedAt       time.Time `json:"created_at"`
	UpdatedAt       time.Time `json:"updated_at"`
}

func (ClientPublishTarget) TableName() string { return "client_publish_targets" }

// §33.1.34 — TorrentInfo: 下载器种子信息
type TorrentInfo struct {
	Hash       string `json:"hash"`
	Name       string `json:"name"`
	IsFinished bool   `json:"is_finished"`
	// §59.635: qb content_path（实际文件位置——移动期间=缓存路径·
	// 移动完成=save+name。空=tr/旧版（客户端不提供）——qb IsStorageMoving 主门判据）
	ContentPath   string   `json:"content_path"`
	IsPaused      bool     `json:"is_paused"`
	Removed       bool     `json:"removed"`
	State         string   `json:"state"`
	Error         string   `json:"error"`
	TrackerMsg    string   `json:"tracker_msg"`
	NumComplete   int      `json:"num_complete"`
	NumIncomplete int      `json:"num_incomplete"`
	Ratio         float64  `json:"ratio"`
	SavePath      string   `json:"save_path"`
	Comment       string   `json:"comment,omitempty"` // §59.61: 种子 comment（TR/qb 同步，簇直达判据凭证）
	Tags          []string `json:"tags"`
	TotalSize     int64    `json:"total_size"`
	Category      string   `json:"category"`
	Progress      float64  `json:"progress"`
	Uploaded      int64    `json:"uploaded"`
	Downloaded    int64    `json:"downloaded"`
	UploadSpeed   int64    `json:"upload_speed"`
	DownloadSpeed int64    `json:"download_speed"`
	// UploadLimit §59.670 刀1: 种子当前上传限速实态（0=未限·>0=bytes/s——
	// qB up_limit 原生 bytes/s·tr uploadLimited+uploadLimit(KB/s)×1024 归一）。
	// 实态门判据：限/解双向指令的「现状」唯一权威源（下载器持有·我方零簿记）。
	UploadLimit int64     `json:"upload_limit"`
	SeedTime    int64     `json:"seed_time"`
	AddedAt     time.Time `json:"added_at"`
	TrackerURL  string    `json:"tracker_url"`
	// v0.0.265: 所有 tracker URL（用于多站点匹配，transmission 填全量，qbittorrent 仅主 tracker）
	TrackerURLs []string `json:"tracker_urls"`
	// §59.710: tracker 总数（qB info 响应 trackers_count；TR trackerStats
	// 长度——混合双级判定数据源）
	TrackersCount int `json:"trackers_count"`
	// §59.31: qb 5.2+ maindata 聚合 announce 信号（旧版 qb 无此字段，零值=走全量轮询档）。
	// 仅作幽灵种子巡检的调度信号（圈怀疑池），永不直接参与判定。
	HasTrackerError       bool `json:"has_tracker_error"`
	HasTrackerWarning     bool `json:"has_tracker_warning"`
	HasOtherAnnounceError bool `json:"has_other_announce_error"`

	// §59.31: TR 轮询自带全部 tracker 消息（qb 为空——需逐个调 GetTrackerMessagesAll）。
	// 幽灵种子巡检：TR 每轮全量关键词匹配零额外请求。
	TrackerMsgs []TrackerMessage `json:"tracker_msgs,omitempty"`
}

// §33.1.35 — AddTorrentOptions: 种子添加选项
type AddTorrentOptions struct {
	SavePath         string   `json:"save_path"`
	Category         string   `json:"category"`
	Tags             []string `json:"tags"`
	Paused           bool     `json:"paused"`
	UploadLimit      int64    `json:"upload_limit"`
	DownloadLimit    int64    `json:"download_limit"`
	SkipChecking     bool     `json:"skip_checking"`
	AutoTMM          bool     `json:"auto_tmm"`
	RatioLimit       float64  `json:"ratio_limit"`
	SeedingTimeLimit int      `json:"seeding_time_limit"`
}

// §33.1.12 — AddResult: 下载器添加种子返回值
type AddResult struct {
	InfoHash    string `json:"info_hash"`
	Name        string `json:"name"`
	IsDuplicate bool   `json:"is_duplicate"`
}

// §33.1.25 — Maindata: 下载器全局状态
type Maindata struct {
	Torrents        map[string]TorrentInfo `json:"torrents"`
	ServerState     ServerState            `json:"server_state"`
	CategoryMap     map[string]string      `json:"categories"`
	Tags            []string               `json:"tags"`
	FreeSpace       int64                  `json:"free_space,string"`
	TotalDiskSpace  int64                  `json:"total_disk_space,string"`
	InflightBytes   int64                  `json:"inflight_bytes"`
	FullUpdate      bool                   `json:"full_update"`
	TorrentsRemoved []string               `json:"torrents_removed"`
}

type ServerState struct {
	DownloadSpeed int64 `json:"download_speed"`
	UploadSpeed   int64 `json:"upload_speed"`
}

// §33.1.68 — SharedPathMapping: 共享路径映射
type SharedPathMapping struct {
	SourcePath string `json:"source_path"`
	ReseedPath string `json:"reseed_path"`
}

// seedReadyStates §59.650: 锚定种「资源完整」态族（qb 校验过才能到达
// 的态——做种/暂停做种均含〔暂停≠文件损坏〕；排除 checkingUP〔校验中
// 结果未知〕/error/missingFiles/moving〔§59.635 竞态〕/全下载态）。
var seedReadyStates = map[string]bool{
	"uploading": true, // 做种
	"stalledUP": true, // 做种停滞（无 peer·资源完整）
	"forcedUP":  true, // 强制做种
	"pausedUP":  true, // 暂停做种（qB 4.x 枚举·资源完整）
	"stoppedUP": true, // §59.723: 停止做种（qB 5.x 枚举——pausedUP 更名·资源完整）
}

// SeedReadyState §59.650: 锚定种状态判定（pusher/reseed 双消费——
// model 公共层收敛零依赖方向问题）。
func SeedReadyState(state string) bool {
	return seedReadyStates[state]
}
