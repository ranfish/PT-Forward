package api

import (
	"context"
	"testing"
	"time"

	"github.com/ranfish/pt-forward/internal/model"
	"github.com/ranfish/pt-forward/internal/publish"
	"go.uber.org/zap"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

// §59.860: BI 守门判定矩阵——在途等/已落地放行/失败终态放行/remote 放行/
// 队列未配放行/nil 安全。
func TestBiScanInFlightGate(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.AutoMigrate(&model.ClientConfig{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	if err := db.Create(&model.ClientConfig{ID: 2, Name: "local-qb", IsLocal: true}).Error; err != nil {
		t.Fatalf("seed client: %v", err)
	}
	queue := publish.NewBDInfoScanQueue(publish.NewBDInfoScanner(zap.NewNop()), zap.NewNop())
	h := &PublishTorrentsHandler{}
	h.bdinfoQueue = queue
	w := &AutoPublishWorker{h: h, db: db}
	ctx := context.Background()
	rec := &model.AutoPublishRecord{ClientUID: 2, SavePath: "/PT/share", Name: "LA_GRANDE_VADROUILLE_1966_CHN_UHD-CMCT"}
	meta := &model.TorrentMetadata{InfoHash: "bi1a00000000000000000000000000000000", SiteName: "天空"}

	// ① 队列空（未入队/盘探测 miss）→ 放行（零毒簇死等）
	if got := w.biScanInFlightMissing(ctx, rec, meta); got != nil {
		t.Errorf("队列空应放行，实际 %v", got)
	}
	// ② 入队（同簇键·DetectDiscPath 真探测语义）→ 等
	if !queue.Enqueue(publish.BDInfoScanTask{
		ClientUID: rec.ClientUID, SavePath: rec.SavePath, Name: rec.Name, DiscPath: "/PT/share/BDMV",
	}) {
		t.Fatal("入队应成功")
	}
	if got := w.biScanInFlightMissing(ctx, rec, meta); len(got) != 1 || got[0] != "bdinfo" {
		t.Fatalf("在途应返回 [bdinfo]，实际 %v", got)
	}
	// ③ BI 已落地 → 放行
	meta.BDInfo = "DISC INFO:"
	if got := w.biScanInFlightMissing(ctx, rec, meta); got != nil {
		t.Errorf("BI 已落地应放行，实际 %v", got)
	}
	// ④ 失败终态 → 放行（desc 无 BI=现状语义）
	meta.BDInfo = ""
	now := time.Now()
	meta.BDScanFailedAt = &now
	if got := w.biScanInFlightMissing(ctx, rec, meta); got != nil {
		t.Errorf("失败终态应放行，实际 %v", got)
	}
	// ⑤ remote 下载器 → 放行（无本地链·维持现状）
	meta.BDScanFailedAt = nil
	if err := db.Model(&model.ClientConfig{}).Where("id = ?", 2).Update("is_local", false).Error; err != nil {
		t.Fatalf("flip remote: %v", err)
	}
	if got := w.biScanInFlightMissing(ctx, rec, meta); got != nil {
		t.Errorf("remote 应放行，实际 %v", got)
	}
	// ⑥ nil 安全（rec/meta nil·队列未配）
	if got := w.biScanInFlightMissing(ctx, nil, nil); got != nil {
		t.Errorf("rec nil 应放行，实际 %v", got)
	}
	h2 := &PublishTorrentsHandler{}
	w2 := &AutoPublishWorker{h: h2, db: db}
	if got := w2.biScanInFlightMissing(ctx, rec, meta); got != nil {
		t.Errorf("队列未配应放行，实际 %v", got)
	}
}

// §59.860: onlyAsyncMissing 家族扩展——bdinfo 归异步族（自动可解）。
func TestOnlyAsyncMissingBdinfo(t *testing.T) {
	if !onlyAsyncMissing([]string{"bdinfo"}) {
		t.Error("仅缺 bdinfo 应归异步族（否则落 pending_human 人工域——bdinfo 自动可解）")
	}
	if !onlyAsyncMissing([]string{"screenshots", "mediainfo", "bdinfo"}) {
		t.Error("三异步族混合应归 waiting")
	}
	if onlyAsyncMissing([]string{"bdinfo", "description"}) {
		t.Error("混同步字段（description）应落 pending_human")
	}
	if onlyAsyncMissing(nil) || onlyAsyncMissing([]string{}) {
		t.Error("空 missing 应 false")
	}
}
