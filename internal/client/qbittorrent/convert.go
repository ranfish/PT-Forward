package qbittorrent

import (
	"strings"
	"time"

	"github.com/ranfish/pt-forward/internal/model"
)

type qbTorrent struct {
	Hash          string  `json:"hash"`
	Name          string  `json:"name"`
	TotalSize     int64   `json:"total_size"`
	Progress      float64 `json:"progress"`
	Uploaded      int64   `json:"uploaded"`
	Downloaded    int64   `json:"downloaded"`
	UploadSpeed   int64   `json:"upspeed"`
	DownloadSpeed int64   `json:"dlspeed"`
	// UpLimit §59.670 刀1: per 种子上传限速实态（qB 原生 bytes/s·0/-1=无限制）
	UpLimit       int64   `json:"up_limit"`
	Ratio         float64 `json:"ratio"`
	State         string  `json:"state"`
	SavePath      string  `json:"save_path"`
	ContentPath   string  `json:"content_path"` // §59.635: 实际文件位置（移动窗口判据）
	Category      string  `json:"category"`
	Tags          string  `json:"tags"`
	NumComplete   int     `json:"num_complete"`
	NumIncomplete int     `json:"num_incomplete"`
	SeedingTime   int64   `json:"seeding_time"`
	AddedOn       int64   `json:"added_on"`
	Tracker       string  `json:"tracker"`
	// §59.710: 种子 tracker 总数〔混合双级判定——>1 走 API 保 announce-list 完整性〕
	TrackersCount int     `json:"trackers_count"`

	// §59.31: qb 5.2+ 聚合 announce 信号（旧版无此键，零值回退全量轮询档）
	HasTrackerError       bool `json:"has_tracker_error"`
	HasTrackerWarning     bool `json:"has_tracker_warning"`
	HasOtherAnnounceError bool `json:"has_other_announce_error"`

	Comment string `json:"comment"` // §59.61: 种子 comment（/api/v2/torrents/info 原生返回；AutoDUT 5620/5620 实证）
}

func (t qbTorrent) toModel() *model.TorrentInfo {
	var tags []string
	if t.Tags != "" {
		for _, tag := range strings.Split(t.Tags, ", ") {
			tag = strings.TrimSpace(tag)
			if tag != "" {
				tags = append(tags, tag)
			}
		}
	}
	if tags == nil {
		tags = []string{}
	}

	var errStr string
	if t.State == "error" || t.State == "missingFiles" {
		errStr = t.State
	}

	return &model.TorrentInfo{
		Hash:          t.Hash,
		Name:          t.Name,
		Comment:       t.Comment, // §59.61: 簇直达判据凭证
		IsFinished:    t.Progress >= 1.0,
		IsPaused:      t.State == "pausedDL" || t.State == "pausedUP" || t.State == "stoppedDL" || t.State == "stoppedUP",
		Removed:       false,
		State:         t.State,
		Error:         errStr,
		NumComplete:   t.NumComplete,
		NumIncomplete: t.NumIncomplete,
		Ratio:         t.Ratio,
		SavePath:      t.SavePath,
		ContentPath:   t.ContentPath, // §59.635: qb 专用（tr 不填空）
		Tags:          tags,
		TotalSize:     t.TotalSize,
		Category:      t.Category,
		Progress:      t.Progress,
		Uploaded:      t.Uploaded,
		Downloaded:    t.Downloaded,
		UploadSpeed:   t.UploadSpeed,
		DownloadSpeed: t.DownloadSpeed,
		// §59.670 刀1: 限速实态归一（qB up_limit 为 bytes/s·≤0=无限制→0）
		UploadLimit:   qbUpLimit(t.UpLimit),
		SeedTime:      t.SeedingTime,
		AddedAt:       time.Unix(t.AddedOn, 0),
		TrackerURL:    t.Tracker,
		TrackerURLs:   trackerURLs(t.Tracker),
		TrackersCount: t.TrackersCount,

		// §59.31: 调度信号透传（幽灵种子巡检圈怀疑池用）
		HasTrackerError:       t.HasTrackerError,
		HasTrackerWarning:     t.HasTrackerWarning,
		HasOtherAnnounceError: t.HasOtherAnnounceError,
	}
}

// qbUpLimit §59.670 刀1: qB up_limit 归一（≤0〔含 -1〕=无限制→0·>0=bytes/s）。
func qbUpLimit(v int64) int64 {
	if v <= 0 {
		return 0
	}
	return v
}

// trackerURLs 把单个 tracker URL 包装成切片（qbittorrent /torrents/info 只返回主 tracker）。
func trackerURLs(primary string) []string {
	if primary == "" {
		return nil
	}
	return []string{primary}
}
