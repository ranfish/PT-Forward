package seeding

// §59.832 刀C 锚：collectTorrentTraffic 行为等价（O(N²)→map + 逐行→分块事务）。
// ① current 列批量刷正确（匹配行刷、缺失行不动）；② site_traffic_flows
// 差值数学正确（map 化等价锚）；③ torrent_traffic 行数正确；④ 零增量不落
// flow；⑤ 分块边界（120 行跨 100 块界全刷）。

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/ranfish/pt-forward/internal/model"
	"go.uber.org/zap"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func trafficCollectDB(t *testing.T) *gorm.DB {
	t.Helper()
	gdb, err := gorm.Open(sqlite.Open(t.TempDir()+"/traffic_collect.db"), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := gdb.AutoMigrate(&model.SeedingTorrentRecord{}, &model.TorrentTraffic{}, &model.SiteTrafficFlow{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return gdb
}

func seedTrafficRecords(t *testing.T, gdb *gorm.DB, n int, site string) []string {
	t.Helper()
	hashes := make([]string, n)
	for i := 0; i < n; i++ {
		h := fmt.Sprintf("hash%04d", i)
		hashes[i] = h
		rec := &model.SeedingTorrentRecord{
			ClientUID: 1, InfoHash: h, SiteName: site,
			Status: model.SeedingStatusSeeding,
		}
		rec.CurrentUploaded = 100
		rec.CurrentDownloaded = 10
		if err := gdb.Create(rec).Error; err != nil {
			t.Fatalf("seed rec: %v", err)
		}
	}
	return hashes
}

func maindataFor(hashes []string, up, down int64) *model.Maindata {
	md := &model.Maindata{Torrents: map[string]model.TorrentInfo{}}
	for _, h := range hashes {
		md.Torrents[h] = model.TorrentInfo{Hash: h, Uploaded: up, Downloaded: down}
	}
	return md
}

func TestCollectTorrentTraffic(t *testing.T) {
	gdb := trafficCollectDB(t)
	e := NewEngine(gdb, zap.NewNop())
	hashes := seedTrafficRecords(t, gdb, 3, "站A")
	// 第三颗不在 maindata（缺失行——不刷不产 traffic）
	md := maindataFor(hashes[:2], 200, 20)

	e.collectTorrentTraffic(context.Background(), 1, md, time.Now())

	// ① current 列批量刷正确（匹配行=新值·缺失行=旧值）
	var recs []model.SeedingTorrentRecord
	gdb.Order("id").Find(&recs)
	if recs[0].CurrentUploaded != 200 || recs[0].CurrentDownloaded != 20 {
		t.Errorf("① 匹配行 current 应刷 200/20，实 %d/%d", recs[0].CurrentUploaded, recs[0].CurrentDownloaded)
	}
	if recs[2].CurrentUploaded != 100 || recs[2].CurrentDownloaded != 10 {
		t.Errorf("① 缺失行 current 应保持 100/10，实 %d/%d", recs[2].CurrentUploaded, recs[2].CurrentDownloaded)
	}

	// ② 差值数学：2 行 × (200-100)=200 上传增量·(20-10)=20 下载增量
	var flows []model.SiteTrafficFlow
	gdb.Find(&flows)
	if len(flows) != 1 {
		t.Fatalf("② flow 应 1 行（站A），实 %d", len(flows))
	}
	if flows[0].UploadDelta != 200 || flows[0].DownloadDelta != 20 {
		t.Errorf("② 差值应 200/20，实 %d/%d", flows[0].UploadDelta, flows[0].DownloadDelta)
	}

	// ③ traffic 行数=匹配数
	var trafficCount int64
	gdb.Model(&model.TorrentTraffic{}).Count(&trafficCount)
	if trafficCount != 2 {
		t.Errorf("③ traffic 应 2 行，实 %d", trafficCount)
	}
}

func TestCollectTrafficChunkBoundary(t *testing.T) {
	gdb := trafficCollectDB(t)
	e := NewEngine(gdb, zap.NewNop())
	// ⑤ 120 行跨 100 块界（两块：100+20）——全刷验证
	hashes := seedTrafficRecords(t, gdb, 120, "站B")
	md := maindataFor(hashes, 500, 50)

	e.collectTorrentTraffic(context.Background(), 1, md, time.Now())

	var updated int64
	gdb.Model(&model.SeedingTorrentRecord{}).
		Where("current_uploaded = ? AND current_downloaded = ?", 500, 50).
		Count(&updated)
	if updated != 120 {
		t.Errorf("⑤ 分块刷应全 120 行（跨块界），实 %d", updated)
	}
	// 首轮差值落 flow（400×120=48000/40×120=4800）
	var flows []model.SiteTrafficFlow
	gdb.Find(&flows)
	if len(flows) != 1 || flows[0].UploadDelta != 48000 || flows[0].DownloadDelta != 4800 {
		t.Errorf("⑤ 首轮 flow 差值应 48000/4800，实 %+v", flows)
	}
	// ④ 零增量不落 flow：同值二跑（current 已刷平=差值 0）不新增 flow
	e.collectTorrentTraffic(context.Background(), 1, md, time.Now())
	var flowCount int64
	gdb.Model(&model.SiteTrafficFlow{}).Count(&flowCount)
	if flowCount != 1 {
		t.Errorf("④ 零增量二跑应不新增 flow，实 %d", flowCount)
	}
}
