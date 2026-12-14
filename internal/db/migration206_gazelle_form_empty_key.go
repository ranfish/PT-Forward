package db

import (
	"encoding/json"

	"gorm.io/gorm"
)

// migration206 §59.704 刀B 后续：海豹 form_fields 空串键修复。
//
// 案源：243/29 实测 DryRun〔刀不留人〕发现 processing 恒空——根因=
// 存量 form_config 的 form_fields["medium"]="""（**空串键·历史残留**）：
//   ·migration205 幂等检查 `if _, exists := ff[k]; !exists`——键在即跳过
//     （空串≠不存在——外科式「保用户自定义」把历史残留噪声也保了）
//   ·executor jobs 段 `ok && field != ""`——空串=域映射空转
//   ·value_mappings 的 medium 值集〔migration205 已补〕成死配置
//
// 空串键定性：配置噪声非用户自定义——空串域被运行时 `field != ""` 检查
// 跳过=配了零行为——不存在「有意配空串关闭域」的语义（无消费面）。
// 覆写安全。
//
// 本 migration 修复存量环境（205 已跑过的环境不会再跑 205——新号兜底）；
// migration205 源码逻辑同步加固（空串视为未配置——新环境防线）。
// 幂等：键已是目标值跳过；非空非目标值（真用户自定义）不覆写。
func init() {
	RegisterMigration(206, "gazelle_form_empty_key_fix", func(gormDB *gorm.DB) error {
		var raw string
		if err := gormDB.Raw("SELECT publish_form_config FROM sites WHERE name = ?", "海豹").Scan(&raw).Error; err != nil || raw == "" {
			return nil // 无海豹站/未配置——预期 skip
		}
		cfg := map[string]any{}
		if err := json.Unmarshal([]byte(raw), &cfg); err != nil {
			return nil // 坏 JSON 不动
		}
		ff, _ := cfg["form_fields"].(map[string]any)
		if ff == nil {
			return nil // 无 form_fields——migration205 会补（顺序保证）
		}
		// 目标键集（与 migration205 同表）：值为空串时覆写为目标值。
		fixed := map[string]string{
			"description":      "release_desc",
			"techinfo":         "mediainfo",
			"source":           "source",
			"medium":           "processing",
			"processing":       "processing",
			"processing_other": "processing_other",
			"codec":            "codec",
			"standard":         "resolution",
		}
		changed := false
		for k, target := range fixed {
			if v, exists := ff[k]; exists && v == "" {
				ff[k] = target
				changed = true
			}
		}
		if !changed {
			return nil // 幂等：无可修键零动作
		}
		out, err := json.Marshal(cfg)
		if err != nil {
			return nil
		}
		return gormDB.Exec("UPDATE sites SET publish_form_config = ?, updated_at = datetime('now') WHERE name = ?", string(out), "海豹").Error
	})
}
