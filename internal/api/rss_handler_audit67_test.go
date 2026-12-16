package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	audit "github.com/ranfish/pt-forward/internal/audit"
	"github.com/ranfish/pt-forward/internal/model"
	"github.com/ranfish/pt-forward/internal/rss"

	"go.uber.org/zap"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"
)

// §59.659 锚：审计 67 篇——V-01 触发语义 / V-02 fallback 订阅级 /
// V-03 四操作审计 / V-04 cron 写入口。

func newRSSAudit67Env(t *testing.T) (*RSSHandler, *gorm.DB, func()) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(t.TempDir()+"/rss67.db"), &gorm.Config{
		Logger: gormlogger.Discard,
	})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := model.AutoMigrate(db); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	// audit 接线（66 篇同款确定性排空）
	al := audit.NewLogger(db, zap.NewNop())
	audit.SetDefault(al)
	actx, acancel := context.WithCancel(context.Background())
	al.Start(actx)
	flushNow := func() { acancel(); al.Stop() }
	h := &RSSHandler{
		repo:   rss.NewRepository(db),
		engine: rss.NewEngine(db, zap.NewNop()),
		db:     db,
		logger: zap.NewNop(),
	}
	return h, db, flushNow
}

func rss67Sub(t *testing.T, db *gorm.DB, name, site string, enabled bool) uint {
	t.Helper()
	sub := model.RSSSubscription{Name: name, SiteName: site, Enabled: enabled,
		Cron: "*/5 * * * *", URLs: []string{"https://example.com/rss"}}
	if err := db.Create(&sub).Error; err != nil {
		t.Fatalf("create sub %s: %v", name, err)
	}
	return sub.ID
}

// V-01：Trigger 响应语义——异步启动即返回（§59.345 设计）·文案不得
// 声称「已完成」。
func TestRSSTriggerAsyncMessage_V01(t *testing.T) {
	h, _, flushNow := newRSSAudit67Env(t)
	id := rss67Sub(t, h.db, "sub_v01", "ghost-site", true)

	w := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodPost, "/api/v1/rss/subscriptions/trigger", nil)
	h.handleTrigger(w, r, strconv.FormatUint(uint64(id), 10))
	flushNow()
	if w.Code != http.StatusOK {
		t.Fatalf("V-01: 应 200，实 %d: %s", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), "已触发") {
		t.Errorf("V-01: 响应应含「已触发」异步语义，实: %s", w.Body.String())
	}
	if strings.Contains(w.Body.String(), "已完成") {
		t.Errorf("V-01: 响应不得声称已完成（异步设计 §59.345）: %s", w.Body.String())
	}
}

// V-02：DryRun 失败 fallback 只返回本订阅 seen（原站点级——跨订阅
// 泄露同站其他订阅的历史种子）。
func TestRSSDryrunFallbackSubscriptionScoped_V02(t *testing.T) {
	h, db, flushNow := newRSSAudit67Env(t)
	id1 := rss67Sub(t, db, "sub1", "ghost-site", true)
	id2 := rss67Sub(t, db, "sub2", "ghost-site", true)
	// 同站两订阅各一条 seen：sub1 的 A1 / sub2 的 B1
	db.Create(&model.RSSTorrentSeen{SiteName: "ghost-site", TorrentID: "A1",
		SubscriptionID: strconv.FormatUint(uint64(id1), 10), InfoHash: "h1", Title: "t1"})
	db.Create(&model.RSSTorrentSeen{SiteName: "ghost-site", TorrentID: "B1",
		SubscriptionID: strconv.FormatUint(uint64(id2), 10), InfoHash: "h2", Title: "t2"})

	// DryRun 必失败（站点无行→"site not found"）→ fallback
	w := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodGet, "/api/v1/rss/subscriptions/dryrun", nil)
	h.handleDryrun(w, r, strconv.FormatUint(uint64(id1), 10))
	flushNow()
	body := w.Body.String()
	if w.Code != http.StatusOK {
		t.Fatalf("V-02: fallback 应 200，实 %d: %s", w.Code, body)
	}
	if !strings.Contains(body, "\"live\":false") {
		t.Errorf("V-02: 应为 fallback 形态 live=false，实: %s", body[:200])
	}
	if !strings.Contains(body, "A1") {
		t.Error("V-02: 本订阅 seen（A1）应在 fallback 中")
	}
	if strings.Contains(body, "B1") {
		t.Error("V-02: 他订阅 seen（B1）不得泄露（原站点级 fallback 缺陷）")
	}
}

// V-03：pause/resume/update-rules/clear-seen 四操作审计落库。
func TestRSSOpsAudit_V03(t *testing.T) {
	h, db, flushNow := newRSSAudit67Env(t)
	id := rss67Sub(t, db, "sub_v03", "ghost-site", true)
	idStr := strconv.FormatUint(uint64(id), 10)

	do := func(method, body string, fn func(w *httptest.ResponseRecorder, r *http.Request)) {
		w := httptest.NewRecorder()
		r := httptest.NewRequest(method, "/x", strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		fn(w, r)
	}
	do(http.MethodPost, "", func(w *httptest.ResponseRecorder, r *http.Request) {
		h.handleSetPause(w, r, idStr, true)
	})
	do(http.MethodPost, "", func(w *httptest.ResponseRecorder, r *http.Request) {
		h.handleSetPause(w, r, idStr, false)
	})
	do(http.MethodPost, "{}", func(w *httptest.ResponseRecorder, r *http.Request) {
		h.handleUpdateRules(w, r, idStr)
	})
	do(http.MethodPost, `{"all":true}`, func(w *httptest.ResponseRecorder, r *http.Request) {
		h.handleClearSeen(w, r, idStr)
	})
	flushNow()
	for _, action := range []string{"pause", "resume", "update_rules", "clear_seen"} {
		var n int64
		db.Model(&model.OperationAuditLog{}).
			Where("module = ? AND action = ?", "rss", action).Count(&n)
		if n != 1 {
			t.Errorf("V-03: %s 应落 1 行审计，实 %d", action, n)
		}
	}
}

// V-04：cron 写入口校验——§59.712 后语义=格式错误拒绝（robfig 5 域
// 完整语义·定点/范围/列表全放行——严格按配置执行）。
// TestRSSCreateCronGate_V04 §59.659 V-04 → §59.712 语义翻转：
// 定点形态「0 3 * * *」从拒〔方言限制〕→放〔robfig 完整 5 域语义·
// 严格按配置执行〕；格式错误〔缺域/越界〕仍 400 拒。
func TestRSSCreateCronGate_V04(t *testing.T) {
	h, db, _ := newRSSAudit67Env(t)
	db.Create(&model.Site{Name: "s67", Domain: "s67.example.com"})

	// ① 合法定点 cron——放行〔§59.712 翻转·每日 3 点真跑〕
	w := httptest.NewRecorder()
	body := `{"name":"cron-ok","urls":["https://example.com/rss"],"siteName":"s67","cron":"0 3 * * *"}`
	r := httptest.NewRequest(http.MethodPost, "/api/v1/rss/subscriptions", strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	h.handleCreate(w, r)
	if w.Code != http.StatusOK {
		t.Errorf("§59.712: 定点 cron 应放行，实 %d: %s", w.Code, w.Body.String())
	}

	// ② 格式错误〔4 域缺月〕——仍 400 拒
	w2 := httptest.NewRecorder()
	body2 := `{"name":"cron-bad","urls":["https://example.com/rss"],"siteName":"s67","cron":"0 3 * *"}`
	r2 := httptest.NewRequest(http.MethodPost, "/api/v1/rss/subscriptions", strings.NewReader(body2))
	r2.Header.Set("Content-Type", "application/json")
	h.handleCreate(w2, r2)
	if w2.Code != http.StatusBadRequest || !strings.Contains(w2.Body.String(), "抓取周期格式不合法") {
		t.Errorf("V-04: 非法 cron 应 400，实 %d: %s", w2.Code, w2.Body.String())
	}
}
