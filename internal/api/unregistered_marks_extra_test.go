package api

import (
	"net/http"
	"testing"

	"github.com/ranfish/pt-forward/internal/model"
	"github.com/ranfish/pt-forward/internal/patrol"
)

// TestKeywordsGetUnion §59.803 V-2039-03: GET 走 LoadKeywords 运行时并集——
// 存量 settings 缺基础词也返回全集（基础词补齐）+ 自定义词保留。
func TestKeywordsGetUnion(t *testing.T) {
	db, mux := newMarksTestEnv(t)
	if err := db.Exec("INSERT OR REPLACE INTO system_settings (key, value) VALUES ('seeding.unregistered_keywords', ?)",
		`["my-custom"]`).Error; err != nil {
		t.Fatal(err)
	}
	w, out := doReq(t, mux, http.MethodGet, "/api/v1/seeding/unregistered-keywords", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("GET should 200, got %d", w.Code)
	}
	d, _ := out["data"].(map[string]any)
	kws, _ := d["keywords"].([]any)
	if len(kws) != len(patrol.DefaultKeywords)+1 {
		t.Fatalf("union keywords should contain defaults+custom, got %d: %v", len(kws), kws)
	}
	found := false
	for _, kw := range kws {
		if kw == "my-custom" {
			found = true
		}
	}
	if !found {
		t.Errorf("custom keyword missing from union: %v", kws)
	}
}

// TestMarksGetPageTotal §59.803 V-2039-05: 分页 limit=1 时 total 仍是真实总数。
func TestMarksGetPageTotal(t *testing.T) {
	db, mux := newMarksTestEnv(t)
	for i := 1; i <= 3; i++ {
		if err := db.Create(&model.UnregisteredMark{
			ClientUID: 1, InfoHash: "h" + string(rune('a'+i)),
			Msg: "torrent not found", Tracker: "t",
		}).Error; err != nil {
			t.Fatal(err)
		}
	}
	w, out := doReq(t, mux, http.MethodGet, "/api/v1/seeding/unregistered-marks?limit=1", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("GET marks should 200, got %d", w.Code)
	}
	d, _ := out["data"].(map[string]any)
	marks, _ := d["marks"].([]any)
	if len(marks) != 1 {
		t.Errorf("marks page len=%d want 1", len(marks))
	}
	if total, _ := d["total"].(float64); total != 3 {
		t.Errorf("total=%v want 3", d["total"])
	}
}
