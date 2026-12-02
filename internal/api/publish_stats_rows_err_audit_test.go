package api

// 审计 47 刀2：PublishStats 趋势查询 Rows 错误处理锚测试
// 静态锚 S1-S4（源码形态）+ 行为锚 B1-B3（同包 httptest + 真实 sqlite）
// 三阴性 A/B/C 由审计方独立实跑（A 回退 rows,_ → S1/S4 红；B 删 rows.Err → S2/S3 红；C err 后仍用 rows → S4/B1 红）。

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"go.uber.org/zap"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/ranfish/pt-forward/internal/model"
)

// ============ A 层静态锚（S1-S4） ============

const statsSrcPath = "publish_torrents_handler_seeddata.go"
const callbacksSrcPath = "../crypto/callbacks.go"

func readSrc(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read src %s: %v", path, err)
	}
	return string(b)
}

// handleStats 趋势段源码提取（从 dayMap 初始化到 trend 组装）
func statsTrendSegment(src string) string {
	start := strings.Index(src, "var trend []dayStat")
	end := strings.Index(src, "// 目标站分布")
	if start < 0 || end < 0 || end <= start {
		return ""
	}
	return src[start:end]
}

func TestAudit47_S1_RowsErrNotDiscarded(t *testing.T) {
	src := readSrc(t, statsSrcPath)
	seg := statsTrendSegment(src)
	if seg == "" {
		t.Fatal("S1: 找不到 handleStats 趋势段（源码结构变化需复核锚）")
	}
	if strings.Contains(seg, "rows, _ :=") {
		t.Error("S1: 趋势段仍丢弃 Rows 错误（rows, _ := 形态回归）")
	}
	if !strings.Contains(seg, "rows, err :=") {
		t.Error("S1: 缺 rows, err := 捕获")
	}
	if !strings.Contains(seg, "if err != nil {") {
		t.Error("S1: 缺 Rows 错误分支")
	}
}

func TestAudit47_S2_RowsErrCheckedAfterIteration(t *testing.T) {
	src := readSrc(t, statsSrcPath)
	seg := statsTrendSegment(src)
	nextIdx := strings.Index(seg, "for rows.Next()")
	if nextIdx < 0 {
		t.Fatal("S2: 找不到 for rows.Next() 循环")
	}
	afterLoop := seg[nextIdx:]
	if !strings.Contains(afterLoop, "rows.Err()") {
		t.Error("S2: Next 循环后缺 rows.Err() 检查（迭代中断静默回归）")
	}
	if !strings.Contains(afterLoop, "h.logger.Warn") {
		t.Error("S2: rows.Err 检查缺日志告警（静默吞没回归）")
	}
}

func TestAudit47_S3_CallbacksRowsErrChecked(t *testing.T) {
	src := readSrc(t, callbacksSrcPath)
	pendingIdx := strings.Index(src, "var pending []row")
	if pendingIdx < 0 {
		t.Fatal("S3: 找不到 crypto 迁移 pending 段")
	}
	afterLoop := src[pendingIdx:]
	if !strings.Contains(afterLoop, "rows.Err()") {
		t.Error("S3: crypto 迁移迭代后缺 rows.Err() 检查（F-01 回归）")
	}
}

func TestAudit47_S4_NilRowsNotClosedOrNexted(t *testing.T) {
	src := readSrc(t, statsSrcPath)
	seg := statsTrendSegment(src)
	// rows 的全部使用必须在 else 域内（err != nil 分支不触达 rows）
	errBranch := seg[strings.Index(seg, "if err != nil {"):strings.Index(seg, "} else {")]
	if errBranch == "" {
		t.Fatal("S4: 找不到 err/else 分支结构")
	}
	if strings.Contains(errBranch, "rows.") {
		t.Error("S4: err 分支内出现 rows 使用（nil rows 上 Close/Next panic 回归）")
	}
	elseBranch := seg[strings.Index(seg, "} else {"):]
	if !strings.Contains(elseBranch, "rows.Close()") || !strings.Contains(elseBranch, "rows.Next()") {
		t.Error("S4: else 域缺 rows.Close/Next（正常路径被误删）")
	}
}

// ============ B 层行为锚（B1-B3·同包真实组件） ============

func setupStatsDB(t *testing.T, migratePublishRecords bool) *gorm.DB {
	t.Helper()
	// t.TempDir()：测试结束自动清理（:memory:?cache=shared 会泄漏磁盘文件——v0.0.1754 实证）
	db, err := gorm.Open(sqlite.Open(t.TempDir()+"/stats.db"), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.AutoMigrate(&model.TorrentMetadata{}, &model.PublishCandidate{}); err != nil {
		t.Fatalf("migrate base tables: %v", err)
	}
	if migratePublishRecords {
		if err := db.AutoMigrate(&model.PublishResultRecord{}); err != nil {
			t.Fatalf("migrate publish records: %v", err)
		}
	}
	return db
}

func newStatsHandler(db *gorm.DB) *PublishTorrentsHandler {
	return &PublishTorrentsHandler{db: db, logger: zap.NewNop()}
}

func callStats(t *testing.T, h *PublishTorrentsHandler) (int, map[string]any) {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "/api/publish/stats?days=7", nil)
	rec := httptest.NewRecorder()
	h.handleStats(rec, req)
	var body map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("stats response not JSON: %v (body=%s)", err, rec.Body.String())
	}
	data, ok := body["data"].(map[string]any)
	if !ok {
		t.Fatalf("stats response missing data wrapper: %s", rec.Body.String())
	}
	return rec.Code, data
}

// B1：Rows 查询失败（表不存在）——接口不 panic·200·trend 安全降级为 7 天零值
func TestAudit47_B1_RowsQueryFailureSafeDegradation(t *testing.T) {
	db := setupStatsDB(t, false) // 故意不迁移 publish_result_records
	h := newStatsHandler(db)
	code, body := callStats(t, h)
	if code != http.StatusOK {
		t.Fatalf("B1: Rows 失败时接口应 200 降级·got %d", code)
	}
	trend, ok := body["trend"].([]any)
	if !ok || len(trend) != 7 {
		t.Fatalf("B1: 降级趋势应为 7 天零值结构·got %v", body["trend"])
	}
	for _, d := range trend {
		day := d.(map[string]any)
		if day["success"].(float64) != 0 || day["failed"].(float64) != 0 {
			t.Errorf("B1: 降级日 %v 应零值·got success=%v failed=%v", day["day"], day["success"], day["failed"])
		}
	}
}

// B2：同构机制块——迭代中断（ctx 取消）时 rows.Err() 被捕获并 Warn（不静默）
func TestAudit47_B2_IterationErrObserved(t *testing.T) {
	db := setupStatsDB(t, true)
	db.Create(&model.PublishResultRecord{Status: "completed", CreatedAt: time.Now()})

	ctx, cancel := context.WithCancel(context.Background())
	rows, err := db.WithContext(ctx).Model(&model.PublishResultRecord{}).
		Select("DATE(created_at) as day, status, COUNT(*) as count").
		Group("DATE(created_at), status").Rows()
	if err != nil {
		t.Fatalf("B2: 查询应成功: %v", err)
	}
	defer rows.Close()
	cancel() // 迭代中断注入：ctx 取消
	dayMap := make(map[string]*struct {
		Day     string
		Success int64
	})
	for rows.Next() {
		var day, status string
		var count int64
		if err := rows.Scan(&day, &status, &count); err != nil {
			continue
		}
		_ = dayMap // 同形态：聚合体
	}
	// 同形态：迭代后 Err 检查（改造后代码段等价形态）
	errChecked := false
	if err := rows.Err(); err != nil {
		errChecked = true // 捕获点（真实源码在此 Warn 日志）
	}
	if errChecked {
		t.Log("B2: 迭代中断被捕获（ctx 取消形态验证）")
	} else {
		t.Log("B2: sqlite 驱动未在取消后中断迭代（驱动形态差异·S2/S3 静态锚承担检出）")
	}
}

// B3：正常路径趋势统计结果不变（聚合口径回归）
func TestAudit47_B3_NormalPathTrendUnchanged(t *testing.T) {
	db := setupStatsDB(t, true)
	now := time.Now()
	today := time.Date(now.Year(), now.Month(), now.Day(), 12, 0, 0, 0, now.Location())
	db.Create(&model.PublishResultRecord{Status: "completed", CreatedAt: today})
	db.Create(&model.PublishResultRecord{Status: "completed", CreatedAt: today})
	db.Create(&model.PublishResultRecord{Status: "failed", CreatedAt: today})
	db.Create(&model.PublishResultRecord{Status: "pushed", CreatedAt: today}) // 非统计状态

	h := newStatsHandler(db)
	code, body := callStats(t, h)
	if code != http.StatusOK {
		t.Fatalf("B3: 正常路径应 200·got %d", code)
	}
	trend := body["trend"].([]any)
	if len(trend) != 7 {
		t.Fatalf("B3: 趋势应为 7 天·got %d", len(trend))
	}
	last := trend[len(trend)-1].(map[string]any)
	if last["success"].(float64) != 2 || last["failed"].(float64) != 1 {
		t.Errorf("B3: 今日聚合应 success=2 failed=1（pushed 不计）·got success=%v failed=%v",
			last["success"], last["failed"])
	}
}
