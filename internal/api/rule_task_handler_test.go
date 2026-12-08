package api

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"

	"go.uber.org/zap"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/ranfish/pt-forward/internal/model"
)

// §59.655 刀1 锚：JSON 数组剥离（rule_tasks / AutoPublishTask 共用）。
// 覆盖：命中剥离 / 不命中原样 / 解析失败保守原样 / 剥空成 [] / 多值精确。
func TestRemoveRuleIDFromJSON(t *testing.T) {
	cases := []struct {
		name     string
		raw      string
		ruleID   uint
		wantKept string
		wantHit  bool
	}{
		{"命中剥离", "[3,7,13]", 7, "[3,13]", true},
		{"首值剥离", "[7,13]", 7, "[13]", true},
		{"不命中", "[3,13]", 7, "[3,13]", false},
		{"剥空", "[7]", 7, "[]", true},
		{"解析失败保守", "not-json", 7, "not-json", false},
		{"空串", "", 7, "", false},
		{"多值精确不误伤", "[70,71,7]", 7, "[70,71]", true},
	}
	for _, tc := range cases {
		kept, hit := removeRuleIDFromJSON(tc.raw, tc.ruleID)
		if hit != tc.wantHit || kept != tc.wantKept {
			t.Errorf("[%s] removeRuleIDFromJSON(%q, %d) = (%q, %v)·want (%q, %v)",
				tc.name, tc.raw, tc.ruleID, kept, hit, tc.wantKept, tc.wantHit)
		}
	}
}

// §59.655 刀1 锚：剥离落库链（rule_tasks+auto_publish_tasks 两表）。
func TestStripRuleIDFromRuleTasksAndAutoPublish(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(t.TempDir()+"/strip.db"), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := db.AutoMigrate(&model.RuleTask{}, &model.AutoPublishTask{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	rt := model.RuleTask{ClientUID: 7, Role: "download", Name: "默认任务", RuleIDs: `[3,7,13]`}
	apt := model.AutoPublishTask{ClientUID: 7, SavePath: "/p", Name: "n", RuleIDs: `[7,9]`}
	db.Create(&rt)
	db.Create(&apt)

	h := &DeleteRuleHandler{db: db, logger: zap.NewNop()}
	ctx := context.Background()
	if err := h.stripRuleIDFromRuleTasks(ctx, 7); err != nil {
		t.Fatalf("strip rule_tasks: %v", err)
	}
	if err := h.stripRuleIDFromAutoPublishTasks(ctx, 7); err != nil {
		t.Fatalf("strip auto_publish: %v", err)
	}
	var afterRT model.RuleTask
	db.First(&afterRT, rt.ID)
	if afterRT.RuleIDs != "[3,13]" {
		t.Errorf("rule_tasks 剥离错: %q", afterRT.RuleIDs)
	}
	var afterAPT model.AutoPublishTask
	db.First(&afterAPT, apt.ID)
	if afterAPT.RuleIDs != "[9]" {
		t.Errorf("auto_publish 剥离错: %q", afterAPT.RuleIDs)
	}
}

// §59.655 刀1 锚：任务防呆三查（role 匹配 / client 存在 / name 空）。
func TestRuleTaskValidate(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(t.TempDir()+"/val.db"), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := db.AutoMigrate(&model.ClientConfig{}, &model.RuleTask{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	// 下载器：role=seeding（uid 9）与 role=download（uid 7）
	db.Create(&model.ClientConfig{Name: "QB0", Role: "download"})
	db.Create(&model.ClientConfig{Name: "FL0", Role: "seeding"})
	var qb, fl model.ClientConfig
	db.Where("name = ?", "QB0").First(&qb)
	db.Where("name = ?", "FL0").First(&fl)

	h := &RuleTaskHandler{db: db, logger: zap.NewNop()}
	r := httptest.NewRequest("POST", "/api/v1/rule-tasks", strings.NewReader("{}"))

	// ① name 空
	err = h.validateTask(r, &model.RuleTask{ClientUID: qb.ID, Role: "download", RuleIDs: "[]"})
	if err == nil || !strings.Contains(err.Error(), "任务名") {
		t.Errorf("name 空应拒: %v", err)
	}
	// ② rule_ids 非 JSON
	err = h.validateTask(r, &model.RuleTask{ClientUID: qb.ID, Role: "download", Name: "n", RuleIDs: "3,7"})
	if err == nil || !strings.Contains(err.Error(), "JSON") {
		t.Errorf("rule_ids 非 JSON 应拒: %v", err)
	}
	// ③ client 不存在
	err = h.validateTask(r, &model.RuleTask{ClientUID: 999, Role: "download", Name: "n", RuleIDs: "[]"})
	if err == nil || !strings.Contains(err.Error(), "下载器不存在") {
		t.Errorf("client 不存在应拒: %v", err)
	}
	// ④ role 错配：download 下载器建 seeding 任务
	err = h.validateTask(r, &model.RuleTask{ClientUID: qb.ID, Role: "seeding", Name: "n", RuleIDs: "[]"})
	if err == nil || !strings.Contains(err.Error(), "不匹配") {
		t.Errorf("download 客户端建 seeding 任务应拒: %v", err)
	}
	// ⑤ role 错配：seeding 下载器建 download 任务
	err = h.validateTask(r, &model.RuleTask{ClientUID: fl.ID, Role: "download", Name: "n", RuleIDs: "[]"})
	if err == nil || !strings.Contains(err.Error(), "不匹配") {
		t.Errorf("seeding 客户端建 download 任务应拒: %v", err)
	}
	// ⑥ 正向：匹配组合放行+空值兜底（Role 空→download·Scope 空→managed）
	req := &model.RuleTask{ClientUID: qb.ID, Name: "n", RuleIDs: "[]"}
	if err = h.validateTask(r, req); err != nil {
		t.Errorf("合法任务应过: %v", err)
	}
	if req.Role != "download" || req.Scope != "managed" {
		t.Errorf("空值兜底错: role=%q scope=%q", req.Role, req.Scope)
	}
	// ⑦ 正向：seeding 组合放行
	if err = h.validateTask(r, &model.RuleTask{ClientUID: fl.ID, Role: "seeding", Name: "n", RuleIDs: "[]"}); err != nil {
		t.Errorf("seeding 合法任务应过: %v", err)
	}
}
