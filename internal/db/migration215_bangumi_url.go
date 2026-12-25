package db

import (
	"gorm.io/gorm"
)

// migration215 §59.806: torrent_metadata 加 bangumi_url 列——Bangumi 条目
// 链接（动画类获取侧自动搜索存库·馒头发布动画类投递站方 API bangumi
// 字段）。列可空可后补（非发布硬门——incomplete 语义不适用）。
// 幂等：列已存在（重复跑）容忍继续（migration184 先例）。
func init() {
	RegisterMigration(215, "torrent_metadata_bangumi_url", func(gormDB *gorm.DB) error {
		if err := gormDB.Exec(`ALTER TABLE torrent_metadata ADD COLUMN bangumi_url VARCHAR(200) DEFAULT ''`).Error; err != nil {
			if !isDuplicateColumnErr(gormDB, err) {
				return err
			}
		}
		return nil
	})
}
