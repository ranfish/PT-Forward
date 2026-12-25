package db

import (
	"encoding/json"
	"strings"

	"github.com/ranfish/pt-forward/internal/patrol"
	"gorm.io/gorm"
)

// legacyUnregisteredKeywords §59.802: 旧 13 条默认关键词冻结快照
// （migration 历史输入，不可随 patrol.DefaultKeywords 漂移）。
var legacyUnregisteredKeywords = []string{
	"unregistered torrent",
	"unregistered",
	"torrent not found",
	"torrent not exist",
	"not registered",
	"unknown torrent",
	"invalid torrent",
	"torrent has been deleted",
	"已经被删除",
	"木有了",
	"种子不存在",
	"deleted due to dupe",
	"torrent banned",
}

// migration214 §59.802: 删种关键词 13→11 存量一次性重写。
//
// 语义：
//   - key 不存在 → skip（不建行：从未配置过，运行时 loadList 回退 DefaultKeywords）
//   - 空串/非法 JSON → 重写为新 11 条（修复脏配置；与 loadList 兜底语义一致）
//   - 合法列表 → 剔除旧 13 条内置词 + 保留用户自定义词（归一去重）+ 前置新 11 条
//
// 幂等：schema_migrations 版本门只跑一次 + 变换自身幂等（重复执行结果不变）。
func init() {
	RegisterMigration(214, "unregistered_keywords_consolidate", func(gormDB *gorm.DB) error {
		const key = "seeding.unregistered_keywords"

		var rows []struct{ Value string }
		if err := gormDB.Raw("SELECT value FROM system_settings WHERE key = ? LIMIT 1", key).Scan(&rows).Error; err != nil {
			return err
		}
		// 空态三问：key 不存在是有意识 skip——不建配置行，运行时回退新默认集。
		if len(rows) == 0 {
			return nil
		}

		legacy := make(map[string]bool, len(legacyUnregisteredKeywords))
		for _, kw := range legacyUnregisteredKeywords {
			legacy[strings.ToLower(strings.TrimSpace(kw))] = true
		}
		seen := make(map[string]bool, len(patrol.DefaultKeywords))
		out := make([]string, 0, len(patrol.DefaultKeywords))
		for _, kw := range patrol.DefaultKeywords {
			k := strings.ToLower(strings.TrimSpace(kw))
			if k == "" || seen[k] {
				continue
			}
			seen[k] = true
			out = append(out, kw)
		}

		var stored []string
		if rows[0].Value != "" {
			if err := json.Unmarshal([]byte(rows[0].Value), &stored); err != nil {
				// 非法 JSON：视为空表并按新默认集重写（修复脏配置）。
				stored = nil
			}
		}
		for _, kw := range stored {
			k := strings.ToLower(strings.TrimSpace(kw))
			if k == "" || legacy[k] || seen[k] {
				continue
			}
			seen[k] = true
			out = append(out, strings.TrimSpace(kw))
		}

		data, err := json.Marshal(out)
		if err != nil {
			return err
		}
		return gormDB.Exec("UPDATE system_settings SET value = ? WHERE key = ?", string(data), key).Error
	})
}
