package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/ranfish/pt-forward/internal/model"
	"github.com/ranfish/pt-forward/internal/publish"
	"go.uber.org/zap"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// 批量删除发布记录锚：路由分发（精确匹配先于 Contains 块）+批量删+计数返回。
// （对齐 seed-data batch-delete 先例形态。）

func newBatchDeleteTestEnv(t *testing.T) (*PublishHandler, *gorm.DB) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(t.TempDir()+"/batch-delete.db"), &gorm.Config{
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

func TestPublishBatchDeleteResults(t *testing.T) {
	h, db := newBatchDeleteTestEnv(t)

	// 三条记录
	ids := make([]uint, 0, 3)
	for i := 0; i < 3; i++ {
		rec := &model.PublishResultRecord{Status: model.PublishResultPublishing}
		if err := db.Create(rec).Error; err != nil {
			t.Fatalf("seed: %v", err)
		}
		ids = append(ids, rec.ID)
	}

	body, _ := json.Marshal(map[string]interface{}{"ids": ids})
	req := httptest.NewRequest(http.MethodPost, "/api/v1/publish/results/batch-delete", bytes.NewReader(body))
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("B1: 批量删除应 200·got %d·body=%s", w.Code, w.Body.String())
	}
	var resp struct {
		Code int `json:"code"`
		Data struct {
			Deleted int `json:"deleted"`
		} `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("B1: %v", err)
	}
	if resp.Data.Deleted != 3 {
		t.Errorf("B1: 应删 3 条·got %d", resp.Data.Deleted)
	}
	var remain int64
	db.Model(&model.PublishResultRecord{}).Count(&remain)
	if remain != 0 {
		t.Errorf("B1: 库中应 0 条·got %d", remain)
	}
}

func TestPublishBatchDeleteResults_EmptyIDs(t *testing.T) {
	h, _ := newBatchDeleteTestEnv(t)

	body, _ := json.Marshal(map[string]interface{}{"ids": []uint{}})
	req := httptest.NewRequest(http.MethodPost, "/api/v1/publish/results/batch-delete", bytes.NewReader(body))
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)

	if w.Code != http.StatusBadRequest {
		t.Errorf("B2: 空 ids 应 400·got %d", w.Code)
	}
}

func TestPublishBatchDeleteResults_Routing(t *testing.T) {
	h, _ := newBatchDeleteTestEnv(t)

	// 错误方法（GET）→ 405
	req := httptest.NewRequest(http.MethodGet, "/api/v1/publish/results/batch-delete", nil)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusMethodNotAllowed {
		t.Errorf("B3: GET 应 405·got %d", w.Code)
	}

	// 单条删除路径不破坏（DELETE /results/{id} 仍走 ParseUint 分发）
	db2 := newBatchDeleteTestEnv2(t)
	req2 := httptest.NewRequest(http.MethodDelete, "/api/v1/publish/results/999", nil)
	w2 := httptest.NewRecorder()
	db2.ServeHTTP(w2, req2)
	if w2.Code != http.StatusOK {
		t.Errorf("B3: 单条删除路径应不受影响（删不存在=id 0 行也 200）·got %d", w2.Code)
	}
}

func newBatchDeleteTestEnv2(t *testing.T) *PublishHandler {
	h, _ := newBatchDeleteTestEnv(t)
	return h
}
