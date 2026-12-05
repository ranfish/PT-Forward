package db

import (
	"testing"

	"github.com/ranfish/pt-forward/internal/model"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"
)

// TestMigration193PTGenLinkBackfill §59.642 件④b锚：存量回填三态——
// 空列回填命中/列非空不覆盖/坏 JSON 零触碰。
func TestMigration193PTGenLinkBackfill(t *testing.T) {
	gdb, err := gorm.Open(sqlite.Open("file:migration193_test?mode=memory&cache=shared"), &gorm.Config{
		Logger: gormlogger.Discard,
	})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := gdb.AutoMigrate(&model.TorrentMetadata{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	cache := `{"chinese_title":"测试","douban_url":"https://movie.douban.com/subject/37245631","imdb_url":"https://www.imdb.com/title/tt4214862"}`
	// B1：双列空+缓存双在场 → 双回填（844102 形态）
	gdb.Create(&model.TorrentMetadata{InfoHash: "aa1122334455", SiteName: "站A", PTGenSourceJSON: cache})
	// B2：列非空 → 不覆盖（终态层/用户编辑层语义）
	gdb.Create(&model.TorrentMetadata{InfoHash: "bb1122334455", SiteName: "站A",
		DoubanURL: "https://movie.douban.com/subject/1111111", IMDbURL: "https://www.imdb.com/title/tt2222222",
		PTGenSourceJSON: cache})
	// B3：坏 JSON → 零触碰（12/249 实测 malformed 行）
	gdb.Create(&model.TorrentMetadata{InfoHash: "cc1122334455", SiteName: "站A", PTGenSourceJSON: "{not-json"})

	var m193 *Migration
	for i := range registeredMigrations {
		if registeredMigrations[i].Version == 193 {
			m193 = &registeredMigrations[i]
			break
		}
	}
	if m193 == nil {
		t.Fatal("migration193 未注册")
	}
	if err := m193.Up(gdb); err != nil {
		t.Fatalf("Up: %v", err)
	}

	assertRow := func(hash, wantDouban, wantIMDb string) {
		t.Helper()
		var m model.TorrentMetadata
		if err := gdb.Where("info_hash = ?", hash).First(&m).Error; err != nil {
			t.Fatalf("query %s: %v", hash, err)
		}
		if m.DoubanURL != wantDouban {
			t.Errorf("%s: douban=%q·want %q", hash, m.DoubanURL, wantDouban)
		}
		if m.IMDbURL != wantIMDb {
			t.Errorf("%s: imdb=%q·want %q", hash, m.IMDbURL, wantIMDb)
		}
	}
	assertRow("aa1122334455", "https://movie.douban.com/subject/37245631", "https://www.imdb.com/title/tt4214862")
	assertRow("bb1122334455", "https://movie.douban.com/subject/1111111", "https://www.imdb.com/title/tt2222222")
	assertRow("cc1122334455", "", "")

	// B4：幂等——重跑无漂移
	if err := m193.Up(gdb); err != nil {
		t.Fatalf("B4 重跑: %v", err)
	}
	assertRow("aa1122334455", "https://movie.douban.com/subject/37245631", "https://www.imdb.com/title/tt4214862")
}
