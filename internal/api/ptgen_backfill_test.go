package api

import (
	"context"
	"testing"

	"github.com/ranfish/pt-forward/internal/model"
	"go.uber.org/zap"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// §59.638 锚：ptgen 回填豆瓣链接——result.DoubanURL 落 douban_url 列
// （只填空列：已有值不覆盖——对齐手动链 :236 语义）。

// fakePTGenDouban：返回带 DoubanURL 的固定结果（接口形态对齐 bombPTGen 先例）。
type fakePTGenDouban struct {
	calls int
}

func (f *fakePTGenDouban) AnalyzePTGen(ctx context.Context, key string) (*model.PTGenResult, error) {
	f.calls++
	return &model.PTGenResult{
		RawBBCode: "简介 BBCode",
		DoubanURL: "https://movie.douban.com/subject/35242942",
		IMDBURL:   "https://www.imdb.com/title/tt4214862", // §59.642 件③锚扩展
		PosterURL: "https://example.com/p.jpg",
	}, nil
}

func (f *fakePTGenDouban) AnalyzePTGenForce(ctx context.Context, key string) (*model.PTGenResult, error) {
	return f.AnalyzePTGen(ctx, key)
}

func newPTGenBackfillEnv(t *testing.T) (*PublishTorrentsHandler, *gorm.DB, *fakePTGenDouban) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(t.TempDir()+"/ptgen-backfill.db"), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := db.AutoMigrate(&model.TorrentMetadata{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	fake := &fakePTGenDouban{}
	h := &PublishTorrentsHandler{ptgen: fake, logger: zap.NewNop(), db: db}
	return h, db, fake
}

// P1：列空+result 有豆瓣 → 回填。
func TestPTGenBackfill_EmptyColumn(t *testing.T) {
	h, db, _ := newPTGenBackfillEnv(t)
	meta := &model.TorrentMetadata{
		InfoHash: "aa1122334455", SiteName: "不可说", TorrentID: "499080",
		Title: "Bad.Luck.Banging.or.Loony.Porn.2021", // Title 兜底查询键
	}
	db.Create(meta)

	if !h.runMainlinePTGen(context.Background(), meta, false) {
		t.Fatal("P1: runMainlinePTGen 应成功")
	}
	var reloaded model.TorrentMetadata
	db.First(&reloaded, "info_hash = ?", meta.InfoHash)
	if reloaded.DoubanURL != "https://movie.douban.com/subject/35242942" {
		t.Errorf("P1: douban_url 应回填·got %q", reloaded.DoubanURL)
	}
}

// P2：列已有值+result 豆瓣 → 不覆盖（手动链语义对齐）。
func TestPTGenBackfill_NoOverwrite(t *testing.T) {
	h, db, _ := newPTGenBackfillEnv(t)
	meta := &model.TorrentMetadata{
		InfoHash: "bb1122334455", SiteName: "不可说", TorrentID: "499081",
		Title:     "Some.Title.2021",
		DoubanURL: "https://movie.douban.com/subject/1111111", // 已有值（用户/源站编辑）
	}
	db.Create(meta)

	h.runMainlinePTGen(context.Background(), meta, false)
	var reloaded model.TorrentMetadata
	db.First(&reloaded, "info_hash = ?", meta.InfoHash)
	if reloaded.DoubanURL != "https://movie.douban.com/subject/1111111" {
		t.Errorf("P2: 已有值不应被覆盖·got %q", reloaded.DoubanURL)
	}
}

// P3（§59.642 件③）：im_db_url 列空+result 有 IMDb → 回填（844102 形态
// ——ptgen_source_json imdb_url 在场但列空无回填通道的补桥）。
func TestPTGenBackfill_IMDbEmptyColumn(t *testing.T) {
	h, db, _ := newPTGenBackfillEnv(t)
	meta := &model.TorrentMetadata{
		InfoHash: "cc1122334455", SiteName: "不可说", TorrentID: "844102",
		Title: "Wish.You.Well.2026", // 844102 案同名
	}
	db.Create(meta)

	if !h.runMainlinePTGen(context.Background(), meta, false) {
		t.Fatal("P3: runMainlinePTGen 应成功")
	}
	var reloaded model.TorrentMetadata
	db.First(&reloaded, "info_hash = ?", meta.InfoHash)
	if reloaded.IMDbURL != "https://www.imdb.com/title/tt4214862" {
		t.Errorf("P3: im_db_url 应回填·got %q", reloaded.IMDbURL)
	}
	if reloaded.DoubanURL != "https://movie.douban.com/subject/35242942" {
		t.Errorf("P3: douban_url 回填应并存·got %q", reloaded.DoubanURL)
	}
}

// P4（§59.642 件③）：im_db_url 列已有值 → 不覆盖（豆瓣同语义）。
func TestPTGenBackfill_IMDbNoOverwrite(t *testing.T) {
	h, db, _ := newPTGenBackfillEnv(t)
	meta := &model.TorrentMetadata{
		InfoHash: "dd1122334455", SiteName: "不可说", TorrentID: "844103",
		Title:   "Some.Title.2026",
		IMDbURL: "https://www.imdb.com/title/tt1111111", // 已有值（用户/源站编辑）
	}
	db.Create(meta)

	h.runMainlinePTGen(context.Background(), meta, false)
	var reloaded model.TorrentMetadata
	db.First(&reloaded, "info_hash = ?", meta.InfoHash)
	if reloaded.IMDbURL != "https://www.imdb.com/title/tt1111111" {
		t.Errorf("P4: IMDb 已有值不应被覆盖·got %q", reloaded.IMDbURL)
	}
}
