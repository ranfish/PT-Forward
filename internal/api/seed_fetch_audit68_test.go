package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	audit "github.com/ranfish/pt-forward/internal/audit"
	"github.com/ranfish/pt-forward/internal/model"
	"github.com/ranfish/pt-forward/internal/publish"

	"go.uber.org/zap"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"
)

// §59.660 锚：审计 68 篇——V-01 收尾链重置时序 / V-02 物化重算触发面 /
// V-03 写口审计 / V-04 批量错误归一化。

func newAudit68DB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(t.TempDir()+"/a68.db"), &gorm.Config{
		Logger: gormlogger.Discard,
	})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := model.AutoMigrate(db); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return db
}

func newAudit68Wiring(t *testing.T, db *gorm.DB) func() {
	t.Helper()
	al := audit.NewLogger(db, zap.NewNop())
	audit.SetDefault(al)
	actx, acancel := context.WithCancel(context.Background())
	al.Start(actx)
	return func() { acancel(); al.Stop() }
}

// V-01：获取收尾链统一时序——runFetchPostArtifacts 先重置 reviewed
// （资源组）再重算（原：重算在前·handler 重置在后·批量路径零重置）。
func TestRunFetchPostArtifacts_ResetsReviewed_V01(t *testing.T) {
	db := newAudit68DB(t)
	h := &PublishTorrentsHandler{
		db:               db,
		logger:           zap.NewNop(),
		resourceResolver: publish.NewResourceResolver(db),
	}

	// ① 资源组形态：H1/H2 同簇（同 client/path/name 活跃快照）·
	// 两行 metadata reviewed=true → 以 H1 收尾 → 全组重置
	db.Create(&model.TorrentSnapshot{Hash: "h1", ClientUID: 1, Name: "n68", SavePath: "/p68",
		Size: 100, State: "seeding", Progress: 1, IsHidden: false})
	db.Create(&model.TorrentSnapshot{Hash: "h2", ClientUID: 1, Name: "n68", SavePath: "/p68",
		Size: 100, State: "seeding", Progress: 1, IsHidden: false})
	db.Create(&model.TorrentMetadata{InfoHash: "h1", SiteName: "s", Reviewed: true})
	db.Create(&model.TorrentMetadata{InfoHash: "h2", SiteName: "s", Reviewed: true})

	h.runFetchPostArtifacts(context.Background(),
		&model.TorrentMetadata{InfoHash: "h1", SiteName: "s"}, 1, "/p68", "n68", false, false, "")

	for _, hash := range []string{"h1", "h2"} {
		var m model.TorrentMetadata
		db.Where("info_hash = ?", hash).First(&m)
		if m.Reviewed {
			t.Errorf("V-01 ①: %s 应随获取收尾重置 reviewed=false（资源组）", hash)
		}
	}

	// ② 无快照形态（resolver nil 兜底）：直 hash 重置
	db.Create(&model.TorrentMetadata{InfoHash: "solo68", SiteName: "s", Reviewed: true})
	h.runFetchPostArtifacts(context.Background(),
		&model.TorrentMetadata{InfoHash: "solo68", SiteName: "s"}, 1, "/x", "y", false, false, "")
	var m model.TorrentMetadata
	db.Where("info_hash = ?", "solo68").First(&m)
	if m.Reviewed {
		t.Error("V-01 ②: 无快照形态应直 hash 重置")
	}
}

// V-02：metadata 手工更新/类型更新触发 onMetaChanged（原仅 delete/review）。
func TestMetadataUpdateTriggersReclassify_V02(t *testing.T) {
	db := newAudit68DB(t)
	h := &MetadataHandler{db: db, logger: zap.NewNop()}
	db.Create(&model.TorrentMetadata{InfoHash: "u68", SiteName: "s", Title: "旧标题"})

	var got []string
	h.SetOnMetaChanged(func(ctx context.Context, hashes []string) { got = append(got, hashes...) })

	do := func(fn func(w http.ResponseWriter, r *http.Request), body string) {
		w := httptest.NewRecorder()
		r := httptest.NewRequest(http.MethodPost, "/x", strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		fn(w, r)
		if w.Code != http.StatusOK {
			t.Fatalf("V-02: 应 200，实 %d: %s", w.Code, w.Body.String())
		}
	}
	do(h.handleUpdate, `{"infoHash":"u68","siteName":"s","title":"新标题"}`)
	do(h.handleUpdateType, `{"infoHash":"u68","siteName":"s","standardType":"category.tv_series"}`)

	if len(got) != 2 || got[0] != "u68" || got[1] != "u68" {
		t.Errorf("V-02: update/updateType 均应触发 onMetaChanged，实 %v", got)
	}
}

// V-03：metadata 四写口+seed 清除审计落库。
func TestMetadataAndSeedClearAudit_V03(t *testing.T) {
	db := newAudit68DB(t)
	flushNow := newAudit68Wiring(t, db)
	h := &MetadataHandler{db: db, logger: zap.NewNop()}
	db.Create(&model.TorrentMetadata{InfoHash: "a68", SiteName: "s", Title: "t"})

	do := func(fn func(w http.ResponseWriter, r *http.Request), body string) {
		w := httptest.NewRecorder()
		r := httptest.NewRequest(http.MethodPost, "/x", strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		fn(w, r)
	}

	// metadata update / update_type / review
	do(h.handleUpdate, `{"infoHash":"a68","siteName":"s","title":"t2"}`)
	do(h.handleUpdateType, `{"infoHash":"a68","siteName":"s","standardType":"category.tv_series"}`)
	do(h.handleReview, `{"infoHash":"a68","siteName":"s","reviewed":true}`)
	// metadata delete（query 参数形态：info_hash + site_name）
	{
		w := httptest.NewRecorder()
		r := httptest.NewRequest(http.MethodDelete, "/x?info_hash=a68&site_name=s", nil)
		h.handleDelete(w, r)
		if w.Code != http.StatusOK {
			t.Fatalf("V-03: delete 应 200，实 %d: %s", w.Code, w.Body.String())
		}
	}
	flushNow()

	for _, action := range []string{"update", "update_type", "review", "delete"} {
		var n int64
		db.Model(&model.OperationAuditLog{}).
			Where("module = ? AND action = ?", "metadata", action).Count(&n)
		if n != 1 {
			t.Errorf("V-03: metadata/%s 应落 1 行审计，实 %d", action, n)
		}
	}

	// seed 清除（handleDeleteSeed：快照+meta 行 → 资源级清除 → 审计）
	db2 := newAudit68DB(t)
	flush2 := newAudit68Wiring(t, db2)
	ph := &PublishTorrentsHandler{db: db2, logger: zap.NewNop(),
		resourceResolver: publish.NewResourceResolver(db2)}
	db2.Create(&model.TorrentSnapshot{Hash: "d68", ClientUID: 1, Name: "n68c", SavePath: "/p68c",
		Size: 1, State: "seeding", Progress: 1, IsHidden: false})
	db2.Create(&model.TorrentMetadata{InfoHash: "d68", SiteName: "s", Title: "t"})
	w := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodDelete, "/api/v1/publish/torrents/seeds/d68", nil)
	ph.handleDeleteSeed(w, r)
	flush2()
	if w.Code != http.StatusOK {
		t.Fatalf("V-03: seed 清除应 200，实 %d: %s", w.Code, w.Body.String())
	}
	var n2 int64
	db2.Model(&model.OperationAuditLog{}).
		Where("module = ? AND action = ?", "seeds", "seed_clear").Count(&n2)
	if n2 != 1 {
		t.Errorf("V-03: seeds/seed_clear 应落 1 行审计，实 %d", n2)
	}
}

// V-04：批量项错误归一化——原文不外泄·分类可辨。
func TestSanitizeBatchItemErr_V04(t *testing.T) {
	cases := []struct {
		err  string
		want string
	}{
		{"circuit open for site X", "瞬态失败"},
		{"context deadline exceeded", "瞬态失败"},
		{"无可用源站（制作组未映射 + 无覆盖）", "无可用源站"},
		{"upstream 500: <html>internal path /var/data</html>", "获取失败"},
		{"", ""},
	}
	for _, c := range cases {
		var e error
		if c.err != "" {
			e = &testErr68{c.err}
		}
		got := sanitizeBatchItemErr(e)
		if !strings.Contains(got, c.want) {
			t.Errorf("V-04: %q 应归类为 %q，实 %q", c.err, c.want, got)
		}
		if e != nil && got == e.Error() {
			t.Errorf("V-04: 原文不得原样回传: %q", got)
		}
	}
}

type testErr68 struct{ msg string }

func (e *testErr68) Error() string { return e.msg }
