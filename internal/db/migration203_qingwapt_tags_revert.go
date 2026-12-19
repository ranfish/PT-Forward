package db

import (
	"encoding/json"

	"gorm.io/gorm"
)

// migration203 §59.686: 青蛙标签值集回正（§59.641 误诊复盘——249 tid
// 210549 审拒实证：站方「去掉【HDR】标签+必须勾【Remux】」）。
//
// 误诊链复盘：migration191 按 docs/32/qingwapt.md :584-591 值集表
// （「Wiki 实采」）定「站方权威 12=HDR·15=杜比视界·7=Remux」——但
// 10-01 upload HTML 夹具（examples/box-send .../qingwa-upload.html·
// §59.641 同期实采源）的真实表单为 **12=杜比视界·15=Remux·7=HDR**。
// Wiki 标签说明页与 upload 表单 value 分配不同步——migration78 原始
// 录入（与表单一致）是正确的·migration191 把它改反了（15/12/7 三值
// label 对调）。
//
// 站上实证闭环：210549（1080p AVC SDR BluRay Remux）投 tags[4][]=7
// （migration191 语义的 Remux）→ 站上显示【HDR】绿标（表单 7=HDR）·
// 真 Remux 位（15）空——站方两条审拒全解释。
//
// 修正（value 为站方表单稳定契约·按 value 定位）：
//
//	value 7 : label→HDR      keys→[tag.hdr10, tag.hdr10_plus]（复合双键：
//	          推理 hdr10_plus 时 7+13 双勾——站方「勾 HDR10+ 须同时选
//	          HDR」规则·§59.523 财神杜比双键同型）
//	value 15: label→Remux    keys→[tag.remux]
//	value 12: label→杜比视界 keys→[tag.dolby_vision]
//	value 13: 不动 [tag.hdr10_plus]
//
// 语义矩阵验算（终态）：
//
//	Remux 种→15 ✓（210549 本案闭环）
//	纯 HDR10+ → 7+13 双勾 ✓（§59.641 三颗旧案 209836/843/844 的
//	  站方规则「含 HDR10+ 须同勾 HDR+HDR10+」在新值集下同样满足）
//	纯 HDR10 → 7 ✓ / 纯 DoVi → 12 ✓ / P8 双层 → 7+12+13 ✓
//
// 链路叠加：fresh 环境 78（正确）→191（改错）→203（回正）终态正确；
// 存量环境（191 已跑）→203 回正。191/78 均为历史尸体不动。
// 幂等：value 条目 label 已是目标值则跳过。全量 map 改写（§59.318
// 稀疏覆盖防线）。
func init() {
	RegisterMigration(203, "qingwapt_tags_revert", func(gormDB *gorm.DB) error {
		type entry struct {
			label string
			keys  []string
		}
		fixes := map[string]entry{ // value → 终态（表单 HTML 权威）
			"7":  {label: "HDR", keys: []string{"tag.hdr10", "tag.hdr10_plus"}},
			"15": {label: "Remux", keys: []string{"tag.remux"}},
			"12": {label: "杜比视界", keys: []string{"tag.dolby_vision"}},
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
