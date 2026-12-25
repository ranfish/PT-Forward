package db

import (
	"gorm.io/gorm"
)

// migration213 §59.799: unregistered 标记存量迁移——record 四字段 → 信号源
// unregistered_marks（单源 join 定案：record 字段停写停读，DDL 不删列保守）。
//
// 排除词过滤在迁移窗口：msg 含 timeout/temporarily/try again 的标记**不迁**
// ——fnos 实证 pterclub `err torrent not registered …: redis timeout during
// torrent lookup`（站点查询故障）3 颗误标，迁移即修正，无需独立处置端点。
// record.Unregistered 残留 true 无消费面（Context 构造已切信号源），无害。
//
// 幂等：migration 版本记录机制（schema_migrations）天然幂等；INSERT OR IGNORE
// 双保险（唯一索引 idx_unreg_client_hash）。
func init() {
	RegisterMigration(213, "unregistered_marks_decouple", func(gormDB *gorm.DB) error {
		// ① 建表（AutoMigrate 亦会建——显式建保证 INSERT 目标先存在，
		// 与 migration196_rule_tasks 同款形态）
		if err := gormDB.Exec(`CREATE TABLE IF NOT EXISTS unregistered_marks (
		id integer PRIMARY KEY AUTOINCREMENT,
		client_uid integer NOT NULL,
		info_hash text NOT NULL,
		msg text,
		tracker text,
		marked_at datetime NOT NULL
	)`).Error; err != nil {
			return err
		}
		if err := gormDB.Exec("CREATE UNIQUE INDEX IF NOT EXISTS idx_unreg_client_hash ON unregistered_marks (client_uid, info_hash)").Error; err != nil {
			return err
		}
		// ② 存量标记迁移（排除词过滤：站点查询故障/临时态不迁）
		return gormDB.Exec(`INSERT OR IGNORE INTO unregistered_marks (client_uid, info_hash, msg, tracker, marked_at)
		SELECT client_uid, info_hash, unregistered_msg, unregistered_tracker, COALESCE(unregistered_at, updated_at)
		FROM seeding_torrent_records
		WHERE unregistered = 1
		  AND (unregistered_msg NOT LIKE '%timeout%' OR unregistered_msg IS NULL)
		  AND (unregistered_msg NOT LIKE '%temporarily%' OR unregistered_msg IS NULL)
		  AND (unregistered_msg NOT LIKE '%try again%' OR unregistered_msg IS NULL)`).Error
	})
}
