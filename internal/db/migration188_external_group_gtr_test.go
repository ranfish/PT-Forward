package db

import (
	"testing"

	"github.com/ranfish/pt-forward/internal/model"
	"go.uber.org/zap"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// 锚F（§59.602 刀·migration188）: GTR 外站组补录——INSERT OR IGNORE 幂等
// （唯一索引 idx_ext_group_name 在·§59.577 附 migration185 三件套交付）
// ·双跑不炸不重。22 实案：Red.to.Kill...-GTR 六站辅种簇 unsupported①
// → 收录后判定走状态流（既有锚 TestClassifySeedStatusExternalGroup
// 「获取后标题外站组」case 锁定判定链——不重复）。
func TestMigration188_ExternalGroupGTR(t *testing.T) {
	gormDB, err := gorm.Open(sqlite.Open("file:mig188_test?mode=memory&cache=shared"), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	if err := model.AutoMigrate(gormDB); err != nil {
		t.Fatal(err)
	}

	if err := RunMigrations(gormDB, zap.NewNop()); err != nil {
		t.Fatalf("migration188 执行失败: %v", err)
	}

	// 断言：GTR 行在（source=manual）
	var g model.ExternalReleaseGroup
	if err := gormDB.Where("group_name = ?", "GTR").First(&g).Error; err != nil {
		t.Fatalf("锚F: GTR 应已收录: %v", err)
	}
	if g.Source != "manual" {
		t.Fatalf("锚F: source 应 manual 实 %q", g.Source)
	}

	// 幂等双跑：不炸不重
	if err := RunMigrations(gormDB, zap.NewNop()); err != nil {
		t.Fatalf("锚F: 双跑不炸失败: %v", err)
	}
	var count int64
	gormDB.Model(&model.ExternalReleaseGroup{}).Where("group_name = ?", "GTR").Count(&count)
	if count != 1 {
		t.Fatalf("锚F: 幂等应恰 1 行实 %d", count)
	}
}
