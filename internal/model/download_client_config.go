package model

import "time"

type DownloadClientConfig struct {
	ID        uint      `json:"id" gorm:"primaryKey;autoIncrement"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`

	ClientUID     uint   `json:"client_uid" gorm:"uniqueIndex;not null;default:0"`
	Enabled       bool   `json:"enabled" gorm:"default:true"`
	DeleteRuleIDs string `json:"delete_rule_ids" gorm:"type:text"`

	AutoDeleteCron string `json:"auto_delete_cron" gorm:"size:100;default:'*/30 * * * *'"`
	MainDataCron   string `json:"main_data_cron" gorm:"size:100;default:'*/20 * * * *'"`

	DiskProtectEnabled  bool    `json:"disk_protect_enabled" gorm:"default:true"`
	MinDiskSpaceGB      float64 `json:"min_disk_space_gb" gorm:"default:50"`
	SpaceAlarmEnabled   bool    `json:"space_alarm_enabled" gorm:"default:false"`
	SpaceAlarmGB        float64 `json:"space_alarm_gb" gorm:"default:10"`
	MinDiskSpacePercent float64 `json:"min_disk_space_percent" gorm:"default:0"`

	MaxActiveUploads   int `json:"max_active_uploads" gorm:"default:0"`
	MaxActiveDownloads int `json:"max_active_downloads" gorm:"default:0"`

	SuperSeedingDefault bool `json:"super_seeding_default" gorm:"default:false"`

	Scope string `json:"scope" gorm:"size:16;not null;default:'managed'"`

	ReannounceBefore     bool `json:"reannounce_before" gorm:"default:true"`
	ReannounceRetries    int  `json:"reannounce_retries" gorm:"default:2"`
	ReannounceIntervalMs int  `json:"reannounce_interval_ms" gorm:"default:3000"`
	ReannounceWaitMs     int  `json:"reannounce_wait_ms" gorm:"default:2000"`
}

func (DownloadClientConfig) TableName() string { return "download_client_configs" }

// CalcDiskMinBytes §59.655 刀4：磁盘保护阈值计算（公共单点——GB 绝对值/
// 百分比/紧急缓冲取 max）。原 seeding 包私有 calcDiskMinBytes 提升公共
// （§59.156 私有跨包先提升惯例）：刷流域（consumer/flush）与 RSS 下载器
// 级守卫（刀4 接线）共用一份判定。
func CalcDiskMinBytes(minGB, percent, emergencyBuffer float64, totalSpace int64) int64 {
	minBytes := int64(minGB * 1024 * 1024 * 1024)
	if totalSpace > 0 {
		if percent > 0 {
			if pct := int64(float64(totalSpace) * percent / 100.0); pct > minBytes {
				minBytes = pct
			}
		}
		if emergencyBuffer > 0 {
			if buf := int64(float64(totalSpace) * emergencyBuffer); buf > minBytes {
				minBytes = buf
			}
		}
	}
	return minBytes
}

// §59.655 刀4 锚文档：CalcDiskMinBytes 测试在 model 包同文件测试中（纯函数）。
