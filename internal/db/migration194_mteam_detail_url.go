package db

import (
	"gorm.io/gorm"
)

// migration194 §59.643: 馒头存量发布记录详情链接修正（243 实证 10 条
// api.m-team.cc/detail/ 错链——11-28 1298296 至 12-04 1305307）。
//
// 根因：mteam UploadTorrent :140 DetailURL=baseURL+"/detail/"+tid——
// baseURL=API 域（馒头双域架构：Domain/BaseURL=api.m-team.cc·Web 前端
// =kp.m-team.cc〔mteam.md :8 权威〕）——API 域无 SPA 路由·用户点击
// 404/WAF 拦截。修复三层（本 migration 为存量层）：适配器模板化+
// supported_sites 模板配置+SeedSites「仅 DB 为空时填充」同步（§59.478
// 既有机制——各环境 OTA 启动自动填充 sites.details_url_template）。
//
// 幂等：WHERE publish_url LIKE 'https://api.m-team.cc/detail/%'——修正
// 后（kp 域）不再命中·重跑无害。馒头 tid 与 kp 前端路由一一对应
// （SPA /detail/{id} 标准·243 现有 10 条均可点击验证）。
func init() {
	RegisterMigration(194, "mteam_detail_url_fix", func(gormDB *gorm.DB) error {
		return gormDB.Exec(`UPDATE publish_result_records
			SET publish_url = 'https://kp.m-team.cc/detail/' || substr(publish_url, length('https://api.m-team.cc/detail/') + 1)
			WHERE target_site = '馒头'
			AND publish_url LIKE 'https://api.m-team.cc/detail/%'`).Error
	})
}
