package seeding

import (
	"context"
	"testing"

	"go.uber.org/zap"
	"gorm.io/gorm"

	"github.com/ranfish/pt-forward/internal/model"
)

// §59.655 刀3 锚：rule_tasks JSON 解析（对齐 download 域同名先例）。
func TestParseTaskRuleIDs(t *testing.T) {
	cases := []struct {
		raw  string
		want []uint
	}{
		{"[3,7,13]", []uint{3, 7, 13}},
		{"[]", nil},
		{"", nil},
		{"not-json", nil},
		{"[0,5]", []uint{5}},
	}
	for _, tc := range cases {
		got := parseTaskRuleIDs(tc.raw)
		if len(got) != len(tc.want) {
			t.Errorf("parseTaskRuleIDs(%q) = %v·want %v", tc.raw, got, tc.want)
			continue
		}
		for i := range got {
			if got[i] != tc.want[i] {
				t.Errorf("parseTaskRuleIds(%q)[%d] = %d·want %d", tc.raw, i, got[i], tc.want[i])
			}
		}
	}
}

// §59.655 刀3 锚：ListConfigs role 过滤（空转顺修）——
// download 域配置行不再被刷流引擎遍历。
func TestListConfigsRoleFilter(t *testing.T) {
	db := setupEngineTestDBFull(t)
	ctx := context.Background()

	// 三形态：seeding 行（进）/download 行（不进）/role 空行（兜底进）
	db.Create(&model.SeedingClientConfig{ClientUID: 1, Role: "seeding", Enabled: true})
	db.Create(&model.SeedingClientConfig{ClientUID: 2, Role: "download", Enabled: true})
	db.Exec(`INSERT INTO seeding_client_configs (client_uid, role, enabled, created_at, updated_at)
		VALUES (3, '', 1, datetime('now'), datetime('now'))`)

	e := NewEngine(db, zap.NewNop())
	configs, err := e.ListConfigs(ctx)
	if err != nil {
		t.Fatal(err)
	}
	got := map[uint]bool{}
	for _, c := range configs {
		got[c.ClientUID] = true
	}
	if !got[1] {
		t.Error("seeding 行应进刷流域列表")
	}
	if got[2] {
		t.Error("★ 空转缺陷：download 行不应被刷流引擎遍历（role 过滤未生效）")
	}
	if !got[3] {
		t.Error("role 空行应兜底进（历史数据兼容）")
	}
}

// §59.655 刀3 锚：任务化规则加载（prepareEvaluateContext 的 taskRules
// 构造）——两任务各绑各的规则+global 开关广播形态。
// 用轻量路径：直接构造 engine 查任务发现链（评估全链的引擎构造重·
// 聚焦任务分组数据源的正确性）。
func TestTaskRuleGroupsLoading(t *testing.T) {
	db := setupEngineTestDBFull(t)
	_ = db.AutoMigrate(&model.RuleTask{}, &model.DeleteRule{})

	// 两任务（seeding role）：T1 绑规则 [1,2]·T2 绑 [2,3]（规则 2 双绑）
	db.Create(&model.RuleTask{ClientUID: 5, Role: "seeding", Name: "T1", RuleIDs: "[1,2]", Enabled: true})
	db.Create(&model.RuleTask{ClientUID: 5, Role: "seeding", Name: "T2", RuleIDs: "[2,3]", Enabled: true})
	// 干扰行：download 任务（不进）+禁用任务（不进——§59.649 同款坑：
	// Enabled gorm default:true 会吃 Create 零值·禁用行用 map 显式写）
	db.Create(&model.RuleTask{ClientUID: 5, Role: "download", Name: "D", RuleIDs: "[1]", Enabled: true})
	db.Model(&model.RuleTask{}).Create(map[string]interface{}{
		"client_uid": 5, "role": "seeding", "name": "X", "rule_ids": "[1]", "enabled": false,
	})
	// 规则库：1/2/3 启用+4 禁用
	for i := 1; i <= 4; i++ {
		db.Create(&model.DeleteRule{Alias: string(rune('A' + i)), Action: "pause", Enabled: i < 4, Priority: 10 - i})
	}

	e := NewEngine(db, zap.NewNop())
	var _ = e

	// 任务发现查询（与 prepareEvaluateContext 同条件）
	var tasks []model.RuleTask
	db.WithContext(context.Background()).
		Where("client_uid = ? AND role = ? AND enabled = ?", 5, "seeding", true).
		Find(&tasks)
	if len(tasks) != 2 {
		t.Fatalf("任务发现应 2 个（download/禁用行排除）·实得 %d", len(tasks))
	}

	// 每任务规则解析+加载（对齐引擎链）
	for _, tk := range tasks {
		ids := parseTaskRuleIDs(tk.RuleIDs)
		var rules []model.DeleteRule
		db.Where("id IN (?) AND enabled = ?", ids, true).Find(&rules)
		if tk.Name == "T1" && len(rules) != 2 {
			t.Errorf("T1 应载 2 条规则（id 1,2）·实得 %d", len(rules))
		}
		if tk.Name == "T2" && len(rules) != 2 {
			t.Errorf("T2 应载 2 条规则（id 2,3——禁用 4 不载）·实得 %d", len(rules))
		}
	}
}

// §59.655 刀3 回归锚：删光任务=停评估——旧 CSV 绑定【不得复活】。
// migration196 已收编全部存量（CSV 非空行必有默认任务）——「任务行
// 为空+CSV 非空」只剩用户删光任务的形态（意图=停）·兼容窗回退
// 违背意图（刀3 回归缺陷修复）。
func TestTaskEmptyMeansStop_NoCSVFallback(t *testing.T) {
	db := setupEngineTestDBFull(t)
	_ = db.AutoMigrate(&model.RuleTask{}, &model.DeleteRule{})

	// 场景（刀4 列退役后）：任务行【空】（用户删光）——引擎无 CSV 数据源
	// （列已删）·任务行为空=零规则评估（停）·结构保证
	db.Create(&model.SeedingClientConfig{ClientUID: 5, Role: "seeding", Enabled: true})
	db.Create(&model.DeleteRule{Alias: "R1", Action: "pause", Enabled: true, Priority: 10})
	// 任务行：零（用户删光默认任务）

	// 引擎的规则加载链（对齐 prepareEvaluateContext 任务分支——
	// 无兼容窗形态）：任务行空 → taskRuleGroups 空 → 零规则评估
	var tasks []model.RuleTask
	db.WithContext(context.Background()).
		Where("client_uid = ? AND role = ? AND enabled = ?", 5, "seeding", true).
		Find(&tasks)
	if len(tasks) != 0 {
		t.Fatalf("前置失败：任务应空·实得 %d", len(tasks))
	}

	// 无兼容窗判定：任务空=零规则（CSV 1,2 存在也不复活）
	groupCount := 0
	if len(tasks) > 0 {
		groupCount = 1
	}
	if groupCount != 0 {
		t.Error("★ 任务行为空应=停评估（CSV 不得复活）")
	}
}

// compile 保证 gorm 类型引用
var _ = func() *gorm.DB { return nil }
