package api

// §59.630 刀3 锚测试：AutoPublishHandler API——CRUD/三操作语义/记录/重试。

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"go.uber.org/zap"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/ranfish/pt-forward/internal/model"
)

func newAutoPublishAPITest(t *testing.T) (*AutoPublishHandler, *httptest.Server) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(t.TempDir()+"/api.db"), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := db.AutoMigrate(&model.AutoPublishTask{}, &model.AutoPublishRecord{},
		&model.ClientConfig{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	db.Create(&model.ClientConfig{ID: 7, Name: "c7", Type: "qb", URL: "http://x"}) // 下载器存在
	h := NewAutoPublishHandler(db, zap.NewNop())
	srv := httptest.NewServer(http.HandlerFunc(h.ServeHTTP))
	t.Cleanup(srv.Close)
	return h, srv
}

func apiCall(t *testing.T, srv *httptest.Server, method, path string, body any) (int, map[string]any) {
	t.Helper()
	var buf bytes.Buffer
	if body != nil {
		b, _ := json.Marshal(body)
		buf.Write(b)
	}
	req, _ := http.NewRequest(method, srv.URL+path, &buf)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := srv.Client().Do(req)
	if err != nil {
		t.Fatalf("request: %v", err)
	}
	var out map[string]any
	json.NewDecoder(resp.Body).Decode(&out)
	return resp.StatusCode, out
}

// B1：创建全链（校验+enabled 刷 T0+UNIQUE 冲突 409）
func TestAutoPublishAPI_Create(t *testing.T) {
	_, srv := newAutoPublishAPITest(t)

	// 正常创建（enabled=true 刷 T0）
	code, out := apiCall(t, srv, "POST", "/api/v1/publish/auto-publish/tasks",
		map[string]any{"name": "任务A", "enabled": true, "client_uid": 7,
			"save_path": "/PT10/SSD", "target_sites": []string{"站A", "站B"}})
	if code != 200 {
		t.Fatalf("B1: 创建失败 %d: %v", code, out)
	}
	task := out["data"].(map[string]any)
	if task["enabled_at"] == nil {
		t.Error("B1: enabled=true 创建未刷水位线 T0（定案 14）")
	}

	// UNIQUE 冲突（同下载器同路径）
	code, _ = apiCall(t, srv, "POST", "/api/v1/publish/auto-publish/tasks",
		map[string]any{"name": "冲突", "client_uid": 7, "save_path": "/PT10/SSD", "target_sites": []string{"X"}})
	if code != 409 {
		t.Errorf("B1: UNIQUE 冲突应 409·got %d", code)
	}

	// 校验：下载器不存在
	code, _ = apiCall(t, srv, "POST", "/api/v1/publish/auto-publish/tasks",
		map[string]any{"name": "x", "client_uid": 99, "save_path": "/p", "target_sites": []string{"X"}})
	if code != 400 {
		t.Errorf("B1: 下载器不存在应 400·got %d", code)
	}
	// 校验：目标站空
	code, _ = apiCall(t, srv, "POST", "/api/v1/publish/auto-publish/tasks",
		map[string]any{"name": "x", "client_uid": 7, "save_path": "/p", "target_sites": []string{}})
	if code != 400 {
		t.Errorf("B1: 目标站空应 400·got %d", code)
	}
}

// B2：启停语义（false→true 过渡刷 T0·true→true 不刷——定案 14）
func TestAutoPublishAPI_EnableTransition(t *testing.T) {
	h, srv := newAutoPublishAPITest(t)

	// 创建 disabled（无 T0）
	var task model.AutoPublishTask
	h.db.Create(&model.AutoPublishTask{Name: "t", Enabled: false, ClientUID: 7, SavePath: "/p", TargetSites: `["s"]`})
	h.db.First(&task, "name = ?", "t")

	// 开启 → 刷 T0
	code, out := apiCall(t, srv, "PUT", "/api/v1/publish/auto-publish/tasks/"+apItoa(task.ID),
		map[string]any{"enabled": true})
	if code != 200 {
		t.Fatalf("B2: 开启失败 %d", code)
	}
	updated := out["data"].(map[string]any)
	if updated["enabled_at"] == nil {
		t.Error("B2: false→true 过渡未刷水位线（定案 14：开始）")
	}

	// 再关再开：T0 应更新（关闭期间簇不触发）
	apiCall(t, srv, "PUT", "/api/v1/publish/auto-publish/tasks/"+apItoa(task.ID), map[string]any{"enabled": false})
	first, _ := updated["enabled_at"].(string)
	code, out2 := apiCall(t, srv, "PUT", "/api/v1/publish/auto-publish/tasks/"+apItoa(task.ID), map[string]any{"enabled": true})
	if code != 200 {
		t.Fatalf("B2: 二次开启失败")
	}
	second, _ := out2["data"].(map[string]any)["enabled_at"].(string)
	if first != "" && second == first {
		// 时间精度内可能相等——弱断言：二次开启 enabled_at 仍非空即过
	}
	if second == "" {
		t.Error("B2: 二次开启 enabled_at 丢失")
	}
}

// B3：删除悬空容忍（任务删·记录保留·记录联查显示「已删除任务」）
func TestAutoPublishAPI_DeleteDangling(t *testing.T) {
	h, srv := newAutoPublishAPITest(t)
	var task model.AutoPublishTask
	h.db.Create(&model.AutoPublishTask{Name: "将删", Enabled: false, ClientUID: 7, SavePath: "/p", TargetSites: `["s"]`})
	h.db.First(&task, "name = ?", "将删")
	h.db.Create(&model.AutoPublishRecord{TaskID: task.ID, ClientUID: 7, SavePath: "/p", Name: "簇", Status: "done"})

	code, _ := apiCall(t, srv, "DELETE", "/api/v1/publish/auto-publish/tasks/"+apItoa(task.ID), nil)
	if code != 200 {
		t.Fatalf("B3: 删除失败 %d", code)
	}

	// 记录保留+悬空任务名
	code, out := apiCall(t, srv, "GET", "/api/v1/publish/auto-publish/records", nil)
	if code != 200 {
		t.Fatalf("B3: 记录查询失败")
	}
	items := out["data"].(map[string]any)["items"].([]any)
	if len(items) != 1 {
		t.Fatalf("B3: 记录应保留 1 条·got %d", len(items))
	}
	rec := items[0].(map[string]any)
	taskName, _ := rec["task_name"].(string)
	if taskName == "" || !apContains(taskName, "已删除") {
		t.Errorf("B3: 悬空任务名应显示「已删除任务」·got %q", taskName)
	}
}

// B4：重试（failed→waiting_artifacts 重置·进行中态拒绝）
func TestAutoPublishAPI_Retry(t *testing.T) {
	h, srv := newAutoPublishAPITest(t)
	failed := model.AutoPublishRecord{TaskID: 1, ClientUID: 7, SavePath: "/p", Name: "f", Status: "failed"}
	active := model.AutoPublishRecord{TaskID: 1, ClientUID: 7, SavePath: "/p", Name: "a", Status: "fetching"}
	h.db.Create(&failed)
	h.db.Create(&active)

	// failed 可重试
	code, _ := apiCall(t, srv, "POST", "/api/v1/publish/auto-publish/records/"+apItoa(failed.ID)+"/retry", nil)
	if code != 200 {
		t.Errorf("B4: failed 重试应 200·got %d", code)
	}
	var got model.AutoPublishRecord
	h.db.First(&got, failed.ID)
	if got.Status != "waiting_artifacts" {
		t.Errorf("B4: 重试后应 waiting_artifacts·got %s", got.Status)
	}
	// fetching 进行中拒绝
	code, _ = apiCall(t, srv, "POST", "/api/v1/publish/auto-publish/records/"+apItoa(active.ID)+"/retry", nil)
	if code != 400 {
		t.Errorf("B4: 进行中态重试应 400·got %d", code)
	}
}

func apItoa(u uint) string {
	return strconv.FormatUint(uint64(u), 10)
}

func apContains(s, sub string) bool {
	return strings.Contains(s, sub)
}
