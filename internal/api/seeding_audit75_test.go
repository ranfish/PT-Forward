package api

// §59.673 锚：审计 75 篇（业务链14-刷流做种管理与下载规则）——V-01 写链路+
// 审计补齐 / V-02 白名单+delete_num+删除 404 / V-03 pause/resume/dryrun 审计 /
// V-04 测试审计+频控定性 / V-05 生效契约文档定性（§59.670 刀3 架构）。

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	audit "github.com/ranfish/pt-forward/internal/audit"
	"github.com/ranfish/pt-forward/internal/model"
	"github.com/ranfish/pt-forward/internal/seeding"

	"go.uber.org/zap"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"
)

func newSD75Env(t *testing.T) (*gorm.DB, *httptest.Server, *httptest.Server, func()) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(t.TempDir()+"/sd75.db"), &gorm.Config{
		Logger: gormlogger.Discard,
	})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := model.AutoMigrate(db); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	engine := seeding.NewEngine(db, zap.NewNop())
	sh := NewSeedingHandler(db, zap.NewNop(), engine)
	dh := NewDeleteRuleHandler(db, zap.NewNop(), nil) // clientMgr nil→测试路径跳过实时拉种
	shSrv := httptest.NewServer(http.HandlerFunc(sh.ServeHTTP))
	dhSrv := httptest.NewServer(http.HandlerFunc(dh.ServeHTTP))
	al := audit.NewLogger(db, zap.NewNop())
	audit.SetDefault(al)
	actx, acancel := context.WithCancel(context.Background())
	al.Start(actx)
	flush := func() { acancel(); al.Stop(); shSrv.Close(); dhSrv.Close() }
	return db, shSrv, dhSrv, flush
}

// V-01/V-02/V-03 行为锚：白名单/护栏/404/三审计族落库。
func TestSeedingAudit75_Behavior(t *testing.T) {
	db, shSrv, dhSrv, flush := newSD75Env(t)
	defer flush()

	// ① create 规则 type 非法 → 400
	code, _ := apiCall(t, dhSrv, "POST", "/api/v1/seeding/delete-rules",
		map[string]any{"alias": "t75", "type": "xyz"})
	if code != 400 {
		t.Errorf("① type=xyz 应 400·got %d", code)
	}
	// ② create logic 非法 → 400
	code, _ = apiCall(t, dhSrv, "POST", "/api/v1/seeding/delete-rules",
		map[string]any{"alias": "t75", "logic": "xor"})
	if code != 400 {
		t.Errorf("② logic=xor 应 400·got %d", code)
	}
	// ③ create delete_num 爆表 → 400
	code, _ = apiCall(t, dhSrv, "POST", "/api/v1/seeding/delete-rules",
		map[string]any{"alias": "t75", "delete_num": 99999})
	if code != 400 {
		t.Errorf("③ delete_num=99999 应 400·got %d", code)
	}
	// ④ create 合法 → 200
	code, out := apiCall(t, dhSrv, "POST", "/api/v1/seeding/delete-rules",
		map[string]any{"alias": "t75ok", "action": "pause",
			"conditions": `[{"field":"seeder","operator":"bigger","value":"100"}]`})
	if code != 200 {
		t.Fatalf("④ create 合法 %d: %v", code, out)
	}
	ruleID := out["data"].(map[string]any)["id"].(float64)
	rpath := "/api/v1/seeding/delete-rules/" + apItoa(uint(ruleID))
	// ⑤ update type 非法 → 400
	code, _ = apiCall(t, dhSrv, "PUT", rpath, map[string]any{"type": "bad"})
	if code != 400 {
		t.Errorf("⑤ update type=bad 应 400·got %d", code)
	}
	// ⑥ update delete_num 负数 → 400
	code, _ = apiCall(t, dhSrv, "PUT", rpath, map[string]any{"delete_num": -5})
	if code != 400 {
		t.Errorf("⑥ update delete_num=-5 应 400·got %d", code)
	}
	// ⑦ 规则测试（clientMgr nil → 零扫描）→ 200 + test 审计
	code, _ = apiCall(t, dhSrv, "POST", rpath+"/test", nil)
	if code != 200 {
		t.Fatalf("⑦ test %d", code)
	}
	// ⑧ dryrun（无配置 → evaluated=0）→ 200 + dryrun 审计
	code, _ = apiCall(t, shSrv, "POST", "/api/v1/seeding/dryrun", nil)
	if code != 200 {
		t.Fatalf("⑧ dryrun %d", code)
	}
	// ⑨ pause/resume 记录（造记录 → pause → 审计）
	db.Create(&model.SeedingTorrentRecord{ClientUID: 1, InfoHash: "ih75", SiteName: "s", TorrentID: "1", Status: model.SeedingStatusSeeding})
	recID := uint(0)
	db.Where("info_hash = ?", "ih75").Select("id").Scan(&recID)
	code, _ = apiCall(t, shSrv, "POST", "/api/v1/seeding/records/"+apItoa(recID)+"/pause", nil)
	if code != 200 {
		t.Fatalf("⑨ pause %d", code)
	}
	// ⑩ 删除不存在规则 → 404
	code, _ = apiCall(t, dhSrv, "DELETE", "/api/v1/seeding/delete-rules/99999", nil)
	if code != 404 {
		t.Errorf("⑩ 删除不存在应 404·got %d", code)
	}
	// ⑪ 删除存在 → 200 + 审计（detail=alias）
	code, _ = apiCall(t, dhSrv, "DELETE", rpath, nil)
	if code != 200 {
		t.Fatalf("⑪ 删除存在 %d", code)
	}

	flush()

	// 审计断言：pause/test/dryrun/delete（模块两族）落库
	modActions := map[string]bool{}
	var rows []model.OperationAuditLog
	db.Where("module IN ?", []string{"seeding", "delete_rule"}).Find(&rows)
	for _, r := range rows {
		modActions[r.Module+"/"+r.Action] = true
	}
	for _, want := range []string{"seeding/pause", "seeding/dryrun", "delete_rule/test", "delete_rule/delete"} {
		if !modActions[want] {
			t.Errorf("审计缺 %s（实得 %v）", want, modActions)
		}
	}
	// delete 审计 detail 含 alias（可追溯）
	for _, r := range rows {
		if r.Module == "delete_rule" && r.Action == "delete" && !strings.Contains(r.Detail, "t75ok") {
			t.Errorf("delete 审计 detail 应含 alias·实 %q", r.Detail)
		}
	}
}

// 静态锚：V-01 双路由 writeLimitMW + V-02 白名单双侧 + V-03 三审计形态。
func TestSeedingAudit75_StaticAnchors(t *testing.T) {
	read := func(p string) string {
		b, err := os.ReadFile(p)
		if err != nil {
			t.Fatalf("read %s: %v", p, err)
		}
		return string(b)
	}

	router := read("../../internal/api/router.go")
	if !strings.Contains(router, "seedingHandler := rt.chain(writeLimitMW") {
		t.Error("V-01: seedingHandler 应挂 writeLimitMW")
	}
	if !strings.Contains(router, "deleteRuleHandler := rt.chain(writeLimitMW") {
		t.Error("V-01: deleteRuleHandler 应挂 writeLimitMW")
	}

	records := read("../../internal/api/seeding_handler_records.go")
	if !strings.Contains(records, `auditLog(r, "seeding", "pause"`) || !strings.Contains(records, `auditLog(r, "seeding", "resume"`) {
		t.Error("V-03: pause/resume 应有审计")
	}

	scoring := read("../../internal/api/seeding_handler_scoring.go")
	if !strings.Contains(scoring, `auditLog(r, "seeding", "dryrun"`) {
		t.Error("V-01/V-03: dryrun 应有审计")
	}

	drh := read("../../internal/api/delete_rule_handler.go")
	if !strings.Contains(drh, `auditLog(r, "delete_rule", "test"`) {
		t.Error("V-01/V-04: 规则测试应有审计")
	}
	// V-02：白名单双侧（create+update 各一处 type 校验）
	if strings.Count(drh, `"type 仅支持 normal/expr"`) < 2 {
		t.Error("V-02: type 白名单应双侧（create+update）")
	}
	if strings.Count(drh, "delete_num 超出范围") < 2 {
		t.Error("V-02: delete_num 护栏应双侧")
	}
}
