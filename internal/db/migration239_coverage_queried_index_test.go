package db

// §59.832 锚：migration239 coverage 两表 queried_at 索引（存在性+幂等+计划走索引）。
// 装配序前提：AutoMigrate 先跑建表——本测试自建简表模拟存量库形态。

import (
	"strings"
	"testing"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func coverageIndexDB(t *testing.T) *gorm.DB {
	t.Helper()
	gdb, err := gorm.Open(sqlite.Open(t.TempDir()+"/coverage_idx.db"), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	// 存量库形态：两表已在但 queried_at 无索引
	for _, ddl := range []string{
		`CREATE TABLE site_coverage_cache (id INTEGER PRIMARY KEY AUTOINCREMENT, info_hash TEXT, site_name TEXT, queried_at DATETIME NOT NULL, expires_at DATETIME NOT NULL)`,
		`CREATE TABLE coverage_query_state (info_hash TEXT PRIMARY KEY, queried_at DATETIME NOT NULL, expires_at DATETIME NOT NULL)`,
		`CREATE TABLE schema_migrations (id INTEGER PRIMARY KEY AUTOINCREMENT, version INTEGER UNIQUE, name TEXT, applied_at DATETIME)`,
	} {
		if err := gdb.Exec(ddl).Error; err != nil {
			t.Fatalf("ddl: %v", err)
		}
	}
	return gdb
}

func coverageQueriedIndexes(t *testing.T, gdb *gorm.DB) map[string]bool {
	t.Helper()
	out := map[string]bool{}
	for _, tbl := range []string{"site_coverage_cache", "coverage_query_state"} {
		var names []string
		if err := gdb.Raw("SELECT name FROM sqlite_master WHERE type='index' AND tbl_name=?", tbl).Scan(&names).Error; err != nil {
			t.Fatalf("scan indexes of %s: %v", tbl, err)
		}
		for _, n := range names {
			if n == "idx_"+tbl+"_queried_at" {
				out[n] = true
			}
		}
	}
	return out
}

func TestCoverageQueriedIndexMigration239(t *testing.T) {
	gdb := coverageIndexDB(t)
	if err := runM(gdb, 239); err != nil {
		t.Fatalf("migration239: %v", err)
	}
	// ① 两索引建出（命名与 model tag/AutoMigrate 同名收敛）
	got := coverageQueriedIndexes(t, gdb)
	if !got["idx_site_coverage_cache_queried_at"] {
		t.Errorf("① site_coverage_cache.queried_at 索引未建: %v", got)
	}
	if !got["idx_coverage_query_state_queried_at"] {
		t.Errorf("① coverage_query_state.queried_at 索引未建: %v", got)
	}

	// ② 幂等：重跑零变化
	if err := runM(gdb, 239); err != nil {
		t.Fatalf("② 重跑: %v", err)
	}
	got2 := coverageQueriedIndexes(t, gdb)
	if len(got2) != 2 {
		t.Errorf("② 幂等后索引数应仍为 2，实 %v", got2)
	}

	// ③ 索引后清理谓词走索引（EXPLAIN 计划含 USING INDEX——不再裸全表 SCAN）
	for _, q := range []struct {
		sql, tbl string
	}{
		{`EXPLAIN QUERY PLAN DELETE FROM site_coverage_cache WHERE queried_at < '2026-01-01'`, "site_coverage_cache"},
		{`EXPLAIN QUERY PLAN DELETE FROM coverage_query_state WHERE queried_at < '2026-01-01'`, "coverage_query_state"},
	} {
		var plans []struct {
			ID      int
			Parent  int
			NotUsed int
			Detail  string
		}
		if err := gdb.Raw(q.sql).Scan(&plans).Error; err != nil {
			t.Fatalf("explain %s: %v", q.tbl, err)
		}
		joined := ""
		for _, p := range plans {
			joined += p.Detail + " "
		}
		if !strings.Contains(joined, "USING INDEX") {
			t.Errorf("③ %s 清理谓词计划未走索引: %q", q.tbl, joined)
		}
	}
}
