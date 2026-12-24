package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/ranfish/pt-forward/internal/client"
	"github.com/ranfish/pt-forward/internal/model"
	"go.uber.org/zap"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// TestClientListLightUnreachable §59.787 锚: light 分支的 Unreachable
// 填充〔V-2022-01 light 路径修复的行为锚——池空+enabled=失联 true〕。
func TestClientListLightUnreachable(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&model.ClientConfig{}); err != nil {
		t.Fatal(err)
	}
	// 一个 enabled 失联〔池空〕+一个禁用
	db.Create(&model.ClientConfig{ID: 1, Name: "qB1", Type: "qbittorrent", Enabled: true})
	db.Create(&model.ClientConfig{ID: 2, Name: "TR2", Type: "transmission"})
	db.Model(&model.ClientConfig{}).Where("id = ?", 2).Update("enabled", false)
	// 池空 Manager〔无任何实例〕
	mgr := client.NewManager(db, zap.NewNop())
	h := NewClientHandler(db, zap.NewNop(), mgr)
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/downloaders?light=true", nil)
	h.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("light 请求 200 期望，got %d", w.Code)
	}
	var resp struct {
		Data struct {
			Items []struct {
				Name        string `json:"name"`
				Enabled     bool   `json:"enabled"`
				Connected   bool   `json:"connected"`
				Unreachable bool   `json:"unreachable"`
			} `json:"items"`
		} `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	for _, it := range resp.Data.Items {
		if it.Name == "qB1" {
			if !it.Unreachable {
				t.Error("enabled+池空（light）应 unreachable=true〔失联〕")
			}
		}
		if it.Name == "TR2" {
			if it.Unreachable {
				t.Error("禁用态（light）应 unreachable=false〔区别失联〕")
			}
		}
	}
}
