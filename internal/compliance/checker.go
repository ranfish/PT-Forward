package compliance

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"time"

	"github.com/ranfish/pt-forward/internal/model"
	"github.com/ranfish/pt-forward/internal/util"
	"go.uber.org/zap"
	"gorm.io/gorm"
)

type Result struct {
	Passed   bool   `json:"passed"`
	Reason   string `json:"reason"`
	Category string `json:"category"`
}

var Pass = &Result{Passed: true}

// CheckScope §56.39: 合规检查场景（用于 scope 字段过滤）。
type CheckScope string

const (
	ScopeShare   CheckScope = "share"   // 通用（默认场景）
	ScopePublish CheckScope = "publish" // 发布检查
	ScopeReseed  CheckScope = "reseed"  // 辅种检查
)

type Checker struct {
	db     *gorm.DB
	logger *zap.Logger

	mu              sync.RWMutex
	userKeywords    []string
	userKeywordsTS  time.Time
	siteBlacklist   map[string][]string
	siteBlacklistTS time.Time

	// §56.39: DB 驱动的合规规则缓存（原始规则，按 scope 过滤后使用）
	rulesCache []model.ComplianceRule
	rulesTS    time.Time
}

func NewChecker(db *gorm.DB, logger *zap.Logger) *Checker {
	return &Checker{
		db:            db,
		logger:        logger,
		siteBlacklist: SiteCategoryBlacklist,
	}
}

// scopeMatch §56.39: 判断规则的 scope 是否匹配当前检查场景。
func scopeMatch(ruleScope string, checkScope CheckScope) bool {
	switch ruleScope {
	case model.ScopeAll:
		return true
	case model.ScopeShare:
		return checkScope == ScopeShare || checkScope == ScopePublish || checkScope == ScopeReseed
	case model.ScopePublish:
		return checkScope == ScopePublish
	case model.ScopeReseed:
		return checkScope == ScopeReseed
	case model.ScopeDownload:
		// §59.606 案B: download 档已收窄——永不匹配（存量行兼容：配了
		// 不生效·与「未知值拒绝」语义区分）
		return false
	}
	// §59.606 F-02: 未知 scope 原恒 true（当 all 全场景放行——拼错/未登记
	// 值静默生效）。改显式拒绝；getFilteredRules 对未知值打 Warn 可观测。
	return false
}

// knownScope §59.606 F-02: scope 值域登记（写入侧收窄后的合法集合——含
// download（存量兼容）。getFilteredRules 遇集合外的值打 Warn）。
func knownScope(s string) bool {
	switch s {
	case model.ScopeAll, model.ScopeShare, model.ScopePublish, model.ScopeReseed, model.ScopeDownload:
		return true
	}
	return false
}

// getRawRules §56.39: 从 DB 加载全部合规规则（5 分钟缓存）。
func (c *Checker) getRawRules(ctx context.Context) []model.ComplianceRule {
	c.mu.RLock()
	if c.rulesCache != nil && time.Since(c.rulesTS) < userKeywordCacheTTL {
		result := c.rulesCache
		c.mu.RUnlock()
		return result
	}
	c.mu.RUnlock()

	var rules []model.ComplianceRule
	if c.db != nil {
		c.db.WithContext(ctx).Find(&rules)
	}
	if len(rules) == 0 {
		// §59.692 重新回归修复：DB 空 → embed 兜底（default_rules.json 单源）。
		// 原走 keywords.go 硬编码常量〔ForbiddenGroups 仅 1 组〕——DB 异常态
		// 黑名单从 110 组缩水到 1 组。embed 与 DB 同走 SyncComplianceRulesToDB
		// 同源——fallback 后三源收敛单源〔keywords.go 常量仅 embed 解析失败的
		// 最终兜底——编译期资产损坏态〕。
		// 不进 rulesCache：DB 规则直写〔无 InvalidateCache 的场景——测试直写
		// 实证缓存遮蔽 5 分钟盲〕后立即可见——embed 每次现解析（140 条微秒级）。
		if embedRules, err := LoadDefaultRules(); err == nil && len(embedRules) > 0 {
			out := make([]model.ComplianceRule, 0, len(embedRules))
			for _, r := range embedRules {
				out = append(out, model.ComplianceRule{
					RuleType: r.RuleType,
					Pattern:  r.Pattern,
					Category: r.Category,
					SiteCode: r.SiteCode,
					Scope:    r.Scope,
					Source:   "builtin",
				})
			}
			return out
		}
		return nil
	}

	c.mu.Lock()
	c.rulesCache = rules
	c.rulesTS = time.Now()
	c.mu.Unlock()

	return rules
}

// getFilteredRules §56.39: 按 scope 过滤规则，返回三类关键词列表。
func (c *Checker) getFilteredRules(ctx context.Context, scope CheckScope) (adult, forbidden, group []string) {
	rules := c.getRawRules(ctx)
	for _, r := range rules {
		if !scopeMatch(r.Scope, scope) {
			// §59.606 F-02: 未知 scope 值可见化（download 为已知收窄值·
			// 语义明确不打扰日志；集合外=数据异常——打 Warn 防静默）
			if !knownScope(r.Scope) && c.logger != nil {
				c.logger.Warn("compliance rule with unknown scope skipped",
					zap.String("scope", r.Scope), zap.String("pattern", r.Pattern))
			}
			continue
		}
		switch r.RuleType {
		case model.RuleTypeAdult:
			adult = append(adult, r.Pattern)
		case model.RuleTypeForbiddenKeyword:
			forbidden = append(forbidden, r.Pattern)
		case model.RuleTypeForbiddenGroup:
			group = append(group, r.Pattern)
		}
	}
	// DB 过滤后某类型为空 → 不 fallback（用户可能故意只配置某场景）
	// 仅当 DB 完全为空时才 fallback 到硬编码
	if len(rules) == 0 {
		return AdultKeywords, ForbiddenTransferKeywords, ForbiddenGroups
	}
	return adult, forbidden, group
}

// InvalidateCache §56.21 Q6: CRUD 触发缓存失效。
func (c *Checker) InvalidateCache() {
	c.mu.Lock()
	c.rulesCache = nil
	c.userKeywords = nil
	c.siteBlacklist = nil
	c.mu.Unlock()
}

func (c *Checker) Check(ctx context.Context, title string) *Result {
	return c.checkFull(ctx, title, "", ScopeShare)
}

// CheckWithTitleAndSubtitle §56.39: 带 subtitle 的合规检查（修复 DetectAdult subtitle 接入遗漏）。
func (c *Checker) CheckWithTitleAndSubtitle(ctx context.Context, title, subtitle string) *Result {
	return c.checkFull(ctx, title, subtitle, ScopeShare)
}

// CheckWithScope §56.40: 指定场景的合规检查（规则测试用）。
func (c *Checker) CheckWithScope(ctx context.Context, title, subtitle string, scope CheckScope) *Result {
	return c.checkFull(ctx, title, subtitle, scope)
}

// checkFull §59.489: isMusicOpt 变参——音乐种分流（音乐不存在成人内容·
// 用户定案 2026-11-08）：跳过 adult 段（DB adult 规则+DetectAdult 四正则）。
// School Rumble 案：文件夹名 [2005.04.27] 日期前缀命中 bracket_date 规则
// 误判系统禁转——音乐语境 [YYYY.MM.DD] 是发行日期标准命名法（影视/综合
// 站才是成人特征）。保留：禁转词/禁转组/用户词/站点黑名单（音乐≠免疫
// 禁转——皇后 ShareRule R7 依赖）。
// CheckOptions §59.638: 豆瓣判据扩展后的参数形态（isMusic/hasDouban 显式
// 化——编译器强制调用点更新·变参漏传=静默 false 的回归面根除）。
type CheckOptions struct {
	IsMusic   bool
	HasDouban bool // §59.638: 豆瓣链接存在（影视）——adult 域放行判据
}

func (c *Checker) checkFull(ctx context.Context, title, subtitle string, scope CheckScope, isMusicOpt ...bool) *Result {
	if title == "" && subtitle == "" {
		return Pass
	}
	isMusic := false
	for _, v := range isMusicOpt {
		if v {
			isMusic = true
			break
		}
	}
	return c.checkFullWithDouban(ctx, title, subtitle, scope, CheckOptions{IsMusic: isMusic})
}

// checkFullWithDouban §59.638: 带 hasDouban 的完整判定（豆瓣判据入口——
// 语义：豆瓣不收录色情影视+PT 站非色情发布必带豆瓣（用户定案·领域权威
// 一票）——命中成人关键词/qui 正则但有豆瓣 → 放行 adult 段继续查禁转/
// 组/用户词。无豆瓣=不能证明非色情=保守拦（与 gate nil detector 同哲学）。
func (c *Checker) checkFullWithDouban(ctx context.Context, title, subtitle string, scope CheckScope, opts CheckOptions) *Result {
	isMusic := opts.IsMusic

	// §56.39: 从 DB 加载规则并按 scope 过滤（缓存 5 分钟）
	adult, forbidden, group := c.getFilteredRules(ctx, scope)

	// §56.2x: 预计算 lowercase + matchKeyword 防误伤统一入口（ASCII 词边界/中文子串）
	titleLower := strings.ToLower(title)
	subtitleLower := strings.ToLower(subtitle)

	// §59.294: 成人豁免单点守卫——A1 关键词循环与 A2 DetectAdult 结构化正则
	// 共用前置（原豁免散在两处（isBenignXXX 在 A2 内、§59.292 补进 A1）——
	// 改一漏一结构性风险（xXx 电影案实证）；上提单点后任何成人判据命中前
	// 先过豁免）
	// §59.489: isMusic 整段旁路（音乐不存在成人内容·用户定案）
	if !isMusic {
		if adultExempted(titleLower, subtitleLower) {
			goto forbiddenCheck
		}

		for _, kw := range adult {
			if matchKeyword(kw, title, titleLower) || matchKeyword(kw, subtitle, subtitleLower) {
				// §56.2x: 中文误报排除（成人教育/高考/大学/学院）
				if isChineseFalsePositive(title, kw) || isChineseFalsePositive(subtitle, kw) {
					continue
				}
				// §59.638: 豆瓣放行（用户定案：豆瓣不收录色情+PT 非色情发布必带
				// 豆瓣——领域权威一票。命中词+有豆瓣=非色情·跳过 adult 段）
				if opts.HasDouban {
					goto forbiddenCheck
				}
				return &Result{Passed: false, Reason: kw, Category: "adult"}
			}
		}

		// qui 精确正则检测（JAV 番号 / 日期格式 / XXX 关键词），补充关键词无法覆盖的结构化模式
		if matched, reason := DetectAdult(title, subtitle); matched {
			// §59.638: A2 同款豆瓣放行（一致性——日期格式正则本身有误伤面）
			if opts.HasDouban {
				goto forbiddenCheck
			}
			return &Result{Passed: false, Reason: reason, Category: "adult"}
		}
	}

forbiddenCheck:

	for _, kw := range forbidden {
		if matchKeyword(kw, title, titleLower) || matchKeyword(kw, subtitle, subtitleLower) {
			return &Result{Passed: false, Reason: kw, Category: "forbidden_transfer"}
		}
	}

	// §59.692 刀2：forbidden_group 匹配改造——Contains→组名提取+EqualFold
	// 〔标题组名后缀语义——不含标题中间·防误匹配〕。
	if extracted := util.ExtractGroupName(title); extracted != "" {
		for _, g := range group {
			if strings.EqualFold(extracted, g) {
				return &Result{Passed: false, Reason: g, Category: "forbidden_group"}
			}
		}
	}

	userKws := c.getUserKeywords(ctx)
	for _, kw := range userKws {
		if kw == "" {
			continue
		}
		if matchKeyword(kw, title, titleLower) || matchKeyword(kw, subtitle, subtitleLower) {
			return &Result{Passed: false, Reason: kw, Category: "user_filter"}
		}
	}

	return Pass
}

// CheckWithSite §59.489: isMusicOpt 变参——音乐种分流（见 checkFull 文档）。
// 现有调用（影视链）零改动。
func (c *Checker) CheckWithSite(ctx context.Context, title, siteName string, isMusicOpt ...bool) *Result {
	r := c.checkFull(ctx, title, "", ScopePublish, isMusicOpt...)
	if !r.Passed {
		return r
	}
	return c.checkSite(ctx, title, siteName)
}

// CheckWithSiteOpts §59.638: 带 CheckOptions 的站点检查（豆瓣判据入口——
// 调用方传 meta.DoubanURL != ""）。checkSite 独立第二段不受豆瓣影响
// （馒头 adult 类目黑名单双保险保持）。
func (c *Checker) CheckWithSiteOpts(ctx context.Context, title, siteName string, opts CheckOptions) *Result {
	r := c.checkFullWithDouban(ctx, title, "", ScopePublish, opts)
	if !r.Passed {
		return r
	}
	return c.checkSite(ctx, title, siteName)
}

func (c *Checker) checkSite(ctx context.Context, title, siteName string) *Result {

	if siteName == "" {
		return Pass
	}

	blacklist := c.getSiteBlacklist(ctx)
	if cats, ok := blacklist[siteName]; ok && len(cats) > 0 {
		sourceCat := c.lookupSourceCategory(ctx, title, siteName)
		if sourceCat != "" {
			for _, blockedCat := range cats {
				// 13 刀3 F-01（v0.0.1656）: 空串守卫——Contains(x, "")
				// 恒真·配置含空串条目即该站全部种子被拒。与同函数
				// catExcludes 循环（:305 if cat == "" { continue }）纪律
				// 对齐（原一处有一处无的明确不一致）。
				if blockedCat == "" {
					continue
				}
				if strings.Contains(sourceCat, blockedCat) {
					return &Result{Passed: false, Reason: siteName + ":" + blockedCat, Category: "site_blacklist"}
				}
			}
		}
	}

	return Pass
}

// CheckWithTask 辅种域检查。§59.638 注：辅种 title 级检查——无 metadata
// 上下文（豆瓣判据 false=保守拦·等同现状零回归。辅种任务的站点黑名单/
// 关键词排除继续生效——辖域正交）。
func (c *Checker) CheckWithTask(ctx context.Context, title string, task *model.ReseedTask) *Result {
	r := c.checkFull(ctx, title, "", ScopeReseed)
	if !r.Passed {
		return r
	}

	if task == nil {
		return Pass
	}

	var titleExcludes []string
	if task.TitleKeywordExcludes != "" {
		_ = json.Unmarshal([]byte(task.TitleKeywordExcludes), &titleExcludes)
	}
	for _, kw := range titleExcludes {
		if kw == "" {
			continue
		}
		if strings.Contains(title, kw) || strings.Contains(strings.ToLower(title), strings.ToLower(kw)) {
			return &Result{Passed: false, Reason: kw, Category: "task_exclude:keyword"}
		}
	}

	var groupExcludes []string
	if task.ReleaseGroupExcludes != "" {
		_ = json.Unmarshal([]byte(task.ReleaseGroupExcludes), &groupExcludes)
	}
	if len(groupExcludes) > 0 {
		groupName := extractReleaseGroup(title)
		for _, g := range groupExcludes {
			if g == "" {
				continue
			}
			if strings.EqualFold(groupName, g) {
				return &Result{Passed: false, Reason: g, Category: "task_exclude:group"}
			}
		}
	}

	var catExcludes []string
	if task.CategoryExcludes != "" {
		_ = json.Unmarshal([]byte(task.CategoryExcludes), &catExcludes)
	}
	if len(catExcludes) > 0 {
		sourceCat := c.lookupSourceCategory(ctx, title, "")
		if sourceCat != "" {
			for _, cat := range catExcludes {
				if cat == "" {
					continue
				}
				if strings.Contains(sourceCat, cat) {
					return &Result{Passed: false, Reason: cat, Category: "task_exclude:category"}
				}
			}
		}
	}

	return Pass
}

const userKeywordCacheTTL = 5 * time.Minute

func (c *Checker) getUserKeywords(ctx context.Context) []string {
	if c.db == nil {
		return nil
	}
	c.mu.RLock()
	if time.Since(c.userKeywordsTS) < userKeywordCacheTTL && c.userKeywords != nil {
		result := c.userKeywords
		c.mu.RUnlock()
		return result
	}
	c.mu.RUnlock()

	var raw string
	if err := c.db.WithContext(ctx).
		Table("system_settings").
		Where("key = ?", "compliance_user_keywords").
		Select("value").Row().Scan(&raw); err != nil {
		return nil
	}

	var kws []string
	if raw != "" {
		_ = json.Unmarshal([]byte(raw), &kws)
	}

	c.mu.Lock()
	c.userKeywords = kws
	c.userKeywordsTS = time.Now()
	c.mu.Unlock()

	return kws
}

func (c *Checker) getSiteBlacklist(ctx context.Context) map[string][]string {
	c.mu.RLock()
	if c.siteBlacklist != nil && time.Since(c.siteBlacklistTS) < userKeywordCacheTTL {
		result := c.siteBlacklist
		c.mu.RUnlock()
		return result
	}
	c.mu.RUnlock()

	result := make(map[string][]string)
	for k, v := range SiteCategoryBlacklist {
		result[k] = v
	}

	// nil 安全（§59.489 测试锚暴露：getUserKeywords/lookupSourceCategory 均有
	// 此守卫·本函数漏——nil db 单测构造 CheckWithSite 即 panic）
	if c.db == nil {
		return result
	}

	var raw string
	if err := c.db.WithContext(ctx).
		Table("system_settings").
		Where("key = ?", "compliance_site_blacklist").
		Select("value").Row().Scan(&raw); err == nil && raw != "" {
		var userBL map[string][]string
		if json.Unmarshal([]byte(raw), &userBL) == nil {
			for site, cats := range userBL {
				result[site] = cats
			}
		}
	}

	c.mu.Lock()
	c.siteBlacklist = result
	c.siteBlacklistTS = time.Now()
	c.mu.Unlock()

	return result
}

func (c *Checker) lookupSourceCategory(ctx context.Context, title, siteName string) string {
	if c.db == nil {
		return ""
	}
	var sourceCat string
	if siteName != "" {
		_ = c.db.WithContext(ctx).Model(&model.RSSTorrentSeen{}).
			Where("site_name = ? AND title = ?", siteName, title).
			Select("source_category").Limit(1).Row().Scan(&sourceCat)
	}
	if sourceCat == "" {
		_ = c.db.WithContext(ctx).Model(&model.RSSTorrentSeen{}).
			Where("title = ?", title).
			Select("source_category").Limit(1).Row().Scan(&sourceCat)
	}
	return sourceCat
}

func extractReleaseGroup(title string) string {
	idx := strings.LastIndex(title, "-")
	if idx < 0 || idx == len(title)-1 {
		return ""
	}
	group := title[idx+1:]
	dotIdx := strings.LastIndex(group, ".")
	if dotIdx >= 0 {
		group = group[:dotIdx]
	}
	return strings.TrimSpace(group)
}

// adultExempted §59.294: 成人内容豁免单点守卫（A1 关键词 + A2 结构化正则
// 共用前置）。当前豁免面：xXx 电影系列（isBenignXXX——2002/2005/2017 年份
// + Xander Cage 片名白名单）。新增豁免（未来误判案）只加此处。
func adultExempted(titleLower, subtitleLower string) bool {
	if strings.Contains(titleLower, "xxx") || strings.Contains(subtitleLower, "xxx") {
		if isBenignXXX(titleLower, subtitleLower) {
			return true
		}
	}
	return false
}
