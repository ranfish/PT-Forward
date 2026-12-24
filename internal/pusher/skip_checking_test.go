package pusher

import (
	"context"
	"testing"

	"github.com/ranfish/pt-forward/internal/model"

	"go.uber.org/zap"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"
)

// §59.650 锚：qb 跳过校验 state 门——四态矩阵+开关+降级。

type fakeGateClient struct {
	torrent *model.TorrentInfo
	err     error
}

func (f *fakeGateClient) GetTorrentByHash(ctx context.Context, hash string) (*model.TorrentInfo, error) {
	return f.torrent, f.err
}

func newSkipGateEnv(t *testing.T) (*Pusher, *gorm.DB) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(t.TempDir()+"/skipgate.db"), &gorm.Config{
		Logger: gormlogger.Discard,
	})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := model.AutoMigrate(db); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return &Pusher{db: db, logger: zap.NewNop()}, db
}

// S1：开关开+锚定种做种态 → skip=true（安全捷径）。
func TestResolveSkipChecking_SeedReady(t *testing.T) {
	p, db := newSkipGateEnv(t)
	db.Create(&model.ClientConfig{ID: 801, Name: "qb", Type: "qbittorrent",
		URL: "http://x", Role: "download", Enabled: true, SkipChecking: true})
	fc := &fakeGateClient{torrent: &model.TorrentInfo{Hash: "aa", State: "uploading"}}

	req := &PushRequest{ClientUID: 801, InfoHash: "aa"}
	if !p.resolveSkipChecking(context.Background(), req, fc, nil) {
		t.Error("S1: 做种态应 skip=true")
	}
	// 五态族全覆盖〔§59.723：pausedUP 修正+stoppedUP 补〕
	for _, st := range []string{"uploading", "stalledUP", "forcedUP", "pausedUP", "stoppedUP"} {
		fc.torrent.State = st
		req := &PushRequest{ClientUID: 801, InfoHash: "aa"}
		if !p.resolveSkipChecking(context.Background(), req, fc, nil) {
			t.Errorf("S1: 态 %s 应过门", st)
		}
	}
}

// S2：开关开+锚定种非做种态（校验中/error/moving/下载态）→ 降级 false。
func TestResolveSkipChecking_NotReady(t *testing.T) {
	p, db := newSkipGateEnv(t)
	db.Create(&model.ClientConfig{ID: 802, Name: "qb", Type: "qbittorrent",
		URL: "http://x", Role: "download", Enabled: true, SkipChecking: true})
	fc := &fakeGateClient{torrent: &model.TorrentInfo{Hash: "bb", State: "checkingUP"}}

	for _, st := range []string{"checkingUP", "error", "missingFiles", "moving", "downloading", "stalledDL", "stoppedDL"} {
		fc.torrent.State = st
		req := &PushRequest{ClientUID: 802, InfoHash: "bb"}
		if p.resolveSkipChecking(context.Background(), req, fc, nil) {
			t.Errorf("S2: 态 %s 应降级（非做种态）", st)
		}
	}
}

// S3：锚定种不存在（查询 miss/错）→ 降级。
func TestResolveSkipChecking_AnchorMissing(t *testing.T) {
	p, db := newSkipGateEnv(t)
	db.Create(&model.ClientConfig{ID: 803, Name: "qb", Type: "qbittorrent",
		URL: "http://x", Role: "download", Enabled: true, SkipChecking: true})
	fc := &fakeGateClient{torrent: nil}

	req := &PushRequest{ClientUID: 803, InfoHash: "cc"}
	if p.resolveSkipChecking(context.Background(), req, fc, nil) {
		t.Error("S3: 锚定种不存在应降级")
	}
	// 无锚定 hash（InfoHash 空）同款降级
	req2 := &PushRequest{ClientUID: 803}
	if p.resolveSkipChecking(context.Background(), req2, fc, nil) {
		t.Error("S3: 空锚定 hash 应降级")
	}
}

// S4：开关关 → 恒 false（现状零影响）；tr 类型 → 恒 false（天然忽略）。
func TestResolveSkipChecking_SwitchOffAndTR(t *testing.T) {
	p, db := newSkipGateEnv(t)
	db.Create(&model.ClientConfig{ID: 804, Name: "qb-off", Type: "qbittorrent",
		URL: "http://x", Role: "download", Enabled: true, SkipChecking: false})
	db.Create(&model.ClientConfig{ID: 805, Name: "tr", Type: "transmission",
		URL: "http://x", Role: "download", Enabled: true, SkipChecking: true})
	fc := &fakeGateClient{torrent: &model.TorrentInfo{Hash: "dd", State: "uploading"}}

	reqOff := &PushRequest{ClientUID: 804, InfoHash: "dd"}
	if p.resolveSkipChecking(context.Background(), reqOff, fc, nil) {
		t.Error("S4: 开关关应 false")
	}
	reqTR := &PushRequest{ClientUID: 805, InfoHash: "dd"}
	if p.resolveSkipChecking(context.Background(), reqTR, fc, nil) {
		t.Error("S4: tr 类型应 false（天然忽略）")
	}
}

// S5：model.SeedReadyState 判定单点（五态族表锁·§59.723）。
func TestSeedReadyState(t *testing.T) {
	ready := []string{"uploading", "stalledUP", "forcedUP", "pausedUP", "stoppedUP"}
	notReady := []string{"", "checkingUP", "error", "missingFiles", "moving", "downloading", "stalledDL", "pausedDL", "stoppedDL"}
	for _, st := range ready {
		if !model.SeedReadyState(st) {
			t.Errorf("S5: %s 应为 ready", st)
		}
	}
	for _, st := range notReady {
		if model.SeedReadyState(st) {
			t.Errorf("S5: %s 应为 not ready", st)
		}
	}
}
