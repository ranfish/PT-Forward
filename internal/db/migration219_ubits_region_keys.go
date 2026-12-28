package db

// migration219 §59.823: 优堡 region 桶键扩容 + 死键清理。
//
// 案情（§59.823 逐站桶审计）：①优堡欧美桶死键 region.ru_eu（migration155
// 原产地——dict 无此键；优堡有独立俄罗斯条目 region.ru→9 兜着不 miss
// 但死键该清）；②12 环境摸底词表全收后逐站桶审计——优堡「4 欧美
// (Euro/American)」泛桶（ubits.md §地区 权威）欧洲系键 gap 同熊猫。
//
// 修法（桶策略同 §59.823 migration217 用户定案）：
//   欧美桶（value=4）：死键 ru_eu 删除（不换 region.ru——俄罗斯独立桶
//     value=9 已挂 region.ru，ru 不入欧美桶）+ A 组欧洲系 30 键 +
//     region.eu + §59.823 前置增补 ru 修复时的 nz/se/nl 已在（155 原有）
//   B/C 组不挂键（miss 兜 11 其它——审核实践一致·待定案）
//   俄罗斯独立桶（value=9 region.ru）不动。
// 幂等：欧美桶 keys 已含 region.be 跳过。空态：region 域不存在 skip。

import (
	"encoding/json"
	"fmt"

	"gorm.io/gorm"
)

func init() {
	RegisterMigration(219, "ubits_region_keys_expansion", func(gormDB *gorm.DB) error {
		var config string
		if err := gormDB.Raw("SELECT publish_form_config FROM sites WHERE domain = 'ubits.club'").Scan(&config).Error; err != nil {
			return fmt.Errorf("read ubits config: %w", err)
		}
		if config == "" {
			return nil
		}
		var cfg map[string]interface{}
		if err := json.Unmarshal([]byte(config), &cfg); err != nil {
			return fmt.Errorf("parse ubits config: %w", err)
		}
		vm, ok := cfg["value_mappings"].(map[string]interface{})
		if !ok {
			return nil // 空态 skip
		}
		regions, ok := vm["region"].([]interface{})
		if !ok || len(regions) == 0 {
			return nil // 空态 skip
		}
		fixed := false
		for _, r := range regions {
			entry, ok := r.(map[string]interface{})
			if !ok {
				continue
			}
			if entry["value"] != "4" { // 只动欧美桶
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
			if has("region.be") { // 幂等标记（扩容已完成）
				continue
			}
			// 死键删除 + 增量追加（保留既有键去重；region.ru 不加——独立桶）
			out := make([]interface{}, 0, len(keys)+len(m217EuropeKeys)+1)
			existing := map[string]bool{}
			for _, k := range keys {
				ks, ok := k.(string)
				if !ok {
					out = append(out, k)
					continue
				}
				if ks == "region.ru_eu" { // 死键删除（dict 无此键）
					continue
				}
				out = append(out, ks)
				existing[ks] = true
			}
			for _, add := range append(append([]string{}, m217EuropeKeys...), "region.eu") {
				if !existing[add] {
					out = append(out, add)
				}
			}
			entry["standard_keys"] = out
			fixed = true
		}
		if !fixed {
			return nil // 幂等/无可修——零写
		}
		blob, err := json.Marshal(cfg)
		if err != nil {
			return err
		}
		return gormDB.Exec(`UPDATE sites SET publish_form_config = ?, updated_at = datetime('now') WHERE domain = 'ubits.club'`, string(blob)).Error
	})
}
