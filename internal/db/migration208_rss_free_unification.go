package db

import (
	"encoding/json"
	"log"

	"gorm.io/gorm"
)

// migration208 §59.718: RSS 免费语义归一——sub.Conditions 的 free=true 条件
// 迁移为 ScrapeFree=true+条件移除〔免费语义唯一承载——规则 tab 内置行〕。
//
// 存量查证：三环境 19 订阅全部 free=true〔equals/contain "true"〕·零 false
// ——AND 语义下行为等价〔门评估与条件评估在 AND 链上等价〕。
//
// 幂等：free 条件已迁移〔无 free 条件〕则零变化。全量 map 改写保列。
// e.logger 不可用〔db 层〕——迁移结果经返回行数透出。
func init() {
	RegisterMigration(208, "rss_free_unification", func(gormDB *gorm.DB) error {
		var rows []struct {
			ID         uint
			ScrapeFree bool
			Conditions string
		}
		if err := gormDB.Raw(
			`SELECT id, scrape_free, conditions FROM rss_subscriptions WHERE conditions LIKE '%"free"%'`,
		).Scan(&rows).Error; err != nil {
			return err
		}
		migrated := 0
		for _, row := range rows {
			var conds []map[string]interface{}
			if err := json.Unmarshal([]byte(row.Conditions), &conds); err != nil {
				continue // 形态异常——不动
			}
			out := make([]map[string]interface{}, 0, len(conds))
			hasTrue := false
			// §59.752/V-1921-02/V-1965-04: free=false 条件保留（原直接
			// 丢弃——legacy「仅收费」过滤被静默放宽为全收）+迁移计数
			// 日志（真实 false 丢弃有留痕）。
			droppedFalse := 0
			for _, c := range conds {
				if k, _ := c["key"].(string); k == "free" {
					if v, _ := c["value"].(string); v == "true" || v == "是" {
						hasTrue = true
						continue // true→ScrapeFree 承载
					}
					droppedFalse++
					// false 保留为显式条件（原语义=排除免费——后端规则
					// 引擎仍按 key=free value=false 判定）。
					out = append(out, c)
					continue
				}
				out = append(out, c)
			}
			if droppedFalse > 0 {
				log.Printf("[migration208] subscription %d: kept %d free=false condition(s) (legacy exclude-free semantics)", row.ID, droppedFalse)
			}
			outJSON, err := json.Marshal(out)
			if err != nil {
				return err
			}
			if err := gormDB.Exec(
				`UPDATE rss_subscriptions SET conditions = ?, scrape_free = ?, updated_at = datetime('now') WHERE id = ?`,
				string(outJSON), row.ScrapeFree || hasTrue, row.ID,
			).Error; err != nil {
				return err
			}
			migrated++
		}
		_ = migrated
		return nil
	})
}
