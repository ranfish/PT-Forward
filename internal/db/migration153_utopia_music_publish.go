package db

import "gorm.io/gorm"

// migration153 §59.485 刀2: 乌托邦音乐发布开闸（原「系统级默认匿名」②
// 已收编 §59.640·v0.0.1794）。
//
// ① 乌托邦 publish_form_config（音乐目标站第一站——值集词表在
// internal/publish/utopia_music.go 直配·配置层只配键名域+开关）；
// is_target 同步开（目标站门槛 §59.318）。
// ②〔已废〕原「全站 is_target 刷 anonymous=true」——SQL json('true')
// 形态曾绕过 §59.640 件①的 73 模板 false 改写（fresh install 全站翻
// true·TestFreshInstallChain 57 站红的真凶）。§59.640 用户定案：匿名
// 默认=全系统 false（最保守用户起点）——本子句收编为 no-op。
// 老用户保护：存量环境已 applied 永不重跑·body 改动零影响。
func init() {
	RegisterMigration(153, "utopia_music_publish_anonymous", func(gormDB *gorm.DB) error {
		// ① 乌托邦发布配置（不存在则插入·已存在不覆盖用户调整）
		utopiaCfg := `{"enabled":true,"framework":"np","anonymous":false,"form_fields":{` +
			`"type":"type","medium":"medium_sel[4]","audiocodec":"audiocodec_sel[4]",` +
			`"team":"team_sel[4]","small_descr":"small_descr"}}`
		if err := gormDB.Exec(`UPDATE sites SET
			publish_form_config = ?,
			is_target = 1
			WHERE name = '乌托邦' AND (publish_form_config IS NULL OR publish_form_config = '')`,
			utopiaCfg).Error; err != nil {
			return err
		}
		// ② 全站默认匿名——§59.640 收编为 no-op（fresh install 不再刷 true）
		return nil
	})
}
