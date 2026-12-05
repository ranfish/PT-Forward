package db

import (
	"gorm.io/gorm"
)

// migration193 §59.642 件④b: PTGen 链接列存量回填（豆瓣+IMDb 双列）——
// backfill 收编 migration（用户零操作·OTA 即生效·163/164/166/191/192
// 数据刷正型同族）。收两挂账：
//   - §59.642 件③配套存量（IMDb 列空+缓存有——12:41 行+249:13 行实测）
//   - §59.638 fnos 豆瓣 backfill 挂账（「fnos 待用户执行」——本刀收编
//     后挂账销案；12 豆瓣命中 0 行〔§59.638 回填轮已闭环〕幂等无害）
//
// 语义：只填空列（对齐运行时回填 §59.638/:107+§59.642/:113 的「非空
// 不覆盖」——列=终态层/用户可编辑层）+json_valid 门（ptgen_source_json
// 坏行零触碰——12/249 实测存在 malformed 行）。
//
// 与运行时通道分工：本 migration=存量一次性收敛；增量靠 fetch_postprocess
// 运行时回填（§59.638 豆瓣+§59.642 件③ IMDb）——migration 管存量·运行时
// 管增量·163 tags 补键同款模式。
//
// 幂等：只填空列（重跑无新命中）+schema_migrations applied 防重跑。
func init() {
	RegisterMigration(193, "ptgen_link_backfill", func(gormDB *gorm.DB) error {
		// ① IMDb 列回填（§59.642 件③存量）
		if err := gormDB.Exec(`UPDATE torrent_metadata
			SET im_db_url = json_extract(ptgen_source_json, '$.imdb_url')
			WHERE (im_db_url IS NULL OR im_db_url = '')
			AND ptgen_source_json IS NOT NULL
			AND json_valid(ptgen_source_json)
			AND json_extract(ptgen_source_json, '$.imdb_url') != ''`).Error; err != nil {
			return err
		}
		// ② 豆瓣列回填（§59.638 fnos 挂账收编）
		return gormDB.Exec(`UPDATE torrent_metadata
			SET douban_url = json_extract(ptgen_source_json, '$.douban_url')
			WHERE (douban_url IS NULL OR douban_url = '')
			AND ptgen_source_json IS NOT NULL
			AND json_valid(ptgen_source_json)
			AND json_extract(ptgen_source_json, '$.douban_url') != ''`).Error
	})
}
