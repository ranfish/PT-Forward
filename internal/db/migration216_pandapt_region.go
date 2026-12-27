package db

// migration216 §59.821: 熊猫（pandapt.net）地区字段补配。
// 案情：242 实证熊猫全部发布地区为空——migration117 建适配时漏配 region 键。
// docs/32-站点适配器设计/pandapt.md 已记录 source_sel[4] 8 选项（权威源）。
// 修法对齐优堡 migration155（同用 source_sel[4] 的先例模式）。
// 按文档实施（用户发布权限暂停无法实测——若字段名/值集变更发布报错可见可修）。

import (
	"encoding/json"
	"fmt"

	"gorm.io/gorm"
)

func init() {
	RegisterMigration(216, "pandapt_region_config", func(gormDB *gorm.DB) error {
		// 幂等：已有 region 键则跳过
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
			return fmt.Errorf("pandapt config value_mappings not found")
		}
		if _, exists := vm["region"]; exists {
			return nil
		}
		// form_fields 补 region 键
		if ff, ok := cfg["form_fields"].(map[string]interface{}); ok {
			ff["region"] = "source_sel[4]"
		}
		// value_mappings 补 region 域（pandapt.md 权威值集）
		vm["region"] = []map[string]interface{}{
			{"label": "CHN(中国大陆)", "value": "7", "standard_keys": []string{"region.cn"}},
			// 欧美大桶：多键归并（对齐优堡 migration155 先例——站方值集
			// 仅一个"EU/US"——PTGen 小国产区词全部收敛此桶）
			{"label": "EU/US(欧美)", "value": "1", "standard_keys": []string{
				"region.us", "region.gb", "region.ca", "region.au",
				"region.fr", "region.de", "region.it", "region.es",
				"region.ru_eu", "region.nz", "region.se", "region.nl",
			}},
			{"label": "HK/MAC/TW(港澳台)", "value": "2", "standard_keys": []string{"region.hk", "region.tw", "region.mo"}},
			{"label": "JPN(日本)", "value": "3", "standard_keys": []string{"region.jp"}},
			{"label": "KOR(韩国)", "value": "4", "standard_keys": []string{"region.kr"}},
			{"label": "IND(印度)", "value": "9", "standard_keys": []string{"region.in"}},
			{"label": "SEA(东南亚)", "value": "8", "standard_keys": []string{
				"region.th", "region.vn", "region.ph", "region.my", "region.sg", "region.id",
			}},
			{"label": "Other(其他)", "value": "6"},
		}
		blob, err := json.Marshal(cfg)
		if err != nil {
			return err
		}
		return gormDB.Exec(`UPDATE sites SET publish_form_config = ?, updated_at = datetime('now') WHERE domain = 'pandapt.net'`, string(blob)).Error
	})
}
