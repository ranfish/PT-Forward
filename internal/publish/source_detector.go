package publish

import (
	"time"
	"context"
	"encoding/json"
	"github.com/ranfish/pt-forward/internal/comment"
	"sort"
	"strings"
	"sync"

	"github.com/ranfish/pt-forward/internal/model"
	"github.com/ranfish/pt-forward/internal/util"
	"go.uber.org/zap"
	"gorm.io/gorm"
)

type SourceSiteDetector struct {
	db     *gorm.DB
	logger *zap.Logger
	cache  map[string]string // group_name → site_name
	mu     sync.RWMutex
	// §59.577 刀1: 外站组注册表缓存（group_name → true·命中=外站组）
	extCache map[string]bool
	// §59.331: 当前层选的种子标识（SelectFetchSite set，logSelect 落库读）
	pendingHash string
}

func NewSourceSiteDetector(db *gorm.DB, logger *zap.Logger) *SourceSiteDetector {
	return &SourceSiteDetector{db: db, logger: logger, cache: make(map[string]string), extCache: make(map[string]bool)}
}

// ExtractGroupName 从标题末尾提取制作组名（委托至 util.ExtractGroupName）
func ExtractGroupName(title string) string {
	return util.ExtractGroupName(title)
}

type SourceDetectResult struct {
	SourceSite   string
	SourceSiteID uint
	GroupName    string
	TorrentID    string
	AutoDetected bool
}

func (d *SourceSiteDetector) Detect(ctx context.Context, title, infoHash string, coverageSites []model.SiteCoverageCache) SourceDetectResult {
	result := SourceDetectResult{}

	// §56.40: 用户配置的优先级列表优先（用户配置 > 自动检测）
	if priority := d.getSourcePriority(ctx); len(priority) > 0 && len(coverageSites) > 0 {
		siteMap := make(map[string]model.SiteCoverageCache)
		for _, c := range coverageSites {
			if c.Status == model.CoverageConfirmedHas || c.Status == model.CoverageProbablyHas {
				siteMap[c.SiteName] = c
			}
		}
		for _, siteName := range priority {
			if c, ok := siteMap[siteName]; ok {
				if site, ok := d.findEnabledCredentialSiteByName(ctx, siteName); ok {
					result.SourceSite = site.Name
					result.SourceSiteID = site.ID
					result.TorrentID = c.TorrentID
					result.AutoDetected = false
					return result
				}
			}
		}
	}

	groupName := ExtractGroupName(title)
	result.GroupName = groupName

	if groupName != "" {
		siteName := d.LookupGroup(ctx, groupName)
		if siteName != "" {
			// §59.20: Step 2 加 cookie 检查——源站无 cookie 时降级到 Step 3
			if site, ok := d.findEnabledCredentialSiteByName(ctx, siteName); ok {
				result.SourceSite = site.Name
				result.SourceSiteID = site.ID
				result.AutoDetected = true
				for _, c := range coverageSites {
					if c.SiteName == site.Name {
						result.TorrentID = c.TorrentID
						break
					}
				}
				return result
			}
		}
	}

	// 降级：覆盖数据中找第一个有 cookie 的源站
	siteMap := make(map[string]model.SiteCoverageCache)
	for _, c := range coverageSites {
		if c.Status == model.CoverageConfirmedHas || c.Status == model.CoverageProbablyHas {
			siteMap[c.SiteName] = c
		}
	}
	if len(siteMap) > 0 {
		sites, ok := d.listEnabledSourceSites(ctx)
		if !ok {
			return result
		}
		for _, site := range sites {
			if c, ok := siteMap[site.Name]; ok {
				if site.Cookie != "" {
					result.SourceSite = site.Name
					result.SourceSiteID = site.ID
					result.TorrentID = c.TorrentID
					result.AutoDetected = false
					return result
				}
			}
		}
		for siteName, c := range siteMap {
			var site model.Site
			if err := d.db.WithContext(ctx).Where("name = ? AND enabled = ?", siteName, true).First(&site).Error; err == nil {
				if site.Cookie != "" {
					result.SourceSite = site.Name
					result.SourceSiteID = site.ID
					result.TorrentID = c.TorrentID
					result.AutoDetected = false
					return result
				}
			}
		}
	}

	return result
}

// IsOfficialSite §59.593: 站点是否官组站（release_group_mappings 有该站
// 的映射行=有官组=可能是种子的初始发布站）。gate 组名空退化判定用
// （cache 值集合派生——RefreshCache 后自动跟随）。
func (d *SourceSiteDetector) IsOfficialSite(siteName string) bool {
	if siteName == "" {
		return false
	}
	d.mu.RLock()
	defer d.mu.RUnlock()
	for _, mapped := range d.cache {
		if mapped == siteName {
			return true
		}
	}
	return false
}

func (d *SourceSiteDetector) LookupGroup(ctx context.Context, groupName string) string {
	if groupName == "" {
		return ""
	}
	d.mu.RLock()
	if siteName, ok := d.cache[groupName]; ok {
		d.mu.RUnlock()
		return siteName
	}
	d.mu.RUnlock()

	// §59.211: @子组署名形态（cXcY@FRDS——§59.179 保留完整署名）——官方组是
	// @ 后段（FRDS→朋友）。全名 miss 时回退官方组键再查（克兰弗德/恐怖大师/
	// 根 三种无源站映射案：映射键 FRDS 与完整署名失配）。
	lookupName := groupName
	if util.OfficialGroupKey(groupName) != groupName {
		var sub model.ReleaseGroupMapping
		if err := d.db.WithContext(ctx).
			Where("LOWER(group_name) = LOWER(?)", groupName).
			First(&sub).Error; err != nil {
			lookupName = util.OfficialGroupKey(groupName)
		}
	}

	var mapping model.ReleaseGroupMapping
	if err := d.db.WithContext(ctx).
		Where("LOWER(group_name) = LOWER(?)", lookupName).
		First(&mapping).Error; err != nil {
		// §59.29: 缓存 miss 结果——大列表（2w+ 行）循环中未映射组名
		// 会反复触发 DB 查询（不同 title 同组名），miss 缓存消除重复查询
		d.mu.Lock()
		d.cache[groupName] = ""
		d.mu.Unlock()
		return ""
	}

	// 优先用用户修正的 site_name
	if mapping.SiteName != "" {
		d.mu.Lock()
		d.cache[groupName] = mapping.SiteName
		d.mu.Unlock()
		return mapping.SiteName
	}

	// 按 domain 模糊匹配站点表（含 alternative_domains，自动去除 www.）
	if mapping.Domain != "" {
		bareDomain := strings.TrimPrefix(strings.ToLower(mapping.Domain), "www.")
		// 13 刀3（v0.0.1656）: DB 配置数据进 LIKE 的防御纵深收编
		// （静态锚白名单外从严路径）——正常域名不含 %/_·转义幂等·
		// 配置含通配符时语义不劫持。
		pattern := "%" + util.LikeEscape(bareDomain) + "%"
		var site model.Site
		if err := d.db.WithContext(ctx).
			Where("LOWER(REPLACE(domain, 'www.', '')) LIKE ?"+util.LikeEscapeSuffix+" OR LOWER(REPLACE(base_url, 'www.', '')) LIKE ?"+util.LikeEscapeSuffix+" OR LOWER(alternative_domains) LIKE ?"+util.LikeEscapeSuffix, pattern, pattern, pattern).
			First(&site).Error; err == nil {
			resolved := site.Name
			d.mu.Lock()
			d.cache[groupName] = resolved
			d.mu.Unlock()
			return resolved
		}
	}

	return ""
}

func (d *SourceSiteDetector) RefreshCache(ctx context.Context) {
	var mappings []model.ReleaseGroupMapping
	if err := d.db.WithContext(ctx).Find(&mappings).Error; err != nil {
		d.logger.Warn("query group mappings failed", zap.Error(err))
	}
	var extGroups []model.ExternalReleaseGroup
	if err := d.db.WithContext(ctx).Find(&extGroups).Error; err != nil {
		d.logger.Warn("query external release groups failed", zap.Error(err))
	}

	d.mu.Lock()
	defer d.mu.Unlock()
	d.cache = make(map[string]string, len(mappings))
	for _, m := range mappings {
		if m.SiteName != "" {
			d.cache[m.GroupName] = m.SiteName
		}
	}
	// §59.577 刀1: 外站组缓存重建（CRUD 后 RefreshCache 联动——mappings 同款）
	d.extCache = make(map[string]bool, len(extGroups))
	for _, g := range extGroups {
		d.extCache[g.GroupName] = true
	}
}

// LookupExternalGroup §59.577 刀1: 外站组注册表查询（命中=true=外站组）。
// @子组回退镜像 LookupGroup（OfficialGroupKey——Yumi@FRDS 先例）：
// 全名 miss 时回退 @ 后段官方组键再查。miss 缓存（nil 不缓存——
// CRUD 后 RefreshCache 重建·与 mappings 缓存生命周期一致）。
func (d *SourceSiteDetector) LookupExternalGroup(ctx context.Context, groupName string) bool {
	if groupName == "" {
		return false
	}
	d.mu.RLock()
	if hit, ok := d.extCache[groupName]; ok {
		d.mu.RUnlock()
		return hit
	}
	d.mu.RUnlock()

	lookupName := groupName
	if util.OfficialGroupKey(groupName) != groupName {
		var sub model.ExternalReleaseGroup
		if err := d.db.WithContext(ctx).
			Where("LOWER(group_name) = LOWER(?)", groupName).
			First(&sub).Error; err != nil {
			lookupName = util.OfficialGroupKey(groupName)
		}
	}

	var count int64
	d.db.WithContext(ctx).Model(&model.ExternalReleaseGroup{}).
		Where("LOWER(group_name) = LOWER(?)", lookupName).
		Count(&count)
	hit := count > 0

	d.mu.Lock()
	d.extCache[groupName] = hit
	d.mu.Unlock()
	return hit
}

// HasGroupMappings 检查站点是否有官组映射
func (d *SourceSiteDetector) HasGroupMappings(ctx context.Context, site *model.Site) bool {
	if site == nil {
		return false
	}
	var count int64
	d.db.WithContext(ctx).Model(&model.ReleaseGroupMapping{}).
		Where("site_name = ? OR domain LIKE ?"+util.LikeEscapeSuffix, site.Name, "%"+util.LikeEscape(strings.ToLower(site.Domain))+"%").
		Count(&count)
	return count > 0
}

// getSourcePriority §56.40: 从 system_settings 读取用户配置的源站点优先级。
func (d *SourceSiteDetector) getSourcePriority(ctx context.Context) []string {
	var val string
	if err := d.db.WithContext(ctx).Raw("SELECT value FROM system_settings WHERE key = 'source_priority' LIMIT 1").Row().Scan(&val); err != nil {
		return nil
	}
	var priority []string
	if err := json.Unmarshal([]byte(val), &priority); err != nil {
		return nil
	}
	return priority
}

// getFetchPriority §59.20: 从 system_settings 读取用户配置的获取优先级（与 source_priority 独立）。
func (d *SourceSiteDetector) getFetchPriority(ctx context.Context) []string {
	var val string
	if err := d.db.WithContext(ctx).Raw("SELECT value FROM system_settings WHERE key = 'fetch_priority' LIMIT 1").Row().Scan(&val); err != nil {
		return nil
	}
	var priority []string
	if err := json.Unmarshal([]byte(val), &priority); err != nil {
		return nil
	}
	return priority
}

// SelectFetchSite §59.20: "获取数据"时的站点选择（制作组优先 → fetch_priority → 兜底）。
// 与 Detect()（发布流程，source_priority 优先）的区别：制作组映射优先于 fetch_priority。
// SelectFetchSite §59.61: clusterTargets = 簇 comment 解析出的直达候选
// （(client_id, save_path, name) 群内各副本 comment 聚合，调用方经
// GetClusterComments + comment.Resolve 产出）。官组链消费指向源站的候选（J1/J1b），
// 非官组链消费任意候选（J2）。nil 表示无簇数据（旧调用方等价行为）。
func (d *SourceSiteDetector) SelectFetchSite(ctx context.Context, title string, coverageSites []model.SiteCoverageCache, clusterTargets []comment.DirectTarget, infoHash ...string) SourceDetectResult {
	result := SourceDetectResult{}
	// §59.331: 层选落库标识（变参形态——现有调用/测试零改动）
	selHash := ""
	if len(infoHash) > 0 {
		selHash = infoHash[0]
	}
	d.mu.Lock()
	d.pendingHash = selHash
	d.mu.Unlock()
	defer func() { d.mu.Lock(); d.pendingHash = ""; d.mu.Unlock() }()

	siteMap := make(map[string]model.SiteCoverageCache)
	for _, c := range coverageSites {
		if c.Status == model.CoverageConfirmedHas || c.Status == model.CoverageProbablyHas {
			siteMap[c.SiteName] = c
		}
	}

	// ① 制作组映射 → 源站（有 cookie AND 在覆盖列表中）
	groupName := ExtractGroupName(title)
	result.GroupName = groupName
	if groupName != "" {
		siteName := d.LookupGroup(ctx, groupName)
		if siteName != "" {
			// §59.61 ①c: 簇 comment tid（J1 源站副本自指 / J1b 溯源指向源站）——
			// 指向源站的直达候选即原发页凭证，优先于 coverage_tid（确定性证据：
			// 文件出生地声明 vs 系统历史缓存）
			for _, ct := range clusterTargets {
				if ct.SiteName != siteName || ct.TorrentID == "" {
					continue
				}
				if site2, ok := d.findEnabledCredentialSiteByName(ctx, siteName); ok {
					result.SourceSite = site2.Name
					result.SourceSiteID = site2.ID
					result.TorrentID = ct.TorrentID
					result.AutoDetected = true
					d.logSelect("①组映射+comment_tid", groupName, site2.Name, ct.TorrentID, "cluster")
					return result
				}
			}
			// 优先：coverage 命中 + cookie → 有 tid 可直接获取
			if c, ok := siteMap[siteName]; ok {
				if site, ok := d.findEnabledCredentialSiteByName(ctx, siteName); ok {
					result.SourceSite = site.Name
					result.SourceSiteID = site.ID
					result.TorrentID = c.TorrentID
					result.AutoDetected = true
					// §59.59: 层选可观测——审计"匹配源站"正确性的回放依据（永久保留）
					d.logSelect("①组映射+coverage_tid", groupName, site.Name, c.TorrentID, c.Source)
					return result
				}
			}
			// §59.25: 无 coverage 时也允许选站（batch-fetch 场景），用搜索方式获取
			if site, ok := d.findEnabledCredentialSiteByName(ctx, siteName); ok {
				result.SourceSite = site.Name
				result.SourceSiteID = site.ID
				result.AutoDetected = true
				d.logSelect("①b组映射_搜索", groupName, site.Name, "", "")
				return result
			}
		}
	}

	// §59.61 ②a: 非官组簇 comment 直达（J2）——无组映射种子，
	// 簇内任意副本 comment 可解析即直达该站（PT0 实测 99% 覆盖）
	for _, ct := range clusterTargets {
		if ct.TorrentID == "" {
			continue
		}
		if site2, ok := d.findEnabledCredentialSiteByName(ctx, ct.SiteName); ok {
			result.SourceSite = site2.Name
			result.SourceSiteID = site2.ID
			result.TorrentID = ct.TorrentID
			result.AutoDetected = false
			d.logSelect("②a簇comment_tid", groupName, site2.Name, ct.TorrentID, "cluster")
			return result
		}
	}

	// ② fetch_priority ∩ coverage ∩ cookie
	if priority := d.getFetchPriority(ctx); len(priority) > 0 {
		for _, siteName := range priority {
			if c, ok := siteMap[siteName]; ok {
				if site, ok := d.findEnabledCredentialSiteByName(ctx, siteName); ok {
					result.SourceSite = site.Name
					result.SourceSiteID = site.ID
					result.TorrentID = c.TorrentID
					result.AutoDetected = false
					d.logSelect("②priority+coverage_tid", groupName, site.Name, c.TorrentID, c.Source)
					return result
				}
			}
		}
	}

	// ③ coverage ∩ cookie 兜底（map 遍历无序——tid 来源为确定性证据时直达，
	// §59.59 Q3b 定案保持现状）
	// §59.341 ①: 原 map 遍历无序——改按 fetch_priority 排序遍历
	// （配置内站按序在前、未配置站字典序兜底确定性）。
	{
		coverSites := make([]string, 0, len(siteMap))
		for siteName := range siteMap {
			coverSites = append(coverSites, siteName)
		}
		rank := make(map[string]int)
		for i, s := range d.getFetchPriority(ctx) {
			rank[s] = i
		}
		sort.SliceStable(coverSites, func(i, j int) bool {
			ri, oki := rank[coverSites[i]]
			rj, okj := rank[coverSites[j]]
			if oki && okj {
				return ri < rj
			}
			if oki != okj {
				return oki
			}
			return coverSites[i] < coverSites[j]
		})
		for _, siteName := range coverSites {
			c := siteMap[siteName]
			if site, ok := d.findEnabledCredentialSiteByName(ctx, siteName); ok {
				result.SourceSite = site.Name
				result.SourceSiteID = site.ID
				result.TorrentID = c.TorrentID
				result.AutoDetected = false
				d.logSelect("③coverage兜底", groupName, site.Name, c.TorrentID, c.Source)
				return result
			}
		}
	}

	// §59.337 ④: tracker-only 覆盖选站搜索——组映射/comment/coverage(tid) 全
	// miss 后的救回层：tracker 铁证（种子 announce 在该站 = confidence 1.0）
	// 仍可确定站点，只是无 tid（L0 tracker 解析不产生 tid）→ 选站 + 空 tid
	// 走搜索反查。位置最后：前四层有 tid 直达更便宜（§59.330 P1 本地决策
	// 优先于网络操作同理）。多站按 fetch_priority 单选（与 ② 对称）；
	// 无优先级命中时任选第一个有 cookie 的站（确定性兜底）。
	{
		trackerOnly := make(map[string]struct{})
		for siteName, c := range siteMap {
			if c.TorrentID == "" && c.Source == model.CoverageSourceTracker {
				trackerOnly[siteName] = struct{}{}
			}
		}
		if len(trackerOnly) > 0 {
			tryOrder := make([]string, 0, len(trackerOnly))
			for _, siteName := range d.getFetchPriority(ctx) {
				if _, ok := trackerOnly[siteName]; ok {
					tryOrder = append(tryOrder, siteName)
				}
			}
			if len(tryOrder) == 0 {
				for siteName := range trackerOnly {
					tryOrder = append(tryOrder, siteName)
				}
			}
			for _, siteName := range tryOrder {
				if site, ok := d.findEnabledCredentialSiteByName(ctx, siteName); ok {
					result.SourceSite = site.Name
					result.SourceSiteID = site.ID
					result.TorrentID = ""
					result.AutoDetected = true
					d.logSelect("④tracker覆盖_搜索", groupName, site.Name, "", model.CoverageSourceTracker)
					return result
				}
			}
		}
	}

	return result
}

// logSelect §59.59: 选站层选日志——记录命中层级/组名/站点/tid 及其证据来源，
// "为什么从这站获取"的永久回放依据。layer 为空串时不记（防御）。
func (d *SourceSiteDetector) logSelect(layer, groupName, siteName, torrentID, evidence string) {
	if layer == "" {
		return
	}
	if d.logger != nil {
		d.logger.Info("source site selected",
			zap.String("layer", layer),
			zap.String("group", groupName),
			zap.String("site", siteName),
			zap.String("tid", torrentID),
			zap.String("evidence", evidence))
	}
	// §59.331: 层选落库——error 级环境可查（freeze_events 同款先例；
	// pt4 案实证 info/debug 被吞后只能 DB 反向验证——机制化）
	d.persistSelectEvent(layer, groupName, siteName, torrentID, evidence)
}

// persistSelectEvent §59.331: 层选事件落库（失败不阻断选站）。
func (d *SourceSiteDetector) persistSelectEvent(layer, groupName, siteName, torrentID, evidence string) {
	if d.db == nil {
		return
	}
	d.mu.RLock()
	h := d.pendingHash
	d.mu.RUnlock()
	if h == "" {
		return
	}
	rec := &model.FetchSelectEvent{
		InfoHash: h, Layer: layer, GroupName: groupName,
		SiteName: siteName, TorrentID: torrentID, Evidence: evidence,
	}
	if err := d.db.Create(rec).Error; err != nil {
		// §59.691（242 实证锁面五处之一）：锁忙重试一次（§59.653 同款
		// 200ms 退避）——原「静默失败」在 242 稀疏锁环境下丢层选可观测
		// 事件（14:07 三连实证）。可观测增强非主链·重试仍败保静默语义。
		time.Sleep(200 * time.Millisecond)
		if rerr := d.db.Create(rec).Error; rerr != nil {
			_ = rerr // 静默失败——落库是可观测增强非主链（原语义保留）
		}
	}
}

// findEnabledCredentialSiteByName §59.553: 按名查启用且有凭证（cookie/api_key）
// 的站点——收敛九处逐字重复的查询条件（一处改条件九处漏的漂移风险）。
func (d *SourceSiteDetector) findEnabledCredentialSiteByName(ctx context.Context, name string) (model.Site, bool) {
	var site model.Site
	if err := d.db.WithContext(ctx).
		Where("name = ? AND enabled = ? AND (cookie != '' OR api_key != '')", name, true).
		First(&site).Error; err != nil {
		return model.Site{}, false
	}
	return site, true
}

// listEnabledSourceSites §59.553: 启用中的源站列表。
func (d *SourceSiteDetector) listEnabledSourceSites(ctx context.Context) ([]model.Site, bool) {
	var sites []model.Site
	if err := d.db.WithContext(ctx).
		Where("enabled = ? AND is_source = ?", true, true).
		Find(&sites).Error; err != nil {
		return nil, false
	}
	return sites, true
}
