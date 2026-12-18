package db

import (
	"gorm.io/gorm"
)

// migration 211 §59.749: 阳光改版重接入——framework=sunnypt（API 通道）+
// auth_type=apikey + base_url=https://api.sunnypt.top + id_strategy=path_segment
// （RSS link /torrent/{id} 路径形态——extractTorrentID 五策略之 path_segment）。
// 镜像 migration173_piggo_api 先例。
// 幂等：已是新值零操作；行不存在跳过。
func migrateSunnyPTAPI(gormDB *gorm.DB) error {
	res := gormDB.Exec(`UPDATE sites SET framework = 'sunnypt', auth_type = 'apikey',
		base_url = 'https://api.sunnypt.top', id_strategy = 'path_segment'
		WHERE domain = 'sunnypt.top' AND framework != 'sunnypt'`)
	if res.Error != nil {
		return res.Error
	}
	return nil
}

func init() {
	RegisterMigration(211, "sunnypt_api_reentry", migrateSunnyPTAPI)
}
