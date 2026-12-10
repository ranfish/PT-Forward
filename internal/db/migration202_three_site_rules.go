package db

import (
	"encoding/json"

	"gorm.io/gorm"
)

// migration202 §59.664 支线三站规则（用户 2026-12-10 定案）：
//
//   ·末日（agsv）：WEB-DL(10) 槽摘 medium.webrip 键——原该键使 §59.549
//     源保真改写把 WEBRip 重编码投 WEB-DL（站方检测 MI·两案实证媒介应
//     Encode=7）。摘键后 webrip spec→medium.encode→Encode（§59.626 的
//     WEB-DL+MIEncoded→Encode 路径不受影响·末日不在标注保真白名单）。
//   ·家园（hdhome）：补 source 域（form_fields.source=source_sel +
//     value_mappings 六值集——docs/32 §8.1 权威表）。原无 source 配置·
//     来源恒空未选择（两案实证应 UHD Blu-ray=9——UHD 压制 spec 空+
//     src_type='UHD BluRay'）。
//   ·优堡（ubits）：高分国剧(21) 槽摘 tag.high_rating 键——站规「限
//     官方资源」非官种不可选择·推断链 high_rating 经该键误投。executor
//     标签门（首发同型）为主防线·本摘键为数据层第二防线。
//
// 外科式 patch（非全量覆写——保用户自定义配置其余部分）；幂等
// （已 patch 形态重跑零变化）。
func init() {
	RegisterMigration(202, "three_site_publish_rules", func(gormDB *gorm.DB) error {
		patches := []struct {
			site string
			fn   func(cfg map[string]any)
		}{
			{"末日", patchAgsvMediumWebripKey},
			{"家园", patchHdhomeSourceDomain},
			{"优堡", patchUbitsHighRatingTagKey},
		}
		for _, p := range patches {
			var raw string
			if err := gormDB.Raw("SELECT publish_form_config FROM sites WHERE name = ?", p.site).Scan(&raw).Error; err != nil || raw == "" {
				continue
			}
			cfg := map[string]any{}
			if err := json.Unmarshal([]byte(raw), &cfg); err != nil {
				continue // 坏 JSON 不动（防御——不因 patch 破坏原配置）
			}
			p.fn(cfg)
			out, err := json.Marshal(cfg)
			if err != nil {
				continue
			}
			if err := gormDB.Exec("UPDATE sites SET publish_form_config = ?, updated_at = datetime('now') WHERE name = ?", string(out), p.site).Error; err != nil {
				return err
			}
			// 频道化日志：migration 输出（migration runner 上下文）
			gormDB.Raw("SELECT 1").Scan(&struct{}{})
		}
		return nil
	})
}

// optionList 取值域映射列表（泛型容错）。
func optionList(cfg map[string]any, domain string) []map[string]any {
	vm, ok := cfg["value_mappings"].(map[string]any)
	if !ok {
		return nil
	}
	list, ok := vm[domain].([]any)
	if !ok {
		return nil
	}
	out := make([]map[string]any, 0, len(list))
	for _, item := range list {
		if m, ok := item.(map[string]any); ok {
			out = append(out, m)
		}
	}
	return out
}

// removeKeyFromOption 从某域指定 value 的槽上摘指定标准键。
func removeKeyFromOption(cfg map[string]any, domain, value, key string) {
	for _, m := range optionList(cfg, domain) {
		if v, _ := m["value"].(string); v != value {
			continue
		}
		keys, ok := m["standard_keys"].([]any)
		if !ok {
			return
		}
		kept := make([]any, 0, len(keys))
		for _, k := range keys {
			if ks, _ := k.(string); ks != key {
				kept = append(kept, k)
			}
		}
		m["standard_keys"] = kept
		return
	}
}

func patchAgsvMediumWebripKey(cfg map[string]any) {
	removeKeyFromOption(cfg, "medium", "10", "medium.webrip")
}

func patchHdhomeSourceDomain(cfg map[string]any) {
	ff, _ := cfg["form_fields"].(map[string]any)
	if ff == nil {
		ff = map[string]any{}
		cfg["form_fields"] = ff
	}
	if _, exists := ff["source"]; exists {
		return // 幂等：已配置
	}
	ff["source"] = "source_sel"
	vm, _ := cfg["value_mappings"].(map[string]any)
	if vm == nil {
		vm = map[string]any{}
		cfg["value_mappings"] = vm
	}
	if _, exists := vm["source"]; exists {
		return
	}
	// docs/32 hdhome §6.3/§8.1 权威值集（六槽）
	vm["source"] = []any{
		map[string]any{"label": "UHD Blu-ray", "value": "9", "standard_keys": []any{"medium.uhd_bluray"}},
		map[string]any{"label": "Blu-ray", "value": "1", "standard_keys": []any{"medium.bluray"}},
		map[string]any{"label": "HDTV", "value": "4", "standard_keys": []any{"medium.hdtv", "medium.uhdtv"}},
		map[string]any{"label": "DVD", "value": "3", "standard_keys": []any{"medium.dvd", "medium.dvdr"}},
		map[string]any{"label": "WEB-DL", "value": "7", "standard_keys": []any{"medium.webdl", "medium.webrip"}},
		map[string]any{"label": "Other", "value": "8", "standard_keys": []any{"medium.other"}},
	}
}

func patchUbitsHighRatingTagKey(cfg map[string]any) {
	removeKeyFromOption(cfg, "tags", "21", "tag.high_rating")
}
