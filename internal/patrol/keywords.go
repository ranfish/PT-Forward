package patrol

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/ranfish/pt-forward/internal/model"
)

// DefaultKeywords §59.31 默认判定语料（§59.799 单点化——原 engine_patrol.go
// 与 seeding_handler_config.go 双份硬编码消解，handler GET 回退引用本单点）。
// 12 环境全网语料实证（§59.799/§59.800）：测试锚内 11 真删种形态+1
// 故障形态覆盖验证（文档口径§59.801修正）。
var DefaultKeywords = []string{
	"unregistered torrent",
	"unregistered",
	"torrent not found",
	"torrent not exist",
	"not registered",
	"unknown torrent",
	"invalid torrent",
	"torrent has been deleted",
	// §59.800 附: 刀1 后续讨论新增 5 条（12 环境实证语料扩充——
	// 代码常量与 settings 现状对齐，纳入锁死范围）
	"已经被删除",
	"木有了",
	"种子不存在",
	"deleted due to dupe",
	"torrent banned",
}

// LoadKeywords 生效关键词表：settings 非空自定义 → 否则默认表。
// §59.799 刀2 将补 is_default 诚实化（GET 回显区分自定义/默认）。
func (s *Service) LoadKeywords(ctx context.Context) []string {
	loaded := s.loadList(ctx, "seeding.unregistered_keywords", DefaultKeywords)
	// §59.801 V-2039-03: 并集归一——存量 settings 缺基础词自动补齐
	// （锁死不只在 PUT 层——运行时加载也保证全集生效）。
	seen := make(map[string]bool, len(loaded)+len(DefaultKeywords))
	out := make([]string, 0, len(loaded)+len(DefaultKeywords))
	for _, kw := range loaded {
		k := strings.ToLower(strings.TrimSpace(kw))
		if k != "" && !seen[k] {
			seen[k] = true
			out = append(out, kw)
		}
	}
	for _, base := range DefaultKeywords {
		bk := strings.ToLower(strings.TrimSpace(base))
		if !seen[bk] {
			seen[bk] = true
			out = append(out, base)
		}
	}
	return out
}

func (s *Service) loadList(ctx context.Context, key string, fallback []string) []string {
	var val string
	row := s.db.WithContext(ctx).Raw("SELECT value FROM system_settings WHERE key = ? LIMIT 1", key).Row()
	if err := row.Scan(&val); err != nil || val == "" {
		return fallback
	}
	var list []string
	if json.Unmarshal([]byte(val), &list) == nil && len(list) > 0 {
		return list
	}
	return fallback
}

// HitKeyword msg 文本 × 关键词表（大小写不敏感 Contains——§59.31 语义：
// tracker msg 变体多，子串包含是宽容匹配的正确选择；12 环境 31 形态实证）。
func HitKeyword(msg string, keywords []string) bool {
	return hitList(msg, keywords)
}

// EvaluateMsg §59.800: 单条 msg 判定（语义单点——测试端点/
// UI 测试工具消费，防前端复刻漂移）。返回命中的关键词列表。
// §59.800 排除词已删除（聚合语义覆盖——两公理定案）。
func EvaluateMsg(msg string, keywords []string) (matched []string) {
	msgLower := strings.ToLower(msg)
	for _, kw := range keywords {
		kw = strings.TrimSpace(kw)
		if kw == "" {
			continue
		}
		if strings.Contains(msgLower, strings.ToLower(kw)) {
			matched = append(matched, kw)
		}
	}
	return matched
}

func hitList(msg string, words []string) bool {
	msgLower := strings.ToLower(msg)
	for _, w := range words {
		w = strings.TrimSpace(w)
		if w == "" {
			continue
		}
		if strings.Contains(msgLower, strings.ToLower(w)) {
			return true
		}
	}
	return false
}

// marks 读写（信号源）。

// LoadMarkedHashes 已标记集合（Detect 候选跳过判据——标记单向）。
func (s *Service) LoadMarkedHashes(ctx context.Context, clientUID uint) (map[string]bool, error) {
	var hashes []string
	if err := s.db.WithContext(ctx).Model(&model.UnregisteredMark{}).
		Where("client_uid = ?", clientUID).Pluck("info_hash", &hashes).Error; err != nil {
		return nil, err
	}
	set := make(map[string]bool, len(hashes))
	for _, h := range hashes {
		set[strings.ToLower(h)] = true
	}
	return set, nil
}

// LoadAllByClient 全量标记（双域 enrich 批量取数——一轮一次）。
func (s *Service) LoadAllByClient(ctx context.Context, clientUID uint) (map[string]model.UnregisteredMark, error) {
	var marks []model.UnregisteredMark
	if err := s.db.WithContext(ctx).Where("client_uid = ?", clientUID).Find(&marks).Error; err != nil {
		return nil, err
	}
	out := make(map[string]model.UnregisteredMark, len(marks))
	for _, m := range marks {
		out[strings.ToLower(m.InfoHash)] = m
	}
	return out, nil
}

// RecentMarks §59.799 刀2 预留: 最近命中（观测面/最近命中表格消费）。
func (s *Service) RecentMarks(ctx context.Context, limit int) ([]model.UnregisteredMark, error) {
	var marks []model.UnregisteredMark
	if err := s.db.WithContext(ctx).Order("marked_at DESC").Limit(limit).Find(&marks).Error; err != nil {
		return nil, err
	}
	return marks, nil
}
