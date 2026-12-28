package db

// migration238 §59.831：红豆饭（hdfans.org）WEB-DL 槽摘 medium.webrip 键。
//
// 根因（§59.828 审计 57 站同型键）：红豆饭站方规则把 WEBRip 归为重编码
// 压制（重编码作品按分辨率选 UHD压制/1080P/i压制/720P压制/MiniSD），
// 但配置仍把 medium.webrip 挂在 WEB-DL(5) 槽上——发布链源保真
// （§59.549）见 WEBRip spec 查 medium.webrip 命中 → 投 WEB-DL(5)，
// 与站方归类冲突（实测 FRDS/cXcY 等 1080p WEBRip 均标「1080P/i压制」，
// 我方 290363/290593 两颗因该键被投成 WEB-DL）。
//
// 站方证据：upload.php 当前无「来源」字段，medium_sel[4] 无 WEBRip
// 独立槽也无通用 Encode 项，压制按分辨率拆为四项（20 UHD压制 /
// 24 1080P/i压制 / 25 720P压制 / 26 MiniSD）；论坛 topicid=173（admin
// 「媒介要选对」）与 topicid=27 §4.4.5/§4.4.6 定义重编码作品选「压制」，
// 2022-03-10 更新记录媒介中通用 encode 已移除、重编码按压制细分。
//
// 修正：外科式摘掉 WEB-DL(5) 槽的 medium.webrip 键（保留 medium.webdl
// 键），摘键后源保真无该键回退 medium.encode → resolutionEncodeOption
// 按分辨率投 20/24/25/26 压制槽（1080p/1080i→24，2160p/4320p→20，
// 720p→25，SD→26）。
//
// 空态：站点无配置 skip；坏 JSON 返回错误可见（不静默吞）。
// 幂等：已摘键重跑内容零变化。

import (
	"encoding/json"
	"fmt"

	"gorm.io/gorm"
)

func init() {
	RegisterMigration(238, "hdfans_medium_webrip_key", func(gormDB *gorm.DB) error {
		const domain = "hdfans.org"
		var config string
		if err := gormDB.Raw("SELECT publish_form_config FROM sites WHERE domain = ?", domain).Scan(&config).Error; err != nil {
			return fmt.Errorf("read %s config: %w", domain, err)
		}
		if config == "" {
			return nil // 空态：站点不存在/未配置
		}
		var cfg map[string]any
		if err := json.Unmarshal([]byte(config), &cfg); err != nil {
			return fmt.Errorf("parse %s config: %w", domain, err)
		}
		removeKeyFromOption(cfg, "medium", "5", "medium.webrip")
		blob, err := json.Marshal(cfg)
		if err != nil {
			return err
		}
		if err := gormDB.Exec(`UPDATE sites SET publish_form_config = ?, updated_at = datetime('now') WHERE domain = ?`, string(blob), domain).Error; err != nil {
			return fmt.Errorf("update %s config: %w", domain, err)
		}
		return nil
	})
}
