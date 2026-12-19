package db

import (
	"fmt"

	"gorm.io/gorm"
)

// migration188 §59.602（GTR 外站组补录）: external_release_groups 插入
// GTR 行——22 实案触发：Red.to.Kill.1994.USA.BluRay.1080p.x264.FLAC.2Audios
// -GTR 六站辅种簇（tracker: 春天/mypt/垃圾堆/PTSKIT/鸭脖/PTlover）落
// unsupported①（组名双 miss——官组映射 254 行无·注册表 19 组无）。
// 用户定案补录（2026-11-29）。
//
// 收录通道纪律（§59.578 刀3 用户定案）：严格 migration-only——API 收录
// 撤除（多环境注册表漂移防线）·普查→seed→tag 单源模式。本行为增量
// 补录（同形）：INSERT OR IGNORE 幂等（idx_ext_group_name 唯一索引在——
// §59.577 附 migration185 三件套交付）。
//
// 归属考据：home_site 未定（六站 tracker 无对应·系统内无痕迹——用户
// 未给归属·按 19 组先例的「国际组」空 home_site 形态收录）。
//
// 收录后运维三步序列（§59.578 设计）：
// ① migration 部署（本 migration·随版本 OTA）
// ② unsupported 视图批量重置——存量 unsupported① 物化颗重算（烙印颗
//
//	需清除烙印——本组形态无烙印·纯重算）
//
// ③ 获取未配置弹窗重取（如需）
// 空值行走自愈/兜底（查询触发实时判定——注册表命中即状态流）。
func init() {
	RegisterMigration(188, "external_group_gtr", func(gormDB *gorm.DB) error {
		if err := gormDB.Exec(`INSERT OR IGNORE INTO external_release_groups
			(group_name, home_site, source, notes, created_at, updated_at)
			VALUES ('GTR', '', 'manual', '外站组（归属待考·用户补录 2026-11-29）',
			CURRENT_TIMESTAMP, CURRENT_TIMESTAMP)`).Error; err != nil {
			return fmt.Errorf("insert external group GTR: %w", err)
		}
		return nil
	})
}
