package db

import (
	"encoding/json"
	"fmt"
	"strings"

	"gorm.io/gorm"
)

// §59.655 刀1 migration196：rule_tasks 存量收编（双轨期开局——旧列保留）。
//
// 收编形态（用户零感知·§59.655 ⑥c 定案）：
//   · SeedingClientConfig 每行 → 自动生成「默认任务」一条
//   · role=download 行：DeleteRuleIDs（CSV→JSON）+ AutoDeleteCron（评估
//     节奏）+ Enabled + Scope 迁入
//   · role=seeding 行：DeleteRuleIDs（CSV→JSON）+ Enabled + Scope 迁入
//     （③甲：节奏不迁——刷流域跟全局 30min）
//   · 绑定为空的行不生成任务（零规则绑定=无任务可迁·零噪声）
//
// 幂等：UNIQUE(client_uid, name) 冲突跳过（重跑零副作用）+
// schema_migrations applied 防重跑。旧列【保留】（双轨期·刀4 退役）。
func init() {
	RegisterMigration(196, "rule_tasks_seed", func(gormDB *gorm.DB) error {
		// 建表（AutoMigrate 已建·此处幂等兜底——migration 先于 AutoMigrate
		// 跑的旧库形态零防御）
		if err := gormDB.Exec(`CREATE TABLE IF NOT EXISTS rule_tasks (
			id integer PRIMARY KEY AUTOINCREMENT,
			created_at datetime,
			updated_at datetime,
			client_uid integer NOT NULL,
			role text NOT NULL DEFAULT 'download',
			name text NOT NULL,
			rule_ids text,
			enabled numeric DEFAULT 1,
			eval_cron text DEFAULT '*/30 * * * *',
			scope text NOT NULL DEFAULT 'managed',
			save_path text
		)`).Error; err != nil {
			return fmt.Errorf("rule_tasks create: %w", err)
		}
		if err := gormDB.Exec(`CREATE UNIQUE INDEX IF NOT EXISTS idx_rule_task_client_name
			ON rule_tasks(client_uid, name)`).Error; err != nil {
			return fmt.Errorf("rule_tasks index: %w", err)
		}
		if err := gormDB.Exec(`CREATE INDEX IF NOT EXISTS idx_rule_tasks_client_uid
			ON rule_tasks(client_uid)`).Error; err != nil {
			return fmt.Errorf("rule_tasks uid index: %w", err)
		}

		// §59.655 刀4 守卫：新装库形态——AutoMigrate 按 model 建表后
		// delete_rule_ids/auto_delete_cron 列已不存在（刀4 退役）——
		// 零存量可收编·直接空表跳过（列存在=旧库升级形态才收编）
		var colCnt int
		gormDB.Raw("SELECT COUNT(*) FROM pragma_table_info('seeding_client_configs') WHERE name = 'delete_rule_ids'").Scan(&colCnt)
		if colCnt == 0 {
			return nil // 新装：无旧绑定可迁
		}

		// 存量收编：配置行 → 默认任务
		rows, err := gormDB.Raw(`SELECT client_uid, role, delete_rule_ids,
			auto_delete_cron, enabled, scope FROM seeding_client_configs`).Rows()
		if err != nil {
			return fmt.Errorf("rule_tasks seed scan: %w", err)
		}
		defer rows.Close()

		type seedRow struct {
			clientUID    uint
			role         string
			ruleIDsCSV   string
			evalCron     string
			enabled      bool
			scope        string
		}
		var seeds []seedRow
		for rows.Next() {
			var s seedRow
			var enabledInt int
			if err := rows.Scan(&s.clientUID, &s.role, &s.ruleIDsCSV, &s.evalCron, &enabledInt, &s.scope); err != nil {
				return fmt.Errorf("rule_tasks seed row: %w", err)
			}
			s.enabled = enabledInt != 0
			seeds = append(seeds, s)
		}

		for _, s := range seeds {
			// CSV → JSON（"3,7,13" → [3,7,13]·空/零值绑定跳过——不生成空任务）
			ids, ok := csvRuleIDsToJSON(s.ruleIDsCSV)
			if !ok {
				continue
			}
			role := s.role
			if role != "seeding" {
				role = "download" // 历史行 role 兜底归一（含空值）
			}
			scope := s.scope
			if scope != "all" {
				scope = "managed" // 历史空值兜底
			}
			evalCron := s.evalCron
			if role == "seeding" || evalCron == "" {
				evalCron = "*/30 * * * *" // ③甲：刷流域节奏不迁·空值兜底默认
			}
			res := gormDB.Exec(`INSERT OR IGNORE INTO rule_tasks
				(client_uid, role, name, rule_ids, enabled, eval_cron, scope, save_path, created_at, updated_at)
				VALUES (?, ?, ?, ?, ?, ?, ?, '', datetime('now'), datetime('now'))`,
				s.clientUID, role, "默认任务", ids, s.enabled, evalCron, scope)
			if res.Error != nil {
				return fmt.Errorf("rule_tasks seed insert (client %d): %w", s.clientUID, res.Error)
			}
			if res.RowsAffected > 0 {
				fmt.Printf("[migration196] client %d role=%s → 默认任务 (%s)\n", s.clientUID, role, ids)
			}
		}
		return nil
	})
}

// csvRuleIDsToJSON CSV 规则绑定转 JSON 数组。返回 (json, ok)——
// ok=false 表示无可迁绑定（空串/全空白/零项）。
func csvRuleIDsToJSON(csv string) (string, bool) {
	if strings.TrimSpace(csv) == "" {
		return "", false
	}
	parts := strings.Split(csv, ",")
	ids := make([]int, 0, len(parts))
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		var id int
		if _, err := fmt.Sscanf(p, "%d", &id); err != nil || id <= 0 {
			continue // 脏项保守跳过（对齐 removeRuleIDFromCSV 保守惯例）
		}
		ids = append(ids, id)
	}
	if len(ids) == 0 {
		return "", false
	}
	b, err := json.Marshal(ids)
	if err != nil {
		return "", false
	}
	return string(b), true
}
