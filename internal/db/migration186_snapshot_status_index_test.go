package db

import (
	"testing"

	"github.com/ranfish/pt-forward/internal/model"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func indexColumns186(t *testing.T, gormDB *gorm.DB, idx string) []string {
	t.Helper()
	var cols []struct{ Name string }
	if err := gormDB.Raw("SELECT name FROM pragma_index_info('" + idx + "')").Scan(&cols).Error; err != nil {
		t.Fatalf("读索引形态 %s: %v", idx, err)
	}
	got := make([]string, 0, len(cols))
	for _, c := range cols {
		got = append(got, c.Name)
	}
	return got
}

// 锚D（§59.599 刀3）: migration186 幂等重建——存量废件 (status×3) →
// 正确复合 (client_uid, save_path, status)·双跑不炸不改形。
//
// 模拟路径：AutoMigrate（修后 tag 建正确件）→ 手动替换为 v0.0.1686 废件
// 形态（真实存量环境实态——22/29 双库 PRAGMA 实锤）→ 跑 186 → 断言
// 收敛正确形态 → 再跑（幂等）→ 不炸不改形。
func TestMigration186_SnapshotStatusIndexFix(t *testing.T) {
	gormDB, err := gorm.Open(sqlite.Open("file:mig186_test?mode=memory&cache=shared"), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	if err := model.AutoMigrate(gormDB); err != nil {
		t.Fatal(err)
	}

	// 模拟 v0.0.1686 存量废件（SQLite 允许重复列索引——22/29 实库同形态）
	if err := gormDB.Exec("DROP INDEX IF EXISTS idx_snapshots_status").Error; err != nil {
		t.Fatal(err)
	}
	if err := gormDB.Exec("CREATE INDEX idx_snapshots_status ON torrent_snapshots(status, status, status)").Error; err != nil {
		t.Fatalf("造废件索引: %v", err)
	}
	if got := indexColumns186(t, gormDB, "idx_snapshots_status"); len(got) != 3 || got[0] != "status" {
		t.Fatalf("前置失败: 废件形态未造成: %v", got)
	}

	// 跑 186（registeredMigrations 直取——migration_test.go 同款模式）
	run186 := func() {
		for _, m := range registeredMigrations {
			if m.Version == 186 {
				if err := m.Up(gormDB); err != nil {
					t.Fatalf("migration186 up: %v", err)
				}
			}
		}
	}
	run186()
	want := []string{"client_uid", "save_path", "status"}
	got := indexColumns186(t, gormDB, "idx_snapshots_status")
	if len(got) != 3 || got[0] != want[0] || got[1] != want[1] || got[2] != want[2] {
		t.Fatalf("锚D: 修后形态应 %v·实=%v", want, got)
	}

	// 幂等：再跑一遍不炸不改形
	run186()
	got = indexColumns186(t, gormDB, "idx_snapshots_status")
	if len(got) != 3 || got[0] != want[0] || got[1] != want[1] || got[2] != want[2] {
		t.Fatalf("锚D: 二次跑后形态漂移: %v", got)
	}
}
