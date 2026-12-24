package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/ranfish/pt-forward/internal/setting"
	"go.uber.org/zap"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// TestBlocklistPutLogAnchors §59.795 锚: PUT 指令链日志可观测性——
// 失败 Warn/成功 Info〔原静默——TR 繁忙超时不可观测的缺口〕。
// §59.796 补: 指令失败经 applyBlocklistCmd 上抛→PUT 502 行为锚
// （TestHandleUpdate_BlocklistCommand 失败态）覆盖同路径。
func TestBlocklistPutLogAnchors(t *testing.T) {
	src, err := os.ReadFile("client_handler.go")
	if err != nil {
		t.Fatalf("read source: %v", err)
	}
	code := string(src)
	for _, seg := range []string{
		`"blocklist: PUT update failed"`,
		`"blocklist: PUT session-set failed"`,
		`"blocklist: PUT disable failed"`,
		`"blocklist: enabled via PUT"`,
		`"blocklist: disabled via PUT"`,
		// §59.796 V-2031-02: 指令移到事务后+失败回滚列
		`func (h *ClientHandler) applyBlocklistCmd`,
		`Update("tr_blocklist_enabled", prevTRBlocklist)`,
	} {
		if !strings.Contains(code, seg) {
			t.Errorf("PUT 指令链缺日志锚 %q——静默缺口回归", seg)
		}
	}
}

// TestBlocklistAutoURLInjected §59.796 V-2031-07 锚: settings GET
// 注入 main 推导的自动地址〔env 复刻函数已删——注入值即响应值〕；
// 未注入时不出键（空态三问：键缺失=前端回退 i18n 占位）。
func TestBlocklistAutoURLInjected(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&setting.Setting{}); err != nil {
		t.Fatal(err)
	}
	h := NewSettingsHandler(setting.NewRepository(db), zap.NewNop())

	// 空态: 未注入——无 auto 键
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/v1/settings", nil))
	var body map[string]interface{}
	_ = json.Unmarshal(w.Body.Bytes(), &body)
	items, _ := body["data"].(map[string]interface{})["items"].(map[string]interface{})
	if items == nil || items["blocklist_download_url_auto"] != nil {
		t.Fatalf("未注入时应无 blocklist_download_url_auto 键, got %v", items)
	}

	// 注入态: 键值=注入值
	h.SetBlocklistAutoURL("http://10.0.0.29:8765/api/v1/public/blocklist.gz")
	w2 := httptest.NewRecorder()
	h.ServeHTTP(w2, httptest.NewRequest(http.MethodGet, "/api/v1/settings", nil))
	var body2 map[string]interface{}
	_ = json.Unmarshal(w2.Body.Bytes(), &body2)
	items2, _ := body2["data"].(map[string]interface{})["items"].(map[string]interface{})
	if items2["blocklist_download_url_auto"] != "http://10.0.0.29:8765/api/v1/public/blocklist.gz" {
		t.Fatalf("注入值应原样回传, got %v", items2["blocklist_download_url_auto"])
	}
}

// TestSettingsKeyValidation §59.796 V-2031-06/2032-01 锚: 写入口键域
// 校验——cron 非法 400 / 黑名单地址非 http(s) 400 / 合法值放行。
func TestSettingsKeyValidation(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&setting.Setting{}); err != nil {
		t.Fatal(err)
	}
	h := NewSettingsHandler(setting.NewRepository(db), zap.NewNop())
	put := func(key, value string) int {
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPut, "/api/v1/settings/"+key,
			strings.NewReader(`{"value":"`+value+`"}`))
		req.Header.Set("Content-Type", "application/json")
		h.ServeHTTP(w, req)
		return w.Code
	}
	if c := put("blocklist_sync_cron", "6-field cron * * * * * *"); c != http.StatusBadRequest {
		t.Errorf("非法 cron 应 400, got %d", c)
	}
	if c := put("blocklist_download_url", "ftp://x/y"); c != http.StatusBadRequest {
		t.Errorf("非 http(s) 地址应 400, got %d", c)
	}
	if c := put("blocklist_download_url", "not a url"); c != http.StatusBadRequest {
		t.Errorf("非法地址应 400, got %d", c)
	}
	if c := put("blocklist_sync_cron", "0 */6 * * *"); c != http.StatusOK {
		t.Errorf("合法 cron 应 200, got %d", c)
	}
	if c := put("blocklist_download_url", "http://10.0.0.1:8765/api/v1/public/blocklist.gz"); c != http.StatusOK {
		t.Errorf("合法地址应 200, got %d", c)
	}
}
