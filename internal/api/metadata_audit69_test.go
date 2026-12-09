package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	audit "github.com/ranfish/pt-forward/internal/audit"
	"github.com/ranfish/pt-forward/internal/model"

	"go.uber.org/zap"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"
)

// §59.661 锚：审计 69 篇——V-01 审核语义对齐 / V-02 簇同步复用 /
// V-03 保存与批量门槛 / V-04 审计+失败样本。

func newMeta69Env(t *testing.T) (*MetadataHandler, *gorm.DB, func()) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(t.TempDir()+"/m69.db"), &gorm.Config{
		Logger: gormlogger.Discard,
	})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := model.AutoMigrate(db); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	al := audit.NewLogger(db, zap.NewNop())
	audit.SetDefault(al)
	actx, acancel := context.WithCancel(context.Background())
	al.Start(actx)
	flush := func() { acancel(); al.Stop() }
	return &MetadataHandler{db: db, logger: zap.NewNop()}, db, flush
}

func post69(t *testing.T, h func(w http.ResponseWriter, r *http.Request), body string) *httptest.ResponseRecorder {
	t.Helper()
	w := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodPost, "/x", strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	h(w, r)
	return w
}

// V-01：PUT /metadata 审核语义对齐种子 PUT——默认不碰 reviewed·
// 显式审核走 9 字段门槛·force 逃生门。
func TestMetadataUpdateReviewGate_V01(t *testing.T) {
	h, db, _ := newMeta69Env(t)
	// 不完整行：仅 title（缺 poster/screenshots/description/mediainfo 等）
	db.Create(&model.TorrentMetadata{InfoHash: "inc69", SiteName: "s", Title: "X.1080p-GROUP"})

	// ① 默认（无 reviewed 字段）→ 不碰 reviewed
	w := post69(t, h.handleUpdate, `{"infoHash":"inc69","siteName":"s","title":"Y.1080p-GROUP"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("V-01 ①: 应 200，实 %d: %s", w.Code, w.Body.String())
	}
	var m model.TorrentMetadata
	db.Where("info_hash = ?", "inc69").First(&m)
	if m.Reviewed {
		t.Error("V-01 ①: 默认保存不得标已审（原强制 reviewed=true 缺陷）")
	}

	// ② 显式审核 + 缺字段 → 400
	w = post69(t, h.handleUpdate, `{"infoHash":"inc69","siteName":"s","title":"X.1080p-GROUP","reviewed":true}`)
	if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "审核失败") {
		t.Errorf("V-01 ②: 缺字段显式审核应 400 门槛，实 %d: %s", w.Code, w.Body.String())
	}

	// ③ force 逃生门 → 通过+置审
	w = post69(t, h.handleUpdate, `{"infoHash":"inc69","siteName":"s","title":"X.1080p-GROUP","reviewed":true,"force":true}`)
	if w.Code != http.StatusOK {
		t.Fatalf("V-01 ③: force 应 200，实 %d: %s", w.Code, w.Body.String())
	}
	db.Where("info_hash = ?", "inc69").First(&m)
	if !m.Reviewed {
		t.Error("V-01 ③: force 显式审核应置审")
	}

	// ④ 创建分支默认待审核
	w = post69(t, h.handleUpdate, `{"infoHash":"new69","siteName":"s","title":"N-GROUP"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("V-01 ④: 创建应 200，实 %d: %s", w.Code, w.Body.String())
	}
	var mNew model.TorrentMetadata
	if err := db.Where("info_hash = ?", "new69").First(&mNew).Error; err != nil || mNew.Reviewed {
		t.Errorf("V-01 ④: 创建默认应待审核，err=%v reviewed=%v", err, mNew.Reviewed)
	}
}

// V-02：/metadata/review 簇同步——审核 H1 全簇（H2 兄弟行）同步。
func TestMetadataReviewClusterSync_V02(t *testing.T) {
	h, db, _ := newMeta69Env(t)
	db.Create(&model.TorrentSnapshot{Hash: "h169", ClientUID: 1, Name: "n69", SavePath: "/p69",
		Size: 1, State: "seeding", Progress: 1, IsHidden: false})
	db.Create(&model.TorrentSnapshot{Hash: "h269", ClientUID: 1, Name: "n69", SavePath: "/p69",
		Size: 1, State: "seeding", Progress: 1, IsHidden: false})
	db.Create(&model.TorrentMetadata{InfoHash: "h169", SiteName: "s", Title: "T"})
	db.Create(&model.TorrentMetadata{InfoHash: "h269", SiteName: "s2", Title: "T"})

	w := post69(t, h.handleReview, `{"infoHash":"h169","reviewed":true}`)
	if w.Code != http.StatusOK {
		t.Fatalf("V-02: review 应 200，实 %d: %s", w.Code, w.Body.String())
	}
	var m2 model.TorrentMetadata
	db.Where("info_hash = ?", "h269").First(&m2)
	if !m2.Reviewed {
		t.Error("V-02: 兄弟行 h269 应随簇同步 reviewed（原只更新命中行·分叉）")
	}
}

func completeMeta69(hash string) model.TorrentMetadata {
	return model.TorrentMetadata{
		InfoHash: hash, SiteName: "s", Title: "X.1080p-GROUP",
		Poster: "http://p/1.jpg", Screenshots: `["u1","u2","u3"]`,
		Description: "d", MediaInfo: "mi", Resolution: "1080p",
		VideoCodec: "x264", AudioCodec: "aac",
	}
}

// V-03：saveSeedData 门槛 + batchReview 逐项分类（完整过·缺字段跳过·force 逃生）。
func TestSeedDataGates_V03(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(t.TempDir()+"/sd69.db"), &gorm.Config{
		Logger: gormlogger.Discard,
	})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := model.AutoMigrate(db); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	h := &PublishTorrentsHandler{db: db, logger: zap.NewNop()}

	ok := completeMeta69("ok69")
	inc := model.TorrentMetadata{InfoHash: "inc69", SiteName: "s", Title: "Only.Title-GROUP"}
	db.Create(&ok)
	db.Create(&inc)

	// ① saveSeedData 缺字段 → 400（原固定 reviewed=true 零校验）
	{
		w := httptest.NewRecorder()
		r := httptest.NewRequest(http.MethodPut, "/x/2", strings.NewReader(`{"title":"Only.Title-GROUP"}`))
		r.Header.Set("Content-Type", "application/json")
		h.handleSaveSeedData(w, r)
		if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "审核失败") {
			t.Errorf("V-03 ①: save 缺字段应 400 门槛，实 %d: %s", w.Code, w.Body.String())
		}
	}

	// ② batchReview 逐项分类：完整过·缺字段跳过回报
	{
		w := httptest.NewRecorder()
		r := httptest.NewRequest(http.MethodPost, "/x", strings.NewReader(`{"ids":[1,2],"reviewed":true}`))
		r.Header.Set("Content-Type", "application/json")
		h.handleBatchReview(w, r)
		if w.Code != http.StatusOK {
			t.Fatalf("V-03 ②: 应 200，实 %d: %s", w.Code, w.Body.String())
		}
		body := w.Body.String()
		if !strings.Contains(body, `"skipped":1`) {
			t.Errorf("V-03 ②: 应跳过 1 项，实: %s", body)
		}
		var mOk, mInc model.TorrentMetadata
		db.Where("info_hash = ?", "ok69").First(&mOk)
		db.Where("info_hash = ?", "inc69").First(&mInc)
		if !mOk.Reviewed || mInc.Reviewed {
			t.Errorf("V-03 ②: 完整项应审/缺字段项应跳过，实 ok=%v inc=%v", mOk.Reviewed, mInc.Reviewed)
		}
	}

	// ③ force → 全量过
	{
		w := httptest.NewRecorder()
		r := httptest.NewRequest(http.MethodPost, "/x", strings.NewReader(`{"ids":[2],"reviewed":true,"force":true}`))
		r.Header.Set("Content-Type", "application/json")
		h.handleBatchReview(w, r)
		if w.Code != http.StatusOK {
			t.Fatalf("V-03 ③: force 应 200，实 %d: %s", w.Code, w.Body.String())
		}
		var mInc model.TorrentMetadata
		db.Where("info_hash = ?", "inc69").First(&mInc)
		if !mInc.Reviewed {
			t.Error("V-03 ③: force 应置审")
		}
	}
}

// V-04：重建任务审计+失败样本字段+归一化错误。
func TestRecomputeAuditAndSamples_V04(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(t.TempDir()+"/rc69.db"), &gorm.Config{
		Logger: gormlogger.Discard,
	})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := model.AutoMigrate(db); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	al := audit.NewLogger(db, zap.NewNop())
	audit.SetDefault(al)
	actx, acancel := context.WithCancel(context.Background())
	al.Start(actx)
	flush := func() { acancel(); al.Stop() }

	h := &PublishTorrentsHandler{db: db, logger: zap.NewNop()}

	// 启动（空库→0 行任务即完）
	{
		w := httptest.NewRecorder()
		r := httptest.NewRequest(http.MethodPost, "/x", nil)
		h.handleRecomputeProfilesTask(w, r)
		if w.Code != http.StatusOK {
			t.Fatalf("V-04: 启动应 200，实 %d: %s", w.Code, w.Body.String())
		}
	}
	// 取消
	{
		w := httptest.NewRecorder()
		r := httptest.NewRequest(http.MethodPost, "/x", nil)
		h.handleRecomputeCancel(w, r)
		if w.Code != http.StatusOK {
			t.Fatalf("V-04: 取消应 200，实 %d: %s", w.Code, w.Body.String())
		}
	}
	flush()
	for _, action := range []string{"recompute_start", "recompute_cancel"} {
		var n int64
		db.Model(&model.OperationAuditLog{}).
			Where("module = ? AND action = ?", "seeds", action).Count(&n)
		if n != 1 {
			t.Errorf("V-04: %s 应落 1 行审计，实 %d", action, n)
		}
	}
	// 进度接口含失败样本字段（空样本数组在场）
	h.recompute.mu.Lock()
	h.recompute.failSamples = append(h.recompute.failSamples, map[string]interface{}{
		"hash": "x", "error": "获取失败（详情见服务端日志）"})
	h.recompute.mu.Unlock()
	{
		w := httptest.NewRecorder()
		r := httptest.NewRequest(http.MethodGet, "/x", nil)
		h.handleRecomputeProgress(w, r)
		if !strings.Contains(w.Body.String(), "fail_samples") {
			t.Errorf("V-04: 进度接口应含失败样本字段，实: %s", w.Body.String())
		}
	}
}
