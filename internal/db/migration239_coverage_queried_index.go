package db

// migration239 §59.832 刀A-A1：coverage 两表补 queried_at 索引。
//
// 根因（§59.832 七轮回归实证）：§59.656 刀2 把清理谓词从 expires_at 改为
// queried_at（语义正确）时索引未跟随——`site_coverage_cache` 802,421 行
// （242 实测·全库最大表）`queried_at` 无索引 → coverage DELETE 全表扫描，
// 写事务持锁 13 分 56 秒/天（242 时间线+EXPLAIN `SCAN` 双实证；当日 03:15
// 窗口 485 起 database is locked=全天锁量 55%，其中发布结果落库失败 203
// 起=已发布无记录的数据丢失面）。`coverage_query_state`（70,353 行）同病
// 轻症——同一设计缺陷的第二个表。
//
// 修法：两表 `queried_at` 各补单列索引。model 侧同步加 gorm index tag
// （AutoMigrate 新装路径·migration186 双轨模式：AutoMigrate 先跑建表建
// 索引，本 migration IF NOT EXISTS 对新装为 no-op，对存量库统一收敛）。
//
// 装配序保证：AutoMigrate(main.go) 先跑 → RunMigrations 后跑——fresh
// install 表必在，存量库表必在（老表），CREATE INDEX 无缺表风险。
//
// 索引后效果：DELETE 走索引范围定位（毫秒级删除 1101 行/天·242 实测日删
// 量），14 分钟持锁窗口消失。coverage 两表**不进分批 DELETE**（A2）——
// 索引后分批冗余（终局回归 C1 修正）。
//
// 幂等：IF NOT EXISTS 重跑零变化。

import (
	"fmt"

	"gorm.io/gorm"
)

func init() {
	RegisterMigration(239, "coverage_queried_at_index", func(gormDB *gorm.DB) error {
		if err := gormDB.Exec(`CREATE INDEX IF NOT EXISTS idx_site_coverage_cache_queried_at
			ON site_coverage_cache(queried_at)`).Error; err != nil {
			return fmt.Errorf("create idx_site_coverage_cache_queried_at: %w", err)
		}
		if err := gormDB.Exec(`CREATE INDEX IF NOT EXISTS idx_coverage_query_state_queried_at
			ON coverage_query_state(queried_at)`).Error; err != nil {
			return fmt.Errorf("create idx_coverage_query_state_queried_at: %w", err)
		}
		return nil
	})
}
