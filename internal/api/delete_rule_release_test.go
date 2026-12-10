package api

import (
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

// §59.670 刀2 锚：规则 CRUD 解除字段（create/update 落库+校验拦截）。
func TestDeleteRuleHandler_ReleaseFields(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(t.TempDir()+"/rule-release.db"), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := db.AutoMigrate(&model.DeleteRule{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	h := NewDeleteRuleHandler(db, zap.NewNop(), nil)

	do := func(method, path, body string) *httptest.ResponseRecorder {
		var req *http.Request
		if body != "" {
			req = httptest.NewRequest(method, path, strings.NewReader(body))
		} else {
			req = httptest.NewRequest(method, path, nil)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		return w
	}

	// ① create：解除条件+逻辑落库
	w := do(http.MethodPost, "/api/v1/seeding/delete-rules",
		`{"alias":"rl","action":"limit_speed","limit_speed_bytes":1048576,`+
			`"release_conditions":"[{\"field\":\"seeder\",\"operator\":\"smaller\",\"value\":\"3\"}]",`+
			`"release_logic":"or"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("① create 应 200·实得 %d: %s", w.Code, w.Body.String())
	}
	var created model.DeleteRule
	db.Where("alias = ?", "rl").First(&created)
	if created.ReleaseConditions == "" || created.ReleaseLogic != "or" {
		t.Errorf("① 落库失败: conditions=%q logic=%q", created.ReleaseConditions, created.ReleaseLogic)
	}

	// ② create：解除条件拼错字段 → 400
	w = do(http.MethodPost, "/api/v1/seeding/delete-rules",
		`{"alias":"rl-bad","release_conditions":"[{\"field\":\"no_such_field\",\"operator\":\"smaller\",\"value\":\"3\"}]"}`)
	if w.Code != http.StatusBadRequest {
		t.Errorf("② 拼错字段应 400·实得 %d", w.Code)
	}

	// ③ create：非法 release_logic → 400
	w = do(http.MethodPost, "/api/v1/seeding/delete-rules",
		`{"alias":"rl-bad2","release_logic":"xor"}`)
	if w.Code != http.StatusBadRequest {
		t.Errorf("③ 非法 logic 应 400·实得 %d", w.Code)
	}

	// ④ update：改解除条件（presence 语义）+ 传空串=清除解除
	w = do(http.MethodPut, "/api/v1/seeding/delete-rules/"+strconv.FormatUint(uint64(created.ID), 10),
		`{"release_conditions":"[{\"field\":\"uploadSpeed\",\"operator\":\"smaller\",\"value\":\"512000\"}]","release_logic":"and"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("④ update 应 200·实得 %d: %s", w.Code, w.Body.String())
	}
	var updated model.DeleteRule
	db.First(&updated, created.ID)
	if !strings.Contains(updated.ReleaseConditions, "uploadSpeed") || updated.ReleaseLogic != "and" {
		t.Errorf("④ 更新落库失败: conditions=%q logic=%q", updated.ReleaseConditions, updated.ReleaseLogic)
	}

	// ⑤ update：空串清除解除（合法语义=回到永久限速）
	w = do(http.MethodPut, "/api/v1/seeding/delete-rules/"+strconv.FormatUint(uint64(created.ID), 10),
		`{"release_conditions":""}`)
	if w.Code != http.StatusOK {
		t.Fatalf("⑤ 空串清除应 200·实得 %d", w.Code)
	}
	db.First(&updated, created.ID)
	if updated.ReleaseConditions != "" {
		t.Errorf("⑤ 清除失败: conditions=%q", updated.ReleaseConditions)
	}

	// ⑥ update：非法解除条件 → 400
	w = do(http.MethodPut, "/api/v1/seeding/delete-rules/"+strconv.FormatUint(uint64(created.ID), 10),
		`{"release_conditions":"[{\"field\":\"nope\",\"operator\":\"smaller\",\"value\":\"3\"}]"}`)
	if w.Code != http.StatusBadRequest {
		t.Errorf("⑥ 非法条件应 400·实得 %d", w.Code)
	}
}

