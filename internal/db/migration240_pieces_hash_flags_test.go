package db

// §59.834 锚：migration240 四站 flag 补标（只升目标站 + 幂等 + 空站点无副作用）。

import (
	"testing"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/ranfish/pt-forward/internal/model"
)

func TestPiecesHashFlagFourSitesMigration240(t *testing.T) {
	gdb, err := gorm.Open(sqlite.Open(t.TempDir()+"/m240.db"), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := gdb.AutoMigrate(&model.Site{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	seed := []model.Site{
		{Name: "修道院", Domain: "xdypt.vip", Framework: "nexusphp", SupportsPiecesHashAPI: false},
		{Name: "樱花", Domain: "pt.yinghuapt.top", Framework: "nexusphp", SupportsPiecesHashAPI: false},
		{Name: "萝莉", Domain: "mua.xloli.cc", Framework: "nexusphp", SupportsPiecesHashAPI: false},
		{Name: "野马", Domain: "www.yemapt.org", Framework: "yemapt", SupportsPiecesHashAPI: false},
		{Name: "对照站", Domain: "other.example", Framework: "nexusphp", SupportsPiecesHashAPI: false},
	}
	for i := range seed {
		if err := gdb.Create(&seed[i]).Error; err != nil {
			t.Fatalf("create %s: %v", seed[i].Name, err)
		}
	}

	// ① 空态：目标域不存在时不报错（migration 对空库幂等）
	empty, err := gorm.Open(sqlite.Open(t.TempDir()+"/m240_empty.db"), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open empty: %v", err)
	}
	if err := empty.AutoMigrate(&model.Site{}); err != nil {
		t.Fatalf("migrate empty: %v", err)
	}
	if err := runM(empty, 240); err != nil {
		t.Fatalf("① 空站点报错: %v", err)
	}

	if err := runM(gdb, 240); err != nil {
		t.Fatalf("② migration240: %v", err)
	}
	for _, d := range piecesHashFlagFixDomains {
		var s model.Site
		if err := gdb.Where("domain = ?", d).First(&s).Error; err != nil {
			t.Fatalf("reload %s: %v", d, err)
		}
		if !s.SupportsPiecesHashAPI {
			t.Errorf("② %s 未补标 true", d)
		}
	}
	var other model.Site
	if err := gdb.Where("domain = ?", "other.example").First(&other).Error; err != nil {
		t.Fatalf("reload other: %v", err)
	}
	if other.SupportsPiecesHashAPI {
		t.Errorf("② 对照站不应被改 true")
	}

	// ③ 幂等：重跑零变化
	if err := runM(gdb, 240); err != nil {
		t.Fatalf("③ 重跑: %v", err)
	}
	var cnt int64
	if err := gdb.Model(&model.Site{}).Where("supports_pieces_hash_api = ?", true).Count(&cnt).Error; err != nil {
		t.Fatalf("count: %v", err)
	}
	if cnt != 4 {
		t.Errorf("③ 幂等后 true 数应为 4，实 %d", cnt)
	}
}
