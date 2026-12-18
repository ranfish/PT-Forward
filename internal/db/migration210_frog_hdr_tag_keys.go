package db

import (
	"encoding/json"

	"gorm.io/gorm"
)

// §59.745: 青蛙 HDR 标签值集扩展 migration 化。
//
// §59.744 Bug 2 的修复：青蛙值集 HDR(7) 条目的 standard_keys 从
// ["tag.hdr10"] 扩展为 ["tag.hdr10","tag.hdr_vivid","tag.hlg"]——
// HDR Vivid / HLG 种的推断标签也映射到 HDR 标签（审核拒根修）。
//
// 推断代码已有（tag_inferer.go inferHDRTagsFromMI）——本 migration 补
// 值集映射缺口。手动 DB 修改只修了 242+29——migration 化后所有环境
// OTA 自动生效。
//
// 幂等：已是新值则零操作。
func migrateFrogHDRTagKeys(gormDB *gorm.DB) error {
	// 读取青蛙的 publish_form_config
	var config string
	if err := gormDB.Table("sites").
		Where("domain = ?", "www.qingwapt.com").
		Select("publish_form_config").
		Scan(&config).Error; err != nil {
		return nil // 站不存在（未添加）——跳过
	}
	if config == "" {
		return nil // 未配置——跳过
	}

	var fc map[string]interface{}
	if err := json.Unmarshal([]byte(config), &fc); err != nil {
		return nil // 坏 JSON——跳过〔不破坏用户数据〕
	}

	vm, ok := fc["value_mappings"].(map[string]interface{})
	if !ok {
		return nil
	}
	tags, ok := vm["tags"].([]interface{})
	if !ok {
		return nil
	}

	// 找 HDR(7) 条目并扩展 standard_keys
	changed := false
	for i, item := range tags {
		tag, ok := item.(map[string]interface{})
		if !ok {
			continue
		}
		// value 是字符串 "7"〔JSON 形态〕
		if v, _ := tag["value"].(string); v != "7" {
			continue
		}
		// 检查 label 确认是 HDR（非 HDR10+）
		if label, _ := tag["label"].(string); label != "HDR" {
			continue
		}
		// 检查是否已扩展（幂等）
		if keys, _ := tag["standard_keys"].([]interface{}); len(keys) >= 3 {
			continue
		}
		// 扩展 standard_keys
		tag["standard_keys"] = []interface{}{"tag.hdr10", "tag.hdr_vivid", "tag.hlg"}
		tags[i] = tag
		changed = true
	}

	if !changed {
		return nil
	}

	vm["tags"] = tags
	fc["value_mappings"] = vm

	updated, err := json.Marshal(fc)
	if err != nil {
		return err
	}

	return gormDB.Exec(
		"UPDATE sites SET publish_form_config = ? WHERE domain = ?",
		string(updated), "www.qingwapt.com",
	).Error
}

func init() {
	RegisterMigration(210, "frog_hdr_tag_keys", migrateFrogHDRTagKeys)
}
