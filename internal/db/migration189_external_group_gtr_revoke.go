package db

import (
	"fmt"

	"gorm.io/gorm"
)

// migration189 §59.602 附（GTR 归属修正·用户实证撤回）: 撤回 migration188
// 的外站组收录——用户仔细核对不可说（springsunday）站种子详情页：这颗
// Red.to.Kill...-GTR 打「官方」标签·站内搜索 -GTR 全部结果均带官方标签
// → GTR 是不可说的官方小组，归属官组映射而非外站注册表。
//
// 修正双轨：
// ① 本 migration：DELETE external_release_groups GTR 行（撤回 188 收录·
//    幂等——22 已 OTA 1693 行在·其它环境无行 no-op）
// ② 官组行归 data/sites.json 春天 groups（权威 seed 源·SeedGroupMappings
//    每次启动幂等建行：GTR→不可说·springsunday.net·is_official——
//    与 migration 无顺序依赖：不同表·seed goroutine 与 migration
//    goroutine 并行安全）
//
// 判定链变化：LookupExternalGroup miss（外站行删）+ LookupGroup 命中
// （官组行建）→ Ⅱ级站方标题组名走官组路径落穿状态流——与外站组判定
// 同归状态流·发布语义修正：官组链（源站=不可说 is_source=1 ✓·权利
// 归属正确·声明不用外站组小组模板）。
//
// 存量重算：1692→1693 窗口 backfill 物化的 unsupported① 颗（GTR 双 miss
// 时段）需运维三步第 2 步——前端「不支持」视图批量重置（§59.578 设计
// 形态·无烙印纯重算）。
func init() {
	RegisterMigration(189, "external_group_gtr_revoke", func(gormDB *gorm.DB) error {
		if err := gormDB.Exec(`DELETE FROM external_release_groups WHERE group_name = 'GTR'`).Error; err != nil {
			return fmt.Errorf("revoke external group GTR: %w", err)
		}
		return nil
	})
}
