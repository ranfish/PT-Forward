package db

import (
	"gorm.io/gorm"
)

// migration 211 §59.749: 阳光改版重接入——framework=sunnypt（API 通道）+
// auth_type=apikey + base_url=https://api.sunnypt.top + id_strategy=path_segment
// （RSS link /torrent/{id} 路径形态——extractTorrentID 五策略之 path_segment）。
// 镜像 migration173_piggo_api 先例。
// §59.752/V-1955-01: 条件改幂等列值判定（原 framework!='sunnypt'——
// 新装 SeedSites 已建 sunnypt 行时跳过→id_strategy 永久 query_param）。
func migrateSunnyPTAPI(gormDB *gorm.DB) error {
	res := gormDB.Exec(`UPDATE sites SET framework = 'sunnypt', auth_type = 'apikey',
		base_url = 'https://api.sunnypt.top', id_strategy = 'path_segment'
		WHERE domain = 'sunnypt.top' AND (framework != 'sunnypt' OR id_strategy IS NULL OR id_strategy != 'path_segment')`)
	if res.Error != nil {
		return res.Error
	}
	return nil
}

func init() {
	RegisterMigration(211, "sunnypt_api_reentry", migrateSunnyPTAPI)
}
