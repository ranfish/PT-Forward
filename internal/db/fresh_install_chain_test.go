package db_test

// TestFreshInstallChain §59.379: 新装链配置交付回归（CI 固化——新装即拿到从约定变机制）。
//
// 背景：§59.378 发现新装链缺口（RunMigrations 先于 seed——sites 表数据类
// migration 全 miss 却记录已执行→publish_form_config 永远空），修正后
// RunMigrations 挪至 seed 之后。本测试固化修正后的完整新装序列：
//
//	AutoMigrate → seed 全链（SeedSites/FieldMappings/GroupMappings/...）→ RunMigrations
//
// 核心断言：**所有 publish_supported=true 的已适配站，新装环境必须拿到
// 非空 publish_form_config**——未来新增适配站（开闸+form_config migration）
// 或新增配置类 migration 时，若破坏新装交付链（时序回退/漏分发/依赖错误
// 假设），本测试即红。
//
// 放 package db_test（外部测试包）：db→site 存在依赖（site 引 db），
// 同包测试引 site 会 import cycle——外部测试包合法引用依赖被测包的包。

import (
	"path/filepath"
	"testing"

	"github.com/ranfish/pt-forward/internal/db"
	"github.com/ranfish/pt-forward/internal/model"
	"github.com/ranfish/pt-forward/internal/site"

	"go.uber.org/zap"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"
)

func TestFreshInstallChain(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "fresh_install.db")
	gdb, err := gorm.Open(sqlite.Open(dbPath+"?_journal_mode=WAL&_busy_timeout=5000"), &gorm.Config{
		Logger: gormlogger.Discard,
	})
	if err != nil {
		t.Fatalf("open temp db: %v", err)
	}
	log, _ := zap.NewProduction()

	// ① AutoMigrate（= main 启动序列第一步）
	if err := model.AutoMigrate(gdb); err != nil {
		t.Fatalf("AutoMigrate: %v", err)
	}

	// ② seed 全链（= main seed goroutine 完整序列——RunMigrations 之前）
	if err := site.SeedSites(gdb); err != nil {
		t.Fatalf("SeedSites: %v", err)
	}
	if err := site.SyncSiteTemplates(gdb); err != nil {
		t.Fatalf("SyncSiteTemplates: %v", err)
	}
	if err := site.SeedFieldMappings(gdb); err != nil {
		t.Fatalf("SeedFieldMappings: %v", err)
	}
	if err := site.SeedExclusions(gdb); err != nil {
		t.Fatalf("SeedExclusions: %v", err)
	}
	if err := site.SeedFormFieldOverrides(gdb); err != nil {
		t.Fatalf("SeedFormFieldOverrides: %v", err)
	}
	if err := site.SeedGroupMappings(gdb); err != nil {
		t.Fatalf("SeedGroupMappings: %v", err)
	}

	// ③ RunMigrations（= §59.378 修正后位置——seed 之后）
	if err := db.RunMigrations(gdb, log); err != nil {
		t.Fatalf("RunMigrations: %v", err)
	}

	// ④ 断言一：所有 publish_supported 站拿到非空发布配置
	for _, supp := range site.ListSupportedSites() {
		if !supp.PublishSupported {
			continue
		}
		var s model.Site
		if err := gdb.Where("domain = ?", supp.Domain).First(&s).Error; err != nil {
			t.Errorf("已适配站 %s(%s) 新装链站行缺失: %v", supp.NameCN, supp.Domain, err)
			continue
		}
		if s.PublishFormConfig == "" {
			t.Errorf("已适配站 %s(%s) 新装链 publish_form_config 为空——配置交付断裂（检查该站 form_config migration 是否存在/是否依赖 seed 先行）", supp.NameCN, supp.Domain)
			continue
		}
		// §59.640 匿名发布=全系统默认关闭（用户定案·C 方案反转）。系统默认
		// 匹配「最保守的用户起点」——低等级新用户不因高等级开发者采集的配置
		// 被代决匿名。有 uplver 字段（匿名能力）的站 anonymous 必须默认
		// false——未来新站漏配或 refresh 写 true 即 CI 红（防线锚同族：
		// 65/68 refresh 丢键实证·§59.421 布尔重置同族）。
		cfg := model.ParseFormConfig(s.PublishFormConfig)
		if cfg != nil && cfg.FormFields != nil {
			if _, hasUplver := cfg.FormFields["uplver"]; hasUplver && cfg.Anonymous {
				t.Errorf("已适配站 %s(%s) 有 uplver 字段但 anonymous 默认 true——违反全系统匿名默认关闭定案（§59.640 C 方案；检查该站 form_config/refresh migration 是否携带 anonymous:true）", supp.NameCN, supp.Domain)
			}
		}
	}

	// ④-b 断言一b：piggo 契约必填文本域在场（§59.541 首颗实战 422 案）。
	// form_fields 缺域=文本域断链同族第二例（176 description 空键 →
	// 177 small_descr 422）：setForm 守卫按域跳过 → pubReq 文本恒空 →
	// 站方必填校验拒收。契约必填文本域必须在 form_fields 配域——缺即红。
	{
		var piggo model.Site
		if err := gdb.Where("domain = ?", "piggo.me").First(&piggo).Error; err != nil {
			t.Fatalf("piggo 站行缺失: %v", err)
		}
		pcfg := model.ParseFormConfig(piggo.PublishFormConfig)
		if pcfg == nil || pcfg.FormFields == nil {
			t.Fatalf("piggo form_config 解析失败")
		}
		for _, domain := range []string{"small_descr", "description", "technical_info"} {
			if v, ok := pcfg.FormFields[domain]; !ok || v == "" {
				t.Errorf("piggo form_fields 缺 %s 域——契约必填文本域断链（422/空键同族·检查 174/177 配置链）", domain)
			}
		}
	}

	// ⑤ 断言二：采集侧资产（site_field_mappings）非空
	var fmCount int64
	gdb.Model(&model.SiteFieldMapping{}).Count(&fmCount)
	if fmCount == 0 {
		t.Error("新装链 site_field_mappings 为空——采集侧表单资产未随 seed 分发")
	}

	// ⑥ 断言三：官组映射资产非空
	var gmCount int64
	gdb.Model(&model.ReleaseGroupMapping{}).Count(&gmCount)
	if gmCount == 0 {
		t.Error("新装链 release_group_mappings 为空——官组映射资产未随 seed 分发")
	}

	// ⑦ 断言四：RunMigrations 幂等（二跑零副作用——重启等价）
	if err := db.RunMigrations(gdb, log); err != nil {
		t.Fatalf("RunMigrations 二跑（幂等性）: %v", err)
	}
	var cfgAfter string
	gdb.Model(&model.Site{}).Where("domain = ?", "52pt.site").Pluck("publish_form_config", &cfgAfter)
	if cfgAfter == "" {
		t.Error("幂等二跑后配置丢失")
	}
}
