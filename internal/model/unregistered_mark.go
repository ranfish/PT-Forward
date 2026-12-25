package model

import "time"

// UnregisteredMark §59.799: 站点删种检测信号源（patrol 服务唯一真相）。
// 解耦自 SeedingTorrentRecord.Unregistered 四字段（单源 join 定案——
// record 字段停写停读，DDL 不删列保守）。
// 标记单向（§59.31：PT 站不恢复种子，无复查无重置）；唯一索引防重复标记。
type UnregisteredMark struct {
	ID        uint      `gorm:"primaryKey;autoIncrement"`
	ClientUID uint      `gorm:"not null;uniqueIndex:idx_unreg_client_hash"`
	InfoHash  string    `gorm:"size:64;not null;uniqueIndex:idx_unreg_client_hash"`
	Msg       string    `gorm:"size:200"`
	Tracker   string    `gorm:"size:200"`
	MarkedAt  time.Time `gorm:"not null"`
}

func (UnregisteredMark) TableName() string { return "unregistered_marks" }
