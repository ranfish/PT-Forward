package db

import (
	"gorm.io/gorm"
)

// migration204 §59.689: 自动发布失败自动重试——auto_publish_records 加
// 三列（重试三层计数的持久化根基）：
//
//	retry_count    int 默认 0 —— failed 后自动重试次数（3 次封顶·
//	                  单调递增·人工重试清零〔新周期〕）
//	waiting_rounds int 默认 0 —— 瞬态自愈次数（20 次封顶——堵现状
//	                  无限自愈；唯一计数点=fetchAndRoute 瞬态分支）
//	retryable      int 默认 0 —— 前置判定持久化（failed 落库时分类器
//	                  判定·簇级=聚合文案任一站可重试）
//
// 存量回填 A（用户定案 2026-12-12）：默认 0 即全量回填——老失败上下文
// 已过（任务/种子时效·可能已人工发过）·自动重发历史失败有误发风险——
// 只有新失败走自动重试。
//
// 新列默认值天然幂等（ALTER TABLE ADD COLUMN 已存在时跳过——
// SQLite 重复加列报错需防御）。登记表量级小（簇级记录）不加索引。
func init() {
	RegisterMigration(204, "auto_publish_retry_columns", func(gormDB *gorm.DB) error {
		type colDef struct {
			ddl  string
			name string
		}
		cols := []colDef{
			{`ALTER TABLE auto_publish_records ADD COLUMN retry_count INTEGER NOT NULL DEFAULT 0`, "retry_count"},
			{`ALTER TABLE auto_publish_records ADD COLUMN waiting_rounds INTEGER NOT NULL DEFAULT 0`, "waiting_rounds"},
			{`ALTER TABLE auto_publish_records ADD COLUMN retryable INTEGER NOT NULL DEFAULT 0`, "retryable"},
		}
		for _, c := range cols {
			// 幂等：列已存在跳过（SQLite ADD COLUMN 重复报 duplicate column）
			var cnt int64
			if err := gormDB.Raw(
				`SELECT COUNT(*) FROM pragma_table_info('auto_publish_records') WHERE name = ?`, c.name,
			).Scan(&cnt).Error; err != nil {
				return err
			}
			if cnt > 0 {
				continue
			}
			if err := gormDB.Exec(c.ddl).Error; err != nil {
				return err
			}
		}
		return nil
	})
}
