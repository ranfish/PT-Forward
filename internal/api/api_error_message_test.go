package api

// §59.607 专项锚（案 A 收敛）：API 错误详情稳定文案+裸信封统一+前端读序。
// 案源：审计 23——四 handler 25 处 err.Error()（24 处进入响应）。案 A 定案：
// V-01 16 处 5xx/404 稳定文案；V-02 生产端点收敛/dryrun 保留；F-01 裸信封
// 10 处统一；前端读序 e.message 主路径。
// 端到端四探针（升级自审计 23 的 TestRepro23 取证测试）+正例锚+静态锚。

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"go.uber.org/zap"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/ranfish/pt-forward/internal/model"
)

func error23DB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open("file:"+t.Name()+"?mode=memory&cache=shared"), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	if err := model.AutoMigrate(db); err != nil {
		t.Fatal(err)
	}
	return db
}

func do23Req(t *testing.T, h http.Handler, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	var req *http.Request
	if body != "" {
		req = httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
	} else {
		req = httptest.NewRequest(method, path, nil)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	return w
}

// 探针1: form-config/get 空库 404——稳定文案+无 error 键+不含 GORM 细节。
func TestAPIError23_FormConfigGet404(t *testing.T) {
	db := error23DB(t)
	h := NewFormConfigHandler(db)

	w := do23Req(t, h, http.MethodGet, "/api/v1/publish/form-config/get?site_name=不存在站", "")
	if w.Code != http.StatusNotFound {
		t.Fatalf("应 404: got %d", w.Code)
	}
	body := w.Body.String()
	if !strings.Contains(body, `"code":40401`) {
		t.Errorf("应 code=40401: %s", body)
	}
	if !strings.Contains(body, "站点不存在，请查看服务端日志") {
		t.Errorf("应稳定文案: %s", body)
	}
	if strings.Contains(body, "record not found") {
		t.Errorf("不得含 GORM 内部细节: %s", body)
	}
	if strings.Contains(body, `"error"`) {
		t.Errorf("不得有裸 error 键（信封统一）: %s", body)
	}
}

// 探针2: form-config/targets 破坏 schema 500——稳定文案+不含 SQL 细节。
func TestAPIError23_FormConfigTargets500(t *testing.T) {
	db := error23DB(t)
	// 破坏 schema：Drop sites 表制造 Find 错误（复现取证同款）
	if err := db.Exec("DROP TABLE sites").Error; err != nil {
		t.Fatal(err)
	}
	h := NewFormConfigHandler(db)

	w := do23Req(t, h, http.MethodGet, "/api/v1/publish/form-config/targets", "")
	if w.Code != http.StatusInternalServerError {
		t.Fatalf("应 500: got %d", w.Code)
	}
	body := w.Body.String()
	if !strings.Contains(body, "查询站点列表失败，请查看服务端日志") {
		t.Errorf("应稳定文案: %s", body)
	}
	if strings.Contains(body, "no such table") {
		t.Errorf("不得含 SQL 细节: %s", body)
	}
}

// 探针3: client/create URL=ftp:// 400——稳定文案+不含 scheme 解析细节。
func TestAPIError23_ClientCreateURL400(t *testing.T) {
	db := error23DB(t)
	h := NewClientHandler(db, zap.NewNop(), nil)

	w := do23Req(t, h, http.MethodPost, "/api/v1/downloaders", `{"name":"t","type":"qbittorrent","url":"ftp://x","role":"main"}`)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("应 400: got %d body=%s", w.Code, w.Body.String())
	}
	body := w.Body.String()
	if !strings.Contains(body, `"message":"url 不合法"`) {
		t.Errorf("应稳定文案「url 不合法」: %s", body)
	}
	if strings.Contains(body, "scheme") {
		t.Errorf("不得含 scheme 解析细节: %s", body)
	}
}

// 探针4: delete-rule/create 条件字段拼错 400——稳定文案+不含白名单内部文案。
func TestAPIError23_DeleteRuleConditions400(t *testing.T) {
	db := error23DB(t)
	h := NewDeleteRuleHandler(db, zap.NewNop(), nil)

	w := do23Req(t, h, http.MethodPost, "/api/v1/seeding/delete-rules", `{"alias":"t","type":"conditions","conditions":"[{\"field\":\"no_such_field\",\"op\":\"eq\",\"value\":\"1\"}]"}`)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("应 400: got %d body=%s", w.Code, w.Body.String())
	}
	body := w.Body.String()
	if !strings.Contains(body, `"code":14004`) {
		t.Errorf("应 code=14004: %s", body)
	}
	if !strings.Contains(body, "条件校验失败，请查看服务端日志") {
		t.Errorf("应稳定文案: %s", body)
	}
	if strings.Contains(body, "no_such_field") || strings.Contains(body, "支持清单") {
		t.Errorf("不得含白名单内部文案: %s", body)
	}
}

// 正例锚: delete-rule/list 失败仍返回既有稳定文案（框架未坏）。
func TestAPIError23_PositiveStableMessage(t *testing.T) {
	db := error23DB(t)
	if err := db.Exec("DROP TABLE delete_rules").Error; err != nil {
		t.Fatal(err)
	}
	h := NewDeleteRuleHandler(db, zap.NewNop(), nil)

	w := do23Req(t, h, http.MethodGet, "/api/v1/seeding/delete-rules", "")
	if w.Code != http.StatusInternalServerError {
		t.Fatalf("应 500: got %d", w.Code)
	}
	if !strings.Contains(w.Body.String(), "查询删种规则失败") {
		t.Errorf("正例稳定文案应在场: %s", w.Body.String())
	}
}

// 静态锚A: 四 handler err.Error() 允许/禁止清单。
// form_config/debug 禁止（透传全收敛）；client 仅内部判别 1 处；
// delete_rule 仅 dryrun 保留 2 处（reason 调试语义）。
func TestAPIError23_StaticErrErrorAllowance(t *testing.T) {
	cases := []struct {
		file    string
		allowed int
		desc    string
	}{
		{"form_config_handler.go", 0, "全收敛"},
		{"debug_handler.go", 0, "全收敛"},
		{"client_handler.go", 4, "仅 :983 内部判别+§59.649 V-3 mapping JSON 校验错误透传+§59.797 手动端点拉取/推送两处受控透传（管理员自用通道·明细进 502 body）"},
		{"delete_rule_handler.go", 4, "dryrun 两处+§59.652 动作校验两处（受控文案 Error 通道）"},
	}
	for _, c := range cases {
		data, err := os.ReadFile(c.file)
		if err != nil {
			t.Fatalf("read %s: %v", c.file, err)
		}
		n := 0
		for _, line := range bytes.Split(data, []byte("\n")) {
			l := string(bytes.TrimSpace(line))
			// 注释行不计（§59.607 注释中含「err.Error()」字样描述原形态）
			if strings.HasPrefix(l, "//") {
				continue
			}
			if strings.Contains(l, "err.Error()") {
				n++
			}
		}
		if n != c.allowed {
			t.Errorf("%s err.Error() 非注释行数=%d·预期 %d（%s）", c.file, n, c.allowed, c.desc)
		}
	}
}

// 静态锚B: form_config 裸 error 信封形态锁（预期 0——信封统一后）。
func TestAPIError23_StaticNoBareEnvelope(t *testing.T) {
	data, err := os.ReadFile("form_config_handler.go")
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if bytes.Contains(data, []byte(`map[string]any{"error"`)) {
		t.Error("form_config 不得再有裸 {\"error\":...} 信封（F-01 统一）")
	}
}

// 静态锚C: 稳定文案在位计数（form_config 9/debug 1/client 6/delete_rule 4）。
func TestAPIError23_StaticStableMessageCount(t *testing.T) {
	cases := []struct {
		file string
		want int
	}{
		{"form_config_handler.go", 9},
		{"debug_handler.go", 1},
		{"client_handler.go", 6},
		{"delete_rule_handler.go", 6}, // §59.670 刀2: +2（解除条件校验 create/update 对称）
	}
	for _, c := range cases {
		data, err := os.ReadFile(c.file)
		if err != nil {
			t.Fatalf("read %s: %v", c.file, err)
		}
		n := bytes.Count(data, []byte("请查看服务端日志"))
		if n != c.want {
			t.Errorf("%s 稳定文案计数=%d·预期 %d", c.file, n, c.want)
		}
	}
}

// 静态锚D: 前端读序——e.message 主路径（可选链形态·非点号）。
func TestAPIError23_FrontendReadOrder(t *testing.T) {
	data, err := os.ReadFile("../../web/src/views/publish/FormConfigPanel.vue")
	if err != nil {
		t.Fatalf("read FormConfigPanel.vue: %v", err)
	}
	src := string(data)
	// 主路径形态在场（预期 2 处）
	if n := strings.Count(src, "e?.message || e?.response?.data?.message || e?.response?.data?.error"); n != 2 {
		t.Errorf("e.message 主路径读序应 2 处: got %d", n)
	}
	// 旧读序（error 键第一优先·可选链形态）不得在场
	if strings.Contains(src, "e?.response?.data?.error || e?.response?.data?.message") {
		t.Error("不得再以 error 键为第一优先（死分支回退）")
	}
}
