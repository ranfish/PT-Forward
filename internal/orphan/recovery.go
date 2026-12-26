package orphan

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/ranfish/pt-forward/internal/classify"
	"github.com/ranfish/pt-forward/internal/compliance"
	"github.com/ranfish/pt-forward/internal/fingerprint"
	"github.com/ranfish/pt-forward/internal/model"
	"github.com/ranfish/pt-forward/internal/reseed"
	"github.com/ranfish/pt-forward/internal/util"
	"go.uber.org/zap"
	"gorm.io/gorm"
)

type Recovery struct {
	db             *gorm.DB
	siteProvider   model.SiteInfoProvider
	clientProvider model.DownloaderProvider
	logger         *zap.Logger
	coverageSrv    CoverageWriter // §59.196: tid 回写（可空——测试/降级场景）
}

// extractJAVKeyword §59.225: 从孤儿名提取 JAV 番号作为搜索关键词。
// 双条件：① compliance.DetectAdult 判定成人（排除 RIAJ 音乐/电影番号）
// ② 放宽边界正则提取番号段（兼容前导数字/后缀规格词形态）。
// "MDVR-400.8K" → "MDVR-400"，"SVVRT-079_4K" → "SVVRT-079"。
func extractJAVKeyword(name string) (string, bool) {
	// §59.225: 无边界正则提取番号段——兼容前导数字（3dsvr-1912）和
	// 后缀规格词（SVVRT-079_4K / MDVR-400.8K）
	re := regexp.MustCompile(`(?i)[A-Za-z0-9]{2,8}-\d{2,5}`)
	m := re.FindString(name)
	if m == "" {
		return "", false
	}
	// 番号段清理：确保至少含一个字母（排除纯数字如 "2020-1080"）
	hasLetter := false
	for _, c := range m {
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') {
			hasLetter = true
			break
		}
	}
	if !hasLetter {
		return "", false
	}
	// 剥前导数字：番号前的数字是系列编号前缀（如 "3dsvr" 的 3）——保留
	// （馒头标题就是 "3DSVR-1912" 带前导数字）

	// RIAJ 音乐排除
	remaining := strings.Replace(name, m, "", 1)
	if compliance.HasMusicReleaseMarkers(remaining) {
		return "", false
	}
	// 完整电影发布标记排除
	if hasFullMovieMarkers(remaining) {
		return "", false
	}
	return strings.ToUpper(m), true
}

// hasFullMovieMetadata §59.225: 余文含完整电影发布标记组合
// （分辨率+媒介+编码——排除 "MDVR-400.8K" 中的孤立规格词）。
func hasFullMovieMarkers(remaining string) bool {
	lower := strings.ToLower(remaining)
	hasRes := false
	hasCodec := false
	for _, r := range []string{"1080p", "720p", "2160p", "480p"} {
		if strings.Contains(lower, r) {
			hasRes = true
			break
		}
	}
	for _, c := range []string{"x264", "x265", "h264", "h265", "hevc", "avc"} {
		if strings.Contains(lower, c) {
			hasCodec = true
			break
		}
	}
	return hasRes && hasCodec
}

// searchMTeamAdult §59.225: JAV 番号专用馒头搜索（adult 模式优先）。
// 返回 (siteName, torrentID)；空 = 未命中。
func (r *Recovery) searchMTeamAdult(ctx context.Context, keyword string, sourceSize int64, sourceTitle string) (string, string) {
	if r.siteProvider == nil {
		return "", ""
	}
	const siteName = "馒头"
	config, err := r.siteProvider.GetSiteConfig(ctx, siteName)
	if err != nil || config == nil {
		return "", ""
	}
	adapter, err := r.siteProvider.GetAdapter(ctx, siteName)
	if err != nil || adapter == nil {
		return "", ""
	}
	results, err := r.searchWithBackoff(ctx, adapter, config, keyword)
	if err != nil || len(results) == 0 {
		return "", ""
	}
	r.logger.Info("orphan L2: JAV mteam search results",
		zap.String("keyword", keyword),
		zap.Int("rows", len(results)))
	// 验证：组名空（番号形态无组概念），标题中性放行（番号即标题）
	m, _ := reseed.VerifyMatchWithTruncationCheckAndSource(results, "", sourceSize, sourceTitle)
	if m != nil {
		return siteName, m.TorrentID
	}
	return "", ""
}

// CoverageWriter §59.196: 恢复链所需的 coverage 写接口（coverage.Service 实现）。
type CoverageWriter interface {
	UpsertCoverage(ctx context.Context, record *model.SiteCoverageCache) error
}

func NewRecovery(db *gorm.DB, sp model.SiteInfoProvider, cp model.DownloaderProvider, logger *zap.Logger) *Recovery {
	return &Recovery{
		db:             db,
		siteProvider:   sp,
		clientProvider: cp,
		logger:         logger.With(zap.String("component", "orphan-recovery")),
	}
}

// SetCoverageService §59.196: 注入 coverage 写服务（main 装配）。
func (r *Recovery) SetCoverageService(c CoverageWriter) { r.coverageSrv = c }

func (r *Recovery) Recover(ctx context.Context, orphan *Entry, targetClientUID uint) *RecoverResult {
	result := &RecoverResult{Orphan: orphan}
	stats := &SearchStats{}

	siteName, torrentID, method := r.tryDBMatch(ctx, orphan)

	// 分类孤儿类型，按 Form 选择搜索策略
	var classification *classify.DirClassification
	if siteName == "" && orphan.IsDir {
		classification, _ = classify.ClassifyFromDir(orphan.Path, orphan.Name)
		if classification != nil {
			r.logger.Info("orphan classified",
				zap.String("orphan", orphan.Name),
				zap.String("category", classification.Type.Category),
				zap.String("form", classification.Type.Form),
				zap.Int("video_files", len(classification.VideoFiles)),
				zap.Int64("total_size", classification.TotalSize))
		}
	}

	if siteName == "" {
		form := ""
		if classification != nil {
			form = classification.Type.Form
		}
		hasVideoFiles := classification != nil && len(classification.VideoFiles) > 0

		switch {
		case form == "single_episode" || form == "partial_pack":
			// 单集/部分合集：直接走文件级搜索（用单集大小匹配）
			siteName, torrentID, method = r.tryFileLevelL2Search(ctx, orphan, stats)
		case form == "unknown" && hasVideoFiles:
			// S01 无 Complete 无 Exx + 有视频文件：直接走文件级（用文件名 SxxExx 搜索）
			siteName, torrentID, method = r.tryFileLevelL2Search(ctx, orphan, stats)
			if siteName == "" {
				// §59.187 ②: 文件级未命中回退目录级——form 误判安全网
				// （关键词含集粒度 token + 单集尺寸基准双错形态，目录级总尺寸可救）
				siteName, torrentID, method = r.tryL2Search(ctx, orphan, stats)
			}
		default:
			// 全集/电影/音乐：走目录级搜索
			siteName, torrentID, method = r.tryL2Search(ctx, orphan, stats)
		}
	}

	result.SearchStats = stats

	if siteName != "" {
		result.Found = true
		result.Method = method
		result.SiteName = siteName

		// 确定注入校验用的 sourceSize/sourceName
		// 文件级搜索（单集/部分合集/unknown+视频）用最大视频文件大小
		// 目录级搜索（全集/电影）用目录总大小
		injectSize := orphan.Size
		injectName := orphan.Name
		if classification != nil && len(classification.VideoFiles) > 0 {
			form := classification.Type.Form
			if form == "single_episode" || form == "partial_pack" || form == "unknown" {
				injectSize = classification.VideoFiles[0].Size
				injectName = classification.VideoFiles[0].Name
			}
		}

		actualSite, err := r.downloadWithFallback(ctx, orphan, siteName, torrentID, targetClientUID, injectSize, injectName, stats)
		if err != nil {
			// §59.185 ①: 失败必落日志——此前仅写 result.Message 返回，全日志零痕迹（城市
			// cuhash 案实证排查黑洞）
			r.logger.Error("orphan recovery failed",
				zap.String("orphan", orphan.Name),
				zap.String("site", siteName),
				zap.String("torrent_id", torrentID),
				zap.Error(err))
			result.Found = false
			// §59.359: 跨目录做种仲裁命中——如实提示（含做种路径+冗余
			// 处置由用户决定），不再吞错假成功。记录已落表，下次扫描
			// 该孤儿直接展示"已在其它目录做种"。
			var xerr *CrossSeedError
			if errors.As(err, &xerr) {
				result.CrossSeeded = true
				result.Message = xerr.Error()
				return result
			}
			result.Message = fmt.Sprintf("recovery failed: %v", err)
			return result
		}
		result.RecoveredCount = 1

		// 同站扩展：在命中的站点搜索其他集
		if classification != nil && len(classification.VideoFiles) > 1 {
			additional := r.expandSameSite(ctx, orphan, classification, siteName, targetClientUID)
			result.RecoveredCount += additional
		}

		finalSite := siteName
		if actualSite != "" {
			finalSite = actualSite
		}
		if result.RecoveredCount > 1 {
			result.Message = fmt.Sprintf("recovered %d episodes from %s (method=%s, includes same-site expansion)",
				result.RecoveredCount, finalSite, method)
		} else {
			result.Message = fmt.Sprintf("recovered from %s (method=%s)", finalSite, method)
		}
		return result
	}

	result.Message = fmt.Sprintf("no matching torrent found on any site (searched: %d, skipped: %d, failed: %d)",
		stats.Searched, stats.Skipped, len(stats.FailedSites))
	return result
}

// expandSameSite 在主恢复命中的站点上，搜索并恢复其他视频文件（同站扩展）。
// classification.VideoFiles[0] 已被主恢复恢复，从 [1] 开始。
func (r *Recovery) expandSameSite(ctx context.Context, orphan *Entry, classification *classify.DirClassification, siteName string, targetClientUID uint) int {
	if len(classification.VideoFiles) <= 1 {
		return 0
	}

	largestBase := strings.TrimSuffix(classification.VideoFiles[0].Name, filepath.Ext(classification.VideoFiles[0].Name))
	groupName := reseed.ExtractGroupName(largestBase)
	dirKeyword := reseed.ExtractSearchKeyword(orphan.Name)

	recovered := 0
	for i := 1; i < len(classification.VideoFiles); i++ {
		if ctx.Err() != nil {
			break
		}

		vf := classification.VideoFiles[i]
		fileBase := strings.TrimSuffix(vf.Name, filepath.Ext(vf.Name))
		fileKeyword := reseed.ExtractSearchKeyword(fileBase)

		if fileKeyword == "" || fileKeyword == dirKeyword {
			continue
		}

		tid := r.searchSingleSite(ctx, siteName, fileKeyword, groupName, vf.Size, fileBase)
		if tid == "" {
			continue
		}

		err := r.downloadAndAdd(ctx, orphan, siteName, tid, "", targetClientUID, vf.Size, fileBase)
		if err != nil {
			r.logger.Warn("orphan same-site expansion failed",
				zap.String("file", vf.Name),
				zap.String("site", siteName),
				zap.Error(err))
			continue
		}

		recovered++
		r.logger.Info("orphan same-site expansion recovered",
			zap.String("file", vf.Name),
			zap.String("site", siteName),
			zap.String("torrent_id", tid))
	}

	return recovered
}

// searchSingleSite 在单个站点搜索并验证匹配。
// isRateLimitErr §59.185 A: 我方域限流器排队超时/冻结连坐类错误
// （"domain rate limit acquire failed"——请求未出进程，重试零站方压力）。
func isRateLimitErr(err error) bool {
	if err == nil {
		return false
	}
	// §59.199: 异常页（并发限流 503 重试耗尽后的轻量错误页）同按限流类
	// 退避重试——错误≠未命中。
	// §59.224: MTeam API 业务错误码（code=4 并发限流等）同族
	return strings.Contains(err.Error(), "domain rate limit") ||
		strings.Contains(err.Error(), "search page anomaly") ||
		strings.Contains(err.Error(), "MTeam API error")
}

// searchWithBackoff §59.185 A: priority 搜索遇限流类错误退避重试一次
// （错误≠未命中——keepfrds 429 冻结 30s 连坐与批量窗口打满两形态实证；
// 20s 超时 + 10s 退避 + 20s 重试 = 50s 窗口覆盖 30s 冻结期）。
func (r *Recovery) searchWithBackoff(ctx context.Context, adapter model.SiteAdapter, config *model.SiteConfig, keyword string) ([]*model.SeedingSearchResult, error) {
	var results []*model.SeedingSearchResult
	var err error
	emptyRetried := false // §59.219: 空页单次免费重试
	for attempt := 0; ; attempt++ {
		attemptCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
		results, err = adapter.SearchTorrents(attemptCtx, config, keyword, nil)
		cancel()
		// §59.219: 空页重试——批期并发限流形态（springsunday 实证：并发期对
		// 部分请求返回【带空标记的真空页】，合法空页绕过异常检测；同刻死亡
		// 诗社命中/勇敢的心空页、容器内顺序探针 6/6 恒 18 行实证=并发窗口性）。
		// 0 行延迟后免费重试一次（throttle 窗口随并发请求完成释放）。
		if err == nil && len(results) == 0 && ctx.Err() == nil && !emptyRetried {
			emptyRetried = true
			select {
			case <-time.After(1500 * time.Millisecond):
			case <-ctx.Done():
				return results, err
			}
			continue
		}
		if err == nil || !isRateLimitErr(err) || attempt >= 1 || ctx.Err() != nil {
			return results, err
		}
		r.logger.Warn("orphan L2 priority: rate limited, backing off",
			zap.String("keyword", keyword), zap.Error(err))
		select {
		case <-time.After(10 * time.Second):
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
}

func (r *Recovery) searchSingleSite(ctx context.Context, siteName, keyword, groupName string, sourceSize int64, sourceTitle string) string {
	config, err := r.siteProvider.GetSiteConfig(ctx, siteName)
	if err != nil || config == nil {
		return ""
	}
	adapter, err := r.siteProvider.GetAdapter(ctx, siteName)
	if err != nil || adapter == nil {
		return ""
	}

	searchCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()

	results, err := adapter.SearchTorrents(searchCtx, config, keyword, nil)
	if err != nil {
		return ""
	}

	match, _ := reseed.VerifyMatchWithTruncationCheckAndSource(results, groupName, sourceSize, sourceTitle)
	if match == nil {
		return ""
	}
	return match.TorrentID
}

func (r *Recovery) tryDBMatch(ctx context.Context, orphan *Entry) (siteName, torrentID, method string) {
	var candidate model.PublishCandidate
	if err := r.db.WithContext(ctx).
		Where("torrent_name = ?", orphan.Name).
		Order("updated_at DESC").
		First(&candidate).Error; err == nil && candidate.SourceSite != "" && candidate.SourceTorrentID != "" {
		r.logger.Debug("orphan DB match: publish_candidate",
			zap.String("orphan", orphan.Name),
			zap.String("site", candidate.SourceSite),
			zap.String("torrent_id", candidate.SourceTorrentID))
		return candidate.SourceSite, candidate.SourceTorrentID, "db:publish_candidate"
	}

	var meta model.TorrentMetadata
	if err := r.db.WithContext(ctx).
		Where("title = ?", orphan.Name).
		First(&meta).Error; err == nil && meta.SiteName != "" && meta.TorrentID != "" {
		r.logger.Debug("orphan DB match: torrent_metadata",
			zap.String("orphan", orphan.Name),
			zap.String("site", meta.SiteName))
		return meta.SiteName, meta.TorrentID, "db:torrent_metadata"
	}

	return "", "", ""
}

var searchableVideoExts = map[string]bool{
	".mkv": true, ".mp4": true, ".ts": true, ".m2ts": true, ".iso": true,
}

func (r *Recovery) tryFileLevelL2Search(ctx context.Context, orphan *Entry, stats *SearchStats) (siteName, torrentID, method string) {
	entries, err := os.ReadDir(orphan.Path)
	if err != nil || len(entries) == 0 {
		return "", "", ""
	}

	var largestFile string
	var largestSize int64
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		ext := strings.ToLower(filepath.Ext(e.Name()))
		if !searchableVideoExts[ext] {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		if info.Size() > largestSize {
			largestSize = info.Size()
			largestFile = e.Name()
		}
	}
	if largestFile == "" {
		return "", "", ""
	}

	baseName := strings.TrimSuffix(largestFile, filepath.Ext(largestFile))
	fileKeyword := reseed.ExtractSearchKeyword(baseName)
	fileGroup := reseed.ExtractGroupName(baseName)

	dirKeyword := reseed.ExtractSearchKeyword(orphan.Name)
	if fileKeyword == "" || reseed.KeywordHasNoTitle(fileKeyword) || fileKeyword == dirKeyword {
		return "", "", ""
	}

	r.logger.Info("orphan file-level L2: keyword from largest file",
		zap.String("orphan", orphan.Name),
		zap.String("file", largestFile),
		zap.String("keyword", fileKeyword),
		zap.String("group", fileGroup))

	return r.tryL2SearchCore(ctx, orphan, stats, fileKeyword, fileGroup, largestSize, baseName, nil)
}

func (r *Recovery) tryL2Search(ctx context.Context, orphan *Entry, stats *SearchStats) (siteName, torrentID, method string) {
	// §59.225: JAV 番号专用路径——DetectAdult 命中番号模式时，番号即
	// 搜索关键词（馒头标题=纯番号不带规格词），优先馒头 adult 搜索，
	// 未中走全站兜底。零管线侵入（不动 ExtractSearchKeyword）。
	if keyword, ok := extractJAVKeyword(orphan.Name); ok {
		r.logger.Info("orphan L2: JAV series detected",
			zap.String("orphan", orphan.Name),
			zap.String("keyword", keyword))
		if site, tid := r.searchMTeamAdult(ctx, keyword, orphan.Size, orphan.Name); tid != "" {
			return site, tid, "l2:jav:mteam"
		}
		// 未中 → 继续走常规管线（全站兜底）
		return r.tryL2SearchCore(ctx, orphan, stats, keyword, "", orphan.Size, orphan.Name, nil)
	}

	if orphan.IsDir && reseed.DetectMusicFromDir(orphan.Path) {
		musicKeyword := reseed.ExtractMusicKeyword(orphan.Name)
		r.logger.Info("orphan L2: music detected",
			zap.String("orphan", orphan.Name),
			zap.String("keyword", musicKeyword))
		if musicKeyword != "" {
			return r.tryL2SearchCore(ctx, orphan, stats, musicKeyword, "OpenCD", orphan.Size, orphan.Name, nil)
		}
	}

	searchKeyword := reseed.ExtractSearchKeyword(orphan.Name)
	if searchKeyword == "" {
		searchKeyword = orphan.Name
	}
	groupName := reseed.ExtractGroupName(orphan.Name)

	if reseed.KeywordHasNoTitle(searchKeyword) {
		r.logger.Info("orphan L2: skipped (keyword has no title)",
			zap.String("orphan", orphan.Name),
			zap.String("keyword", searchKeyword),
			zap.String("group", groupName))
		return "", "", ""
	}

	return r.tryL2SearchCore(ctx, orphan, stats, searchKeyword, groupName, orphan.Size, orphan.Name, nil)
}

func (r *Recovery) tryL2SearchCore(ctx context.Context, orphan *Entry, stats *SearchStats, searchKeyword, groupName string, sourceSize int64, sourceTitle string, excludeSites map[string]bool) (siteName, torrentID, method string) {
	if r.siteProvider == nil {
		return "", "", ""
	}

	if sourceSize <= 0 {
		sourceSize = orphan.Size
	}
	if sourceTitle == "" {
		sourceTitle = orphan.Name
	}

	if stats == nil {
		// §59.189: nil-stats 防御——retrySearchExcling 等兜底路径可传 nil
		// （08:48 PT30 panic 实证：stats.TotalSites 空指针解引用崩溃重启）
		stats = &SearchStats{}
	}
	sites := r.getSitePriority(ctx, groupName, sourceSize)
	if len(sites) == 0 {
		return "", "", ""
	}
	stats.TotalSites = len(sites)

	// Phase 1: 源站优先——getSitePriority 已把 release_group_mappings(is_official) 的站排在 sites[0]
	// §59.185 A: 搜索走 searchWithBackoff（限流类错误退避重试——错误≠未命中）
	phase1Searched := ""
	if excludeSites == nil {
		excludeSites = map[string]bool{}
	}
	if groupName != "" && len(sites) > 1 && !excludeSites[sites[0]] {
		sourceSite := sites[0]
		phase1Searched = sourceSite
		r.logger.Info("orphan L2: searching source site first",
			zap.String("orphan", orphan.Name),
			zap.String("keyword", searchKeyword),
			zap.String("group", groupName),
			zap.String("source_site", sourceSite))

		cfgCtx, cfgCancel := context.WithTimeout(ctx, 10*time.Second)
		config, cfgErr := r.siteProvider.GetSiteConfig(cfgCtx, sourceSite)
		var adapter model.SiteAdapter
		if cfgErr == nil && config != nil {
			adapter, cfgErr = r.siteProvider.GetAdapter(cfgCtx, sourceSite)
		}
		cfgCancel()

		if cfgErr == nil && config != nil && adapter != nil {
			results, searchErr := r.searchWithBackoff(ctx, adapter, config, searchKeyword)
			if searchErr != nil {
				r.logger.Debug("orphan L2 priority: search error",
					zap.String("site", sourceSite), zap.Error(searchErr))
				stats.FailedSites = append(stats.FailedSites, SiteFailure{Site: sourceSite, Reason: searchErr.Error()})
			} else {
				stats.Searched++
				// §59.181 调试：打印每条结果的 size（定位 size_miss 根因）
				for _, rr := range results {
					r.logger.Debug("orphan L2 priority: result detail",
						zap.String("site", sourceSite),
						zap.String("tid", rr.TorrentID),
						zap.Int64("size", rr.Size),
						zap.String("title", rr.Title[:min(200, len(rr.Title))]),
						zap.Int64("orphan_size", orphan.Size))
				}
				r.logger.Info("orphan L2 priority: search results",
					zap.String("site", sourceSite),
					zap.Int("result_count", len(results)),
					zap.Int64("orphan_size", orphan.Size))

				match, filterStats := reseed.VerifyMatchWithTruncationCheckAndSource(results, groupName, sourceSize, sourceTitle)

				if match == nil {
					firstTitle := ""
					if len(results) > 0 {
						t := results[0].Title
						if len(t) > 80 {
							t = t[:80]
						}
						firstTitle = t
					}
					r.logger.Debug("orphan L2 priority: verify breakdown",
						zap.String("site", sourceSite),
						zap.Int("results", len(results)),
						zap.Int("empty_id", filterStats.EmptyID),
						zap.Int("group_refute", filterStats.GroupRefute),
						zap.Int("group_neutral", filterStats.GroupNeutral),
						zap.Int("sequel_refute", filterStats.SequelRefute),
						zap.Int("title_neutral", filterStats.TitleNeutral),
						zap.Int("size_invalid", filterStats.SizeInvalid),
						zap.Int("tech_refute", filterStats.TechRefute),
						zap.Int("version_refute", filterStats.VersionRefute),
						zap.Int("size_refute", filterStats.SizeRefute),
						zap.String("first_title", firstTitle),
						zap.String("expected_group", groupName))
				}

				if match != nil {
					r.logger.Info("orphan L2 match (priority)",
						zap.String("orphan", orphan.Name),
						zap.String("site", sourceSite),
						zap.String("torrent_id", match.TorrentID),
						zap.String("matched_title", match.Title))
					return sourceSite, match.TorrentID, "l2:priority:" + sourceSite
				}
				r.logger.Debug("orphan L2 priority: no match",
					zap.String("site", sourceSite))

				// §59.187 ③: 混合词归一化降级轮——主词含 CJK+ASCII 粘连词且未命中
				// → 词内拆分+短英文剔除变体重搜（"神秘友友IF 2024"站方分隔形态
				//   粘连 token 零结果案；用户实测归一化词一页命中）
				if nk := reseed.NormalizeMixedKeyword(searchKeyword); nk != "" {
					r.logger.Debug("orphan L2 priority: mixed keyword normalization retry",
						zap.String("site", sourceSite),
						zap.String("normalized", nk))
					retryMix, mixErr := r.searchWithBackoff(ctx, adapter, config, nk)
					if mixErr == nil {
						r.logger.Debug("orphan L2 priority: mixed round rc",
							zap.String("site", sourceSite),
							zap.Int("rows", len(retryMix)))
					}
					if mixErr == nil && len(retryMix) > 0 {
						if m3, _ := reseed.VerifyMatchWithTruncationCheckAndSource(retryMix, groupName, sourceSize, sourceTitle); m3 != nil {
							r.logger.Info("orphan L2 match (priority, mixed-normalized)",
								zap.String("orphan", orphan.Name),
								zap.String("site", sourceSite),
								zap.String("torrent_id", m3.TorrentID))
							return sourceSite, m3.TorrentID, "l2:priority-mix:" + sourceSite
						}
					}
				}

				// §59.194: 中文关键词净化降级轮——版式词残留/词内版式后缀/中点
				// （午夜凶铃 4K修复版/宝贝计划加长版/安娜·卡列尼娜 六案）
				if pk := reseed.PurifyChineseKeyword(searchKeyword); pk != "" {
					r.logger.Debug("orphan L2 priority: chinese purification retry",
						zap.String("site", sourceSite),
						zap.String("purified", pk))
					retryPur, purErr := r.searchWithBackoff(ctx, adapter, config, pk)
					if purErr == nil {
						r.logger.Debug("orphan L2 priority: purify round rc",
							zap.String("site", sourceSite),
							zap.Int("rows", len(retryPur)))
					}
					if purErr == nil && len(retryPur) > 0 {
						if m4, _ := reseed.VerifyMatchWithTruncationCheckAndSource(retryPur, groupName, sourceSize, sourceTitle); m4 != nil {
							r.logger.Info("orphan L2 match (priority, chinese-purified)",
								zap.String("orphan", orphan.Name),
								zap.String("site", sourceSite),
								zap.String("torrent_id", m4.TorrentID))
							return sourceSite, m4.TorrentID, "l2:priority-purify:" + sourceSite
						}
					}
				}

				// §59.184 B 补线（priority 站）：B1 形态（主词无 CJK 且源标题有 CJK）
				// → 前导中文段补一轮 area=0（中文标题站索引中文名）
				if !reseed.HasCJKWord(searchKeyword) && reseed.HasCJKWord(sourceTitle) {
					if cnKW := reseed.LeadingCJKSegment(sourceTitle); cnKW != "" && cnKW != searchKeyword {
						r.logger.Debug("orphan L2 priority: chinese supplement search",
							zap.String("site", sourceSite),
							zap.String("keyword", cnKW))
						retryCN, cnErr := r.searchWithBackoff(ctx, adapter, config, cnKW)
						if cnErr == nil {
							r.logger.Debug("orphan L2 priority: chinese round rc",
								zap.String("site", sourceSite),
								zap.Int("rows", len(retryCN)))
						}
						if cnErr == nil && len(retryCN) > 0 {
							if m2, _ := reseed.VerifyMatchWithTruncationCheckAndSource(retryCN, groupName, sourceSize, sourceTitle); m2 != nil {
								r.logger.Info("orphan L2 match (priority, chinese line)",
									zap.String("orphan", orphan.Name),
									zap.String("site", sourceSite),
									zap.String("torrent_id", m2.TorrentID))
								return sourceSite, m2.TorrentID, "l2:priority-cn:" + sourceSite
							}
						}
					}
				}

				// §59.198: 年份剥离降级轮——站方年份笔误家族（浪潮/三个老
				// 抢手/巴士底日/拾芳 四案：站方主标题年份写错，关键词带年份
				// AND 语义 0 结果）。剥 19xx/20xx token 重试——"拾芳 1080p"
				// 实证返回 2018 题 CMCT 原版 tid=278834。排最末兜底：年份是
				// 有效收窄词，仅前轮全空时触发。
				if yk := reseed.StripYearToken(searchKeyword); yk != "" && yk != searchKeyword {
					r.logger.Debug("orphan L2 priority: yearless retry",
						zap.String("site", sourceSite),
						zap.String("keyword", yk))
					retryY, yErr := r.searchWithBackoff(ctx, adapter, config, yk)
					if yErr == nil {
						r.logger.Debug("orphan L2 priority: yearless round rc",
							zap.String("site", sourceSite),
							zap.Int("rows", len(retryY)))
					}
					if yErr == nil && len(retryY) > 0 {
						if m5, _ := reseed.VerifyMatchWithTruncationCheckAndSource(retryY, groupName, sourceSize, sourceTitle); m5 != nil {
							r.logger.Info("orphan L2 match (priority, yearless)",
								zap.String("orphan", orphan.Name),
								zap.String("site", sourceSite),
								zap.String("torrent_id", m5.TorrentID))
							return sourceSite, m5.TorrentID, "l2:priority-yearless:" + sourceSite
						}
					}
				}

				// §59.215: 全角冒号副题段降级轮——CJK 标题「主题：副题」形态
				// （柯南剧场版16案：站方副标题只含"第11位前锋"，主关键词整段
				// AND 全灭；副题段"第11位前锋 2012"探针双中 tid=11541=本地
				// 720p 3.22GB 同版本）。排在 yearless 后：主关键词含全角冒号
				// 且副题段非空时触发。
				if ck := reseed.ColonSubSegment(searchKeyword); ck != "" && ck != searchKeyword {
					r.logger.Debug("orphan L2 priority: colon sub-segment retry",
						zap.String("site", sourceSite),
						zap.String("keyword", ck))
					retryC, cErr := r.searchWithBackoff(ctx, adapter, config, ck)
					if cErr == nil {
						r.logger.Debug("orphan L2 priority: colon round rc",
							zap.String("site", sourceSite),
							zap.Int("rows", len(retryC)))
					}
					if cErr == nil && len(retryC) > 0 {
						if mc, _ := reseed.VerifyMatchWithTruncationCheckAndSource(retryC, groupName, sourceSize, sourceTitle); mc != nil {
							r.logger.Info("orphan L2 match (priority, colon sub-segment)",
								zap.String("orphan", orphan.Name),
								zap.String("site", sourceSite),
								zap.String("torrent_id", mc.TorrentID))
							return sourceSite, mc.TorrentID, "l2:priority-colon:" + sourceSite
						}
					}
				}

				// §59.202: 原始全名兜底轮——站方搜索丢弃短数字词形态（优堡实证：
				// "65 2023 2160p WEB-DL" 返回 40 行无一含 65、tid=42 被埋——数字
				// 片名词被站方忽略+版本词已剥（§59.188）后关键词失去唯一区分度）。
				// 全名（含版本词/全部技术词）窄化实证首行命中。仅关键词被变换过时触发。
				if searchKeyword != sourceTitle {
					r.logger.Debug("orphan L2 priority: raw name retry",
						zap.String("site", sourceSite),
						zap.String("raw", sourceTitle))
					retryRaw, rawErr := r.searchWithBackoff(ctx, adapter, config, sourceTitle)
					if rawErr == nil {
						r.logger.Debug("orphan L2 priority: rawname round rc",
							zap.String("site", sourceSite),
							zap.Int("rows", len(retryRaw)))
					}
					if rawErr == nil && len(retryRaw) > 0 {
						if m6, _ := reseed.VerifyMatchWithTruncationCheckAndSource(retryRaw, groupName, sourceSize, sourceTitle); m6 != nil {
							r.logger.Info("orphan L2 match (priority, raw name)",
								zap.String("orphan", orphan.Name),
								zap.String("site", sourceSite),
								zap.String("torrent_id", m6.TorrentID))
							return sourceSite, m6.TorrentID, "l2:priority-rawname:" + sourceSite
						}
					}
				}
			}
		}
		r.logger.Info("orphan L2: source site miss, searching all sites",
			zap.String("source_site", sourceSite),
			zap.Int("remaining_sites", len(sites)-1))
	}

	// Phase 2: 并发搜索全部站
	r.logger.Info("orphan L2: searching all sites concurrently",
		zap.String("orphan", orphan.Name),
		zap.String("keyword", searchKeyword),
		zap.Int("sites", len(sites)))

	type matchResult struct {
		site, torrentID, method string
	}

	searchCtx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()

	resultCh := make(chan matchResult, 1)
	sem := make(chan struct{}, 10)
	var wg sync.WaitGroup
	var statsMu sync.Mutex

	for _, site := range sites {
		if site == phase1Searched || excludeSites[site] {
			continue
		}
		wg.Add(1)
		go func(site string) {
			defer wg.Done()

			select {
			case sem <- struct{}{}:
				defer func() { <-sem }()
			case <-searchCtx.Done():
				return
			}

			if searchCtx.Err() != nil {
				return
			}

			config, err := r.siteProvider.GetSiteConfig(searchCtx, site)
			if err != nil || config == nil {
				r.logger.Debug("orphan L2: site config failed",
					zap.String("site", site), zap.Error(err))
				statsMu.Lock()
				stats.Skipped++
				statsMu.Unlock()
				return
			}

			adapter, err := r.siteProvider.GetAdapter(searchCtx, site)
			if err != nil || adapter == nil {
				r.logger.Debug("orphan L2: adapter failed",
					zap.String("site", site), zap.Error(err))
				statsMu.Lock()
				stats.Skipped++
				statsMu.Unlock()
				return
			}

			siteCtx, siteCancel := context.WithTimeout(searchCtx, 20*time.Second)
			results2, err := adapter.SearchTorrents(siteCtx, config, searchKeyword, nil)
			siteCancel()

			if err != nil {
				r.logger.Debug("orphan L2: search error",
					zap.String("site", site),
					zap.String("keyword", searchKeyword),
					zap.Error(err))
				statsMu.Lock()
				stats.FailedSites = append(stats.FailedSites, SiteFailure{
					Site:   site,
					Reason: err.Error(),
				})
				statsMu.Unlock()
				return
			}

			statsMu.Lock()
			stats.Searched++
			statsMu.Unlock()

			if len(results2) == 0 {
				return
			}

			match, filterStats := reseed.VerifyMatchWithTruncationCheckAndSource(results2, groupName, sourceSize, sourceTitle)
			if match == nil {
				// §59.184 B 补线（全站轮）：B1 形态 → 前导中文段补一轮 area=0
				if !reseed.HasCJKWord(searchKeyword) && reseed.HasCJKWord(sourceTitle) {
					if cnKW := reseed.LeadingCJKSegment(sourceTitle); cnKW != "" && cnKW != searchKeyword {
						cnCtx, cnCancel := context.WithTimeout(searchCtx, 20*time.Second)
						if retry, rErr := adapter.SearchTorrents(cnCtx, config, cnKW, nil); rErr == nil && len(retry) > 0 {
							match, _ = reseed.VerifyMatchWithTruncationCheckAndSource(retry, groupName, sourceSize, sourceTitle)
						}
						cnCancel()
						if match != nil {
							r.logger.Info("orphan L2 match (chinese line)",
								zap.String("orphan", orphan.Name),
								zap.String("site", site),
								zap.String("torrent_id", match.TorrentID),
								zap.String("matched_title", match.Title),
								zap.Int64("orphan_size", orphan.Size),
								zap.Int64("matched_size", match.Size))
							select {
							case resultCh <- matchResult{site, match.TorrentID, "l2:search-cn:" + site}:
							case <-searchCtx.Done():
							}
							return
						}
					}
				}

				firstTitle := ""
				if len(results2) > 0 {
					t := results2[0].Title
					if len(t) > 80 {
						t = t[:80]
					}
					firstTitle = t
				}
				r.logger.Debug("orphan L2: verify breakdown",
					zap.String("site", site),
					zap.Int("results", len(results2)),
					zap.Int("empty_id", filterStats.EmptyID),
					zap.Int("group_refute", filterStats.GroupRefute),
					zap.Int("group_neutral", filterStats.GroupNeutral),
					zap.Int("sequel_refute", filterStats.SequelRefute),
					zap.Int("title_neutral", filterStats.TitleNeutral),
					zap.Int("size_invalid", filterStats.SizeInvalid),
					zap.Int("tech_refute", filterStats.TechRefute),
					zap.Int("version_refute", filterStats.VersionRefute),
					zap.Int("size_refute", filterStats.SizeRefute),
					zap.String("first_title", firstTitle),
					zap.String("expected_group", groupName))
				return
			}

			r.logger.Info("orphan L2 match",
				zap.String("orphan", orphan.Name),
				zap.String("site", site),
				zap.String("torrent_id", match.TorrentID),
				zap.String("matched_title", match.Title),
				zap.Int64("orphan_size", orphan.Size),
				zap.Int64("matched_size", match.Size))
			select {
			case resultCh <- matchResult{site, match.TorrentID, "l2:search:" + site}:
			case <-searchCtx.Done():
			}
		}(site)
	}

	allDone := make(chan struct{})
	go func() {
		wg.Wait()
		close(allDone)
	}()

	select {
	case result := <-resultCh:
		cancel()
		return result.site, result.torrentID, result.method
	case <-allDone:
		return "", "", ""
	}
}

func (r *Recovery) getSitePriority(ctx context.Context, groupName string, orphanSize int64) []string {
	sites, err := r.siteProvider.ListSites(ctx)
	if err != nil || len(sites) == 0 {
		return nil
	}

	enabledSites := make([]string, 0, len(sites))
	siteContentTypeMap := make(map[string]string, len(sites))
	for _, s := range sites {
		if s.Enabled {
			enabledSites = append(enabledSites, s.Name)
			siteContentTypeMap[s.Name] = s.ContentType
		}
	}

	// 音乐资源（groupName="OpenCD"）：排除纯视频站
	isMusicSearch := groupName == "OpenCD"
	if isMusicSearch {
		filtered := make([]string, 0, len(enabledSites))
		for _, name := range enabledSites {
			if !util.ContentTypeCompatible("music", siteContentTypeMap[name]) {
				continue
			}
			filtered = append(filtered, name)
		}
		enabledSites = filtered
	}

	if groupName == "" {
		return enabledSites
	}

	priority := make([]string, 0, len(enabledSites))
	seen := make(map[string]bool)

	// 官组映射优先（OpenCD→皇后），确保主音乐站排第一
	if r.db != nil {
		lookupG := groupName
		if util.OfficialGroupKey(groupName) != groupName {
			var probe []string
			r.db.WithContext(ctx).Model(&model.ReleaseGroupMapping{}).
				Where("LOWER(group_name) = LOWER(?) AND site_name IN ?", groupName, enabledSites).
				Order("is_official DESC").
				Pluck("site_name", &probe)
			if len(probe) == 0 {
				lookupG = util.OfficialGroupKey(groupName) // §59.211: @子组署名官方键回退
			}
		}
		var sourceSites []string
		r.db.WithContext(ctx).Model(&model.ReleaseGroupMapping{}).
			Where("LOWER(group_name) = LOWER(?) AND site_name IN ?", lookupG, enabledSites).
			Order("is_official DESC").
			Pluck("site_name", &sourceSites)
		if len(sourceSites) == 0 {
			// §59.550: 前缀回退退役（用户定案「官组必须显式映射·系统不推导」）——
			// CMCTf 类变体由映射表显式收编·此处 miss 即 miss（诚实空）。
		}
		for _, site := range sourceSites {
			if !seen[site] {
				priority = append(priority, site)
				seen[site] = true
			}
		}
	}

	// 音乐搜索：其他纯音乐站次优先（海豚等）
	if isMusicSearch {
		for _, name := range enabledSites {
			if siteContentTypeMap[name] == "music" && !seen[name] {
				priority = append(priority, name)
				seen[name] = true
			}
		}
	}

	type siteFreq struct {
		Name string
		Freq int
	}
	var freqs []siteFreq
	r.db.WithContext(ctx).Raw(
		`SELECT site_name, COUNT(*) as freq FROM seeding_torrent_records WHERE site_name IN ? GROUP BY site_name ORDER BY freq DESC`,
		enabledSites,
	).Scan(&freqs)

	for _, sf := range freqs {
		if !seen[sf.Name] {
			priority = append(priority, sf.Name)
			seen[sf.Name] = true
		}
	}
	for _, s := range enabledSites {
		if !seen[s] {
			priority = append(priority, s)
		}
	}

	return priority
}

func (r *Recovery) getCategoryAndTags(siteName string) (string, []string) {
	category := "orphan-recover"
	tags := []string{"orphan-recover", "from:" + siteName}
	if r.db != nil {
		var catVal, tagVal string
		r.db.Raw("SELECT value FROM system_settings WHERE key = 'orphan_recover_category' LIMIT 1").Scan(&catVal)
		if catVal != "" {
			category = catVal
		}
		r.db.Raw("SELECT value FROM system_settings WHERE key = 'orphan_recover_tags' LIMIT 1").Scan(&tagVal)
		if tagVal != "" {
			tags = strings.Split(tagVal, ",")
			for i := range tags {
				tags[i] = strings.TrimSpace(tags[i])
			}
			tags = append(tags, "from:"+siteName)
		}
	}
	return category, tags
}

// CrossSeedError §59.359: 孤儿数据对应的种子已在下载器其它目录做种
// （infohash 仲裁命中）——此目录为冗余副本，无法建立做种条目
// （tr/qb 同 hash 单条目限制）。是否删除冗余由用户决定。
type CrossSeedError struct {
	InfoHash   string
	SeededPath string
}

func (e *CrossSeedError) Error() string {
	return fmt.Sprintf("种子已在下载器其它目录做种（%s），此目录为冗余副本，是否删除由您决定", e.SeededPath)
}

// precheckCrossSeed §59.359: 跨目录做种预查——下载器 infohash 仲裁。
// torrentData 在手本地算 hash（毫秒级）→ 查目标下载器已有条目：
// 已有 + SavePath（Clean 归一化）≠ 孤儿数据路径 → 短路（不 Add 不触发
// already-exist 吞错假成功）：落记录表 + 返回 CrossSeedError。
// 已有 + SavePath == 孤儿路径（重复恢复之前成功过的）→ 不短路，走正常
// Add（§59.203 already-exist 幂等语义保留）。算不出 hash/查不到下载器
// 不拦截——正常流程兜底。
func (r *Recovery) precheckCrossSeed(ctx context.Context, torrentData []byte, orphan *Entry, clientUID uint, savePath string) *CrossSeedError {
	fp, err := fingerprint.ComputeFromTorrent(torrentData)
	if err != nil || fp.InfoHash == "" {
		return nil
	}
	return r.crossSeedCheck(ctx, fp.InfoHash, orphan, clientUID, savePath)
}

// crossSeedCheck §59.359: 比对层——按 infohash 查目标下载器已有条目。
// 已有 + SavePath（Clean 归一化）≠ 孤儿数据路径 → 落记录+返回仲裁错误；
// 已有 + SavePath == 孤儿路径（重复恢复之前成功过的）→ 不短路，走正常
// Add（§59.203 already-exist 幂等语义保留）。查不到下载器不拦截——
// 正常流程兜底。
func (r *Recovery) crossSeedCheck(ctx context.Context, infoHash string, orphan *Entry, clientUID uint, savePath string) *CrossSeedError {
	client, err := r.clientProvider.Get(clientUID)
	if err != nil {
		return nil
	}
	ti, err := client.GetTorrentByHash(ctx, infoHash)
	if err != nil || ti == nil || ti.Removed {
		return nil
	}
	if filepath.Clean(ti.SavePath) == filepath.Clean(savePath) {
		return nil // 同路径已有条目=重复恢复，幂等走正常 Add
	}
	r.recordCrossSeed(clientUID, orphan.Path, infoHash, ti.SavePath, ti.Name)
	return &CrossSeedError{InfoHash: infoHash, SeededPath: ti.SavePath}
}

// recordCrossSeed §59.359: 仲裁结果落表（Upsert 幂等——同孤儿重复
// 预查命中只更新不重复建行）。失败仅记日志不影响短路流程。
func (r *Recovery) recordCrossSeed(clientUID uint, orphanPath, infoHash, seededPath, torrentName string) {
	if r.db == nil || orphanPath == "" {
		return
	}
	rec := model.OrphanCrossSeedRecord{
		ClientUID:   clientUID,
		OrphanPath:  orphanPath,
		InfoHash:    infoHash,
		SeededPath:  seededPath,
		TorrentName: torrentName,
	}
	if err := r.db.Where("client_uid = ? AND orphan_path = ?", clientUID, orphanPath).
		Assign(map[string]interface{}{
			"info_hash":    infoHash,
			"seeded_path":  seededPath,
			"torrent_name": torrentName,
		}).
		FirstOrCreate(&rec).Error; err != nil {
		r.logger.Warn("orphan cross-seed record upsert failed",
			zap.String("orphan_path", orphanPath),
			zap.Error(err))
		return
	}
	hashShort := infoHash
	if len(hashShort) > 10 {
		hashShort = hashShort[:10]
	}
	r.logger.Info("orphan cross-seed detected",
		zap.String("orphan_path", orphanPath),
		zap.String("info_hash", hashShort),
		zap.String("seeded_path", seededPath))
}

func (r *Recovery) addTorrentWithRecheck(ctx context.Context, orphan *Entry, clientUID uint, torrentData []byte, savePath, category string, tags []string) error {
	client, err := r.clientProvider.Get(clientUID)
	if err != nil {
		return fmt.Errorf("get downloader client: %w", err)
	}

	addResult, err := client.AddFromFile(ctx, torrentData, model.AddTorrentOptions{
		SavePath: savePath,
		Category: category,
		Tags:     tags,
		Paused:   true,
	})
	if err != nil {
		lower := strings.ToLower(err.Error())
		if strings.Contains(lower, "already") || strings.Contains(lower, "exist") || strings.Contains(lower, "duplicate") {
			return nil
		}
		return fmt.Errorf("add to downloader: %w", err)
	}

	infoHash := addResult.InfoHash
	if infoHash != "" {
		if recheckErr := waitForRecheck(ctx, client, infoHash, 120*time.Second); recheckErr != nil {
			r.logger.Warn("orphan recheck incomplete",
				zap.String("orphan", orphan.Name),
				zap.String("hash", infoHash),
				zap.Error(recheckErr))
			// §59.203: recheck 未完成=注入了错误种子（piece hash 全不匹配，
			// 克拉之膝/活着案：错版滞留下载器 0% 且恢复被标成功）。判失败交
			// 三层兜底（次优站递补），并移除错误种子（保留数据文件）。
			if delErr := client.DeleteTorrent(ctx, infoHash, false); delErr != nil {
				r.logger.Warn("orphan wrong-torrent cleanup failed",
					zap.String("orphan", orphan.Name),
					zap.String("hash", infoHash),
					zap.Error(delErr))
			}
			return fmt.Errorf("recheck incomplete (wrong torrent injected): %w", recheckErr)
		} else {
			if resumeErr := client.ResumeTorrent(ctx, infoHash); resumeErr != nil {
				r.logger.Warn("orphan resume failed",
					zap.String("orphan", orphan.Name),
					zap.String("hash", infoHash),
					zap.Error(resumeErr))
			}
		}
	}

	// §59.814: 孤儿恢复推种成功后补建 DownloadTask(source="orphan")
	// （幂等：同 client 同 hash 已有非删除任务时跳过——scope=managed 判据）
	if infoHash != "" && r.db != nil {
		var cnt int64
		r.db.WithContext(ctx).Model(&model.DownloadTask{}).
			Where("client_uid = ? AND info_hash = ? AND status != ?", clientUID, infoHash, model.DownloadStatusDeleted).
			Count(&cnt)
		if cnt == 0 {
			r.db.WithContext(ctx).Create(&model.DownloadTask{
				Source:      model.DownloadSourceOrphan,
				ClientUID:   clientUID,
				InfoHash:    infoHash,
				TorrentName: orphan.Name,
				SavePath:    savePath,
				Status:      model.DownloadStatusCompleted,
			})
		}
	}
	return nil
}

// downloadWithFallback §59.185 ③: 下载失败三层兜底。
// 层1 胜者站下载（失败即落日志——① 黑洞修复）
// 层2 cuhash 模板站懒刷新 + 原站重试一次（cuhash 轮换窗口未知，6h 定时同步有缺口；
//
//	刷新即变化则回写 DB 后重试——保源站偏好，keepfrds 429 类失败不直接跳站）
//
// 层3 次优站递补：排除已败站重搜（优先站/中文线链路复用），最多递补 2 站
// downloadWithFallback 返回实际下载成功的站点（§59.203：次优站递补成功时
// 主匹配站点≠实际站点——绝望的牛仔案结果消息误报主站）。
func (r *Recovery) downloadWithFallback(ctx context.Context, orphan *Entry, primarySite, primaryTid string, targetClientUID uint, sourceSize int64, sourceName string, stats *SearchStats) (string, error) {
	excluded := map[string]bool{}
	var lastErr error

	for attempt := 0; attempt < 3; attempt++ {
		site, tid := primarySite, primaryTid
		if attempt > 0 {
			// 层3: 次优站递补——排除已败站重搜取新胜者
			s2, t2 := r.retrySearchExcluding(ctx, orphan, excluded, stats)
			if s2 == "" {
				break
			}
			site, tid = s2, t2
			r.logger.Info("orphan recovery: falling back to next site",
				zap.String("orphan", orphan.Name),
				zap.String("from_site", primarySite),
				zap.String("to_site", site),
				zap.String("torrent_id", tid))
		}
		excluded[site] = true

		err := r.downloadAndAdd(ctx, orphan, site, tid, "", targetClientUID, sourceSize, sourceName)
		if err == nil {
			return site, nil
		}
		// §59.359: 跨目录做种短路——同 hash 已在下载器其它目录，换站
		// 下载的还是同 hash 种子，fallback 链继续无意义。立即透传。
		var xerr *CrossSeedError
		if errors.As(err, &xerr) {
			return "", err
		}
		lastErr = fmt.Errorf("site=%s tid=%s: %w", site, tid, err)
		r.logger.Warn("orphan recovery: download attempt failed",
			zap.String("orphan", orphan.Name),
			zap.String("site", site),
			zap.String("torrent_id", tid),
			zap.Error(err))

		// 层2: cuhash 懒刷新 + 原站重试
		if r.tryCuhashRefresh(ctx, site) {
			if err2 := r.downloadAndAdd(ctx, orphan, site, tid, "", targetClientUID, sourceSize, sourceName); err2 == nil {
				r.logger.Info("orphan recovery: succeeded after cuhash refresh",
					zap.String("orphan", orphan.Name),
					zap.String("site", site))
				return site, nil
			} else {
				r.logger.Warn("orphan recovery: retry after cuhash refresh still failed",
					zap.String("orphan", orphan.Name),
					zap.String("site", site),
					zap.Error(err2))
				lastErr = fmt.Errorf("site=%s tid=%s (cuhash refreshed): %w", site, tid, err2)
			}
		}
	}
	if lastErr == nil {
		lastErr = fmt.Errorf("no downloadable candidate site")
	}
	return "", lastErr
}

// retrySearchExcluding §59.185 ③: 次优站递补搜索（排除已败站，2 分钟窗口）
func (r *Recovery) retrySearchExcluding(ctx context.Context, orphan *Entry, exclude map[string]bool, stats *SearchStats) (string, string) {
	searchKeyword := reseed.ExtractSearchKeyword(orphan.Name)
	if searchKeyword == "" {
		searchKeyword = orphan.Name
	}
	groupName := reseed.ExtractGroupName(orphan.Name)
	retryCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	site, tid, _ := r.tryL2SearchCore(retryCtx, orphan, stats, searchKeyword, groupName, orphan.Size, orphan.Name, exclude)
	return site, tid
}

// tryCuhashRefresh §59.185 ②: cuhash 模板站懒刷新——下载失败立即抓首页 cuhash，
// 与当前凭证比对，变化则回写 sites.passkey（GetSiteConfig 无缓存直读 DB，即时生效）。
// 返回是否发生了有效刷新（非 cuhash 站/无变化/能力缺失均 false）。
func (r *Recovery) tryCuhashRefresh(ctx context.Context, siteName string) bool {
	config, err := r.siteProvider.GetSiteConfig(ctx, siteName)
	if err != nil || config == nil {
		return false
	}
	if !strings.Contains(config.DownloadURLTemplate, "cuhash=") && config.DownloadMode != "cuhash" {
		return false
	}
	adapter, err := r.siteProvider.GetAdapter(ctx, siteName)
	if err != nil || adapter == nil {
		return false
	}
	cr, ok := adapter.(model.CuhashScraper)
	if !ok {
		return false
	}
	refreshCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	fresh := cr.ScrapeCuhash(refreshCtx, config)
	cancel()
	if fresh == "" || fresh == config.Passkey {
		return false
	}
	if r.db == nil {
		return false
	}
	if err := r.db.WithContext(ctx).Model(&model.Site{}).
		Where("domain = ?", config.Domain).
		Update("passkey", fresh).Error; err != nil {
		r.logger.Warn("cuhash refresh: persist failed", zap.String("site", siteName), zap.Error(err))
		return false
	}
	r.logger.Info("cuhash refreshed on download failure",
		zap.String("site", siteName))
	return true
}

func (r *Recovery) downloadAndAdd(ctx context.Context, orphan *Entry, siteName, torrentID string, savePathOverride string, targetClientUID uint, sourceSize int64, sourceName string) error {
	if sourceSize <= 0 {
		sourceSize = orphan.Size
	}
	if sourceName == "" {
		sourceName = orphan.Name
	}
	config, err := r.siteProvider.GetSiteConfig(ctx, siteName)
	if err != nil || config == nil {
		return fmt.Errorf("get site config: %w", err)
	}
	adapter, err := r.siteProvider.GetAdapter(ctx, siteName)
	if err != nil || adapter == nil {
		return fmt.Errorf("get adapter: %w", err)
	}

	dlCtx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	torrentData, err := adapter.DownloadTorrent(dlCtx, config, torrentID)
	if err != nil {
		return fmt.Errorf("download torrent: %w", err)
	}
	if len(torrentData) == 0 {
		return fmt.Errorf("downloaded torrent data is empty")
	}

	if err := reseed.ValidateInjection(torrentData, sourceSize, sourceName, 0, 1.0); err != nil {
		return fmt.Errorf("注入校验失败: %w", err)
	}

	clientUID := targetClientUID
	if clientUID == 0 && len(orphan.ClientUIDs) > 0 {
		clientUID = orphan.ClientUIDs[0]
	}

	savePath := savePathOverride
	if savePath == "" {
		savePath = orphan.SavePath
		if !orphan.IsDir {
			savePath = filepath.Dir(orphan.Path)
		}
	}

	// §59.359: 跨目录做种预查——下载器 infohash 仲裁（单点覆盖全部
	// 调用方：主链/直达链/cuhash 重试/同站扩展）。命中即短路，不触发
	// Add 的 already-exist 吞错假成功。
	if xerr := r.precheckCrossSeed(ctx, torrentData, orphan, clientUID, savePath); xerr != nil {
		return xerr
	}

	category, tags := r.getCategoryAndTags(siteName)

	if err := r.addTorrentWithRecheck(ctx, orphan, clientUID, torrentData, savePath, category, tags); err != nil {
		return err
	}

	r.logger.Info("orphan recovered",
		zap.String("orphan", orphan.Name),
		zap.String("site", siteName),
		zap.String("save_path", savePath))

	// §59.196: tid 回写——下载成功即源站原发页确定性证据（高于 tracker 存在性）。
	// 同簇后续 fetch 走 ①组映射+coverage_tid 直达详情页，绕开搜索反查
	// （侠女案：tid 丢失→loose 搜索错挂 Valerie）。失败仅记日志不影响恢复结果。
	r.writeDownloadCoverage(ctx, torrentData, siteName, torrentID)

	return nil
}

// writeDownloadCoverage §59.196: 从种子数据取 info_hash 回写 coverage。
func (r *Recovery) writeDownloadCoverage(ctx context.Context, torrentData []byte, siteName, torrentID string) {
	if r.coverageSrv == nil || torrentID == "" {
		return
	}
	fp, err := fingerprint.ComputeFromTorrent(torrentData)
	if err != nil || fp.InfoHash == "" {
		return
	}
	now := time.Now()
	rec := &model.SiteCoverageCache{
		InfoHash:   fp.InfoHash,
		SiteName:   siteName,
		Status:     model.CoverageConfirmedHas,
		Source:     model.CoverageSourceDownload,
		Confidence: 0.99,
		TorrentID:  torrentID,
		QueriedAt:  now,
		ExpiresAt:  now.Add(30 * 24 * time.Hour),
	}
	if err := r.coverageSrv.UpsertCoverage(ctx, rec); err != nil {
		r.logger.Warn("orphan coverage writeback failed",
			zap.String("hash", fp.InfoHash[:10]),
			zap.String("site", siteName),
			zap.Error(err))
		return
	}
	r.logger.Info("orphan coverage writeback",
		zap.String("hash", fp.InfoHash[:10]),
		zap.String("site", siteName),
		zap.String("tid", torrentID))
}

func waitForRecheck(ctx context.Context, dlClient model.DownloaderClient, infoHash string, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	interval := 3 * time.Second
	gracePeriod := 15 * time.Second
	startTime := time.Now()

	for time.Now().Before(deadline) {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		time.Sleep(interval)
		ti, err := dlClient.GetTorrentByHash(ctx, infoHash)
		if err != nil || ti == nil {
			continue
		}
		if strings.HasPrefix(ti.State, "checking") {
			continue
		}
		if ti.Progress >= 1.0 {
			return nil
		}
		if time.Since(startTime) < gracePeriod {
			continue
		}
		return fmt.Errorf("data verification incomplete: %.1f%% state=%s", ti.Progress*100, ti.State)
	}
	return fmt.Errorf("recheck timeout after %v", timeout)
}
