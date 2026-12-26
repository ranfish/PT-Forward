package model

import "time"

const (
	DownloadSourceRSS     = "rss"
	DownloadSourceManual  = "manual"
	DownloadSourceImport  = "import"
	DownloadSourceOrphan   = "orphan"  // §59.814: 孤儿恢复推种
	DownloadSourceTransfer = "transfer" // §59.814: 下载器间转移

	DownloadStatusPending     = "pending"
	DownloadStatusDownloading = "downloading"
	DownloadStatusPaused      = "paused"
	DownloadStatusCompleted   = "completed"
	DownloadStatusError       = "error"
	DownloadStatusDeleted     = "deleted"

	TransferStatusNone         = ""
	TransferStatusPending      = "transfer_pending"
	TransferStatusTransferring = "transferring"
	TransferStatusTransferred  = "transferred"
	TransferStatusFailed       = "transfer_failed"
	TransferStatusPartial      = "transfer_partial"

	// DeleteAction §59.657 审计65 V-04: 删除来源三值约定（status 统一为
	// deleted·来源语义由本字段权威承载——日志/列表/排障按此归因）：
	//   ·with_companions/site_only=人工删除（API handleDelete·伴随清理
	//     范围两档）
	//   ·external=外部删除（syncer 发现下载器中消失·独立 Info 日志
	//     "task auto-deleted (torrent removed externally)"）
	DeleteActionWithCompanions = "with_companions"
	DeleteActionSiteOnly       = "site_only"
	DeleteActionExternal       = "external"
)

type DownloadTask struct {
	ID        uint      `json:"id" gorm:"primaryKey;autoIncrement"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`

	Source         string `json:"source" gorm:"size:20;not null;default:'rss'"`
	SubscriptionID *uint  `json:"subscription_id" gorm:"index"`

	ClientUID uint `json:"client_uid" gorm:"index;not null;default:0"`

	InfoHash    string `json:"info_hash" gorm:"size:40;index"`
	TorrentName string `json:"torrent_name" gorm:"type:text"`
	SavePath    string `json:"save_path" gorm:"type:text"`
	TotalSize   int64  `json:"total_size"`
	SiteName    string `json:"site_name" gorm:"size:100;index"`

	Status        string  `json:"status" gorm:"size:20;not null;default:'pending';index"`
	Progress      float64 `json:"progress"`
	UploadSpeed   int64   `json:"upload_speed"`
	DownloadSpeed int64   `json:"download_speed"`
	Ratio         float64 `json:"ratio"`
	Uploaded      int64   `json:"uploaded"`
	NumSeeds      int     `json:"num_seeds"`
	NumPeers      int     `json:"num_peers"`
	ErrorMessage  string  `json:"error_message" gorm:"type:text"`

	TransferStatus    string     `json:"transfer_status" gorm:"size:20"`
	TransferClientUID uint       `json:"transfer_client_uid"`
	TransferHash      string     `json:"transfer_hash" gorm:"size:40"`
	TransferredAt     *time.Time `json:"transferred_at"`

	FirstMatchedAt *time.Time `json:"first_matched_at"`
	CompletedAt    *time.Time `json:"completed_at"`

	DeletedAt    *time.Time `json:"deleted_at"`
	DeleteAction string     `json:"delete_action" gorm:"size:20"`

	Category string `json:"category" gorm:"size:100"`
}

func (DownloadTask) TableName() string { return "download_tasks" }
