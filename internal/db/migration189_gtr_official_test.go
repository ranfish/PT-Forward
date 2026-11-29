package db_test

// TestMigration189_GTROfficialGroup §59.602 附（GTR 归属修正·用户实证
// 撤回）：不可说站种子详情页「官方」标签实证（搜索 -GTR 全部结果带
// 官方标签）→ GTR 是不可说官方小组·撤回 188 外站组收录·归官组映射。
//
// 双轨修正：
// ① migration189：DELETE external_release_groups GTR（撤回）
// ② data/sites.json 春天 groups+GTR（权威 seed 源·SeedGroupMappings
//    每次启动幂等建行）
//
// 锚覆盖：模拟 22 实态（预插 GTR 外站行=1693 已跑形态）→ seed 全链建
// 官组行 → RunMigrations 撤回 → 三断言：外站行删/官组行在（site=不可说
// ·is_official）/判定链双向（LookupGroup 命中+LookupExternalGroup miss）。
//
// 放 package db_test（外部测试包）：db→site 依赖·同包测试引 site 会
// import cycle（TestFreshInstallChain 同款先例）。

import (
	"path/filepath"
	"testing"

	"github.com/ranfish/pt-forward/internal/db"
	"github.com/ranfish/pt-forward/internal/model"
	"github.com/ranfish/pt-forward/internal/publish"
	"github.com/ranfish/pt-forward/internal/site"

	"go.uber.org/zap"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"
)

func TestMigration189_GTROfficialGroup(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "gtr_official.db")
	gdb, err := gorm.Open(sqlite.Open(dbPath+"?_journal_mode=WAL&_busy_timeout=5000"), &gorm.Config{
		Logger: gormlogger.Discard,
	})
	if err != nil {
		t.Fatalf("open temp db: %v", err)
	}
	log, _ := zap.NewProduction()

	// ① AutoMigrate
	if err := model.AutoMigrate(gdb); err != nil {
		t.Fatalf("AutoMigrate: %v", err)
	}

	// ② seed 全链（真实 sites.json——GTR 官组行由春天 groups 建）
	if err := site.SeedSites(gdb); err != nil {
		t.Fatalf("SeedSites: %v", err)
	}
	if err := site.SeedGroupMappings(gdb); err != nil {
		t.Fatalf("SeedGroupMappings: %v", err)
	}

	// ③ RunMigrations 全链（=老环境 22 升级路径真实模拟：185 建表 →
	// 188 插 GTR 外站行（已发版历史 migration 链保留）→ 189 撤回删除
	// ——终态=GTR 无外站行·官组行在）
	if err := db.RunMigrations(gdb, log); err != nil {
		t.Fatalf("RunMigrations: %v", err)
	}

	// 断言一：外站行已撤（GTR 不在 external_release_groups）
	var extCount int64
	gdb.Model(&model.ExternalReleaseGroup{}).Where("group_name = ?", "GTR").Count(&extCount)
	if extCount != 0 {
		t.Fatalf("锚G: GTR 外站行应已撤回（残留 %d 行）", extCount)
	}

	// 断言二：官组行在（GTR→不可说·is_official·domain 对齐 CMCT 族形态）
	var gtr model.ReleaseGroupMapping
	if err := gdb.Where("group_name = ?", "GTR").First(&gtr).Error; err != nil {
		t.Fatalf("锚G: GTR 官组行应已建（seed 链断裂）: %v", err)
	}
	if gtr.SiteName != "不可说" || gtr.Domain != "springsunday.net" || !gtr.IsOfficial {
		t.Fatalf("锚G: GTR 官组行形态错（site=%q domain=%q official=%v）", gtr.SiteName, gtr.Domain, gtr.IsOfficial)
	}

	// 断言三：判定链双向（detector 真实构造）
	detector := publish.NewSourceSiteDetector(gdb, zap.NewNop())
	if site := detector.LookupGroup(t.Context(), "GTR"); site != "不可说" {
		t.Fatalf("锚G: LookupGroup('GTR') 应命中不可说实 %q", site)
	}
	if detector.LookupExternalGroup(t.Context(), "GTR") {
		t.Fatal("锚G: LookupExternalGroup('GTR') 应 miss（外站收录已撤）")
	}

	// 幂等：双跑不炸
	if err := db.RunMigrations(gdb, log); err != nil {
		t.Fatalf("锚G: 双跑不炸失败: %v", err)
	}
}
