package db

import (
	"encoding/json"

	"gorm.io/gorm"
)

// migration207 §59.711: 青蛙 HDR10+ 双勾联动正式落地（249 tids
// 211109/211100/211076 三颗审拒——「参数检测到含 HDR10+，必须同时勾选
// HDR 和 HDR10+ 标签」）。
//
// 历史链：migration191 就想实现该联动（注释原话「复合联动：推理
// hdr10_plus 时 12+13 双勾」——用 HDR 条目双键 [tag.hdr10,
// tag.hdr10_plus] 手法）——但组装层 tagCfg.Tags 是 map[键]→单值，
// 双键手法=后遍历覆盖（13 丢失）——**联动从未真正生效**（191 意图+
// §59.686 value 修正后遗留至今）。
//
// 修复〔推导统一·投递特化分层——用户 2026-12-16 定案〕：
//
//	value 7 : standard_keys 摘共享键 tag.hdr10_plus → [tag.hdr10]
//	          （键集单投——覆盖病根移除）
//	value 13: 加 implied_values=["7"]（投 13 时联动投 7——站规
//	          「含 HDR10+ 须同时选 HDR」的投递层显式表达）
//
// 组装层消费（executor.AssembleTagArrayForSite）：applied+tagArrayFields
// 双路径 implied 展开（本 migration 只改配置——代码侧同版合入）。
//
// 幂等：7 条目键已无 tag.hdr10_plus 且 13 条目已有 implied_values 则
// 零变化。全量 map 改写保 form_config 全字段（§59.318 稀疏覆盖防线）。
// domain LIKE 兜底（多环境 www./裸域形态差异）。
func init() {
	RegisterMigration(207, "qingwapt_hdr10plus_implied", func(gormDB *gorm.DB) error {
		var rows []struct {
			Domain string
			Cfg    string `gorm:"column:publish_form_config"`
		}
		if err := gormDB.Raw(
			`SELECT domain, publish_form_config FROM sites
			 WHERE domain LIKE '%qingwapt%' AND publish_form_config IS NOT NULL`,
		).Scan(&rows).Error; err != nil {
			return err
		}
		for _, row := range rows {
			if row.Cfg == "" {
				continue
			}
			var cfg map[string]interface{}
			if err := json.Unmarshal([]byte(row.Cfg), &cfg); err != nil {
				continue // 配置形态异常——不动
			}
			vm, ok := cfg["value_mappings"].(map[string]interface{})
			if !ok {
				continue
			}
			tagsRaw, ok := vm["tags"].([]interface{})
			if !ok {
				continue
			}
			changed := false
			for _, item := range tagsRaw {
				m, ok := item.(map[string]interface{})
				if !ok {
					continue
				}
				v, _ := m["value"].(string)
				switch v {
				case "7":
					// 摘共享键（map 覆盖病根）——已是目标态则跳过
					keys, _ := m["standard_keys"].([]interface{})
					out := make([]interface{}, 0, len(keys))
					removed := false
					for _, k := range keys {
						if ks, _ := k.(string); ks == "tag.hdr10_plus" {
							removed = true
							continue
						}
						out = append(out, k)
					}
					if removed {
						m["standard_keys"] = out
						changed = true
					}
				case "13":
					// 加联动（无 implied_values 时）——幂等
					if _, exists := m["implied_values"]; !exists {
						m["implied_values"] = []interface{}{"7"}
						changed = true
					}
				}
			}
			if !changed {
				continue
			}
			out, err := json.Marshal(cfg)
			if err != nil {
				return err
			}
			if err := gormDB.Exec(
				`UPDATE sites SET publish_form_config = ?, updated_at = datetime('now') WHERE domain = ?`,
				string(out), row.Domain).Error; err != nil {
				return err
			}
		}
		return nil
	})
}
