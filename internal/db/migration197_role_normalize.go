package db

import (
	"fmt"

	"gorm.io/gorm"
)

// §59.655 刀2 回归补丁 migration197：role 空值历史数据归正。
//
// 案：migration196 的兜底归一 `role != "seeding" → download` 对
// role='' 历史行（加列未回填的存量——仅 29 孤例·生产全干净）产生
// 错误归一：29 的 client 13 是 seeding 客户端（纯刷流环境）·其配置
// 行 role='' 被收编成 role=download 的任务——挂在 seeding 客户端上
// 的孤儿任务（下载域 syncer 跳过 seeding 客户端 → 永不评估）。
//
// 归正规则（按 client role 判定——配置行/任务的域归属跟随客户端）：
//   · client role=seeding → 配置行/rule_tasks 归 seeding
//   · 其余（download/source/reseed/master_reseed…）→ 归 download
//   · client 不存在的悬空行 → 归 download（§59.251 悬空容忍·保守）
//
// 幂等：归一后 role 非空·重跑零命中。
func init() {
	RegisterMigration(197, "role_empty_normalize", func(gormDB *gorm.DB) error {
		// 配置行归正
		res := gormDB.Exec(`UPDATE seeding_client_configs SET
			role = CASE WHEN EXISTS (
				SELECT 1 FROM clients WHERE clients.id = seeding_client_configs.client_uid
					AND clients.role = 'seeding'
			) THEN 'seeding' ELSE 'download' END
			WHERE role IS NULL OR role = ''`)
		if res.Error != nil {
			return fmt.Errorf("configs role normalize: %w", res.Error)
		}
		if n := res.RowsAffected; n > 0 {
			fmt.Printf("[migration197] 配置行 role 归正 %d 行\n", n)
		}

		// 任务行归正（migration196 兜底错误的修正——按 client role）
		res2 := gormDB.Exec(`UPDATE rule_tasks SET
			role = CASE WHEN EXISTS (
				SELECT 1 FROM clients WHERE clients.id = rule_tasks.client_uid
					AND clients.role = 'seeding'
			) THEN 'seeding' ELSE 'download' END
			WHERE role NOT IN ('download', 'seeding')`)
		if res2.Error != nil {
			return fmt.Errorf("rule_tasks role normalize: %w", res2.Error)
		}
		if n := res2.RowsAffected; n > 0 {
			fmt.Printf("[migration197] rule_tasks role 归正 %d 行\n", n)
		}

		// 错误归一的任务修正（role=download 但挂在 seeding 客户端上——
		// migration196 的 `role='' → download` 兜底产物）
		res3 := gormDB.Exec(`UPDATE rule_tasks SET role = 'seeding'
			WHERE role = 'download' AND EXISTS (
				SELECT 1 FROM clients WHERE clients.id = rule_tasks.client_uid
					AND clients.role = 'seeding'
			)`)
		if res3.Error != nil {
			return fmt.Errorf("rule_tasks seeding fix: %w", res3.Error)
		}
		if n := res3.RowsAffected; n > 0 {
			fmt.Printf("[migration197] seeding 客户端上的 download 任务归正 %d 行\n", n)
		}
		return nil
	})
}
