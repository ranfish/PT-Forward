package db

// migration234 §59.824 附五：红豆饭 EU 桶补 nz（migration233 无效修正）。
//
// 案情：migration233 的幂等标记选了 region.nl——但 m217EuropeKeys
// （A 组 30 键）**本来就含 region.nl**：三站 EU 桶（[eu/se,nz?]+A30）
// 全有 nl → 233 三站全 break **零效果**（29 数据级验证实证：红豆饭
// nz=False）。真实缺口重算：麒麟/野马 EU 桶=自挂 nz+A30 含 nl **零
// 缺口**；红豆饭 224 EU=[se,eu]+A30——**只缺 region.nz**。
//
// 修法：红豆饭 EU 桶补 region.nz。幂等标记=region.nz（精确）。233
// 保留（已发版执行过·幂等无害——文档修正说明其零效果）。

import (
	"encoding/json"
	"fmt"

	"gorm.io/gorm"
)

func init() {
	RegisterMigration(234, "hdfans_eu_nz_fix", func(gormDB *gorm.DB) error {
		var config string
		if err := gormDB.Raw("SELECT publish_form_config FROM sites WHERE domain = 'hdfans.org'").Scan(&config).Error; err != nil {
			return fmt.Errorf("read hdfans: %w", err)
		}
		if config == "" {
			return nil
		}
		var cfg map[string]interface{}
		if err := json.Unmarshal([]byte(config), &cfg); err != nil {
			return fmt.Errorf("parse hdfans: %w", err)
		}
		vm, ok := cfg["value_mappings"].(map[string]interface{})
		if !ok {
			return nil
		}
		regions, ok := vm["region"].([]interface{})
		if !ok {
			return nil // 空态 skip
		}
		for _, r := range regions {
			entry, ok := r.(map[string]interface{})
			if !ok || entry["value"] != "8" { // EU 桶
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
			if has("region.nz") { // 幂等标记=精确缺口键
				return nil
			}
			out := make([]interface{}, 0, len(keys)+1)
			out = append(out, keys...)
			out = append(out, "region.nz")
			entry["standard_keys"] = out
			blob, err := json.Marshal(cfg)
			if err != nil {
				return err
			}
			return gormDB.Exec(`UPDATE sites SET publish_form_config = ?, updated_at = datetime('now') WHERE domain = 'hdfans.org'`, string(blob)).Error
		}
		return nil
	})
}
