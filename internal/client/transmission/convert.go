package transmission

import (
	"strings"
	"time"

	"github.com/ranfish/pt-forward/internal/model"
)

type trTorrent struct {
	HashString     string   `json:"hashString"`
	Name           string   `json:"name"`
	TotalSize      int64    `json:"totalSize"`
	PercentDone    float64  `json:"percentDone"`
	UploadedEver   int64    `json:"uploadedEver"`
	DownloadedEver int64    `json:"downloadedEver"`
	RateUpload     int64    `json:"rateUpload"`
	RateDownload   int64    `json:"rateDownload"`
	// §59.670 刀1: 限速实态（tr 原生 uploadLimit 单位 KB/s·uploadLimited 开关）
	UploadLimited  bool     `json:"uploadLimited"`
	UploadLimitKB  int64    `json:"uploadLimit"`
	UploadRatio    float64  `json:"uploadRatio"`
	Status         int      `json:"status"`
	Error          int      `json:"error"`
	ErrorString    string   `json:"errorString"`
	DownloadDir    string   `json:"downloadDir"`
	Labels         []string `json:"labels"`
	AddedDate      int64    `json:"addedDate"`
	SecondsSeeding int64    `json:"secondsSeeding"`
	IsFinished     bool     `json:"isFinished"`
	TrackerStats   []struct {
		SeederCount  int    `json:"seederCount"`
		LeecherCount int    `json:"leecherCount"`
		Announce     string `json:"announce"`
		// §59.31: 幽灵种子巡检关键字段（此前请求了 trackerStats 但丢弃）
		LastAnnounceResult string `json:"lastAnnounceResult"`
	} `json:"trackerStats"`
	TorrentFile string `json:"torrentFile"`
	ID          int    `json:"id"`
	Comment     string `json:"comment"` // §59.61: 种子 comment（簇直达判据凭证）
}

var allFields = []string{
	"hashString", "name", "totalSize", "percentDone", "uploadedEver", "downloadedEver",
	"rateUpload", "rateDownload", "uploadRatio", "status", "error",
	"errorString", "downloadDir", "labels", "addedDate", "secondsSeeding",
	"isFinished", "trackerStats", "torrentFile", "id", "comment",
	"uploadLimit", "uploadLimited",
}

func (t trTorrent) toModel() *model.TorrentInfo {
	var errStr string
	if t.Error != 0 {
		errStr = t.ErrorString
	}

	var tags []string
	var category string
	if len(t.Labels) > 0 {
		category = t.Labels[0]
		tags = make([]string, 0, len(t.Labels)-1)
		for i := 1; i < len(t.Labels); i++ {
			tags = append(tags, t.Labels[i])
		}
	}
	if tags == nil {
		tags = []string{}
	}

	var numComplete, numIncomplete int
	var trackerURL string
	var trackerURLs []string
	var trackerMsgs []model.TrackerMessage
	if len(t.TrackerStats) > 0 {
		numComplete = t.TrackerStats[0].SeederCount
		numIncomplete = t.TrackerStats[0].LeecherCount
		trackerURL = t.TrackerStats[0].Announce
		trackerURLs = make([]string, 0, len(t.TrackerStats))
		trackerMsgs = make([]model.TrackerMessage, 0, len(t.TrackerStats))
		for _, ts := range t.TrackerStats {
			if ts.Announce != "" {
				trackerURLs = append(trackerURLs, ts.Announce)
				trackerMsgs = append(trackerMsgs, model.TrackerMessage{
					URL: ts.Announce,
					Msg: ts.LastAnnounceResult,
				})
			}
		}
	}

	return &model.TorrentInfo{
		Hash:          t.HashString,
		Name:          t.Name,
		IsFinished:    t.IsFinished || t.PercentDone >= 1.0,
		IsPaused:      t.Status == 0,
		Removed:       false,
		State:         trStateToString(t.Status, t.PercentDone >= 1.0),
		Error:         errStr,
		NumComplete:   numComplete,
		NumIncomplete: numIncomplete,
		Ratio:         t.UploadRatio,
		SavePath:      t.DownloadDir,
		Tags:          tags,
		TotalSize:     t.TotalSize,
		Category:      category,
		Progress:      t.PercentDone,
		Uploaded:      t.UploadedEver,
		Downloaded:    t.DownloadedEver,
		UploadSpeed:   t.RateUpload,
		DownloadSpeed: t.RateDownload,
		// §59.670 刀1: 限速实态归一（uploadLimited=false → 0=未限〔数值残存不采信〕；
		// true → KB/s×1024=bytes/s）
		UploadLimit:   trUpLimit(t.UploadLimited, t.UploadLimitKB),
		SeedTime:      t.SecondsSeeding,
		AddedAt:       time.Unix(t.AddedDate, 0),
		TrackerURL:    trackerURL,
		TrackerURLs:   trackerURLs,
		TrackersCount: len(t.TrackerStats),

		// §59.31: TR 轮询自带全部 tracker 消息（含 lastAnnounceResult），
		// 幽灵种子巡检每轮全量匹配，零额外请求
		TrackerMsgs: trackerMsgs,
		Comment:     t.Comment, // §59.61: 簇直达判据凭证
	}
}

// trUpLimit §59.670 刀1: tr 限速实态归一（开关关闭→0=未限·开启→KB/s×1024=bytes/s·负值防御归 0）。
func trUpLimit(limited bool, kb int64) int64 {
	if !limited || kb <= 0 {
		return 0
	}
	return kb * 1024
}

func trStateToString(status int, done bool) string {
	switch status {
	case 0:
		if done {
			return "pausedUP"
		}
		return "pausedDL"
	case 1, 2:
		if done {
			return "checkingUP"
		}
		return "checkingDL"
	case 3, 4:
		return "downloading"
	case 5:
		return "queuedUP"
	case 6:
		return "uploading"
	default:
		return "unknown"
	}
}

func isSeedingStatus(status int) bool {
	return status == 5 || status == 6
}

func mergeLabels(currentLabels []string, category string, tags []string) []string {
	result := make([]string, 0, 1+len(tags))
	if category != "" {
		result = append(result, category)
	} else if len(currentLabels) > 0 {
		result = append(result, currentLabels[0])
	}
	result = append(result, tags...)
	if len(result) == 0 {
		return []string{}
	}
	return result
}

func removeLabels(currentLabels []string, tagsToRemove []string, keepCategory bool) []string {
	removeSet := make(map[string]bool, len(tagsToRemove))
	for _, t := range tagsToRemove {
		removeSet[strings.ToLower(t)] = true
	}
	result := make([]string, 0, len(currentLabels))
	for i, l := range currentLabels {
		if i == 0 && keepCategory {
			result = append(result, l)
			continue
		}
		if !removeSet[strings.ToLower(l)] {
			result = append(result, l)
		}
	}
	return result
}
