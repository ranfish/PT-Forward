package db

import (
	"gorm.io/gorm"
)

// migration 212 §59.752 V-1917/1918/1919: 弃用字段断链存量清零——
// UI/API 已删（json:"-"）后存量非零值成为不可见/不可关闭的隐藏开关：
// ·lifecycle 三字段〔暂停/删除订阅级覆盖——lifecycle.go 消费〕
// ·auto_transfer/transfer_client_uids〔自动转移/删源链〕
// ·add_paused/auto_tmm/upload_limit_kb/download_limit_kb〔推种行为〕
// 断链+migration 清零双保险（新导入/回滚旧库防御）。
func migrateDeprecatedFieldsCleanup(gormDB *gorm.DB) error {
	if err := gormDB.Exec(`UPDATE rss_subscriptions SET
		lifecycle_pause_seeders = 0, lifecycle_delete_seeders = 0, lifecycle_delete_seed_hours = 0,
		auto_transfer = 0, transfer_client_uids = NULL,
		add_paused = 0, auto_tmm = 0, upload_limit_kb = 0, download_limit_kb = 0
		WHERE lifecycle_pause_seeders != 0 OR lifecycle_delete_seeders != 0 OR lifecycle_delete_seed_hours != 0
			OR auto_transfer != 0 OR transfer_client_uids IS NOT NULL
			OR add_paused != 0 OR auto_tmm != 0 OR upload_limit_kb != 0 OR download_limit_kb != 0`).Error; err != nil {
		return err
	}
	// SeedingTorrentRecord 的 AutoTransfer 存量也清（巡检消费）。
	return gormDB.Exec(`UPDATE seeding_torrent_records SET auto_transfer = 0
		WHERE auto_transfer != 0`).Error
}

func init() {
	RegisterMigration(212, "deprecated_fields_cleanup", migrateDeprecatedFieldsCleanup)
}
