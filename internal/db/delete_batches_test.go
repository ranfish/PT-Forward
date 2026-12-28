package db

// §59.832 锚：DeleteInBatches 分批 DELETE 单点（全删/部分批终止/小批参数/空态）。

import (
	"context"
	"testing"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func batchDeleteDB(t *testing.T) *gorm.DB {
	t.Helper()
	gdb, err := gorm.Open(sqlite.Open(t.TempDir()+"/batch_delete.db"), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := gdb.Exec(`CREATE TABLE batch_demo (id INTEGER PRIMARY KEY AUTOINCREMENT, val INTEGER, recorded_at DATETIME)`).Error; err != nil {
		t.Fatalf("ddl: %v", err)
	}
	return gdb
}

func seedBatchRows(t *testing.T, gdb *gorm.DB, n int) {
	t.Helper()
	for i := 0; i < n; i += 500 {
		end := i + 500
		if end > n {
			end = n
		}
		values := ""
		for j := i; j < end; j++ {
			if j > i {
				values += ","
			}
			values += "(NULL, 1, '2026-01-01 00:00:00')"
		}
		if err := gdb.Exec("INSERT INTO batch_demo (id, val, recorded_at) VALUES " + values).Error; err != nil {
			t.Fatalf("seed: %v", err)
		}
	}
}

func TestDeleteInBatches(t *testing.T) {
	gdb := batchDeleteDB(t)
	seedBatchRows(t, gdb, 1200) // 2.4 批（batch=500 → 2 满批+1 部分批）

	total, err := DeleteInBatches(context.Background(), gdb, "batch_demo", "val = ?", 500, 1)
	if err != nil {
		t.Fatalf("delete: %v", err)
	}
	if total != 1200 {
		t.Errorf("① 应删 1200 行，实 %d", total)
	}
	var left int64
	gdb.Raw("SELECT count(*) FROM batch_demo").Scan(&left)
	if left != 0 {
		t.Errorf("① 应清空，剩 %d", left)
	}
}

func TestDeleteInBatches_PartialAndIdempotent(t *testing.T) {
	gdb := batchDeleteDB(t)
	seedBatchRows(t, gdb, 700)

	// ① 只删一半（val 条件分流）
	if err := gdb.Exec("UPDATE batch_demo SET val = 2 WHERE id <= 300").Error; err != nil {
		t.Fatalf("update: %v", err)
	}
	total, err := DeleteInBatches(context.Background(), gdb, "batch_demo", "val = ?", 500, 2)
	if err != nil {
		t.Fatalf("partial delete: %v", err)
	}
	if total != 300 {
		t.Errorf("① 部分批应删 300，实 %d", total)
	}

	// ② 幂等：再跑删 0（<batch 终止路径）
	total2, err := DeleteInBatches(context.Background(), gdb, "batch_demo", "val = ?", 500, 2)
	if err != nil || total2 != 0 {
		t.Errorf("② 幂等应删 0，实 %d err=%v", total2, err)
	}

	// ③ 空态：条件无匹配行零删零错
	total3, err := DeleteInBatches(context.Background(), gdb, "batch_demo", "val = ?", 500, 9)
	if err != nil || total3 != 0 {
		t.Errorf("③ 空态应删 0，实 %d err=%v", total3, err)
	}
}

func TestDeleteInBatches_DefaultBatch(t *testing.T) {
	gdb := batchDeleteDB(t)
	seedBatchRows(t, gdb, 10)
	// batch=0 → DefaultDeleteBatch（50000）——10 行一批即完
	total, err := DeleteInBatches(context.Background(), gdb, "batch_demo", "val = ?", 0, 1)
	if err != nil || total != 10 {
		t.Errorf("默认批应删 10，实 %d err=%v", total, err)
	}
}
