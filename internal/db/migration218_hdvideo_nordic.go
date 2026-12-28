package db

// migration218 §59.823: HDVideo region 北欧桶挂键 + 港台桶补 mo。
//
// 案情（§59.823 逐站桶审计）：HDVideo 17 桶分国结构——「27 北欧」桶
// **零键**（北欧五国词全 miss 落 28 其他；瑞典是 dict 既有键 region.se
// 词频 1141 却没挂——建适配漏配，§59.821 同型）；「6 中国港台」桶挂
// hk+tw 缺 mo（站方语义「中国港台」= 港澳台组桶——澳门 miss 兜 28）。
//
// 修法：27 北欧桶挂 no/se/dk/is/fi；6 港台桶补 region.mo。西欧小国
// （比利时/荷兰/瑞士…）站方无桶（分国桶+北欧组+其他）——miss 兜 28
// 是正确行为（站方值集语义），不挂。
// 幂等：北欧桶 keys 已含 region.no 跳过。空态：region 域不存在 skip。

import (
	"encoding/json"
	"fmt"

	"gorm.io/gorm"
)

var m218NordicKeys = []string{"region.no", "region.se", "region.dk", "region.is", "region.fi"}

func init() {
	RegisterMigration(218, "hdvideo_region_nordic_keys", func(gormDB *gorm.DB) error {
		var config string
		if err := gormDB.Raw("SELECT publish_form_config FROM sites WHERE domain = 'hdvideo.top'").Scan(&config).Error; err != nil {
			return fmt.Errorf("read hdvideo config: %w", err)
		}
		if config == "" {
			return nil
		}
		var cfg map[string]interface{}
		if err := json.Unmarshal([]byte(config), &cfg); err != nil {
			return fmt.Errorf("parse hdvideo config: %w", err)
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
			switch entry["value"] {
			case "27": // 北欧桶
				keys, _ := entry["standard_keys"].([]interface{})
				has := func(want string) bool {
					for _, k := range keys {
						if ks, ok := k.(string); ok && ks == want {
							return true
						}
					}
					return false
				}
				if has("region.no") {
					continue // 幂等标记
				}
				out := make([]interface{}, 0, len(keys)+len(m218NordicKeys))
				out = append(out, keys...)
				for _, add := range m218NordicKeys {
					out = append(out, add)
				}
				entry["standard_keys"] = out
				fixed = true
			case "6": // 中国港台桶——补 mo
				keys, _ := entry["standard_keys"].([]interface{})
				has := func(want string) bool {
					for _, k := range keys {
						if ks, ok := k.(string); ok && ks == want {
							return true
						}
					}
					return false
				}
				if has("region.mo") {
					continue
				}
				out := make([]interface{}, 0, len(keys)+1)
				out = append(out, keys...)
				out = append(out, "region.mo")
				entry["standard_keys"] = out
				fixed = true
			}
		}
		if !fixed {
			return nil // 幂等/无可修——零写
		}
		blob, err := json.Marshal(cfg)
		if err != nil {
			return err
		}
		return gormDB.Exec(`UPDATE sites SET publish_form_config = ?, updated_at = datetime('now') WHERE domain = 'hdvideo.top'`, string(blob)).Error
	})
}
