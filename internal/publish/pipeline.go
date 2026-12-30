package publish

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/ranfish/pt-forward/internal/compliance"
	"github.com/ranfish/pt-forward/internal/event"
	"github.com/ranfish/pt-forward/internal/fingerprint"
	"github.com/ranfish/pt-forward/internal/imagehost"
	"github.com/ranfish/pt-forward/internal/metadata"
	"github.com/ranfish/pt-forward/internal/model"
	"github.com/ranfish/pt-forward/internal/notification"
	"github.com/ranfish/pt-forward/internal/ptgen"
	"github.com/ranfish/pt-forward/internal/pusher"
	"github.com/ranfish/pt-forward/internal/screenshot"
	"github.com/ranfish/pt-forward/internal/setting"
	"github.com/ranfish/pt-forward/internal/titleparser"
	"github.com/ranfish/pt-forward/internal/util"
	"go.uber.org/zap"
	"gorm.io/gorm"
)

var reTMDBID = regexp.MustCompile(`(?:themoviedb\.org|tmdb\.org)/(?:movie|tv)/(\d+)`)

type Pipeline struct {
	db                *gorm.DB
	logger            *zap.Logger
	siteProvider      model.SiteInfoProvider
	clientProvider    model.DownloaderProvider
	ptgen             *ptgen.Provider
	completionWatcher model.CompletionWatcher
	notifyService     *notification.Service
	// siteCircuit §59.768: 发布域站点熔断器〔executor 经 e.pipe.siteCircuit
	// 消费——三链+repush+auto 一处全覆盖〕
	siteCircuit *SiteCircuit
	// runtimeCfg §59.768: 熔断配置动态读〔settings 版本化缓存〕
	runtimeCfg        *setting.RuntimeConfig
	screenshotConfig  *screenshot.Config
	artifactGenerator *PublishArtifactGenerator
	limitGuard        *PublishLimitGuard
	declarationFilter *DeclarationFilter
	complianceChecker *compliance.Checker
	metadataFetcher   *metadata.Fetcher
	imageHostStrategy string
	// §59.254 附: settings 引用——截图策略运行时动态读（改配置即生效，
	// 免重启。此前启动快照注入——用户改 local_upload 后不生效 PT30 实证）
	settingsRepo  *setting.Repository
	imageHostMgr  *imagehost.Manager
	pusher        *pusher.Pusher // §56.30: 发布后自动加种
	wsBroadcaster event.WSBroadcaster
	// §59.146: TagApplier 灰度站点查询（nil=关闭；返回 settings 逗号分隔串）
	// §59.593: 源站映射 gate 依赖（NoTransferGateBlock 组映射身份判定）
	// ——main 装配注入；nil 保守拦（测试/降级语义）
	sourceSiteDetector *SourceSiteDetector
}

// SetSourceDetector §59.593: 源站映射注入（main 装配——gate 消费）。
func (p *Pipeline) SetSourceDetector(d *SourceSiteDetector) { p.sourceSiteDetector = d }

func NewPipeline(db *gorm.DB, logger *zap.Logger, settingsRepo ptgen.SettingGetter) *Pipeline {
	logger = logger.With(zap.String("component", "publish"))
	return &Pipeline{
		db:         db,
		logger:     logger,
		ptgen:      ptgen.NewProvider(db, logger, settingsRepo),
		limitGuard: NewPublishLimitGuard(db, logger),
		// §59.294: 内建默认 compliance checker（单通道化后 nil 即缺陷——
		// 构造即装配；main.go 显式 Set 仍可覆写同款实例）
		complianceChecker: compliance.NewChecker(db, logger),
	}
}

func (p *Pipeline) SetSiteProvider(sp model.SiteInfoProvider) {
	p.siteProvider = sp
}

func (p *Pipeline) SetClientProvider(cp model.DownloaderProvider) {
	p.clientProvider = cp
}

func (p *Pipeline) SetPTGenEndpoints(endpoints string) {
	if p.ptgen != nil {
		p.ptgen.SetEndpoints(endpoints)
	}
}

func (p *Pipeline) SetPTGenAPIKey(key string) {
	if p.ptgen != nil {
		p.ptgen.SetAPIKey(key)
	}
}

func (p *Pipeline) SetDeclarationFilter(df *DeclarationFilter) {
	p.declarationFilter = df
}

func (p *Pipeline) SetComplianceChecker(c *compliance.Checker) {
	p.complianceChecker = c
}

func (p *Pipeline) SetMetadataFetcher(f *metadata.Fetcher) {
	p.metadataFetcher = f
}

func (p *Pipeline) SetImageHostStrategy(strategy string) {
	if strategy != "" {
		p.imageHostStrategy = strategy
	}
}

// SetSettingsRepository §59.254 附: 注入 settings 仓库（运行时动态读策略）
func (p *Pipeline) SetSettingsRepository(repo *setting.Repository) {
	p.settingsRepo = repo
}

func (p *Pipeline) SetWSBroadcaster(b event.WSBroadcaster) {
	p.wsBroadcaster = b
}

func (p *Pipeline) SetImageHostManager(mgr *imagehost.Manager) {
	p.imageHostMgr = mgr
	if p.artifactGenerator != nil {
		p.artifactGenerator.SetImageHostManager(mgr)
	}
}

// SetPusher §56.30: 注入 pusher 用于发布后自动加种。
func (p *Pipeline) SetPusher(pusher *pusher.Pusher) {
	p.pusher = pusher
}

// isDetailFirst §56.18: 从 publish_settings 读取海报优先级 toggle。

// loadTitleRules §56.19: 从 DB 加载目标站的标题校验规则。
func (p *Pipeline) loadTitleRules(siteCode string) []model.TitleRule {
	if p.db == nil {
		return nil
	}
	var rules []model.TitleRule
	// 查全局规则（site_code=''）+ 目标站规则
	p.db.Where("site_code = ? OR site_code = ?", siteCode, "").Find(&rules)
	return rules
}

// getExistingStrategy §56.23: 从 DB 读取目标站的已存在种子策略。

func (p *Pipeline) SetCompletionWatcher(w model.CompletionWatcher) {
	p.completionWatcher = w
}

func (p *Pipeline) SetNotifyService(ns *notification.Service) {
	p.notifyService = ns
	// §59.768: 熔断器随通知注入创建〔通知消费 notification.Service——
	// DispatchBackground 适配〕
	if p.siteCircuit == nil {
		// §59.769〔观察项修〕: logger 注入——原恒 nil 致熔断 Warn 零留痕
		p.siteCircuit = NewSiteCircuit(p.circuitNotifier(), p.logger)
	}
}

// SetArtifactRuntimeConfig §59.255: 透传给 artifactGenerator（截图五参数运行时化）
func (p *Pipeline) SetArtifactRuntimeConfig(rc *setting.RuntimeConfig) {
	p.runtimeCfg = rc
	if p.artifactGenerator != nil {
		p.artifactGenerator.SetRuntimeConfig(rc)
	}
}

func (p *Pipeline) SetScreenshotConfig(cfg screenshot.Config) {
	p.screenshotConfig = &cfg
	p.artifactGenerator = NewPublishArtifactGenerator(&cfg, p.logger)
	// §56.17 决策 2: 如果 imageHostMgr 已设置，传递给新生成的 artifactGenerator
	if p.imageHostMgr != nil {
		p.artifactGenerator.SetImageHostManager(p.imageHostMgr)
	}
}

func (p *Pipeline) CreateTask(ctx context.Context, task *model.PublishTask) error {
	task.Status = model.PublishTaskPending
	return p.db.WithContext(ctx).Create(task).Error
}

func (p *Pipeline) GetTask(ctx context.Context, id uint) (*model.PublishTask, error) {
	var task model.PublishTask
	err := p.db.WithContext(ctx).First(&task, id).Error
	if err != nil {
		return nil, err
	}
	return &task, nil
}

func (p *Pipeline) ListTasks(ctx context.Context, offset, limit int) ([]model.PublishTask, int64, error) {
	var tasks []model.PublishTask
	var total int64

	if err := p.db.WithContext(ctx).Model(&model.PublishTask{}).Count(&total).Error; err != nil {
		return nil, 0, err
	}
	err := p.db.WithContext(ctx).Order("created_at DESC").
		Offset(offset).Limit(limit).
		Find(&tasks).Error
	return tasks, total, err
}

func (p *Pipeline) Update(ctx context.Context, task *model.PublishTask) error {
	return p.db.WithContext(ctx).Save(task).Error
}

func (p *Pipeline) UpdateTaskStatus(ctx context.Context, id uint, status model.PublishTaskStatus) error {
	return p.db.WithContext(ctx).Model(&model.PublishTask{}).
		Where("id = ?", id).
		Updates(map[string]interface{}{
			"status":     status,
			"updated_at": time.Now(),
		}).Error
}

func (p *Pipeline) DeleteTask(ctx context.Context, id uint) error {
	return p.db.WithContext(ctx).Delete(&model.PublishTask{}, id).Error
}

func (p *Pipeline) CreateCandidate(ctx context.Context, candidate *model.PublishCandidate) error {
	return p.db.WithContext(ctx).Create(candidate).Error
}

func (p *Pipeline) GetCandidate(ctx context.Context, id uint) (*model.PublishCandidate, error) {
	var candidate model.PublishCandidate
	err := p.db.WithContext(ctx).First(&candidate, id).Error
	if err != nil {
		return nil, err
	}
	return &candidate, nil
}

func (p *Pipeline) DeleteCandidate(ctx context.Context, id uint) error {
	return p.db.WithContext(ctx).Delete(&model.PublishCandidate{}, id).Error
}

func (p *Pipeline) AnalyzePTGen(ctx context.Context, name string) (*model.PTGenResult, error) {
	if p.ptgen == nil {
		return nil, nil
	}
	return p.ptgen.Query(ctx, name)
}

// AnalyzePTGenForce §59.173: 强制刷新 PTGen——绕缓存直连 API+写穿。
// 手动重获按钮语义（"点了重获就要新的"）；批量获取等自动化路径仍走缓存版。
func (p *Pipeline) AnalyzePTGenForce(ctx context.Context, name string) (*model.PTGenResult, error) {
	if p.ptgen == nil {
		return nil, nil
	}
	return p.ptgen.QueryForce(ctx, name)
}

// ptgenToMap 把 PTGenResult 字段填入 map（AnalyzeTorrent wrapper 向后兼容用）。
// 字段映射保持与 v0.0.278 之前的 AnalyzeTorrent 一致。
func ptgenToMap(r *model.PTGenResult, result map[string]interface{}) {
	if r == nil {
		return
	}
	if r.RawBBCode != "" {
		result["description"] = r.RawBBCode
	}
	if r.PosterURL != "" {
		result["poster_url"] = r.PosterURL
	}
	if r.DoubanURL != "" {
		result["douban_link"] = r.DoubanURL
	}
	if r.IMDBURL != "" {
		result["imdb_link"] = r.IMDBURL
	}
	if r.TMDbURL != "" {
		result["tmdb_link"] = r.TMDbURL
	}
	if r.ChineseTitle != "" {
		result["subtitle"] = r.ChineseTitle
	}
	if len(r.Genre) > 0 {
		result["ptgen_genre"] = strings.Join(r.Genre, ",")
	}
	if r.Episodes != "" {
		result["ptgen_episodes"] = r.Episodes
	}
}

// AnalyzeLocalArtifacts 只跑本地产物生成（截图 + MediaInfo）。
// §56.33 决策 A1：cachedMeta 命中时跳过此方法（用缓存本地产物），节省最耗时部分。
// §56.35 修复：用 name 模糊匹配精确定位种子文件/目录，避免在根目录找到其他种子的文件。
func (p *Pipeline) AnalyzeLocalArtifacts(ctx context.Context, name, savePath string) (map[string]interface{}, error) {
	result := map[string]interface{}{
		"media_info":  "",
		"screenshots": []string{},
	}
	if p.artifactGenerator == nil || savePath == "" {
		return result, nil
	}

	// 精确定位种子内容路径
	// 先精确匹配 savePath/name，失败时用英文关键词模糊匹配
	// 避免在根目录中 findLargestVideo 找到其他种子的文件
	torrentDir := savePath
	if entryPath, isDir := findTorrentEntry(savePath, name); entryPath != "" {
		// 精确匹配到文件或目录
		// 文件路径：GenerateWithStrategy 会识别为文件直接分析
		// 目录路径：findLargestVideo 在种子目录内搜索
		torrentDir = entryPath
		_ = isDir
	}

	// 分析阶段用 source_direct 策略：只做 MediaInfo，跳过 mpv 截图（截图在发布阶段 buildPublishRequest 做）
	if artifact, err := p.artifactGenerator.GenerateWithStrategy(ctx, torrentDir, "", nil, "source_direct"); err == nil && artifact != nil {
		if artifact.MediaInfoText != "" {
			result["media_info"] = artifact.MediaInfoText
		}
		if len(artifact.ScreenshotURLs) > 0 {
			result["screenshots"] = artifact.ScreenshotURLs
		}
	} else if err != nil {
		p.logger.Warn("analyze: artifact generation failed", zap.Error(err))
	}
	return result, nil
}

// findTorrentEntry 在 dir 中查找 name 对应的种子内容路径。
// 先精确匹配 filepath.Join(dir, name)，失败时用英文关键词模糊匹配。
// 返回 (路径, 是否目录)。路径为空表示未找到。
func findTorrentEntry(dir, name string) (string, bool) {
	// 1. 精确匹配
	joined := filepath.Join(dir, name)
	if info, err := os.Stat(joined); err == nil {
		return joined, info.IsDir()
	}

	// 2. 模糊匹配：用 name 的英文关键词（normalize 去掉分隔符差异）
	keyword := extractMatchKeyword(name)
	if len(keyword) < 5 {
		return "", false
	}

	keywordNorm := normalizeKeyword(keyword)
	entries, err := os.ReadDir(dir)
	if err != nil {
		return "", false
	}

	for _, entry := range entries {
		entryNorm := normalizeKeyword(entry.Name())
		if strings.Contains(entryNorm, keywordNorm) {
			fullpath := filepath.Join(dir, entry.Name())
			if info, err := os.Stat(fullpath); err == nil {
				return fullpath, info.IsDir()
			}
		}
	}

	return "", false
}

// extractMatchKeyword 从种子名提取英文关键词用于模糊匹配。
// 去掉中文前缀和扩展名，取第一个英文+数字+点号连续段（前 15 字符）。
func extractMatchKeyword(name string) string {
	if ext := filepath.Ext(name); ext != "" {
		name = name[:len(name)-len(ext)]
	}
	if strings.HasPrefix(name, "[") {
		if idx := strings.Index(name, "]"); idx > 0 {
			name = name[idx+1:]
		}
	}
	name = strings.TrimLeft(name, ".- _\u00a0")
	var b strings.Builder
	started := false
	for _, r := range name {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
			started = true
		} else if r == '.' && started {
			b.WriteRune(r)
		} else if started {
			break
		}
	}
	result := strings.TrimSuffix(b.String(), ".")
	if len(result) > 15 {
		result = result[:15]
	}
	return result
}

// normalizeKeyword 去掉所有非字母数字字符（小写），用于模糊匹配时忽略分隔符差异。
// "A.Long.Shot.2023" → "alongshot2023"
// "A Long Shot 2023" → "alongshot2023"
func normalizeKeyword(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(s) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// AnalyzeTorrent PTGen + 本地产物一体化分析（向后兼容 wrapper）。
// 新代码应分别调用 AnalyzePTGen / AnalyzeLocalArtifacts 以获得细粒度控制（§56.33）。
func (p *Pipeline) AnalyzeTorrent(ctx context.Context, name, savePath string) (map[string]interface{}, error) {
	result := map[string]interface{}{
		"description": "",
		"poster_url":  "",
		"media_info":  "",
		"screenshots": []string{},
		"douban_link": "",
		"imdb_link":   "",
		"tmdb_link":   "",
		"subtitle":    "",
	}
	if ptgenResult, err := p.AnalyzePTGen(ctx, name); err == nil && ptgenResult != nil {
		ptgenToMap(ptgenResult, result)
	}
	if localResult, err := p.AnalyzeLocalArtifacts(ctx, name, savePath); err == nil {
		for k, v := range localResult {
			result[k] = v
		}
	}
	return result, nil
}

type piecesHashSearcher interface {
	SearchByPiecesHash(ctx context.Context, config *model.SiteConfig, piecesHashes []string) (map[string]int, error)
}

// dedupByPiecesHashFull §59.166: 增强——返回站上 tid（此前 API matches 的 tid 被
// 丢弃；拦截记录消费展示"站上已有种"直达链接）。
func (p *Pipeline) dedupByPiecesHashFull(ctx context.Context, adapter model.SiteAdapter, config *model.SiteConfig, torrentData []byte) (bool, string, int) {
	// §59.679 审计81 V-04：去重退化路径结构化日志（原所有分支统一
	// return false,"",0——调用方无法观测「确认无重复」vs「能力/数据缺失
	// 退化」）。reason 键标记退化原因·Debug 级〔路径非异常·排障用〕。
	if len(torrentData) == 0 {
		p.logger.Debug("dedup skip: no torrent data",
			zap.String("site", config.Domain))
		return false, "", 0
	}

	meta, err := fingerprint.ComputeFromTorrent(torrentData)
	if err != nil || meta == nil || meta.PiecesHash == "" {
		p.logger.Debug("dedup skip: pieces_hash unavailable",
			zap.String("site", config.Domain), zap.NamedError("compute_err", err))
		return false, "", 0
	}

	if !adapter.SupportsSearchByPiecesHash() {
		p.logger.Debug("dedup skip: site unsupported",
			zap.String("site", config.Domain))
		return false, "", 0
	}

	// §59.846: 站点级 pieces_hash 能力门——adapter 层（NexusPHP 恒 true）
	// 不区分站点是否实际部署了该 API；DB sites.supports_pieces_hash_api
	// 是站点真实能力标记（0=无此端点）。不加此门：对 18 个 flag=0 的
	// NP 站每次发布白等 HTTP 超时（不可说实测 30s·SSD 无 /api/pieces-hash
	// 端点）。先例：reseed engine_match_l0.go:82 同款检查。
	if !config.SupportsPiecesHashAPI {
		p.logger.Debug("dedup skip: pieces_hash API unsupported (site flag off)",
			zap.String("site", config.Domain))
		return false, "", 0
	}

	searcher, ok := adapter.(piecesHashSearcher)
	if !ok {
		p.logger.Debug("dedup skip: adapter lacks searcher",
			zap.String("site", config.Domain))
		return false, "", 0
	}

	matches, err := searcher.SearchByPiecesHash(ctx, config, []string{meta.PiecesHash})
	if err != nil {
		p.logger.Debug("dedup skip: site search failed",
			zap.String("site", config.Domain), zap.NamedError("search_err", err))
		return false, "", 0
	}
	if len(matches) == 0 {
		return false, "", 0
	}

	if torrentID, found := matches[meta.PiecesHash]; found && torrentID > 0 {
		return true, meta.PiecesHash, torrentID
	}

	return false, "", 0
}

// applyUserOverrides 将手动转发时用户编辑的字段覆盖到 PublishRequest
// UserOverrides 是 JSON 字符串，包含 subtitle/statement/poster/douban_link/imdb_link/tmdb_link/tags/media_info/screenshots/description/bdinfo

// overridesString 从 UserOverrides JSON 中提取字符串值

// overridesBool 从 UserOverrides JSON 中提取布尔值（§56.27）

// applyTitleComponents 用用户编辑的标题组件覆盖表单字段
// 走标准化路径：原始值 → 标准键 → 规范显示名 → 表单字段

func (p *Pipeline) ListAllCandidates(ctx context.Context, page, pageSize int, status, search string) ([]model.PublishCandidate, int64, error) {
	var total int64
	q := p.db.WithContext(ctx).Model(&model.PublishCandidate{})
	if status != "" {
		q = q.Where("publish_status = ?", status)
	}
	if search != "" {
		// 13 刀1（v0.0.1656）: LIKE 转义收编（V-01）。
		like := util.LikeContains(search)
		q = q.Where("torrent_name LIKE ?"+util.LikeEscapeSuffix+" OR source_site LIKE ?"+util.LikeEscapeSuffix+" OR target_sites LIKE ?"+util.LikeEscapeSuffix, like, like, like)
	}
	if err := q.Count(&total).Error; err != nil {
		p.logger.Warn("query failed", zap.Error(err))
	}

	var candidates []model.PublishCandidate
	if err := q.Order("created_at DESC").Offset((page - 1) * pageSize).Limit(pageSize).Find(&candidates).Error; err != nil {
		p.logger.Warn("query failed", zap.Error(err))
	}

	return candidates, total, nil
}

func (p *Pipeline) ListPendingCandidates(ctx context.Context, limit int) ([]model.PublishCandidate, error) {
	var candidates []model.PublishCandidate
	q := p.db.WithContext(ctx).
		Where("publish_status IN ?", []string{"pending", "downloading"}).
		Order("created_at ASC")
	if limit > 0 {
		q = q.Limit(limit)
	}
	err := q.Find(&candidates).Error
	return candidates, err
}

func (p *Pipeline) UpdateCandidateStatus(ctx context.Context, id uint, status model.PublishCandidateStatus, result string) error {
	now := time.Now()
	r := p.db.WithContext(ctx).Model(&model.PublishCandidate{}).
		Where("id = ? AND publish_status != ?", id, status).
		Updates(map[string]interface{}{
			"publish_status": status,
			"publish_result": result,
			"updated_at":     now,
		})
	if r.Error != nil {
		return r.Error
	}
	if r.RowsAffected == 0 {
		p.logger.Debug("candidate status already updated, CAS skip",
			zap.Uint("id", id),
			zap.String("status", string(status)))
	}
	return nil
}

func (p *Pipeline) MarkDownloadCompleted(ctx context.Context, id uint, savePath, filePath string) error {
	now := time.Now()
	return p.db.WithContext(ctx).Model(&model.PublishCandidate{}).
		Where("id = ?", id).
		Updates(map[string]interface{}{
			"download_completed": true,
			"completed_at":       &now,
			"local_save_path":    savePath,
			"local_file_path":    filePath,
			"publish_status":     model.CandidateCompleted,
			"updated_at":         now,
		}).Error
}

func (p *Pipeline) CreateResult(ctx context.Context, result *model.PublishResultRecord) error {
	return p.db.WithContext(ctx).Create(result).Error
}

func (p *Pipeline) ListResults(ctx context.Context, candidateID uint, limit int) ([]model.PublishResultRecord, error) {
	var results []model.PublishResultRecord
	q := p.db.WithContext(ctx).Order("created_at DESC")
	if candidateID > 0 {
		q = q.Where("candidate_id = ?", candidateID)
	}
	if limit > 0 {
		q = q.Limit(limit)
	}
	err := q.Find(&results).Error
	return results, err
}

func (p *Pipeline) ListResultsFiltered(ctx context.Context, page, pageSize int, status, targetSite, trigger, startDate, endDate string) ([]model.PublishResultRecord, int64, error) {
	var results []model.PublishResultRecord
	var total int64
	q := p.db.WithContext(ctx).Model(&model.PublishResultRecord{})
	if status != "" {
		if status == "seed_failed" {
			// §59.374 B2: 加种失败筛选——跨状态子集（seed_error 非空
			// 且未加种成功——uploaded 状态专属形态）
			q = q.Where("seed_error != '' AND seeded = 0")
		} else if status == "duplicate" {
			// §59.747: 可补推事实分流——duplicate+未做种=可行动（tid 在手
			// 且本地未做种）；已做种行走 existing 筛选。242 铁证：52 行
			// duplicate 中 30 行 seeded=1〔已做种不可补推〕统一标误导。
			q = q.Where("status = 'duplicate' AND seeded = 0")
		} else if status == "existing" {
			// §59.747: 站上已有=已做种形态（duplicate+seeded=1——补推完成
			// 或本地已种）OR 无 ID 辅种（existing——242 零行语义保留）。
			q = q.Where("(status = 'duplicate' AND seeded = 1) OR status = 'existing'")
		} else {
			q = q.Where("status = ?", status)
		}
	}
	if targetSite != "" {
		// §59.506: 目标站模糊搜索（用户定案）——精确匹配改包含匹配
		// （LIKE %X%：优/堡/优堡均命中"优堡"·好/好多/油均命中"好多油"）；
		// 本函数唯一消费方=发布日志页端点（publish_handler:305），语义安全。
		// 13 刀1（v0.0.1656）: LIKE 转义收编（V-01——13 篇清单外漏网
		// 第 10 处·精读盘 477 漏 572·交叉复核抓出）。
		q = q.Where("target_site LIKE ?"+util.LikeEscapeSuffix, util.LikeContains(targetSite))
	}
	if trigger != "" {
		q = q.Where("trigger = ?", trigger)
	}
	if startDate != "" {
		q = q.Where("created_at >= ?", startDate)
	}
	if endDate != "" {
		q = q.Where("created_at <= ?", endDate+" 23:59:59")
	}
	if err := q.Count(&total).Error; err != nil {
		p.logger.Warn("query failed", zap.Error(err))
	}

	if err := q.Order("created_at DESC").Offset((page - 1) * pageSize).Limit(pageSize).Find(&results).Error; err != nil {
		p.logger.Warn("query failed", zap.Error(err))
	}

	return results, total, nil
}

// DistinctTargetSites §59.506: 发布记录出现过的目标站去重列表（日志页
// 搜索自动完成候选源——候选一定有记录可搜·按记录数降序）。
func (p *Pipeline) DistinctTargetSites(ctx context.Context) []string {
	var sites []string
	p.db.WithContext(ctx).Model(&model.PublishResultRecord{}).
		Select("target_site").
		Where("target_site != ''").
		Group("target_site").
		Order("COUNT(*) DESC").
		Pluck("target_site", &sites)
	return sites
}

func (p *Pipeline) CheckPublishEligibility(ctx context.Context, candidate *model.PublishCandidate, targetSite string) (bool, string) {
	// ⚠️ §59.409 附二警示：本方法自 §59.147 拆自动发布流后**零生产调用**
	// （死代码——仅测试引用）。禁转/互斥/排除家族检查已迁
	// PublishExecutor.preflightNoTransfer（Execute 活链单点）——勿在此
	// 挂新检查。保留的映射/compliance/声明过滤/HR/标题校验/limitGuard
	// 维持现状，未来若发布链需要以 preflight 模式接入 Execute。
	// §59.20: 第 0 层——源站映射检查（制作组不在 release_group_mappings 中 → 不可发布）
	// 仅当映射表有数据时生效（测试环境/全新安装跳过）
	var totalMappings int64
	p.db.WithContext(ctx).Model(&model.ReleaseGroupMapping{}).Count(&totalMappings)
	if totalMappings > 0 {
		groupName := util.ExtractGroupName(candidate.TorrentName)
		if groupName == "" {
			return false, "无法提取制作组名（无组名资源不可发布，§59.20）"
		}
		var mappingCount int64
		p.db.WithContext(ctx).Model(&model.ReleaseGroupMapping{}).
			Where("LOWER(group_name) = LOWER(?)", groupName).
			Count(&mappingCount)
		if mappingCount == 0 {
			return false, fmt.Sprintf("制作组 %s 不在源站映射表中，不可发布（§59.20）", groupName)
		}
	}

	// 1. 合规检查（compliance.Checker 单通道——§59.294 影子通道删除：原 nil 降级
	// 路径 checkForbiddenContent 与 Checker 双轨豁免分家（§59.292 xXx 案改一漏一
	// 实证）；装配点 main.go 无条件注入，nil 只可能是测试构造缺位——fail loud
	// 而非静默走影子逻辑）
	if p.complianceChecker == nil {
		return false, "compliance checker 未装配（装配点 main.go——初始化缺陷）"
	}
	// §59.638: candidate 级无 meta——豆瓣判据 false（保守拦·等同现状零回归；
	// 发布链 executor 级（meta 在手）有豆瓣放行——两层的辖域分工）
	if result := p.complianceChecker.CheckWithSite(ctx, candidate.TorrentName, candidate.SourceSite); !result.Passed {
		return false, fmt.Sprintf("compliance_blocked:%s — %s", result.Category, result.Reason)
	}

	if candidate.HasHR {
		return false, "源站种子存在 H&R (Hit and Run) 标记，跳过发布"
	}

	// §56.19: 标题校验（TitleValidator，如果目标站有标题规则）
	if rules := p.loadTitleRules(targetSite); len(rules) > 0 {
		validator := titleparser.NewTitleValidator()
		tpRules := make([]titleparser.TitleRule, len(rules))
		for i, r := range rules {
			tpRules[i] = titleparser.TitleRule{
				RuleType:     r.RuleType,
				Field:        r.Field,
				Pattern:      r.Pattern,
				Replacement:  r.Replacement,
				AutoFix:      r.AutoFix,
				ErrorMessage: r.ErrorMessage,
			}
		}
		vResult := validator.Validate(candidate.TorrentName, tpRules)
		if len(vResult.Errors) > 0 {
			msgs := make([]string, len(vResult.Errors))
			for i, e := range vResult.Errors {
				msgs[i] = e.Message
			}
			return false, "标题校验失败: " + strings.Join(msgs, "; ")
		}
		// 自动修复后的标题覆盖
		if vResult.Title != candidate.TorrentName {
			candidate.TorrentName = vResult.Title
		}
	}

	// §59.409 附二: 以下四块（flags 禁转族/互斥对/官种定向禁转/DB 排除
	// 规则）已迁 PublishExecutor.preflightNoTransfer——此处删除防双实现
	// 漂移（§59.343 教训）。

	// 3. declaration_filter 检查（flags 不可用时兜底）
	if p.declarationFilter != nil {
		texts := []string{candidate.TorrentName}
		patterns := p.declarationFilter.GetPatterns(ctx)
		if len(patterns) > 0 {
			fr := p.declarationFilter.Filter(strings.Join(texts, " "), patterns)
			if len(fr.RemovedDecls) > 0 {
				return false, fmt.Sprintf("声明过滤命中: %v", fr.RemovedDecls)
			}
		}
	}

	// 加种限制 Guard
	if p.limitGuard != nil {
		if allowed, reason := p.limitGuard.Check(ctx, targetSite); !allowed {
			return false, fmt.Sprintf("目标站 %s 加种限制: %s", targetSite, reason)
		}
	}

	return true, ""
}

func (p *Pipeline) checkFlagsFromMetadata(ctx context.Context, infoHash, siteName, targetSite string) (bool, string) {
	if infoHash == "" {
		return false, ""
	}
	// §59.593（语义重定义刀 2·发现 1 根修）: 单行最新读→多行聚合读。
	// torrent_metadata 唯一键 (info_hash, site_name)——同 hash 多站行并存；
	// 原单行口径（updated_at DESC First）在重获跨站后晾掉旧站行的禁转签
	// （列表与发布门口径分裂实锤）。聚合逐行判定：时间态/站规（保持现有
	// 行级语义·行 SiteName 判定）+权利族 gate（NoTransferGateBlock 公共
	// 单点）+adult（合规族）。任一行命中→拦。
	var metas []model.TorrentMetadata
	if err := p.db.WithContext(ctx).
		Where("info_hash = ?", infoHash).
		Order("updated_at DESC").
		Find(&metas).Error; err != nil || len(metas) == 0 {
		return false, ""
	}
	for i := range metas {
		meta := &metas[i]
		if meta.Flags == "" {
			continue
		}
		var flags []string
		if err := json.Unmarshal([]byte(meta.Flags), &flags); err != nil {
			continue
		}
		// §59.162: 限时禁转两态——now<until 才拦（24h 窗到期自动放行）
		if slices.Contains(flags, "限时禁转") {
			if meta.NoTransferUntil == nil || meta.NoTransferUntil.After(time.Now()) {
				return true, "源站 flags 标记限时禁转（窗口内），跳过发布"
			}
		}
		// §59.369 附二: 站规定向禁转两态（深度站 rules.php 首例）——
		// "限转"标签语义：① 发布 72h 内禁一切 ② 72h 后永久禁定向名单站。
		// 窗判定用 torrent_metadata 首见时间近似（官种 RSS 即时抓首见≈发布，
		// 误差小；老种首采低估窗=放行偏宽可接受——方案 A 用户确认）。
		if slices.Contains(flags, "限转") {
			// 72h 全站窗+定向名单语义仅深度站（rules.php 定义）——
			// keepfrds 等"限转"无此窗语义（其窗走"限时禁转"24h 独立通道）。
			if meta.SiteName == "深度" {
				for _, t := range siteDirectedNoTransferTargets[meta.SiteName] {
					if t == targetSite {
						return true, fmt.Sprintf("源站 %s 限转规则永久禁转至 %s（站规定向名单），跳过发布", meta.SiteName, targetSite)
					}
				}
				// NoTransferUntil 精确窗（fetcher 站分支落 PublishedAt+72h；
				// 缺失（提取失败/老数据）不拦：名单已拦三站，缺失时无限保守拦
				// = 老种永久误拦，放行语义更正确。
				if meta.NoTransferUntil != nil && meta.NoTransferUntil.After(time.Now()) {
					return true, fmt.Sprintf("源站 %s 限转标签 72h 发布窗口内（至 %s），跳过发布", meta.SiteName, meta.NoTransferUntil.Format("01-02 15:04"))
				}
			} else {
				// §59.539: 非深度站「限转」通用拦截——标记在=拦（对齐列表
				// forbiddenSet 语义·消除两端口径不一致）；复检发现站方摘除
				// 标记后自动放行（标记跟随·用户定案）。优堡同名历史遗留条目
				// 一并收敛到通用语义。
				return true, fmt.Sprintf("源站 %s 限转标记在效（站方解除后复检自动放行），跳过发布", meta.SiteName)
			}
		}
		// adult 合规族（不进 gate——内容合规体系非权利体系）
		if slices.Contains(flags, "adult") {
			return true, "源站 flags 标记 adult（内容合规），跳过发布"
		}
		// §59.593: 权利族 gate（公共单点·列表链同口径）——组映射身份判定
		// /描述域保守拦/退化二分支/外站组保守
		if blocked, reason := NoTransferGateBlock(p.sourceSiteDetector, meta); blocked {
			return true, reason + "，跳过发布"
		}
	}
	return false, ""
}

// siteDirectedNoTransferTargets §59.369 附二: 站规定向禁转名单单点。
// 触发条件分站（§59.409 附起）：
//   - 深度（首例）："限转"标签驱动——限转解除后仍永久禁名单站
//     （rules.php："限转解除后，此类资源仍然禁转至 PTT、Rousi、HDhome"
//     ——PTT=时间/Rousi=肉丝/HDhome=家园）。
//   - 优堡（第二站，§59.409 附）：官种驱动——"任何官方资源(UBits/
//     UBWEB/UBTV)，禁止转载到以下黑名单PT站点：PTTime，CMCT
//     （SpringSunDay）"。CMCT=不可说已由 HardcodedExclusionPairs 双向
//     互斥覆盖不重复；名单仅 PTTime=时间。docs/32 旧稿"HDSky 黑名单"
//     为 4 月分析杜撰——实时 rules.php 无 HDSky（2026-11-01 实证勘误）。
var siteDirectedNoTransferTargets = map[string][]string{
	"深度": {"时间", "肉丝", "家园"},
	// 优堡条目=checkOfficialDirectedNoTransfer 官组定向消费（§59.409 附
	// 官种通道·优堡官种→时间拦）——限转 flag 通道不消费（§59.539 只查深度）。
	"优堡": {"时间"},
}

// HardcodedExclusionPairs 硬编码互斥站点对（双向），禁止用户修改。
var HardcodedExclusionPairs = map[string]map[string]bool{
	"不可说": {"优堡": true},
	"优堡":  {"不可说": true},
	"家园":  {"铂金家": true},
	"铂金家": {"家园": true},
}

// HardcodedOneWayExclusions §59.539: 硬编码单向互斥（源→目标·禁止转载
// 方向单侧），禁止用户修改。与 pipeline 定向名单（siteDirectedNoTransfer
// Targets·发布门第一重）构成双重防御；为未来其它站单向禁转立参考先例。
// 深度站全站官种非官组不能发种+未开放其目标适配——纯防御性（用户定案）。
var HardcodedOneWayExclusions = map[string]map[string]bool{
	"深度": {"时间": true, "肉丝": true, "家园": true},
}

// PublishHardcodedOneWayExclusions 单向互斥暴露（rules 展示消费）。
func PublishHardcodedOneWayExclusions() map[string]map[string]bool {
	return HardcodedOneWayExclusions
}

// IsHardcodedOneWayExclusion 单向互斥判定：source→target 方向禁止。
func IsHardcodedOneWayExclusion(sourceSite, targetSite string) bool {
	if targets, ok := HardcodedOneWayExclusions[sourceSite]; ok {
		return targets[targetSite]
	}
	return false
}

func PublishHardcodedExclusionPairs() map[string]map[string]bool {
	return HardcodedExclusionPairs
}

func IsHardcodedExclusion(sourceSite, targetSite string) bool {
	if targets, ok := HardcodedExclusionPairs[sourceSite]; ok {
		return targets[targetSite]
	}
	return false
}

// checkOfficialDirectedNoTransfer §59.409 附: 源站官种定向禁转（优堡
// rules.php 首例）。官种判定=统一基建链：util.ExtractGroupName（官方组
// 版——@复合 DIY 形态归一到官方组后段）→ release_group_mappings 查表
// （site_name+is_official——§59.20 第 0 层同款；优堡官组资产在表含
// UBits/UBWEB/UBTV/SHB931@UBWEB 等行）。名单消费 siteDirectedNoTransferTargets。
func (p *Pipeline) checkOfficialDirectedNoTransfer(ctx context.Context, sourceSite, torrentName, targetSite string) (bool, string) {
	targets, ok := siteDirectedNoTransferTargets[sourceSite]
	if !ok {
		return false, ""
	}
	groupName := util.ExtractGroupName(torrentName)
	if groupName == "" {
		return false, ""
	}
	var mapping model.ReleaseGroupMapping
	err := p.db.WithContext(ctx).
		Where("LOWER(group_name) = LOWER(?) AND site_name = ? AND is_official = 1", groupName, sourceSite).
		First(&mapping).Error
	if err != nil {
		return false, ""
	}
	for _, t := range targets {
		if t == targetSite {
			return true, fmt.Sprintf("源站 %s 官种(%s) 站规黑名单禁转至 %s，跳过发布", sourceSite, groupName, targetSite)
		}
	}
	return false, ""
}

func parseTargetSites(s string) []string {
	if s == "" {
		return nil
	}
	parts := strings.Split(s, ",")
	result := make([]string, 0, len(parts))
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p != "" {
			result = append(result, p)
		}
	}
	return result
}

func (p *Pipeline) OnTorrents(ctx context.Context, events []model.TorrentEvent) error {
	// §59.147: 旧自动发布流拆除（R3-2 手动起步定案——发布页显式提交是唯一入口；
	// fetchSourceInfo 现场拉取违反 §59.121 零拉取）。保留接口满足 eventbus handler 签名。
	_ = events
	return nil
}

func extractTMDBID(tmdbURL string) string {
	m := reTMDBID.FindStringSubmatch(tmdbURL)
	if len(m) > 1 {
		return m[1]
	}
	return ""
}

func (p *Pipeline) mapFieldValues(ctx context.Context, targetSite string, fields map[string]string) {
	var mappings []model.SiteFieldMapping
	if err := p.db.WithContext(ctx).
		Where("site_name = ?", targetSite).
		Find(&mappings).Error; err != nil || len(mappings) == 0 {
		return
	}

	fieldMap := make(map[string]map[string]string)
	for _, m := range mappings {
		if _, ok := fieldMap[m.FieldType]; !ok {
			fieldMap[m.FieldType] = make(map[string]string)
		}
		fieldMap[m.FieldType][m.SourceValue] = m.TargetValue
	}

	mapKey := func(fieldType, value string) string {
		if m, ok := fieldMap[fieldType]; ok {
			if mapped, ok := m[value]; ok {
				return mapped
			}
		}
		return value
	}

	if v, ok := fields["category"]; ok {
		fields["category"] = mapKey("cat", v)
	}
	if v, ok := fields["resolution"]; ok {
		mapped := mapKey("standard_sel", v)
		if mapped == v {
			mapped = mapKey("resolution", v)
		}
		fields["resolution"] = mapped
	}
	if v, ok := fields["codec"]; ok {
		mapped := mapKey("codec_sel", v)
		if mapped == v {
			mapped = mapKey("videoCodec", v)
		}
		fields["codec"] = mapped
	}
	if v, ok := fields["source"]; ok {
		mapped := mapKey("source_sel", v)
		if mapped == v {
			mapped = mapKey("source", v)
		}
		fields["source"] = mapped
	}
	if v, ok := fields["audioCodec"]; ok {
		mapped := mapKey("audiocodec_sel", v)
		if mapped == v {
			mapped = mapKey("audioCodec", v)
		}
		fields["audioCodec"] = mapped
	}
	if v, ok := fields["team"]; ok {
		mapped := mapKey("team_sel", v)
		if mapped == v {
			mapped = mapKey("team", v)
		}
		fields["team"] = mapped
	}
	if v, ok := fields["medium"]; ok {
		mapped := mapKey("medium_sel", v)
		if mapped == v {
			mapped = mapKey("medium", v)
		}
		fields["medium"] = mapped
	}
}

// CaptureScreenshots §59.50: 本地 mpv 截图（Tab3 "重新获取截图（mpv）" 专用）。
//
// 与 AnalyzeLocalArtifacts 的区别：后者是 MI 场景（source_direct 跳过截图），
// 本方法走 local_upload 策略——mpv 截图 + 字幕检测 + HDR tone-mapping + 图床上传，
// 失败回源站截图（调用方传 sourceScreenshots 作 fallback）。
// 返回截图 URL 列表（本地截图全失败且无源站值时为空列表）。
func (p *Pipeline) CaptureScreenshots(ctx context.Context, name, savePath string, sourceScreenshots []string, forcedSid ...int) []string {
	if p.artifactGenerator == nil || savePath == "" {
		return sourceScreenshots
	}
	torrentDir := savePath
	if entryPath, _ := findTorrentEntry(savePath, name); entryPath != "" {
		torrentDir = entryPath
	}
	// §59.250 认知对齐: Tab3 重新获取 = 无视缓存 + 硬编码 local_upload
	// （用户定案：本意=对现有截图不满意强制重新截图——不走配置策略；
	//   零缓存查询语义不变）
	artifact, err := p.artifactGenerator.GenerateWithStrategy(ctx, torrentDir, "", sourceScreenshots, "local_upload", forcedSid...)
	if err != nil || artifact == nil {
		p.logger.Warn("capture screenshots failed", zap.Error(err))
		return sourceScreenshots
	}
	return artifact.ScreenshotURLs
}

// ApplyScreenshotStrategy §59.53: 采集链截图策略——按库内截图值跑 auto
// （白名单逐张/转存/差额补足/无图全量），isLocal=false 时只转存不截图（远程无图留空）。
// 返回最终截图列表（落库由调用方执行）。
func (p *Pipeline) ApplyScreenshotStrategy(ctx context.Context, name, savePath string, sourceScreenshots []string, isLocal bool, forceLocal bool, forcedSid int) []string {
	if p.artifactGenerator == nil {
		return sourceScreenshots
	}
	torrentDir := savePath
	if entryPath, _ := findTorrentEntry(savePath, name); entryPath != "" {
		torrentDir = entryPath
	}
	if !isLocal {
		// §59.53 第6点: 远程只转存（白名单逐张判定），无图留空——不截图
		return p.artifactGenerator.ProcessScreenshotsRemote(sourceScreenshots)
	}
	// §59.319 附六（§59.299 意图补全）：单种链（获取/重获）force 无条件
	// mpv 全新截传——硬编码 local_upload 对齐 Tab3（§59.250 用户定案三场景：
	// Tab3/未获取单种获取/已获取单种重获）；批量链 force=false 走配置
	// （§59.254 运行时动态读不变）
	strategy := ""
	if forceLocal {
		strategy = "local_upload"
	} else if p.settingsRepo != nil {
		if v, err := p.settingsRepo.Get(ctx, setting.KeyImageHostStrategy); err == nil && v != "" {
			strategy = v
		}
	}
	if strategy == "" {
		strategy = p.imageHostStrategy // 回落：启动快照（settings 未注入时）
	}
	if strategy == "" {
		strategy = "auto"
	}
	artifact, err := p.artifactGenerator.GenerateWithStrategy(ctx, torrentDir, "", sourceScreenshots, strategy, forcedSid)
	if err != nil || artifact == nil {
		return sourceScreenshots
	}
	return artifact.ScreenshotURLs
}

// circuitNotifier §59.768: SiteCircuit 的通知适配器构造
// 〔notifyService 已注入时真派发；未注入零动作〕。
func (p *Pipeline) circuitNotifier() notifiable {
	if p.notifyService == nil {
		return circuitNopNotifier{}
	}
	return &pipelineCircuitNotifier{svc: p.notifyService}
}

// SiteCircuit §59.768: 熔断器暴露〔API handler 消费〕。
func (p *Pipeline) SiteCircuit() *SiteCircuit { return p.siteCircuit }
