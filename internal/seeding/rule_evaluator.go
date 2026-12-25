package seeding

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/ranfish/pt-forward/internal/model"
	"github.com/ranfish/pt-forward/internal/rule"
	"go.uber.org/zap"
	"gorm.io/gorm"
)

type RuleEvaluator struct {
	db         *gorm.DB
	logger     *zap.Logger
	ruleModule *rule.Module
}

func NewRuleEvaluator(db *gorm.DB, logger *zap.Logger) *RuleEvaluator {
	return &RuleEvaluator{db: db, logger: logger, ruleModule: rule.NewModule(db)}
}

type RuleMatch struct {
	Rule    model.DeleteRule
	Records []model.SeedingTorrentRecord
	// §59.803: 与 Records 对齐的评估时上下文（删前复核精确重评估复合条件用）。
	Contexts []*rule.Context
	Priority int
}

type RuleContext struct {
	Record     *model.SeedingTorrentRecord
	Torrent    *model.TorrentInfo
	FreeSpace  int64
	TotalSpace int64
	Now        time.Time

	ActiveUploads       int
	ActiveDownloads     int
	GlobalUploadSpeed   float64
	GlobalDownloadSpeed float64

	ScoringScore        float64
	ScoringRank         int
	ScoringTotalInCycle int
	LowScoreCount       int

	// §59.631 刀1：发布锚（评估侧 enrich 填充·秒底层——与 rule.Context 同步）
	PublishedTime int64

	logger *zap.Logger
}

func (rc *RuleContext) fieldValue(key string) (string, bool) {
	rec := rc.Record
	ti := rc.Torrent

	switch key {
	case "site_name":
		return rec.SiteName, true
	case "status":
		return string(rec.Status), true
	case "is_free":
		return fmt.Sprintf("%t", rec.IsFree), true
	case "has_hr":
		return fmt.Sprintf("%t", rec.HasHR), true
	case "hr_seed_time_h":
		return fmt.Sprintf("%d", rec.HRSeedTimeH), true
	case "discount":
		return string(rec.Discount), true
	case "client_id":
		return fmt.Sprintf("%d", rec.ClientUID), true
	case "torrent_id":
		return rec.TorrentID, true
	case "free_level":
		return rec.FreeLevel, true
	case "source":
		return rec.Source, true
	case "last_action_by":
		return rec.LastActionBy, true
	case "unregistered":
		return fmt.Sprintf("%t", rec.Unregistered), true
	case "unregistered_msg":
		return rec.UnregisteredMsg, true
	case "subscription_id":
		return rec.SubscriptionID, true
	}

	if ti != nil {
		switch key {
		case "name":
			return ti.Name, true
		case "size":
			return fmt.Sprintf("%d", ti.TotalSize), true
		case "totalSize":
			return fmt.Sprintf("%d", ti.TotalSize), true
		case "progress":
			return fmt.Sprintf("%.4f", ti.Progress), true
		case "state":
			return ti.State, true
		case "uploaded":
			return fmt.Sprintf("%d", ti.Uploaded), true
		case "uploadSpeed":
			return fmt.Sprintf("%d", ti.UploadSpeed), true
		case "downloadSpeed":
			return fmt.Sprintf("%d", ti.DownloadSpeed), true
		case "ratio":
			return fmt.Sprintf("%.4f", ti.Ratio), true
		case "seedingTime", "seed_time":
			return fmt.Sprintf("%d", ti.SeedTime), true
		case "category":
			return ti.Category, true
		case "tags":
			return strings.Join(ti.Tags, ","), true
		case "savePath":
			return ti.SavePath, true
		case "seeder", "num_complete":
			return fmt.Sprintf("%d", ti.NumComplete), true
		case "leecher", "num_incomplete":
			return fmt.Sprintf("%d", ti.NumIncomplete), true
		case "is_finished":
			return fmt.Sprintf("%t", ti.IsFinished), true
		case "is_paused":
			return fmt.Sprintf("%t", ti.IsPaused), true
		case "downloaded":
			return fmt.Sprintf("%d", ti.Downloaded), true
		case "error":
			return ti.Error, true
		case "tracker_url":
			return ti.TrackerURL, true
		}

		// 15 刀1（v0.0.1661）: 零上传=+∞（契约 docs31:7757·与 rule 包
		// 同批同语义〔语义单点 rule.DownloadUploadRatioOf〕——黑车检测
		// 核心需求·原 "0" 反转）。去 TotalSize 门槛（文档未声明）。
		if key == "downloadUploadRatio" {
			return fmt.Sprintf("%.4f", rule.DownloadUploadRatioOf(ti.DownloadSpeed, ti.UploadSpeed)), true
		}

		if !ti.AddedAt.IsZero() && key == "addedTime" {
			elapsed := rc.Now.Sub(ti.AddedAt).Seconds()
			return fmt.Sprintf("%.0f", elapsed), true
		}
	}

	switch key {
	case "publishedTime":
		// §59.631 刀1：发布锚（秒·零值恒不中）
		return fmt.Sprintf("%d", rc.PublishedTime), true
	case "freeRemainSec":
		if rec.FreeEndAt != nil {
			remain := rec.FreeEndAt.Sub(rc.Now).Seconds()
			if remain < 0 {
				remain = 0
			}
			return fmt.Sprintf("%.0f", remain), true
		}
		return "0", true
	case "hrRemainSec":
		if rec.HasHR && rec.HRSeedTimeH > 0 && ti != nil {
			required := int64(rec.HRSeedTimeH) * 3600
			remain := required - ti.SeedTime
			if remain < 0 {
				remain = 0
			}
			return fmt.Sprintf("%d", remain), true
		}
		return "0", true
	case "freeSpace":
		return fmt.Sprintf("%d", rc.FreeSpace), true
	case "totalSpace":
		return fmt.Sprintf("%d", rc.TotalSpace), true
	case "diskUsedPercent":
		if rc.TotalSpace > 0 {
			used := rc.TotalSpace - rc.FreeSpace
			if used < 0 {
				used = 0
			}
			pct := float64(used) / float64(rc.TotalSpace) * 100
			return fmt.Sprintf("%.2f", pct), true
		}
		return "0", true
	case "hour":
		return fmt.Sprintf("%d", rc.Now.Hour()), true
	case "activeUploads":
		return fmt.Sprintf("%d", rc.ActiveUploads), true
	case "activeDownloads":
		return fmt.Sprintf("%d", rc.ActiveDownloads), true
	case "globalUploadSpeed":
		return fmt.Sprintf("%.0f", rc.GlobalUploadSpeed), true
	case "globalDownloadSpeed":
		return fmt.Sprintf("%.0f", rc.GlobalDownloadSpeed), true
	case "scoringScore":
		return fmt.Sprintf("%.2f", rc.ScoringScore), true
	case "scoringRank":
		return fmt.Sprintf("%d", rc.ScoringRank), true
	case "scoringCycleID":
		return "", false
	case "lowScoreCount":
		return fmt.Sprintf("%d", rc.LowScoreCount), true
	}

	return "", false
}

func (re *RuleEvaluator) EvaluateRules(ctx context.Context, clientUID uint, torrentMap map[string]*model.TorrentInfo, freeSpace int64, totalSpace int64) ([]RuleMatch, error) {
	var rules []model.DeleteRule
	if err := re.db.WithContext(ctx).
		Where("enabled = ?", true).
		Order("priority DESC").
		Find(&rules).Error; err != nil {
		return nil, seedingError(ErrSeedingDB, "query delete rules", err)
	}

	if len(rules) == 0 {
		return nil, nil
	}

	var records []model.SeedingTorrentRecord
	if err := re.db.WithContext(ctx).
		Where("client_uid = ? AND status = ?", clientUID, model.SeedingStatusSeeding).
		Find(&records).Error; err != nil {
		return nil, seedingError(ErrSeedingDB, "query seeding records", err)
	}

	if len(records) == 0 {
		return nil, nil
	}

	var globalUpSpeed, globalDownSpeed float64
	var state model.SeedingClientState
	if err := re.db.WithContext(ctx).Where("client_uid = ?", clientUID).First(&state).Error; err == nil {
		globalUpSpeed = state.AvgUploadSpeed
		globalDownSpeed = state.AvgDownloadSpeed
	}

	now := time.Now()
	cache := re.preloadScoringCache(ctx, clientUID, records)
	var matches []RuleMatch
	for _, rule := range rules {
		matched, matchedCtx := re.matchRuleWithCache(ctx, rule, records, torrentMap, freeSpace, totalSpace, now, globalUpSpeed, globalDownSpeed, cache)
		if len(matched) > 0 {
			matches = append(matches, RuleMatch{
				Rule:     rule,
				Records:  matched,
				Contexts: matchedCtx,
				Priority: rule.Priority,
			})
		}
	}

	sort.Slice(matches, func(i, j int) bool {
		return matches[i].Priority > matches[j].Priority
	})

	return matches, nil
}

func (re *RuleEvaluator) EvaluateRulesSimple(ctx context.Context, clientUID uint) ([]RuleMatch, error) {
	return re.EvaluateRules(ctx, clientUID, nil, -1, 0)
}

func (re *RuleEvaluator) MatchRules(ctx context.Context, rules []model.DeleteRule, records []model.SeedingTorrentRecord, torrentMap map[string]*model.TorrentInfo, freeSpace int64, totalSpace int64) []RuleMatch {
	if len(rules) == 0 || len(records) == 0 {
		return nil
	}

	var clientUID uint
	if len(records) > 0 {
		clientUID = records[0].ClientUID
	}

	var globalUpSpeed, globalDownSpeed float64
	var state model.SeedingClientState
	if re.db != nil {
		if err := re.db.WithContext(ctx).Where("client_uid = ?", clientUID).First(&state).Error; err == nil {
			globalUpSpeed = state.AvgUploadSpeed
			globalDownSpeed = state.AvgDownloadSpeed
		}
	}

	now := time.Now()
	cache := re.preloadScoringCache(ctx, clientUID, records)
	var matches []RuleMatch
	for _, rule := range rules {
		matched, matchedCtx := re.matchRuleWithCache(ctx, rule, records, torrentMap, freeSpace, totalSpace, now, globalUpSpeed, globalDownSpeed, cache)
		if len(matched) > 0 {
			matches = append(matches, RuleMatch{
				Rule:     rule,
				Records:  matched,
				Contexts: matchedCtx,
				Priority: rule.Priority,
			})
		}
	}

	sort.Slice(matches, func(i, j int) bool {
		return matches[i].Priority > matches[j].Priority
	})

	return matches
}

// MatchReleases §59.670 刀2：解除方向记录匹配（镜像 MatchRules——同一上下文
// 构建/评分缓存·消费 rule.MatchReleaseRule 而非 MatchRule）。调用方先判定
// 存在限速类+解除条件规则再调（零配置零成本）。返回结构同 MatchRules
// （RuleMatch 列表——调用方过滤 trigger 已中记录后消费）。
func (re *RuleEvaluator) MatchReleases(ctx context.Context, rules []model.DeleteRule, records []model.SeedingTorrentRecord, torrentMap map[string]*model.TorrentInfo, freeSpace int64, totalSpace int64) []RuleMatch {
	if len(rules) == 0 || len(records) == 0 {
		return nil
	}

	var clientUID uint
	if len(records) > 0 {
		clientUID = records[0].ClientUID
	}

	var globalUpSpeed, globalDownSpeed float64
	var state model.SeedingClientState
	if re.db != nil {
		if err := re.db.WithContext(ctx).Where("client_uid = ?", clientUID).First(&state).Error; err == nil {
			globalUpSpeed = state.AvgUploadSpeed
			globalDownSpeed = state.AvgDownloadSpeed
		}
	}

	now := time.Now()
	cache := re.preloadScoringCache(ctx, clientUID, records)
	var matches []RuleMatch
	for _, rule := range rules {
		matched := re.matchReleaseWithCache(rule, records, torrentMap, freeSpace, totalSpace, now, globalUpSpeed, globalDownSpeed, cache)
		if len(matched) > 0 {
			matches = append(matches, RuleMatch{
				Rule:     rule,
				Records:  matched,
				Priority: rule.Priority,
			})
		}
	}
	return matches
}

type scoringCache struct {
	latestScore   map[string]float64
	rankInCycle   map[string]int
	totalInCycle  map[string]int
	lowScoreCount map[string]int
}

func (re *RuleEvaluator) preloadScoringCache(ctx context.Context, clientUID uint, records []model.SeedingTorrentRecord) *scoringCache {
	cache := &scoringCache{
		latestScore:   make(map[string]float64, len(records)),
		rankInCycle:   make(map[string]int, len(records)),
		totalInCycle:  make(map[string]int, len(records)),
		lowScoreCount: make(map[string]int, len(records)),
	}
	if re.db == nil || len(records) == 0 {
		return cache
	}

	hashes := make([]string, 0, len(records))
	for _, r := range records {
		hashes = append(hashes, r.InfoHash)
	}

	// §59.153: preload 改读 record.last_score 列（每轮 UPSERT 的最新值——
	// 原 293 万行 scoring_logs 全表 MAX(id) GROUP BY 子查询实测 1.8s→毫秒级点查）
	type latestRow struct {
		InfoHash string
		Score    float64
		CycleID  string
	}
	var latestRows []latestRow
	// §59.37: IN 子句分块——SQLite 变量上限 999。chunk 500 安全。
	const chunk = 500
	for i := 0; i < len(hashes); i += chunk {
		end := i + chunk
		if end > len(hashes) {
			end = len(hashes)
		}
		var rows []latestRow
		if dbErr := re.db.WithContext(ctx).Model(&model.SeedingTorrentRecord{}).
			Select("info_hash, last_score as score, last_cycle_id as cycle_id").
			Where("info_hash IN ? AND last_score > 0", hashes[i:end]).
			Find(&rows).Error; dbErr != nil {
			re.logger.Warn("preload scoring cache: query last_score failed", zap.Error(dbErr))
			continue
		}
		latestRows = append(latestRows, rows...)
	}

	cycleIDs := make(map[string]struct{})
	for _, row := range latestRows {
		cache.latestScore[row.InfoHash] = row.Score
		if row.CycleID != "" {
			cycleIDs[row.CycleID] = struct{}{}
		}
	}

	if len(cycleIDs) > 0 {
		cidList := make([]string, 0, len(cycleIDs))
		for cid := range cycleIDs {
			cidList = append(cidList, cid)
		}

		type cycleTotal struct {
			CycleID string
			Count   int64
		}
		var totals []cycleTotal
		if dbErr := re.db.WithContext(ctx).Model(&model.ScoringLog{}).
			Select("cycle_id, COUNT(*) as count").
			Where("cycle_id IN ?", cidList).
			Group("cycle_id").
			Find(&totals).Error; dbErr != nil {
			re.logger.Warn("preload scoring cache: query cycle totals failed", zap.Error(dbErr))
		}
		cycleCountMap := make(map[string]int, len(totals))
		for _, t := range totals {
			cycleCountMap[t.CycleID] = int(t.Count)
		}

		for _, row := range latestRows {
			if row.CycleID != "" {
				cache.totalInCycle[row.InfoHash] = cycleCountMap[row.CycleID]
			}
		}

		for _, row := range latestRows {
			if row.CycleID == "" {
				continue
			}
			var rank int64
			if dbErr := re.db.WithContext(ctx).Model(&model.ScoringLog{}).
				Where("cycle_id = ? AND score <= ?", row.CycleID, row.Score).
				Count(&rank).Error; dbErr != nil {
				re.logger.Warn("preload scoring cache: query rank failed", zap.Error(dbErr))
			}
			cache.rankInCycle[row.InfoHash] = int(rank)
		}
	}

	cutoff := time.Now().Add(-scoringCutoffHours)
	type lowRow struct {
		InfoHash string
		Count    int64
	}
	var lowRows []lowRow
	if dbErr := re.db.WithContext(ctx).Model(&model.ScoringLog{}).
		Select("info_hash, COUNT(*) as count").
		Where("client_uid = ? AND info_hash IN ? AND score < ? AND created_at > ?",
			clientUID, hashes, 5.0, cutoff).
		Group("info_hash").
		Find(&lowRows).Error; dbErr != nil {
		re.logger.Warn("preload scoring cache: query low score counts failed", zap.Error(dbErr))
	}
	for _, row := range lowRows {
		cache.lowScoreCount[row.InfoHash] = int(row.Count)
	}

	return cache
}

func (re *RuleEvaluator) matchRuleWithCache(ctx context.Context, r model.DeleteRule, records []model.SeedingTorrentRecord, torrentMap map[string]*model.TorrentInfo, freeSpace int64, totalSpace int64, now time.Time, globalUpSpeed, globalDownSpeed float64, cache *scoringCache) ([]model.SeedingTorrentRecord, []*rule.Context) {
	if r.Conditions == "" && r.Expr == "" {
		return nil, nil
	}

	activeUploads, activeDownloads := countActiveStates(torrentMap)

	var matched []model.SeedingTorrentRecord
	var matchedCtx []*rule.Context
	for _, rec := range records {
		var ti *model.TorrentInfo
		if torrentMap != nil {
			ti = torrentMap[rec.InfoHash]
		}

		var score float64
		var rankInt, lowCountInt int
		if cache != nil {
			score = cache.latestScore[rec.InfoHash]
			rankInt = cache.rankInCycle[rec.InfoHash]
			lowCountInt = cache.lowScoreCount[rec.InfoHash]
		}

		rc := toRuleContext(&rec, ti, freeSpace, totalSpace, now, activeUploads, activeDownloads, globalUpSpeed, globalDownSpeed, score, rankInt, lowCountInt)

		if rule.MatchRule(rc, &r) {
			matched = append(matched, rec)
			matchedCtx = append(matchedCtx, rc)
		}
	}

	if r.DeleteNum > 0 && len(matched) > r.DeleteNum {
		matched = matched[:r.DeleteNum]
		matchedCtx = matchedCtx[:r.DeleteNum]
	}

	return matched, matchedCtx
}

// matchReleaseWithCache §59.670 刀2：解除方向单规则匹配（镜像
// matchRuleWithCache——同一 toRuleContext 上下文构建·消费
// rule.MatchReleaseRule）。无 DeleteNum 截断（解除非删除·无需限量）。
func (re *RuleEvaluator) matchReleaseWithCache(r model.DeleteRule, records []model.SeedingTorrentRecord, torrentMap map[string]*model.TorrentInfo, freeSpace int64, totalSpace int64, now time.Time, globalUpSpeed, globalDownSpeed float64, cache *scoringCache) []model.SeedingTorrentRecord {
	if r.ReleaseConditions == "" {
		return nil
	}

	activeUploads, activeDownloads := countActiveStates(torrentMap)

	var matched []model.SeedingTorrentRecord
	for _, rec := range records {
		var ti *model.TorrentInfo
		if torrentMap != nil {
			ti = torrentMap[rec.InfoHash]
		}

		var score float64
		var rankInt, lowCountInt int
		if cache != nil {
			score = cache.latestScore[rec.InfoHash]
			rankInt = cache.rankInCycle[rec.InfoHash]
			lowCountInt = cache.lowScoreCount[rec.InfoHash]
		}

		rc := toRuleContext(&rec, ti, freeSpace, totalSpace, now, activeUploads, activeDownloads, globalUpSpeed, globalDownSpeed, score, rankInt, lowCountInt)

		if rule.MatchReleaseRule(rc, &r) {
			matched = append(matched, rec)
		}
	}

	return matched
}

func countActiveStates(torrentMap map[string]*model.TorrentInfo) (uploads, downloads int) {
	if torrentMap == nil {
		return 0, 0
	}
	for _, ti := range torrentMap {
		switch ti.State {
		case "uploading", "stalledUP", "forcedUP":
			uploads++
		case "downloading", "stalledDL", "forcedDL", "metaDL", "forcedMetaDL":
			downloads++
		}
	}
	return
}

type ruleCondition struct {
	Field    string `json:"field"`
	Operator string `json:"operator"`
	Value    string `json:"value"`
	// §59.596: 前端时长单位键（minutes/hours/days）——求值零消费（value 恒
	// 字段底层单位）·ValidateConditions 白名单校验+回显还原用。
	Unit string `json:"unit,omitempty"`
}

func ParseConditions(conditionsJSON string) []ruleCondition {
	if conditionsJSON == "" {
		return nil
	}
	var conditions []ruleCondition
	if err := json.Unmarshal([]byte(conditionsJSON), &conditions); err != nil {
		return nil
	}
	return conditions
}

func MatchContext(rc *RuleContext, conditions []ruleCondition) bool {
	return MatchContextWithLogic(rc, conditions, "and")
}

func MatchContextWithLogic(rc *RuleContext, conditions []ruleCondition, logic string) bool {
	if len(conditions) == 0 {
		return false
	}
	if logic == "or" {
		for _, cond := range conditions {
			if evalCondition(rc, cond) {
				return true
			}
		}
		return false
	}
	for _, cond := range conditions {
		if !evalCondition(rc, cond) {
			return false
		}
	}
	return true
}

func evalCondition(rc *RuleContext, cond ruleCondition) bool {
	fv, known := rc.fieldValue(cond.Field)
	if !known {
		// 15 刀3 F-01（v0.0.1661）: 未知字段统一拒绝（原字符串类
		// true+default true 放行——拼错操作符〔如 biggerThen〕落入
		// default 致条件恒真·规则静默生效）。与 rule 包统一口径；
		// 29 实态取证零未知形态——改拒绝零兼容风险。配置期拦截=
		// ValidateConditions（与 ValidateExpr 对称）。
		return false
	}

	result := false
	switch cond.Operator {
	case "equals", "==":
		result = fv == cond.Value
	case "not_equals", "!=":
		result = fv != cond.Value
	case "contains":
		result = strings.Contains(fv, cond.Value)
	case "not_contains":
		result = !strings.Contains(fv, cond.Value)
	case "bigger", ">":
		result = compareNumeric(fv, cond.Value) > 0
	case "smaller", "<":
		result = compareNumeric(fv, cond.Value) < 0
	case "bigger_eq", ">=":
		result = compareNumeric(fv, cond.Value) >= 0
	case "smaller_eq", "<=":
		result = compareNumeric(fv, cond.Value) <= 0
	case "includeIn":
		result = includeIn(fv, cond.Value)
	case "notIncludeIn":
		result = !includeIn(fv, cond.Value)
	case "regExp":
		result = matchRegExp(fv, cond.Value)
	case "notRegExp":
		result = !matchRegExp(fv, cond.Value)
	default:
		// 15 刀3 F-01（v0.0.1661）: 未知操作符拒绝（原 true 放行——
		// 拼错操作符〔如 biggerThen〕恒真·删种规则误删风险）。配置期
		// 拦截=ValidateConditions 操作符白名单。
		result = false
	}

	if rc.logger != nil {
		rc.logger.Debug("rule eval condition",
			zap.String("field", cond.Field),
			zap.String("operator", cond.Operator),
			zap.String("condValue", cond.Value),
			zap.String("fieldValue", fv),
			zap.Bool("known", known),
			zap.Bool("result", result),
			zap.String("torrentID", rc.Record.TorrentID),
		)
	}

	return result
}

func compareNumeric(fieldVal, condVal string) int {
	fv, err1 := parseFloat(fieldVal)
	cv, err2 := parseFloat(condVal)
	if err1 != nil || err2 != nil {
		return strings.Compare(fieldVal, condVal)
	}
	switch {
	case fv < cv:
		return -1
	case fv > cv:
		return 1
	default:
		return 0
	}
}

func parseFloat(s string) (float64, error) {
	return strconv.ParseFloat(s, 64)
}

func includeIn(val, list string) bool {
	for _, item := range strings.Split(list, ",") {
		item = strings.TrimSpace(item)
		if item == val {
			return true
		}
	}
	return false
}

var regexCache struct {
	sync.RWMutex
	m map[string]*regexp.Regexp
}

func matchRegExp(s, pattern string) bool {
	regexCache.RLock()
	if regexCache.m == nil {
		regexCache.RUnlock()
		regexCache.Lock()
		if regexCache.m == nil {
			regexCache.m = make(map[string]*regexp.Regexp)
		}
		regexCache.Unlock()
		regexCache.RLock()
	}
	re, ok := regexCache.m[pattern]
	regexCache.RUnlock()
	if !ok {
		var err error
		re, err = regexp.Compile(pattern)
		if err != nil {
			return false
		}
		regexCache.Lock()
		regexCache.m[pattern] = re
		regexCache.Unlock()
	}
	return re.MatchString(s)
}
