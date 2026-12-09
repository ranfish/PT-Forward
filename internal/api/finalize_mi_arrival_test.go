package api

import (
	"context"
	"testing"

	"github.com/ranfish/pt-forward/internal/model"
	"github.com/ranfish/pt-forward/internal/publish"

	"go.uber.org/zap"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"
)

// §59.648 锚：MI 迟到规格物化——finalizeFetchProfile 直调（MI 到达后
// 的物化重算产出）+幂等（二调零漂移）。242 案种形态：DOM 键在场+
// MI 落库后规格列物化。

const miArrivalTestHash = "miarrival0000000000000000000000000000000"

const miArrivalTestMI = `General
Complete name                            : Once.Upon.a.Time.in.the.Middle.East.2026.mkv
Format                                   : Matroska

Video
ID                                       : 1
Format                                   : HEVC
Format profile                           : Main 10@L5.1@Main
HDR format                               : Dolby Vision, Version 1.0, Profile 5, dvhe.05.06, BL+RPU

Audio
ID                                       : 2
Format                                   : E-AC-3
Channels                                 : 6
`

func newFinalizeProbeEnv(t *testing.T) *PublishTorrentsHandler {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(t.TempDir()+"/finalize.db"), &gorm.Config{
		Logger: gormlogger.Discard,
	})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := model.AutoMigrate(db); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	pipe := publish.NewPipeline(db, zap.NewNop(), nil)
	return &PublishTorrentsHandler{
		db:       db,
		logger:   zap.NewNop(),
		executor: publish.NewPublishExecutor(pipe),
	}
}

// F1：MI 到达后直调 finalize——规格列物化产出（242 案种修复核心：
// MI 迟到落库后的重算——resolution/video_codec/audio_codec 落库）。
func TestFinalizeFetchProfile_MIArrivalRematerialize(t *testing.T) {
	h := newFinalizeProbeEnv(t)
	// 案种形态：DOM 键在场（提取器填了 DetailSourceJSON）+MI 落库完成
	// （media_info 列有值）+规格三列空（fetch 收尾物化未生效形态）
	h.db.Create(&model.TorrentMetadata{
		InfoHash: miArrivalTestHash, SiteName: "憨憨", TorrentID: "56273",
		Title:            "Once Upon a Time in the Middle East 2026 2160p YK WEB-DL H.265 DV HQ DTS5.1-HHWEB",
		FetchSource:      "rss_detail",
		MediaInfo:        miArrivalTestMI,
		DetailSourceJSON: `{"title":"Once.Upon.a.Time.in.the.Middle.East.2026.2160p.YK.WEB-DL.H.265.DV.HQ.DTS5.1-HHWEB","resolution":"resolution.r2160p","video_codec":"video.h265","audio_codec":"audio.lpcm","medium":"medium.webdl"}`,
		Poster:           "https://img.example.com/p.jpg",
	})

	meta := &model.TorrentMetadata{InfoHash: miArrivalTestHash, SiteName: "憨憨"}
	h.finalizeFetchProfile(context.Background(), meta, 0, "/PT/qb", "Once.Upon...HHWEB", true)

	var row model.TorrentMetadata
	if err := h.db.Where("info_hash = ?", miArrivalTestHash).First(&row).Error; err != nil {
		t.Fatalf("F1: %v", err)
	}
	if row.Resolution != "2160p" {
		t.Errorf("F1: resolution=%q·want 2160p", row.Resolution)
	}
	if row.VideoCodec != "HEVC" {
		t.Errorf("F1: video_codec=%q·want HEVC", row.VideoCodec)
	}
	if row.AudioCodec == "" {
		t.Errorf("F1: audio_codec 应物化非空: %q", row.AudioCodec)
	}
	if row.HDR != "DoVi" {
		t.Errorf("F1: hdr=%q·want DoVi", row.HDR)
	}

	// F2：幂等——二调零漂移（值相同重算无害）
	h.finalizeFetchProfile(context.Background(), meta, 0, "/PT/qb", "Once.Upon...HHWEB", true)
	var row2 model.TorrentMetadata
	h.db.Where("info_hash = ?", miArrivalTestHash).First(&row2)
	if row2.Resolution != "2160p" || row2.VideoCodec != "HEVC" || row2.HDR != "DoVi" {
		t.Errorf("F2: 二调漂移: res=%q video=%q hdr=%q", row2.Resolution, row2.VideoCodec, row2.HDR)
	}
}
