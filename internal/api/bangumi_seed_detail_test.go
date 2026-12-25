package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/ranfish/pt-forward/internal/model"
	"github.com/ranfish/pt-forward/internal/publish"
	"go.uber.org/zap"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"
)

// TestGetSeedBangumiURLField §59.806: GET seed 详情响应含 bangumi_url
// （Tab4 三行链接展示数据源——imdb_url/douban_url 同排形态）。
func TestGetSeedBangumiURLField(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(t.TempDir()+"/seed-detail.db"), &gorm.Config{
		Logger: gormlogger.Default.LogMode(gormlogger.Silent),
	})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := db.AutoMigrate(&model.TorrentMetadata{}, &model.TorrentSnapshot{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	db.Create(&model.TorrentSnapshot{Hash: "hbg1", ClientUID: 1, Name: "n", SavePath: "/p",
		Size: 100, State: "seeding", Progress: 1, IsHidden: false})
	db.Create(&model.TorrentMetadata{
		InfoHash: "hbg1", SiteName: "源站", Title: "Some.Anime.2016",
		Category: "category.animation", BangumiURL: "https://bgm.tv/subject/160209",
		IMDbURL: "https://www.imdb.com/title/tt1", DoubanURL: "https://movie.douban.com/subject/1",
	})

	h := &PublishTorrentsHandler{db: db, logger: zap.NewNop(), resourceResolver: publish.NewResourceResolver(db)}
	r := httptest.NewRequest(http.MethodGet, "/api/v1/publish/seeds/hbg1", nil)
	w := httptest.NewRecorder()
	h.handleGetSeed(w, r)
	if w.Code != http.StatusOK {
		t.Fatalf("GET seed: %d %s", w.Code, w.Body.String()[:min(200, len(w.Body.String()))])
	}
	var resp struct {
		Data map[string]any `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if resp.Data["bangumi_url"] != "https://bgm.tv/subject/160209" {
		t.Fatalf("bangumi_url=%v want 透出", resp.Data["bangumi_url"])
	}
	if resp.Data["imdb_url"] != "https://www.imdb.com/title/tt1" {
		t.Errorf("imdb_url 通道回归: %v", resp.Data["imdb_url"])
	}
}
