package db

import (
	"testing"

	"github.com/ranfish/pt-forward/internal/model"
	"go.uber.org/zap"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// 锚E（§59.601 刀2）: migration187 重物化——物化三列全清空（行级错值
// 全量重算由 backfill 接管）·幂等双跑不炸。243 案形态：v0.0.1686-1690
// 间落库的行级物化值（同簇行各异——主种 reviewed·幸存辅种行 unfetched）
// 经 187 清空→启动 backfill（count 驱动+键集分页）全量重算为簇聚合值。
//
// 过渡期语义：清空后空值行走列表兜底（现场 classify=簇聚合 meta）——
// 恰好是旧行为正确值·零错误窗口。
func TestMigration187_ReclusterMaterialization(t *testing.T) {
	gormDB, err := gorm.Open(sqlite.Open("file:mig187_test?mode=memory&cache=shared"), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	if err := model.AutoMigrate(gormDB); err != nil {
		t.Fatal(err)
	}

	// 模拟 v0.0.1690 存量：同簇两行（行级物化值各异——243 案实态）
	row := model.TorrentSnapshot{
		Hash: "mig187a", Name: "Mig 187 Test 2020", ClientUID: 1, SavePath: "/data",
		Progress: 1.0, Status: "reviewed", GroupName: "GRP",
	}
	if err := gormDB.Create(&row).Error; err != nil {
		t.Fatal(err)
	}
	sib := model.TorrentSnapshot{
		Hash: "mig187b", Name: "Mig 187 Test 2020", ClientUID: 1, SavePath: "/data",
		Progress: 1.0, Status: "unfetched",
	}
	if err := gormDB.Create(&sib).Error; err != nil {
		t.Fatal(err)
	}

	// 跑 187（经 migration runner 同链）
	if err := RunMigrations(gormDB, zap.NewNop()); err != nil {
		t.Fatalf("migration187 执行失败: %v", err)
	}

	// 断言：三列全清空（backfill 接管重算）
	var statuses []string
	if err := gormDB.Model(&model.TorrentSnapshot{}).
		Where("status != '' OR group_name != '' OR no_transfer_until IS NOT NULL").
		Pluck("status", &statuses).Error; err != nil {
		t.Fatal(err)
	}
	if len(statuses) != 0 {
		t.Fatalf("锚E: 物化三列应全清空（残留 %d 行）", len(statuses))
	}

	// 幂等双跑：不炸（migration 单次执行·schema_migrations 已记）
	if err := RunMigrations(gormDB, zap.NewNop()); err != nil {
		t.Fatalf("锚E: 双跑不炸失败: %v", err)
	}
}
