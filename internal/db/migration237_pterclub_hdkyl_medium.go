package db

// migration237 §59.829：猫（pterclub.net）+ 麒麟（www.hdkyl.in）WEB-DL 槽摘 medium.webrip 键。
//
// 根因（§59.828 审计 57 站同型键方案 A 核实）：两站站方规则均把 WEBRip
// 识别为 Encode、且审核脚本把「媒介与标题不一致」判为错误，但配置仍把
// medium.webrip 挂在 WEB-DL 槽上——发布链 applyMediumSourceFidelity
// （§59.549 源保真）见 WEBRip spec 查 medium.webrip 命中 → 投 WEB-DL，
// 与站方判定冲突（青蛙 §59.828/末日 migration202 同型）。
//
//   - 猫：source_sel 无 WEBRip 独立槽（5=WEB-DL / 6=Encode；Encode 适用
//     说明含 WEBRip/DVDRip/HDTVRip）；审核脚本质量判定 WEBRip→Encode，
//     规则 #6 质量选择错误 / #29 媒介与质量不匹配均错误级。
//   - 麒麟：medium_sel[4] 无 WEBRip 独立槽（29=Encode / 31=WEB-DL）；
//     审核脚本标题解析 webrip/web-rip→Encode(29)，规则 #6 媒介与标题
//     不一致错误级。
//
// 修正：外科式摘掉两站 WEB-DL 槽的 medium.webrip 键（保留 medium.webdl
// 键），摘键后源保真无该键回退 medium.encode → 投 Encode(6)/(29)。
//
// 空态：站点无配置 skip；坏 JSON 返回错误可见（不静默吞）。
// 幂等：已摘键重跑内容零变化。

import (
	"encoding/json"
	"fmt"

	"gorm.io/gorm"
)

func init() {
	RegisterMigration(237, "pterclub_hdkyl_medium_webrip_key", func(gormDB *gorm.DB) error {
		targets := []struct {
			domain string
			value  string // WEB-DL 槽的 option value
		}{
			{domain: "pterclub.net", value: "5"},
			{domain: "www.hdkyl.in", value: "31"},
		}
		for _, t := range targets {
			var config string
			if err := gormDB.Raw("SELECT publish_form_config FROM sites WHERE domain = ?", t.domain).Scan(&config).Error; err != nil {
				return fmt.Errorf("read %s config: %w", t.domain, err)
			}
			if config == "" {
				continue // 空态：站点不存在/未配置
			}
			var cfg map[string]any
			if err := json.Unmarshal([]byte(config), &cfg); err != nil {
				return fmt.Errorf("parse %s config: %w", t.domain, err)
			}
			removeKeyFromOption(cfg, "medium", t.value, "medium.webrip")
			blob, err := json.Marshal(cfg)
			if err != nil {
				return err
			}
			if err := gormDB.Exec(`UPDATE sites SET publish_form_config = ?, updated_at = datetime('now') WHERE domain = ?`, string(blob), t.domain).Error; err != nil {
				return fmt.Errorf("update %s config: %w", t.domain, err)
			}
		}
		return nil
	})
}
