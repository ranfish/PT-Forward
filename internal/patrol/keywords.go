package patrol

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/ranfish/pt-forward/internal/model"
)

// DefaultKeywords §59.31 默认判定语料（§59.799 单点化——原 engine_patrol.go
// 与 seeding_handler_config.go 双份硬编码消解，handler GET 回退引用本单点）。
// 12 环境全网语料实证（§59.799）：31 个真实删种形态 100% 命中零漏判。
var DefaultKeywords = []string{
	"unregistered torrent",
	"unregistered",
	"torrent not found",
	"torrent not exist",
	"not registered",
	"unknown torrent",
	"invalid torrent",
	"torrent has been deleted",
}

// DefaultExclusions §59.799: 默认排除词（误判防线——fnos 实证 pterclub
// `err torrent not registered …: redis timeout during torrent lookup` 站点
// 查询故障被误标删种）。msg 含任一排除词 → 不判删种。用户可编辑
// （seeding.unregistered_exclusions 独立键）。
var DefaultExclusions = []string{
	"timeout",
	"temporarily",
	"try again",
}

// LoadKeywords 生效关键词表：settings 非空自定义 → 否则默认表。
// §59.799 刀2 将补 is_default 诚实化（GET 回显区分自定义/默认）。
func (s *Service) LoadKeywords(ctx context.Context) []string {
	return s.loadList(ctx, "seeding.unregistered_keywords", DefaultKeywords)
}

// LoadExclusions 生效排除词表：settings 非空自定义 → 否则默认表。
func (s *Service) LoadExclusions(ctx context.Context) []string {
	return s.loadList(ctx, "seeding.unregistered_exclusions", DefaultExclusions)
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

// HitExclusion §59.799: msg × 排除词表（站点查询故障/临时态防线——
// 命中排除词 → 不判删种）。
func HitExclusion(msg string, exclusions []string) bool {
	return hitList(msg, exclusions)
}

// EvaluateMsg §59.799 刀2 预留: 单条 msg 判定（语义单点——测试端点/
// UI 测试工具消费，防前端复刻漂移）。返回命中的关键词与是否被排除词拦截。
func EvaluateMsg(msg string, keywords, exclusions []string) (matched []string, excluded bool) {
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
	if len(matched) == 0 {
		return nil, false
	}
	for _, ex := range exclusions {
		ex = strings.TrimSpace(ex)
		if ex != "" && strings.Contains(msgLower, strings.ToLower(ex)) {
			return matched, true
		}
	}
	return matched, false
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
