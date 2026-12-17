package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/ranfish/pt-forward/internal/model"
	"github.com/ranfish/pt-forward/internal/publish"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// §59.725 锚：清空发布日志——路由分发〔精确匹配先于 Contains 块〕
// +全表删除+计数返回+空表零计数。
// （对齐 publish_batch_delete_test 先例形态。）

func newClearResultsTestEnv(t *testing.T) (*PublishHandler, *gorm.DB) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(t.TempDir()+"/clear-results.db"), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := db.AutoMigrate(&model.PublishResultRecord{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	h := NewPublishHandler(&publish.Pipeline{}, zap.NewNop(), db)
	return h, db
}

func TestPublishClearResults(t *testing.T) {
	h, db := newClearResultsTestEnv(t)

	// 五条记录
	for i := 0; i < 5; i++ {
		rec := &model.PublishResultRecord{Status: model.PublishResultPublishing}
		if err := db.Create(rec).Error; err != nil {
			t.Fatalf("seed: %v", err)
		}
	}

	req := httptest.NewRequest(http.MethodPost, "/api/v1/publish/results/clear", bytes.NewReader(nil))
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)

	require.Equal(t, http.StatusOK, w.Code, "C1: 清空应 200·body=%s", w.Body.String())
	var resp struct {
		Code int `json:"code"`
		Data struct {
			Deleted int64 `json:"deleted"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	require.Equal(t, int64(5), resp.Data.Deleted, "C1: 应清 5 条")
	var remain int64
	db.Model(&model.PublishResultRecord{}).Count(&remain)
	require.Zero(t, remain, "C1: 表应空")

	// C2: 空表再清——200+零计数〔幂等〕
	req2 := httptest.NewRequest(http.MethodPost, "/api/v1/publish/results/clear", bytes.NewReader(nil))
	w2 := httptest.NewRecorder()
	h.ServeHTTP(w2, req2)
	require.Equal(t, http.StatusOK, w2.Code, "C2: 空表清空应 200")
	var resp2 struct {
		Data struct {
			Deleted int64 `json:"deleted"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(w2.Body.Bytes(), &resp2))
	require.Zero(t, resp2.Data.Deleted, "C2: 空表应零计数")
}

func TestPublishClearResultsMethodGuard(t *testing.T) {
	h, _ := newClearResultsTestEnv(t)

	// C3: GET 不允许〔POST 专用〕
	req := httptest.NewRequest(http.MethodGet, "/api/v1/publish/results/clear", nil)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	require.NotEqual(t, http.StatusOK, w.Code, "C3: GET 应 405")
}
