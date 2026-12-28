package db

// migration217 §59.823: 熊猫 region 桶键扩容（12 环境 PTGen 产区摸底）。
//
// 案情链：①§59.823 死键（216 欧美桶抄优堡 155 带 ru_eu——dict 实键
// region.ru，熊猫无独立俄罗斯条目 → 俄罗斯 miss 兜底 Other 与审核判据
// 冲突）；②12 环境摸底（201,911 次出现/116 原子词/18.5% 复合串）实证
// dict 词表缺口 87 词 → 词表已全收（98 词条）；③逐站桶审计（用户定案
// 路线：站方值集=需求方/词表=供给方）——熊猫桶键覆盖矩阵 gap。
//
// 修法（桶策略用户讨论定案）：
//   欧美桶（value=1）：死键 ru_eu→region.ru + A 组欧洲系 30 键 + region.eu
//   SEA 桶（value=8）：D 组缅甸/柬埔寨 2 键
//   B 组（中东/非洲/中亚）+ C 组（美洲）不挂键——miss 兜底 Other(6)
//     =用户审核脚本 pattern 未枚举→default 6 的审核实践一致（待定案
//     挂欧美则增量 migration，词条已备）。
// 幂等：欧美桶 keys 已含 region.be（扩容后标记）跳过。
// 空态：region 域不存在（216 未跑错序）skip 零写。

import (
	"encoding/json"
	"fmt"

	"gorm.io/gorm"
)

// §59.823 A 组欧洲系键（30——地理欧洲+欧亚边缘 PT 圈惯例归欧：
// 土耳其/塞浦路斯；高加索/中东/以色列归 B 组 Other）。
var m217EuropeKeys = []string{
	"region.be", "region.nl", "region.ie", "region.ch", "region.hu",
	"region.no", "region.lu", "region.at", "region.cz", "region.tr",
	"region.pl", "region.mt", "region.fi", "region.bg", "region.is",
	"region.gr", "region.pt", "region.ro", "region.hr", "region.rs",
	"region.lt", "region.mc", "region.li", "region.mk", "region.lv",
	"region.cy", "region.sk", "region.ee", "region.ua", "region.si",
}

// §59.823 D 组东南亚补充键（2）。
var m217SEAKeys = []string{"region.mm", "region.kh"}

func init() {
	RegisterMigration(217, "pandapt_region_keys_expansion", func(gormDB *gorm.DB) error {
		var config string
		if err := gormDB.Raw("SELECT publish_form_config FROM sites WHERE domain = 'pandapt.net'").Scan(&config).Error; err != nil {
			return fmt.Errorf("read pandapt config: %w", err)
		}
		if config == "" {
			return nil
		}
		var cfg map[string]interface{}
		if err := json.Unmarshal([]byte(config), &cfg); err != nil {
			return fmt.Errorf("parse pandapt config: %w", err)
		}
		vm, ok := cfg["value_mappings"].(map[string]interface{})
		if !ok {
			return nil // 空态 skip
		}
		regions, ok := vm["region"].([]interface{})
		if !ok || len(regions) == 0 {
			return nil // 空态 skip：216 未跑（错序）——region 域缺失不制造
		}
		fixed := false
		for _, r := range regions {
			entry, ok := r.(map[string]interface{})
			if !ok {
				continue
			}
			switch entry["value"] {
			case "1": // 欧美桶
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
				// 死键替换 + 增量追加（保留既有键去重）
				out := make([]interface{}, 0, len(keys)+len(m217EuropeKeys)+2)
				existing := map[string]bool{}
				for _, k := range keys {
					ks, ok := k.(string)
					if !ok {
						out = append(out, k)
						continue
					}
					if ks == "region.ru_eu" { // 死键（dict 无此键）→ 实键
						out = append(out, "region.ru")
						existing["region.ru"] = true
						continue
					}
					out = append(out, ks)
					existing[ks] = true
				}
				for _, add := range append(append([]string{}, m217EuropeKeys...), "region.ru", "region.eu") {
					if !existing[add] {
						out = append(out, add)
					}
				}
				entry["standard_keys"] = out
				fixed = true
			case "8": // SEA 桶
				keys, _ := entry["standard_keys"].([]interface{})
				has := func(want string) bool {
					for _, k := range keys {
						if ks, ok := k.(string); ok && ks == want {
							return true
						}
					}
					return false
				}
				if has("region.mm") {
					continue
				}
				out := make([]interface{}, 0, len(keys)+len(m217SEAKeys))
				out = append(out, keys...)
				for _, add := range m217SEAKeys {
					out = append(out, add)
				}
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
		return gormDB.Exec(`UPDATE sites SET publish_form_config = ?, updated_at = datetime('now') WHERE domain = 'pandapt.net'`, string(blob)).Error
	})
}
