package api

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/ranfish/pt-forward/internal/model"
	"go.uber.org/zap"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	glogger "gorm.io/gorm/logger"
)

// §59.652 配置层动作校验：手动专用拒绝+必填参数提醒（显性失败语义）。
func TestValidateRuleActionConfig(t *testing.T) {
	cases := []struct {
		name    string
		action  string
		params  string
		wantErr bool
	}{
		{"recheck 拦截", "recheck", "", true},
		{"set_save_path 拦截", "set_save_path", `{"save_path":"/x"}`, true},
		{"set_category 空参数", "set_category", "", true},
		{"set_category 空串", "set_category", `{"category":""}`, true},
		{"set_category 有效", "set_category", `{"category":"catA"}`, false},
		{"set_tags 空参数", "set_tags", "", true},
		{"set_tags 空数组", "set_tags", `{"tags":[]}`, true},
		{"set_tags 有效", "set_tags", `{"tags":["t1"]}`, false},
		{"delete 不校验", "delete", "", false},
		{"pause 不校验", "pause", "", false},
		{"reannounce 不校验", "reannounce", "", false},
		{"bad json", "set_category", "{not-json", true},
	}
	for _, tc := range cases {
		err := validateRuleActionConfig(tc.action, tc.params)
		if (err != nil) != tc.wantErr {
			t.Errorf("%s: action=%s params=%q err=%v wantErr=%v", tc.name, tc.action, tc.params, err, tc.wantErr)
		}
	}
}

// §59.652 附：CSV 数值精确剥离（删除规则→绑定剥离的防误伤锚）。
func TestRemoveRuleIDFromCSV(t *testing.T) {
	cases := []struct {
		name   string
		csv    string
		ruleID uint
		want   string
		hit    bool
	}{
		{"中位剥离", "1,2,3", 2, "1,3", true},
		{"独占剥离", "2", 2, "", true},
		{"头位剥离", "3,1,2", 3, "1,2", true},
		{"相似数字不误伤", "1,13,3,30,23", 3, "1,13,30,23", true},
		{"非命中零改动", "1,13,30", 3, "1,13,30", false},
		{"空绑定", "", 3, "", false},
		{"脏数据保留", "1,x2,3", 3, "1,x2", true},
		{"带空格容错", "1, 2 ,3", 2, "1,3", true},
	}
	for _, tc := range cases {
		got, hit := removeRuleIDFromCSV(tc.csv, tc.ruleID)
		if got != tc.want || hit != tc.hit {
			t.Errorf("%s: csv=%q ruleID=%d got=%q hit=%v want=%q hit=%v",
				tc.name, tc.csv, tc.ruleID, got, hit, tc.want, tc.hit)
		}
	}
}

// §59.652 附：handleDelete 端到端——删除规则后绑定引用被剥离（悬空 id 零残留）。
func TestHandleDeleteStripsBindings(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(t.TempDir()+"/dr.db"), &gorm.Config{
		Logger: glogger.Default.LogMode(glogger.Silent),
	})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := db.AutoMigrate(&model.DeleteRule{}, &model.SeedingClientConfig{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	// 规则 id=3 + 两域绑定行（download 域 PT0='1,2,3'·seeding 域 QB='3'）
	rule := &model.DeleteRule{Alias: "t3", Action: "pause", Enabled: true}
	if err := db.Create(rule).Error; err != nil {
		t.Fatalf("create rule: %v", err)
	}
	// 绑定 CSV 引用动态 rule.ID（新库自增 id=1——CSV 写 "1"）
	ridCSV := fmt.Sprintf("%d", rule.ID)
	cfgs := []model.SeedingClientConfig{
		{ClientUID: 2, Role: "download", DeleteRuleIDs: "2," + ridCSV + ",5", Enabled: true},
		{ClientUID: 1, Role: "seeding", DeleteRuleIDs: ridCSV, Enabled: true},
		{ClientUID: 3, Role: "download", DeleteRuleIDs: "2,5", Enabled: true}, // 无关行（零改动）
	}
	for i := range cfgs {
		if err := db.Create(&cfgs[i]).Error; err != nil {
			t.Fatalf("create config: %v", err)
		}
	}

	h := NewDeleteRuleHandler(db, zap.NewNop(), nil)
	req := httptest.NewRequest(http.MethodDelete,
		fmt.Sprintf("/api/v1/seeding/delete-rules/%d", rule.ID), nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("delete status=%d body=%s", rec.Code, rec.Body.String())
	}

	var after []model.SeedingClientConfig
	db.Order("client_uid").Find(&after)
	want := map[uint]string{1: "", 2: "2,5", 3: "2,5"} // 按 ClientUID 断言（剥离后悬空零残留）
	for _, c := range after {
		if c.DeleteRuleIDs != want[c.ClientUID] {
			t.Errorf("client %d 绑定=%q want=%q（悬空剥离失败）", c.ClientUID, c.DeleteRuleIDs, want[c.ClientUID])
		}
	}
	var cnt int64
	db.Model(&model.DeleteRule{}).Count(&cnt)
	if cnt != 0 {
		t.Errorf("规则未删: cnt=%d", cnt)
	}
}
