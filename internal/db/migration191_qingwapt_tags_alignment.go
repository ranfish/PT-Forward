package db

import (
	"encoding/json"

	"gorm.io/gorm"
)

// migration191 §59.641: 青蛙标签值集 label-value 错位修正 + HDR 复合
// 联动键（三颗审核拒实证 tid 209836/843/844——站方规则「含 HDR10+ 必须
// 同时勾选 HDR 和 HDR10+ 标签」）。
//
// 根因三层：
//
//	① migration78 原始模板 15/12/7 三 label 循环错位（站方权威
//	   docs/32/qingwapt.md :576-597 Wiki 实采：12=HDR·15=杜比视界·7=Remux；
//	   我们录成 12=杜比视界·15=Remux·7=HDR）
//	② 审计链 163/167 对着错位 label 补键——键-label 自洽·label-value
//	   错位（审计前提「label 可信」不成立）
//	③ 站方复合规则「勾 13〔HDR10+〕须同时勾 12〔HDR〕」值集层零联动
//
// 修正（value 为站方表单稳定契约——label 本身是被修正字段·按 value
// 定位而非 label）：
//
//	value 7 : label→Remux     keys→[tag.remux]
//	value 12: label→HDR       keys→[tag.hdr10, tag.hdr10_plus]（复合联动：
//	          推理 hdr10_plus 时 12+13 双勾——财神「杜比」双键 OR 先例
//	          §59.523 同型；站方「含 HDR10」语义 :593 实采）
//	value 15: label→杜比视界  keys→[tag.dolby_vision]
//	value 13: 不动 [tag.hdr10_plus]
//
// 幂等：value 条目 label 已是目标值则跳过。数组条目改写走全量 map
// （保 form_config 全字段——§59.318 稀疏覆盖防线·160 先例）。78 模板
// 不动（历史 migration 尸体——191 统一 fresh+存量终态）。seed 零同步
// （data/sites.json 无 form_config——publish 配置是 migration 域）。
func init() {
	RegisterMigration(191, "qingwapt_tags_alignment", func(gormDB *gorm.DB) error {
		type entry struct {
			label string
			keys  []string
		}
		fixes := map[string]entry{ // value → 终态
			"7":  {label: "Remux", keys: []string{"tag.remux"}},
			"12": {label: "HDR", keys: []string{"tag.hdr10", "tag.hdr10_plus"}},
			"15": {label: "杜比视界", keys: []string{"tag.dolby_vision"}},
		}
		var cfgStr string
		if err := gormDB.Raw(
			`SELECT publish_form_config FROM sites WHERE domain = 'www.qingwapt.com' AND publish_form_config IS NOT NULL`,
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
		vm, ok := cfg["value_mappings"].(map[string]interface{})
		if !ok {
			return nil
		}
		tagsRaw, ok := vm["tags"].([]interface{})
		if !ok {
			return nil
		}
		changed := false
		for _, item := range tagsRaw {
			m, ok := item.(map[string]interface{})
			if !ok {
				continue
			}
			v, _ := m["value"].(string)
			fix, ok := fixes[v]
			if !ok {
				continue
			}
			if cur, _ := m["label"].(string); cur == fix.label {
				continue // 幂等——已是终态
			}
			keys := make([]interface{}, len(fix.keys))
			for i, k := range fix.keys {
				keys[i] = k
			}
			m["label"] = fix.label
			m["standard_keys"] = keys
			changed = true
		}
		if !changed {
			return nil
		}
		out, err := json.Marshal(cfg)
		if err != nil {
			return err
		}
		return gormDB.Exec(
			`UPDATE sites SET publish_form_config = ?, updated_at = datetime('now') WHERE domain = 'www.qingwapt.com'`,
			string(out)).Error
	})
}
