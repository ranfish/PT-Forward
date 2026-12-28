package db

// migration236 §59.828：青蛙（qingwapt）WEB-DL 槽摘 medium.webrip 键。
//
// 根因：migration78 建适配时 WEB-DL(7) 的 standard_keys 同时挂了
// medium.webdl + medium.webrip。发布链 applyMediumSourceFidelity
// （§59.549 源保真）见 WEBRip spec 查 medium.webrip 命中该槽 → 表单投
// WEB-DL(7)；而青蛙站方规则标题识别 webrip → Encode(10)，并要求所选
// 媒介与标题一致（规则 #31/D3）——242 Godfather Part III 1080p NF
// WEBRip 被拒「表单选择了 WEB-DL，标题必须包含标准的 WEB-DL 标识」。
//
// 青蛙值集有独立 Encode(10)（medium.encode）槽、无 WEBRip 独立槽：
// 按 §59.166 通用翻译 WEBRip→Encode，摘掉误挂的 medium.webrip 键后
// 源保真查无该键回退 medium.encode → 投 Encode(10)，与站方标题识别
// 一致。与 migration202 末日 WEB-DL 槽摘 webrip 键同型（外科式 patch）。
//
// 空态：站点无配置 skip；坏 JSON 返回错误可见（不静默吞）。
// 幂等：已摘键重跑内容零变化。

import (
	"encoding/json"
	"fmt"

	"gorm.io/gorm"
)

func init() {
	RegisterMigration(236, "qingwapt_medium_webrip_key", func(gormDB *gorm.DB) error {
		var config string
		if err := gormDB.Raw("SELECT publish_form_config FROM sites WHERE domain = 'www.qingwapt.com'").Scan(&config).Error; err != nil {
			return fmt.Errorf("read www.qingwapt.com config: %w", err)
		}
		if config == "" {
			return nil // 空态：站点不存在/未配置
		}
		var cfg map[string]any
		if err := json.Unmarshal([]byte(config), &cfg); err != nil {
			return fmt.Errorf("parse www.qingwapt.com config: %w", err)
		}
		removeKeyFromOption(cfg, "medium", "7", "medium.webrip")
		blob, err := json.Marshal(cfg)
		if err != nil {
			return err
		}
		return gormDB.Exec(`UPDATE sites SET publish_form_config = ?, updated_at = datetime('now') WHERE domain = 'www.qingwapt.com'`, string(blob)).Error
	})
}
