package db

import (
	"encoding/json"

	"gorm.io/gorm"
)

// migration192 §59.642 件①: 瓷器（hdwing.org）form_fields 豆瓣域键修正
// （四颗审拒实证 tid 844057/844068/844073/844102——「未投递豆瓣链接」）。
//
// 根因：migration157（§59.511 瓷器适配）域键写成 "douban_url"——域键侧
// 死键（发布链 setForm 查 FieldDomainDoubanURL="dburl" 权威域键〔§59.159
// PTNexus 同款·hdsky "dburl": "url_douban" 同款〕→ FormFields["dburl"]
// miss → meta.DoubanURL 在场也被静默丢弃。「很多正常」是站方宽容假象
// （dburl 非必填+站方不查/IMDb→豆瓣自动补显示——12-02 批 53 颗 dburl
// 全空零拒实证）。
//
// 修正：form_fields 键改名 "douban_url" → "dburl"（值=站方字段名 "dburl"
// 不变）。死键全站唯一（29 DB 14 站豆瓣域键实测 13 活 1 死）。
//
// 幂等：死键不存在（已修正/从未错）跳过；目标键已存在（形态意外）只删
// 死键保目标。全量 map 拉出改回（保 form_config 全字段——§59.318 稀疏
// 覆盖防线·160 先例）。157 模板不动（历史尸体——192 统一 fresh+存量
// 终态）。seed 零同步（data/sites.json 无 form_config——migration 域）。
func init() {
	RegisterMigration(192, "hdwing_douban_domain_key", func(gormDB *gorm.DB) error {
		var cfgStr string
		if err := gormDB.Raw(
			`SELECT publish_form_config FROM sites WHERE domain = 'hdwing.org' AND publish_form_config IS NOT NULL`,
		).Scan(&cfgStr).Error; err != nil {
			return err
		}
		if cfgStr == "" {
			return nil // 站点不存在或无配置——幂等跳过
		}
		var cfg map[string]interface{}
		if err := json.Unmarshal([]byte(cfgStr), &cfg); err != nil {
			return nil // 配置形态异常——不动
		}
		ff, ok := cfg["form_fields"].(map[string]interface{})
		if !ok {
			return nil
		}
		deadVal, hasDead := ff["douban_url"]
		if !hasDead {
			return nil // 死键不在——已修正/从未错
		}
		delete(ff, "douban_url")
		if _, hasAlive := ff["dburl"]; !hasAlive {
			ff["dburl"] = deadVal // 目标键不存在——死键值转正
		}
		out, err := json.Marshal(cfg)
		if err != nil {
			return err
		}
		return gormDB.Exec(
			`UPDATE sites SET publish_form_config = ?, updated_at = datetime('now') WHERE domain = 'hdwing.org'`,
			string(out)).Error
	})
}
