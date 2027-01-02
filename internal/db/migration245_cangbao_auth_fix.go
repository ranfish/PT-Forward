package db

import (
	"gorm.io/gorm"
)

// migration245 §59.869: 藏宝阁 auth_type 笔误修正（api_key→apikey）。
//
// v0.0.2126 首发笔误：migration244 写 auth_type='api_key'（下划线）——
// 前端 useSiteCredentialFields.ts 判 authType==='apikey'（无下划线·
// 全库约定）→ 凭证弹窗 API Key 输入框不显示。
//
// v0.0.2127 改了 migration244 的 SQL 但版本号 244 已被追踪为已执行
// ——不会重跑——DB 里的笔误值永远留着。本 migration（245）补修。
func init() {
	RegisterMigration(245, "cangbao_auth_type_fix", func(gormDB *gorm.DB) error {
		// 幂等：只修正仍是 api_key（下划线）的行
		return gormDB.Exec(`UPDATE sites SET auth_type = 'apikey', updated_at = datetime('now') WHERE domain = 'cangbao.ge' AND auth_type = 'api_key'`).Error
	})
}
