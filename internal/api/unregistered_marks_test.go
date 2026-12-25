package api

// §59.800 附: 复审整改锚——PUT 追加模式校验（400 路径）+ marks CRUD
// + 测试端点行为锚（复审承诺未兑现的补齐——路由漏挂 622c3c43 正是
// CRUD 锚会拦的形态）。

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/ranfish/pt-forward/internal/model"
	"github.com/ranfish/pt-forward/internal/patrol"
	"go.uber.org/zap"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"
)

func newMarksTestEnv(t *testing.T) (*gorm.DB, *http.ServeMux) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(t.TempDir()+"/marks.db"), &gorm.Config{
		Logger: gormlogger.Discard,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := model.AutoMigrate(db); err != nil {
		t.Fatal(err)
	}
	h := NewSeedingHandler(db, zap.NewNop(), nil)
	mux := http.NewServeMux()
	// 复刻 router 挂载（路由级测试——漏挂此处 404 即红）
	mux.Handle("/api/v1/seeding/unregistered-marks", h)
	mux.Handle("/api/v1/seeding/unregistered-marks/", h)
	mux.Handle("/api/v1/seeding/unregistered-keywords", h)
	mux.Handle("/api/v1/seeding/unregistered-keywords/", h)
	mux.Handle("/api/v1/seeding/unregistered-keywords/test", h)
	mux.Handle("/api/v1/seeding/unregistered-keywords/test/", h)
	return db, mux
}

func doReq(t *testing.T, mux *http.ServeMux, method, path string, body any) (*httptest.ResponseRecorder, map[string]any) {
	t.Helper()
	var buf bytes.Buffer
	if body != nil {
		if err := json.NewEncoder(&buf).Encode(body); err != nil {
			t.Fatal(err)
		}
	}
	req := httptest.NewRequest(method, path, &buf)
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)
	var out map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &out)
	return w, out
}

// TestKeywordsPutAppendMode §59.800 附: PUT 追加模式行为锚——
// ①缺基础词→400 ②含全部基础词+自定义→200 ③13条锁死验证。
func TestKeywordsPutAppendMode(t *testing.T) {
	db, mux := newMarksTestEnv(t)
	_ = db

	// ① 缺基础词 → 400
	w, out := doReq(t, mux, http.MethodPut, "/api/v1/seeding/unregistered-keywords",
		map[string]any{"keywords": []string{"not registered", "some-custom"}})
	if w.Code != http.StatusBadRequest {
		t.Fatalf("缺基础词应 400, got %d: %v", w.Code, out)
	}

	// GET 应返回 default_keywords（§59.802 前端内置词锁定依赖）
	w, out = doReq(t, mux, http.MethodGet, "/api/v1/seeding/unregistered-keywords", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("GET keywords 应 200, got %d", w.Code)
	}
	if d, ok := out["data"].(map[string]any); ok {
		if dk, ok := d["default_keywords"].([]any); !ok || len(dk) != len(patrol.DefaultKeywords) {
			t.Errorf("GET default_keywords 应 %d 条, got %v", len(patrol.DefaultKeywords), d["default_keywords"])
		}
	} else {
		t.Error("GET 响应缺 data")
	}

	// ② 含全部 11 条基础词 + 追加自定义 → 200
	kws := make([]string, 0, len(patrol.DefaultKeywords)+1)
	kws = append(kws, patrol.DefaultKeywords...)
	kws = append(kws, "my-site-custom")
	w, out = doReq(t, mux, http.MethodPut, "/api/v1/seeding/unregistered-keywords",
		map[string]any{"keywords": kws})
	if w.Code != http.StatusOK {
		t.Fatalf("含基础词应 200, got %d: %v", w.Code, out)
	}

	// ③ 删自定义词（保留 11 条）→ 200（用户可删自定义词）
	w, _ = doReq(t, mux, http.MethodPut, "/api/v1/seeding/unregistered-keywords",
		map[string]any{"keywords": patrol.DefaultKeywords})
	if w.Code != http.StatusOK {
		t.Fatalf("删自定义词保留基础应 200, got %d", w.Code)
	}
}

// TestMarksCRUD §59.800 附: marks 端点 CRUD 行为锚——
// ①GET 返回标记 ②DELETE 单条 ③DELETE 多条 ④DELETE all ⑤空参数→400。
func TestMarksCRUD(t *testing.T) {
	db, mux := newMarksTestEnv(t)

	// 插入 3 条测试标记
	for i := 1; i <= 3; i++ {
		if err := db.Create(&model.UnregisteredMark{
			ClientUID: 1, InfoHash: fmt.Sprintf("hash%d", i),
			Msg: "torrent not registered", Tracker: "tracker.test.com",
		}).Error; err != nil {
			t.Fatal(err)
		}
	}

	// ① GET → 3 条
	w, out := doReq(t, mux, http.MethodGet, "/api/v1/seeding/unregistered-marks", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("GET marks 应 200, got %d", w.Code)
	}
	if d, ok := out["data"].(map[string]any); ok {
		if total, _ := d["total"].(float64); total != 3 {
			t.Errorf("GET 应 3 条, got %v", total)
		}
	}

	// ② DELETE 单条 {ids:[1]}
	w, out = doReq(t, mux, http.MethodDelete, "/api/v1/seeding/unregistered-marks",
		map[string]any{"ids": []uint{1}})
	if w.Code != http.StatusOK {
		t.Fatalf("DELETE 单条应 200, got %d: %v", w.Code, out)
	}
	var n int64
	db.Model(&model.UnregisteredMark{}).Count(&n)
	if n != 2 {
		t.Errorf("删 1 条后应剩 2, got %d", n)
	}

	// ③ DELETE 多条 {ids:[2,3]}
	w, _ = doReq(t, mux, http.MethodDelete, "/api/v1/seeding/unregistered-marks",
		map[string]any{"ids": []uint{2, 3}})
	if w.Code != http.StatusOK {
		t.Fatalf("DELETE 多条应 200, got %d", w.Code)
	}
	db.Model(&model.UnregisteredMark{}).Count(&n)
	if n != 0 {
		t.Errorf("删 2 条后应剩 0, got %d", n)
	}

	// ④ 再插 2 条 → DELETE all
	for i := 4; i <= 5; i++ {
		db.Create(&model.UnregisteredMark{ClientUID: 1, InfoHash: fmt.Sprintf("h%d", i), Msg: "x", Tracker: "y"})
	}
	w, _ = doReq(t, mux, http.MethodDelete, "/api/v1/seeding/unregistered-marks",
		map[string]any{"all": true})
	if w.Code != http.StatusOK {
		t.Fatalf("DELETE all 应 200, got %d", w.Code)
	}
	db.Model(&model.UnregisteredMark{}).Count(&n)
	if n != 0 {
		t.Errorf("DELETE all 后应 0, got %d", n)
	}

	// ⑤ 空参数 → 400
	w, _ = doReq(t, mux, http.MethodDelete, "/api/v1/seeding/unregistered-marks",
		map[string]any{})
	if w.Code != http.StatusBadRequest {
		t.Errorf("空参数应 400, got %d", w.Code)
	}
}

// TestUnregisteredTestEndpoint §59.800 附: 测试端点行为锚——
// ①真删种命中 ②正常消息零命中 ③空消息 400。
func TestUnregisteredTestEndpoint(t *testing.T) {
	_, mux := newMarksTestEnv(t)

	// ① 真删种消息 → hit=true
	w, out := doReq(t, mux, http.MethodPost, "/api/v1/seeding/unregistered-keywords/test",
		map[string]any{"msg": "torrent not registered with this tracker"})
	if w.Code != http.StatusOK {
		t.Fatalf("test 端点应 200, got %d: %v", w.Code, out)
	}
	if d, ok := out["data"].(map[string]any); ok {
		if hit, _ := d["hit"].(bool); !hit {
			t.Error("真删种消息应 hit=true")
		}
	}

	// ② 正常消息 → hit=false
	w, out = doReq(t, mux, http.MethodPost, "/api/v1/seeding/unregistered-keywords/test",
		map[string]any{"msg": "everything is fine"})
	if w.Code != http.StatusOK {
		t.Fatalf("test 端点应 200, got %d", w.Code)
	}
	if d, ok := out["data"].(map[string]any); ok {
		if hit, _ := d["hit"].(bool); hit {
			t.Error("正常消息应 hit=false")
		}
	}

	// ③ 空消息 → 400
	w, _ = doReq(t, mux, http.MethodPost, "/api/v1/seeding/unregistered-keywords/test",
		map[string]any{"msg": ""})
	if w.Code != http.StatusBadRequest {
		t.Errorf("空消息应 400, got %d", w.Code)
	}
}
