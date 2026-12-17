package db

import (
	"gorm.io/gorm"
)

// §59.728: 发布推种分类/标签——两表加列（AutoPublishTask 任务级配置 +
// PublishResultRecord 回放列）。零默认——空=现状零标（行为不变）。
// 「我们上传」终态才落值：pushed/pushed_existing/uploaded 落；
// duplicate 不落（辅种补推不带标——用户定案 2026-12-17）。
func migratePublishPushTags(gormDB *gorm.DB) error {
	if !gormDB.Migrator().HasColumn(&modelTaskTarget{}, "push_category") {
		if err := gormDB.Exec("ALTER TABLE auto_publish_tasks ADD COLUMN push_category TEXT DEFAULT ''").Error; err != nil {
			return err
		}
	}
	if !gormDB.Migrator().HasColumn(&modelTaskTarget{}, "push_tags") {
		if err := gormDB.Exec("ALTER TABLE auto_publish_tasks ADD COLUMN push_tags TEXT").Error; err != nil {
			return err
		}
	}
	if !gormDB.Migrator().HasColumn(&modelResultTarget{}, "push_category") {
		if err := gormDB.Exec("ALTER TABLE publish_result_records ADD COLUMN push_category TEXT DEFAULT ''").Error; err != nil {
			return err
		}
	}
	if !gormDB.Migrator().HasColumn(&modelResultTarget{}, "push_tags") {
		if err := gormDB.Exec("ALTER TABLE publish_result_records ADD COLUMN push_tags TEXT").Error; err != nil {
			return err
		}
	}
	return nil
}

// modelTaskTarget/modelResultTarget: HasColumn 探测锚（表名对齐 gorm 模型）。
type modelTaskTarget struct{}

func (modelTaskTarget) TableName() string { return "auto_publish_tasks" }

type modelResultTarget struct{}

func (modelResultTarget) TableName() string { return "publish_result_records" }

func init() {
	RegisterMigration(209, "publish_push_tags", migratePublishPushTags)
}
