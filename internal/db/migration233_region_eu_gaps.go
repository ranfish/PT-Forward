package db

// migration233 §59.824 回归修正：分国站 EU 桶补既有键缺口（nz/nl）。
//
// 案情（§59.824 回归审核 e2e 锚抓出）：分国站 EU 桶组装惯性用
// m217EuropeKeys（A 组 30 摸底新增键）——**漏 216 时代既有 13 键里的
// 「站方无独立桶国」**：新西兰（nz）/荷兰（nl）。红豆饭 224 EU 桶=
// [se,eu]+A 组（缺 nz+nl 双缺）；野马 232/麒麟 228 EU 桶=[eu,nz]+A 组
// （缺 nl）。荷兰/新西兰词在这三站 miss EU 桶→兜 Other（发布行为错误）。
// 粗桶站（euroUSBucketKeys 完整 43 键）无此问题。
//
// 修法：三站 EU 桶补缺键。幂等：EU 桶 keys 已含 region.nl 跳过。
// 空态：region 域不存在 skip。

import (
	"encoding/json"
	"fmt"

	"gorm.io/gorm"
)

func init() {
	RegisterMigration(233, "region_eu_bucket_gaps_fix", func(gormDB *gorm.DB) error {
		// 站→EU 桶值（麒麟 28/红豆饭 8/野马 "EU(欧洲)" 字符串 value）
		targets := []struct{ domain, euValue string }{
			{"www.hdkyl.in", "28"},
			{"hdfans.org", "8"},
			{"www.yemapt.org", "EU(欧洲)"},
		}
		for _, tg := range targets {
			var config string
			if err := gormDB.Raw("SELECT publish_form_config FROM sites WHERE domain = ?", tg.domain).Scan(&config).Error; err != nil {
				return fmt.Errorf("read %s: %w", tg.domain, err)
			}
			if config == "" {
				continue
			}
			var cfg map[string]interface{}
			if err := json.Unmarshal([]byte(config), &cfg); err != nil {
				return fmt.Errorf("parse %s: %w", tg.domain, err)
			}
			vm, ok := cfg["value_mappings"].(map[string]interface{})
			if !ok {
				continue
			}
			regions, ok := vm["region"].([]interface{})
			if !ok {
				continue // 空态 skip
			}
			fixed := false
			for _, r := range regions {
				entry, ok := r.(map[string]interface{})
				if !ok || entry["value"] != tg.euValue {
					continue
				}
				keys, _ := entry["standard_keys"].([]interface{})
				has := func(want string) bool {
					for _, k := range keys {
						if ks, ok := k.(string); ok && ks == want {
							return true
						}
					}
					return false
				}
				if has("region.nl") { // 幂等标记（双缺已补）
					break
				}
				out := make([]interface{}, 0, len(keys)+2)
				out = append(out, keys...)
				for _, add := range []string{"region.nz", "region.nl"} {
					if !has(add) {
						out = append(out, add)
					}
				}
				entry["standard_keys"] = out
				fixed = true
				break
			}
			if !fixed {
				continue
			}
			blob, err := json.Marshal(cfg)
			if err != nil {
				return err
			}
			if err := gormDB.Exec(`UPDATE sites SET publish_form_config = ?, updated_at = datetime('now') WHERE domain = ?`, string(blob), tg.domain).Error; err != nil {
				return err
			}
		}
		return nil
	})
}
