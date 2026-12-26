package model

import (
	"sync"
	"testing"

	"gorm.io/gorm/schema"
)

// TestCoverageQueryStateColumns §59.809 锚: 清理 SQL 列名与模型列同步性
// 防线——main.go 数据清理 cron 的 Where("queried_at < ?") 引用模型真实列
// （原 created_at 幽灵列事故：模型无字段→每日 03:30 no such column 空转）。
// gorm schema 解析模型列集，断言清理谓词所用列在场。
func TestCoverageQueryStateColumns(t *testing.T) {
	s, err := schema.Parse(&CoverageQueryState{}, &sync.Map{}, schema.NamingStrategy{})
	if err != nil {
		t.Fatalf("parse schema: %v", err)
	}
	cols := map[string]bool{}
	for _, f := range s.Fields {
		cols[f.DBName] = true
	}
	// 数据清理谓词列（§59.809 修复后形态）
	for _, col := range []string{"queried_at", "info_hash", "expires_at"} {
		if !cols[col] {
			t.Errorf("清理/清理相邻列 %q 不在模型列集 %v——SQL 与模型脱节", col, cols)
		}
	}
	// 幽灵列反锚：created_at 曾是事故列（模型从未有过）
	if cols["created_at"] {
		t.Errorf("created_at 出现在列集——与 §59.809 事故记录矛盾，需复核清理 SQL")
	}
}
