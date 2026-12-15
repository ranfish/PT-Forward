package model

import (
	"context"
	"time"
)

// TorrentExportTask §59.710: 种子导出异步任务。
// 三维单线映射「下载器→路径→站点→种子」——hashes_json 空则维度全选。
type TorrentExportTask struct {
	ID        uint      `json:"id" gorm:"primaryKey;autoIncrement"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`

	ClientUID uint   `json:"client_uid" gorm:"index"`
	SavePath  string `json:"save_path" gorm:"type:text"`
	SiteName  string `json:"site_name" gorm:"size:50"`
	// HashesJSON 勾选子集〔搜索收窄后勾选——任务幂等/重放/审计必需〕
	HashesJSON string `json:"hashes_json,omitempty" gorm:"type:text"`

	Status       string `json:"status" gorm:"size:20;index;default:'pending'"`
	Total        int    `json:"total" gorm:"default:0"`
	Exported     int    `json:"exported" gorm:"default:0"`
	Refetched    int    `json:"refetched" gorm:"default:0"`
	Skipped      int    `json:"skipped" gorm:"default:0"`
	ReportJSON   string `json:"report_json,omitempty" gorm:"type:text"`
	ZipPath      string `json:"zip_path,omitempty" gorm:"size:500"`
	ErrorMessage string `json:"error_message,omitempty" gorm:"type:text"`
}

// ExportReportRow §59.710: 逐颗导出报告〔report_json 数组元素〕。
type ExportReportRow struct {
	Hash     string `json:"hash"`
	Name     string `json:"name"`
	SavePath string `json:"save_path"`
	Site     string `json:"site"`
	Source   string `json:"source"` // exported|site_refetch|skipped
	Error    string `json:"error,omitempty"`
}

// TorrentExporter §59.710: 混合双级导出能力接口〔qB 实现——能力
// 接口模式零破坏：exportSingle type assert 有则用无则退原版〕。
type TorrentExporter interface {
	ExportTorrentWithTracker(ctx context.Context, hash string, trackerURL string, trackerCount int) ([]byte, error)
}
