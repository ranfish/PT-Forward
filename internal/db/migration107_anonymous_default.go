package db

import (
	"gorm.io/gorm"
)

// migration107 §59.422 附二（已收编 §59.640·v0.0.1794）: 原语义「三站
// anonymous 刷 true」随匿名默认反转定案失效——§59.640 用户定案：匿名
// 默认=全系统 false（系统默认匹配最保守用户起点·低等级新用户不被高等级
// 开发者采集的配置代决）。
//
// 老用户保护：本 migration 已在所有存量环境 applied（schema_migrations
// 有记录永不重跑）——body 收编为 no-op 对存量零影响；fresh install 三站
// 从 65/68/106 模板拿到 anonymous:false（§59.640 件①）。
//
// 历史背景（§59.422 附二·已废定案）：当时刷 true 的三站成因（五二/财神
// refresh 丢键·麒麟误移除）已在 65/68/106 源码补齐 anonymous:false——
// 本 migration 的修复使命已由模板层承接。
func init() {
	RegisterMigration(107, "anonymous_default_true", func(gormDB *gorm.DB) error {
		_ = gormDB
		return nil
	})
}
