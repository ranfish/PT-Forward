package model

import (
	"testing"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// §59.631 刀1 锚：模型扩展——ActionParams 列/RuleExecution 表/结构完整性。

func setupRuleExecDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(t.TempDir()+"/rule_exec.db"), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := db.AutoMigrate(&RuleExecution{}, &DeleteRule{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return db
}

// B1：RuleExecution 建表+关键列（执行记录结构完整性）
func TestRuleExecution_TablesAndColumns(t *testing.T) {
	db := setupRuleExecDB(t)
	var n int64
	db.Raw("SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name='rule_executions'").Scan(&n)
	if n != 1 {
		t.Fatal("B1: rule_executions 表未建")
	}
	for _, col := range []string{"rule_id", "rule_alias", "client_uid", "info_hash",
		"torrent_name", "action", "action_params", "result", "reason"} {
		var c int64
		db.Raw("SELECT COUNT(*) FROM pragma_table_info('rule_executions') WHERE name=?", col).Scan(&c)
		if c != 1 {
			t.Errorf("B1: rule_executions 缺列 %s", col)
		}
	}
}

// B2：DeleteRule.ActionParams 列（新动作参数宿主——AutoMigrate 加列）
func TestDeleteRule_ActionParamsColumn(t *testing.T) {
	db := setupRuleExecDB(t)
	var c int64
	db.Raw("SELECT COUNT(*) FROM pragma_table_info('delete_rules') WHERE name='action_params'").Scan(&c)
	if c != 1 {
		t.Fatal("B2: delete_rules 缺 action_params 列（AutoMigrate 未加）")
	}
	// 写读冒烟（JSON 参数）
	r := DeleteRule{Alias: "t", Action: "set_category", ActionParams: `{"category":"my-cat"}`}
	if err := db.Create(&r).Error; err != nil {
		t.Fatalf("B2: 创建失败: %v", err)
	}
	var got DeleteRule
	db.First(&got, r.ID)
	if got.ActionParams != `{"category":"my-cat"}` {
		t.Errorf("B2: ActionParams 读写不一致: %s", got.ActionParams)
	}
}

// B3：执行记录含失败行（0d 周期自愈——多行重试轨迹可见）
func TestRuleExecution_FailRetryRows(t *testing.T) {
	db := setupRuleExecDB(t)
	db.Create(&RuleExecution{RuleID: 1, RuleAlias: "r1", ClientUID: 2, InfoHash: "h1",
		TorrentName: "种子A", Action: "delete", Result: "fail", Reason: "not found"})
	db.Create(&RuleExecution{RuleID: 1, RuleAlias: "r1", ClientUID: 2, InfoHash: "h1",
		TorrentName: "种子A", Action: "delete", Result: "ok"})
	var rows []RuleExecution
	db.Where("info_hash = ?", "h1").Order("id").Find(&rows)
	if len(rows) != 2 {
		t.Fatalf("B3: 重试轨迹应 2 行·got %d", len(rows))
	}
	if rows[0].Result != "fail" || rows[1].Result != "ok" {
		t.Error("B3: 失败→成功轨迹顺序错")
	}
}
