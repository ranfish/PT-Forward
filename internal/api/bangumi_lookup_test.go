package api

import (
	"context"
	"errors"
	"testing"

	"github.com/ranfish/pt-forward/internal/metadata"
	"github.com/ranfish/pt-forward/internal/model"
	"go.uber.org/zap"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"
)

// §59.806: runBangumiLookupWith 行为锚——动画门（非动画零搜）、列空幂等
// （非空不搜）、主词优先+ChineseTitle 回退、首条命中条件写列、搜索失败
// 不阻断（列保留空·下轮重试）、无结果零写。
func newBangumiLookupEnv(t *testing.T) (*PublishTorrentsHandler, *gorm.DB) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(t.TempDir()+"/bangumi-lookup.db"), &gorm.Config{
		Logger: gormlogger.Default.LogMode(gormlogger.Silent),
	})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := db.AutoMigrate(&model.TorrentMetadata{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return &PublishTorrentsHandler{db: db, logger: zap.NewNop()}, db
}

type fakeBangumiSearch struct {
	calls   []string // 收到的 keyword
	results map[string]*metadata.BangumiSubject
	err     error
}

func (f *fakeBangumiSearch) search(_ context.Context, _ *gorm.DB, _ *zap.Logger, keyword, year string) (*metadata.BangumiSubject, error) {
	f.calls = append(f.calls, keyword+"|"+year)
	if f.err != nil {
		return nil, f.err
	}
	return f.results[keyword], nil
}

func TestRunBangumiLookup(t *testing.T) {
	ctx := context.Background()

	t.Run("anime_hit_persists", func(t *testing.T) {
		h, db := newBangumiLookupEnv(t)
		db.Create(&model.TorrentMetadata{
			InfoHash: "h1", SiteName: "源站", Title: "Kimi.no.Na.wa.2016.BluRay",
			Category: "category.animation",
		})
		fake := &fakeBangumiSearch{results: map[string]*metadata.BangumiSubject{
			"Kimi no Na wa": {URL: "https://bgm.tv/subject/160209", Name: "君の名は。", NameCN: "你的名字。"},
		}}
		h.runBangumiLookupWith(ctx, &model.TorrentMetadata{InfoHash: "h1", SiteName: "源站"}, fake.search)
		if len(fake.calls) != 1 {
			t.Fatalf("calls=%v want 1（主词优先）", fake.calls)
		}
		var m model.TorrentMetadata
		db.First(&m, "info_hash = ? AND site_name = ?", "h1", "源站")
		if m.BangumiURL != "https://bgm.tv/subject/160209" {
			t.Fatalf("bangumi_url=%q", m.BangumiURL)
		}
	})

	t.Run("chinese_title_fallback", func(t *testing.T) {
		h, db := newBangumiLookupEnv(t)
		db.Create(&model.TorrentMetadata{
			InfoHash: "h2", SiteName: "源站", Title: "Suzume.no.Tojimari.2022",
			Category: "category.animation", ChineseTitle: "铃芽之旅",
		})
		fake := &fakeBangumiSearch{results: map[string]*metadata.BangumiSubject{
			"铃芽之旅": {URL: "https://bgm.tv/subject/362577"},
		}}
		h.runBangumiLookupWith(ctx, &model.TorrentMetadata{InfoHash: "h2", SiteName: "源站"}, fake.search)
		if len(fake.calls) != 2 {
			t.Fatalf("calls=%v want 2（主词 miss → ChineseTitle 回退）", fake.calls)
		}
		var m model.TorrentMetadata
		db.First(&m, "info_hash = ? AND site_name = ?", "h2", "源站")
		if m.BangumiURL != "https://bgm.tv/subject/362577" {
			t.Fatalf("bangumi_url=%q", m.BangumiURL)
		}
	})

	t.Run("non_anime_no_search", func(t *testing.T) {
		h, db := newBangumiLookupEnv(t)
		db.Create(&model.TorrentMetadata{
			InfoHash: "h3", SiteName: "源站", Title: "Some.Movie.2020", Category: "category.movie",
		})
		fake := &fakeBangumiSearch{}
		h.runBangumiLookupWith(ctx, &model.TorrentMetadata{InfoHash: "h3", SiteName: "源站"}, fake.search)
		if len(fake.calls) != 0 {
			t.Fatalf("非动画零搜, calls=%v", fake.calls)
		}
	})

	t.Run("column_nonempty_idempotent", func(t *testing.T) {
		h, db := newBangumiLookupEnv(t)
		db.Create(&model.TorrentMetadata{
			InfoHash: "h4", SiteName: "源站", Title: "X.2016", Category: "category.animation",
			BangumiURL: "https://bgm.tv/subject/1",
		})
		fake := &fakeBangumiSearch{}
		h.runBangumiLookupWith(ctx, &model.TorrentMetadata{InfoHash: "h4", SiteName: "源站"}, fake.search)
		if len(fake.calls) != 0 {
			t.Fatalf("列非空幂等零搜, calls=%v", fake.calls)
		}
	})

	t.Run("search_error_no_persist", func(t *testing.T) {
		h, db := newBangumiLookupEnv(t)
		db.Create(&model.TorrentMetadata{
			InfoHash: "h5", SiteName: "源站", Title: "Y.2016", Category: "category.animation",
		})
		fake := &fakeBangumiSearch{err: errors.New("network down")}
		h.runBangumiLookupWith(ctx, &model.TorrentMetadata{InfoHash: "h5", SiteName: "源站"}, fake.search)
		var m model.TorrentMetadata
		db.First(&m, "info_hash = ? AND site_name = ?", "h5", "源站")
		if m.BangumiURL != "" {
			t.Fatalf("失败不写列, bangumi_url=%q", m.BangumiURL)
		}
	})

	t.Run("no_result_zero_write", func(t *testing.T) {
		h, db := newBangumiLookupEnv(t)
		db.Create(&model.TorrentMetadata{
			InfoHash: "h6", SiteName: "源站", Title: "Z.2016", Category: "category.animation", ChineseTitle: "未知片",
		})
		fake := &fakeBangumiSearch{results: map[string]*metadata.BangumiSubject{}}
		h.runBangumiLookupWith(ctx, &model.TorrentMetadata{InfoHash: "h6", SiteName: "源站"}, fake.search)
		if len(fake.calls) != 2 {
			t.Fatalf("两键全试, calls=%v", fake.calls)
		}
		var m model.TorrentMetadata
		db.First(&m, "info_hash = ? AND site_name = ?", "h6", "源站")
		if m.BangumiURL != "" {
			t.Fatalf("无结果零写, bangumi_url=%q", m.BangumiURL)
		}
	})
}
