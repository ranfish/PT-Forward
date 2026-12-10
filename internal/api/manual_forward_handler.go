package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/ranfish/pt-forward/internal/audit"
	"github.com/ranfish/pt-forward/internal/compliance"
	"github.com/ranfish/pt-forward/internal/imagehost"
	"github.com/ranfish/pt-forward/internal/model"
	"github.com/ranfish/pt-forward/internal/publish"
	"go.uber.org/zap"
	"gorm.io/gorm"
)

type ManualForwardHandler struct {
	baseCtx             context.Context // §59.562 刀3: service ctx——截图后台任务停机信号
	db                  *gorm.DB
	logger              *zap.Logger
	pipeline            PublishPipeline
	capture             screenshotCaptureState // §59.51 后台截图任务（全局单例）
	siteMgr             SiteManager
	clientMgr           MFClientProvider
	seedingCache        SeedingCacheProvider
	declFilter          *publish.DeclarationFilter
	bdinfoScanner       *publish.BDInfoScanner
	bdinfoQueue         *publish.BDInfoScanQueue // §59.319 P2: 原盘扫描队列（手动刷新入队）
	metadataFetcher     MetadataFetcherProvider
	coverage            CoverageServiceProvider
	sourceDetector      *publish.SourceSiteDetector
	complianceChecker   *compliance.Checker
	imageHostMgr        *imagehost.Manager
	screenshotCacheDays int // §59.63: 手动捕获结果写穿缓存（观察期与自动链同配）
	// onShotsLanded §59.605 刀3f: 手动链截图落库+簇级覆盖后的物化重算桥
	// （nil 容忍——单测；main 装配注入 ReclassifyByHashes·§59.603 刀3
	// SetOnHiddenReclassify 同款闭包先例）
	onShotsLanded func(ctx context.Context, hashes []string)
}

// SetOnShotsLanded §59.605: 注入截图落地后的物化重算回调（跨 handler 桥）。
func (h *ManualForwardHandler) SetOnShotsLanded(fn func(ctx context.Context, hashes []string)) {
	h.onShotsLanded = fn
}

// SeedingCacheProvider 从 seeding engine 读取已缓存的种子列表（避免直连下载器）。
type SeedingCacheProvider interface {
	GetCachedTorrents(clientUID uint) []*model.TorrentInfo
}

// CoverageServiceProvider §56.33 决策 C1：源站识别用 coverage 历史数据查 tid。
type CoverageServiceProvider interface {
	GetCachedCoverage(ctx context.Context, infoHash string) ([]model.SiteCoverageCache, error)
}

type MetadataFetcherProvider interface {
	GetMetadata(ctx context.Context, infoHash, siteName string) (*model.TorrentMetadata, bool)
	FetchAndStore(ctx context.Context, infoHash, siteName, torrentID string, sourceLocalMI ...string) (*model.TorrentMetadata, error)
	FetchAndStoreBySearch(ctx context.Context, infoHash, siteName, torrentName string, size int64, sourceLocalMI ...string) (*model.TorrentMetadata, error)
	FetchAndStoreDirect(ctx context.Context, infoHash, siteName, torrentID, sourceName string) (*model.TorrentMetadata, error)              // §59.61 D3
	FetchFromSiteNoFallback(ctx context.Context, infoHash, siteName, torrentID string) (*model.TorrentMetadata, error)                      // §59.65 直取
	FetchAndStoreIYUU(ctx context.Context, infoHash string, excludeSites []string, sourceLocalMI ...string) (*model.TorrentMetadata, error) // §59.65 IYUU 末位兜底（§59.337 变参排除集；§59.348 切片化+互斥门信号）
	PersistCoverageHit(ctx context.Context, infoHash, siteName, torrentID string)                                                           // §59.482 刀7 簇兄弟标题桥 coverage 回写
}

type PublishPipeline interface {
	AnalyzeTorrent(ctx context.Context, name, savePath string) (map[string]interface{}, error)
	AnalyzePTGen(ctx context.Context, name string) (*model.PTGenResult, error)
	AnalyzePTGenForce(ctx context.Context, name string) (*model.PTGenResult, error) // §59.173
	AnalyzeLocalArtifacts(ctx context.Context, name, savePath string) (map[string]interface{}, error)
	CaptureScreenshots(ctx context.Context, name, savePath string, sourceScreenshots []string, forcedSid ...int) []string
}

type SiteManager interface {
	ListSites(ctx context.Context) ([]*model.SiteInfo, error)
	GetSiteConfig(ctx context.Context, siteURL string) (*model.SiteConfig, error)
}

type MFClientProvider interface {
	Get(clientUID uint) (model.DownloaderClient, error)
}

func NewManualForwardHandler(ctx context.Context, db *gorm.DB, logger *zap.Logger) *ManualForwardHandler {
	if ctx == nil { // 附录A §2.5 边界防御
		ctx = context.Background()
	}
	h := &ManualForwardHandler{
		baseCtx: ctx,
		db:      db,
		logger:  logger,
	}
	return h
}

// SetScreenshotCacheDays §59.63: 手动捕获写穿缓存的观察期（天）。
func (h *ManualForwardHandler) SetScreenshotCacheDays(days int) { h.screenshotCacheDays = days }

func (h *ManualForwardHandler) SetPipeline(p PublishPipeline)                     { h.pipeline = p }
func (h *ManualForwardHandler) SetSiteManager(s SiteManager)                      { h.siteMgr = s }
func (h *ManualForwardHandler) SetClientProvider(c MFClientProvider)              { h.clientMgr = c }
func (h *ManualForwardHandler) SetSeedingCache(s SeedingCacheProvider)            { h.seedingCache = s }
func (h *ManualForwardHandler) SetDeclarationFilter(f *publish.DeclarationFilter) { h.declFilter = f }
func (h *ManualForwardHandler) SetBDInfoScanner(s *publish.BDInfoScanner)         { h.bdinfoScanner = s }
func (h *ManualForwardHandler) SetBDInfoQueue(q *publish.BDInfoScanQueue)         { h.bdinfoQueue = q }
func (h *ManualForwardHandler) SetMetadataFetcher(f MetadataFetcherProvider)      { h.metadataFetcher = f }
func (h *ManualForwardHandler) SetCoverageService(c CoverageServiceProvider)      { h.coverage = c }
func (h *ManualForwardHandler) SetSourceDetector(d *publish.SourceSiteDetector)   { h.sourceDetector = d }
func (h *ManualForwardHandler) SetComplianceChecker(c *compliance.Checker)        { h.complianceChecker = c }
func (h *ManualForwardHandler) SetImageHostManager(m *imagehost.Manager)          { h.imageHostMgr = m }

func (h *ManualForwardHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	path := strings.TrimRight(r.URL.Path, "/")
	switch {
	case strings.HasSuffix(path, "/manual-forward/screenshot-capture") && r.Method == http.MethodPost:
		h.handleScreenshotCaptureStart(w, r)
	case strings.HasSuffix(path, "/manual-forward/screenshot-capture-progress") && r.Method == http.MethodGet:
		h.handleScreenshotCaptureProgress(w, r)
	case strings.HasSuffix(path, "/manual-forward/refresh"):
		if r.Method == http.MethodPost {
			h.handleRefresh(w, r)
		} else {
			methodNotAllowed(w)
		}
	default:
		Error(w, http.StatusNotFound, 40400, "接口不存在")
	}
}

func (h *ManualForwardHandler) refreshFromSource(ctx context.Context, infoHash, siteName, torrentName string) (*model.TorrentMetadata, error) {
	// §59.44: 资源视图解析——传入 hash 可能是列表保留行（无 tid），按资源键圈
	// hash 后查任一挂载行的 tid，避免不必要的搜索反查（挂载行有 tid 直接重抓）
	var hashes []string
	var row model.TorrentSnapshot
	if err := h.db.WithContext(ctx).
		Where("hash = ? AND is_hidden = ?", infoHash, false).
		First(&row).Error; err == nil && row.Name != "" {
		h.db.WithContext(ctx).Model(&model.TorrentSnapshot{}).
			Where("client_uid = ? AND save_path = ? AND name = ? AND is_hidden = ?",
				row.ClientUID, row.SavePath, row.Name, false).
			Pluck("hash", &hashes)
	}
	candidates := []string{infoHash}
	if len(hashes) > 0 {
		candidates = hashes
	}
	var existing model.TorrentMetadata
	h.db.WithContext(ctx).
		Where("info_hash IN ? AND site_name = ? AND torrent_id != ''", candidates, siteName).
		Order("updated_at DESC").
		First(&existing)
	if existing.TorrentID != "" {
		return h.metadataFetcher.FetchAndStore(ctx, existing.InfoHash, siteName, existing.TorrentID)
	}
	return h.metadataFetcher.FetchAndStoreBySearch(ctx, infoHash, siteName, torrentName, 0)
}

func (h *ManualForwardHandler) handleRefresh(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Type        string   `json:"type"`
		Name        string   `json:"name"`
		SavePath    string   `json:"savePath"`
		InfoHash    string   `json:"infoHash"`
		SiteName    string   `json:"siteName"`
		Screenshots []string `json:"screenshots"`
		ClientUID   uint     `json:"clientId"` // §59.21: 查 is_local
		// §59.341 ③: 用户手动注入的豆瓣链接（Tab4 输入框）——空走 DB 键三级链
		DoubanLink string `json:"doubanLink"`
	}
	if !decodeJSONBody(w, r, &req) {
		return
	}
	if req.Name == "" {
		Error(w, http.StatusBadRequest, 40001, "name 必填")
		return
	}

	ctx := r.Context()
	result := map[string]interface{}{}

	// §59.667 审计72 V-01: 手动刷新统一审计（defer 形态——全部早退
	// Error 路径与成功路径统一落审计·detail=type/name/hash；置于
	// pipeline 守卫前——503 配置错路径同样留痕）
	refreshOK := false
	defer func() {
		auditResult := "fail"
		if refreshOK {
			auditResult = "success"
		}
		auditLog(r, "seeds", "manual_refresh", "torrent", req.InfoHash,
			fmt.Sprintf(`{"type":%q,"name":%.60q}`, req.Type, req.Name), auditResult)
	}()

	if h.pipeline == nil {
		Error(w, http.StatusServiceUnavailable, 50001, "pipeline 未配置")
		return
	}

	// §59.21: 查下载器 is_local
	isLocal := true // 默认 true（向后兼容：无 client_id 时走本地路径）
	if req.ClientUID != 0 {
		var client model.ClientConfig
		if err := h.db.WithContext(ctx).Where("id = ?", req.ClientUID).First(&client).Error; err == nil {
			isLocal = client.IsLocal
		}
	}

	switch req.Type {
	case "poster", "intro":
		// §59.42 延伸: PTGen query 优先级——DB douban_url > imdb_url > 种子名。
		// 现配 endpoint（doubaninfo/cspt）只接受资源 URL，种子名必然失败
		// （用户报"重新获取海报报 无法解析资源URL"根因）；§59.286 三级顺序链。
		// §59.286 终版: 三级顺序链（douban→imdb→name，失败落下一级，成功短路
		// ——与主链同构）+ Force 绕缓存（§59.173 手动重获语义）
		// §59.341 ③: 用户注入豆瓣链接最高优先（Tab4 输入框——From S01 类
		// 数据质量差的行用户手动补键）。
		keys := h.resolvePTGenQueryKeys(ctx, req.InfoHash, req.SiteName, req.Name)
		if req.DoubanLink != "" {
			keys = append([]string{req.DoubanLink}, keys...)
		}
		var ptgen *model.PTGenResult
		var lastErr error
		for _, k := range keys {
			r, err := h.pipeline.AnalyzePTGenForce(ctx, k)
			if err == nil && r != nil && (r.RawBBCode != "" || r.PosterURL != "") {
				ptgen = r
				break
			}
			lastErr = err
		}
		if ptgen == nil {
			// §59.564 刀B: 5xx 业务日志
			h.logger.Error("ptgen all tiers failed", zap.String("op", "ptgen"), zap.Error(lastErr))
			Error(w, http.StatusInternalServerError, 50000, "PTGen 查询失败，请查看服务端日志")
			return
		}
		if ptgen != nil {
			if req.Type == "poster" {
				result["poster"] = ptgen.PosterURL
				result["douban_link"] = ptgen.DoubanURL
				result["imdb_link"] = ptgen.IMDBURL
				result["tmdb_link"] = ptgen.TMDbURL
			} else {
				result["description"] = ptgen.RawBBCode
				// §59.20: 不再返回 subtitle——副标题来自源站，PTGen 不覆盖
			}
			// §59.341 ③: PTGen 成功且用户注入了链接 → 写回 DB 行的
			// douban_url（该行从此有键，后续链路/重获复用）。
			// 写回条件：用户链接与 PTGen 解析结果一致（正常）或 PTGen 未回
			// 豆瓣链接（部分端点形态）——不一致时不写（防错链污染）。
			if req.DoubanLink != "" && req.InfoHash != "" &&
				(ptgen.DoubanURL == req.DoubanLink || ptgen.DoubanURL == "") {
				if uErr := h.db.WithContext(ctx).Model(&model.TorrentMetadata{}).
					Where("info_hash = ?", req.InfoHash).
					Updates(map[string]interface{}{"douban_url": req.DoubanLink}).Error; uErr != nil {
					h.logger.Warn("douban link writeback failed", zap.Error(uErr))
				}
			}
		}

	case "mediainfo":
		if !isLocal {
			// §59.21: 转种上盒——从源站重新抓取
			// §59.36 审计: tid 链——DB 已有 tid 直接用；无 tid（元数据缺失场景）
			// 走 FetchAndStoreBySearch 反查（v0.0.557 原实现传空 tid 必然失败，
			// 维护模式屏蔽按钮期间无人踩到）
			if req.InfoHash != "" && req.SiteName != "" && h.metadataFetcher != nil {
				meta, err := h.refreshFromSource(ctx, req.InfoHash, req.SiteName, req.Name)
				if err != nil {
					// §59.564 刀B: 5xx 业务日志
					h.logger.Error("refresh from source failed", zap.String("op", "refresh_from_source"), zap.String("site", req.SiteName), zap.String("info_hash", req.InfoHash), zap.Error(err))
					Error(w, http.StatusInternalServerError, 50000, "源站重新获取失败，请查看服务端日志")
					return
				}
				if meta != nil {
					// §59.36: 远程场景返回源站列——meta.MediaInfo 是本地列（远程下载器
					// 恒空），空则 fallback SourceMediaInfo（重抓源站得到的正是它）。
					// v0.0.557 is_local 改造遗漏。
					mi := meta.MediaInfo
					if mi == "" {
						mi = meta.SourceMediaInfo
					}
					if mi != "" {
						result["mediainfo"] = mi
					}
					if meta.BDInfo != "" {
						result["bdinfo"] = meta.BDInfo
					}
				}
			}
			break
		}
		// §59.319 P2: 原盘分支——伪 MI 停产（D8）+ BDInfo 走扫描队列。
		// 原 ScanIfBD 同步 2min 块对 5-11min 全盘扫描恒超时（死块已删）；
		// 手动刷新语义：簇已有产物直接返回现值，无则入队返回 queued
		// （前端提示扫描中，完成后 Tab5 重读列自然可见）。
		if h.bdinfoScanner != nil && req.SavePath != "" {
			if discPath := h.bdinfoScanner.DetectDiscPath(req.SavePath, req.Name); discPath != "" {
				if clusterHasBDInfoDB(h.db, ctx, req.ClientUID, req.SavePath, req.Name) {
					if req.InfoHash != "" {
						var m model.TorrentMetadata
						q := h.db.WithContext(ctx).Where("info_hash = ?", req.InfoHash)
						if req.SiteName != "" {
							q = q.Where("site_name = ?", req.SiteName)
						}
						if err := q.First(&m).Error; err == nil && m.BDInfo != "" {
							result["bdinfo"] = m.BDInfo
						}
					}
					break
				}
				if h.bdinfoQueue != nil {
					// §59.361 B: 快照查 size 供超时自适应（req 无 size 字段）
					var snapshotSize int64
					if req.InfoHash != "" {
						h.db.WithContext(ctx).Model(&model.TorrentSnapshot{}).
							Where("hash = ? AND client_uid = ?", req.InfoHash, req.ClientUID).
							Pluck("size", &snapshotSize)
					}
					h.bdinfoQueue.Enqueue(publish.BDInfoScanTask{
						ClientUID: req.ClientUID, SavePath: req.SavePath,
						Name: req.Name, DiscPath: discPath,
						Size: snapshotSize, // §59.361 B: 超时自适应
					})
					result["bdinfo_queued"] = true
				}
				break
			}
		}
		artifacts, err := h.pipeline.AnalyzeLocalArtifacts(ctx, req.Name, req.SavePath)
		if err != nil {
			// §59.564 刀B: 5xx 业务日志
			h.logger.Error("analyze local artifacts failed", zap.String("op", "analyze_artifacts"), zap.String("name", req.Name), zap.Error(err))
			Error(w, http.StatusInternalServerError, 50000, "MediaInfo 获取失败，请查看服务端日志")
			return
		}
		if mi, ok := artifacts["media_info"]; ok {
			result["mediainfo"] = mi
			// §59.171 C: 本地 MI 持久化源行 + 簇传播——原实现只返回表单，
			// 而 PUT 请求体无 mediainfo 字段，手动获取的 MI 无落库通道
			// （PT31 实锤：Tab5 获取"成功"仅表单内存，DB 恒空）。与手动截图
			// §59.169 行为对齐。
			if miStr, isStr := mi.(string); isStr && miStr != "" && req.InfoHash != "" && h.db != nil {
				// §59.667 审计72 V-02: ctx 统一（原 r.Context() 与函数 ctx
				// 混写——值相同〔ctx := r.Context()〕但形态分叉损可读性）
				q := h.db.WithContext(ctx).Model(&model.TorrentMetadata{}).Where("info_hash = ?", req.InfoHash)
				if req.SiteName != "" {
					q = q.Where("site_name = ?", req.SiteName)
				}
				if err := q.Updates(map[string]interface{}{
					"media_info":        miStr,
					"media_info_source": "local",
				}).Error; err != nil {
					h.logger.Warn("refresh mediainfo persist failed",
						zap.String("hash", req.InfoHash[:min(10, len(req.InfoHash))]), zap.Error(err))
				} else {
					propagateClusterMediainfoDB(h.db, h.logger, ctx, req.ClientUID, req.SavePath, req.Name, req.InfoHash, miStr)
				}
			}
		}

	case "screenshots":
		if !isLocal {
			// §59.21: 转种上盒——从源站重新抓取（§59.36 审计: tid 链同 mediainfo）
			if req.InfoHash != "" && req.SiteName != "" && h.metadataFetcher != nil {
				meta, err := h.refreshFromSource(ctx, req.InfoHash, req.SiteName, req.Name)
				if err != nil {
					// §59.564 刀B: 5xx 业务日志
					h.logger.Error("refresh from source failed", zap.String("op", "refresh_from_source"), zap.String("site", req.SiteName), zap.String("info_hash", req.InfoHash), zap.Error(err))
					Error(w, http.StatusInternalServerError, 50000, "源站重新获取失败，请查看服务端日志")
					return
				}
				if meta != nil && len(model.ParseScreenshotColumn(meta.Screenshots)) > 0 {
					result["screenshots"] = model.ParseScreenshotColumn(meta.Screenshots)
				}
			}
			break
		}
		// §59.51: 本地 mpv 截图已迁移后台任务（POST /manual-forward/screenshot-capture +
		// 轮询 progress）——长任务绑 HTTP 请求生命周期会被前端超时取消（§59.50 审计）。
		// 本分支保留兼容旧客户端（同步退化行为），新前端按 seedIsLocal 分流不再调此路径。
		// §59.50: 本地 mpv 截图（local_upload 策略）——原 AnalyzeLocalArtifacts 是
		// MI 场景的 source_direct（跳过截图恒返回空），mpv/字幕检测/HDR/图床上传
		// 能力从未接到本按钮。源站截图作 fallback（本地全失败时回源站值）。
		capCtx, capCancel := context.WithTimeout(ctx, 5*time.Minute)
		defer capCancel()
		shots := h.pipeline.CaptureScreenshots(capCtx, req.Name, req.SavePath, nil)
		if len(shots) > 0 {
			result["screenshots"] = shots
		}

	case "rehost_screenshots":
		if h.imageHostMgr == nil {
			Error(w, http.StatusServiceUnavailable, 50001, "图床管理器未配置")
			return
		}
		if len(req.Screenshots) == 0 {
			Error(w, http.StatusBadRequest, 40001, "screenshots 必填")
			return
		}
		rehosted := make([]string, 0, len(req.Screenshots))
		for _, url := range req.Screenshots {
			if url == "" {
				continue
			}
			r, err := h.imageHostMgr.Rehost(ctx, url)
			if err != nil || r == nil || r.URL == "" {
				h.logger.Warn("rehost screenshot failed, keeping original",
					zap.String("url", url), zap.Error(err))
				rehosted = append(rehosted, url)
				continue
			}
			rehosted = append(rehosted, r.URL)
		}
		result["screenshots"] = rehosted

	default:
		Error(w, http.StatusBadRequest, 40001, "未知 type: "+req.Type)
		return
	}

	// 如果有 info_hash + site_name，更新 DB
	// §59.36 审计: updates 键必须是真实 DB 列名（mediainfo → media_info 拼写修复，
	// v0.0.557 起该列名错误导致 MI 重获从未持久化；且行不存在时静默 0 行——
	// 元数据缺失场景先建行再更新）
	if req.InfoHash != "" && req.SiteName != "" && len(result) > 0 {
		updates := map[string]interface{}{}
		if v, ok := result["poster"]; ok {
			updates["poster"] = v
		}
		if v, ok := result["description"]; ok {
			updates["description"] = v
		}
		if v, ok := result["mediainfo"]; ok {
			updates["media_info"] = v // DB 列名（torrent_metadata.media_info）
			if isLocal {
				updates["media_info_source"] = "local"
			}
		}
		if v, ok := result["bdinfo"]; ok {
			updates["bd_info"] = v
		}
		if v, ok := result["screenshots"]; ok {
			if arr, ok := v.([]string); ok && len(arr) > 0 {
				jsonBytes, _ := json.Marshal(arr)
				updates["screenshots"] = string(jsonBytes)
			}
		}
		if v, ok := result["subtitle"]; ok {
			updates["subtitle"] = v
		}
		if len(updates) > 0 {
			// 行不存在（unfetched 种子直接点重获）→ 先建骨架行再更新
			var cnt int64
			h.db.WithContext(ctx).Model(&model.TorrentMetadata{}).
				Where("info_hash = ? AND site_name = ?", req.InfoHash, req.SiteName).
				Count(&cnt)
			if cnt == 0 {
				// §59.667 审计72 V-02: 骨架行创建错误检查（原吞错——接口
				// 成功但行未建·「页面说成功库里没变」）
				if err := h.db.WithContext(ctx).Create(&model.TorrentMetadata{
					InfoHash: req.InfoHash,
					SiteName: req.SiteName,
					Title:    req.Name,
				}).Error; err != nil {
					h.logger.Error("refresh skeleton row create failed",
						zap.String("hash", req.InfoHash[:min(10, len(req.InfoHash))]), zap.Error(err))
					Error(w, http.StatusInternalServerError, 50000, "元数据落库失败（骨架行创建），请查看服务端日志")
					return
				}
			}
			// §59.667 审计72 V-02: 更新错误检查（原吞错——同上）
			if err := h.db.WithContext(ctx).
				Model(&model.TorrentMetadata{}).
				Where("info_hash = ? AND site_name = ?", req.InfoHash, req.SiteName).
				Updates(updates).Error; err != nil {
				h.logger.Error("refresh metadata update failed",
					zap.String("hash", req.InfoHash[:min(10, len(req.InfoHash))]), zap.Error(err))
				Error(w, http.StatusInternalServerError, 50000, "元数据落库失败（字段更新），请查看服务端日志")
				return
			}
		}
	}

	result["type"] = req.Type
	refreshOK = true // §59.667: 审计成功标记（defer 落 success）
	Success(w, result)
}

func (h *ManualForwardHandler) resolvePTGenQueryKeys(ctx context.Context, infoHash, siteName, fallbackName string) []string {
	var keys []string
	if infoHash != "" {
		var m model.TorrentMetadata
		q := h.db.WithContext(ctx).
			Where("info_hash = ?", infoHash).
			Order("updated_at DESC")
		if siteName != "" {
			q = q.Where("site_name = ?", siteName)
		}
		if err := q.First(&m).Error; err == nil {
			if m.DoubanURL != "" {
				keys = append(keys, m.DoubanURL)
			}
			if m.IMDbURL != "" {
				keys = append(keys, m.IMDbURL)
			}
		}
	}
	if fallbackName != "" {
		keys = append(keys, fallbackName)
	}
	return keys
}

// screenshotCaptureState §59.51: 后台截图任务全局单例状态（内存态，batch-fetch 同款）。
type screenshotCaptureState struct {
	mu          sync.Mutex
	active      bool
	status      string // running / done / failed
	name        string // 发起时的种子名（前端会话一致性校验）
	screenshots []string
	error       string
}

// handleScreenshotCaptureStart §59.51: 启动后台 mpv 截图任务。
// is_local=true 专用（守卫拒绝非本地下载器）；全局单例；结果落库。
func (h *ManualForwardHandler) handleScreenshotCaptureStart(w http.ResponseWriter, r *http.Request) {
	if h.pipeline == nil {
		Error(w, http.StatusServiceUnavailable, 50001, "pipeline 未配置")
		return
	}
	var req struct {
		Name      string `json:"name"`
		SavePath  string `json:"savePath"`
		ClientUID uint   `json:"clientId"`
		InfoHash  string `json:"infoHash"`
		SiteName  string `json:"siteName"`
		// §59.298 C: 指定字幕轨（人工纠偏——tab3 轨下拉；0/缺省=自动选择）
		SubtitleSid int `json:"subtitleSid"`
	}
	if !decodeJSONBody(w, r, &req) {
		return
	}
	if req.Name == "" || req.SavePath == "" || req.ClientUID == 0 {
		Error(w, http.StatusBadRequest, 40001, "name/savePath/clientId 必填")
		return
	}

	// §59.51 遗漏2: is_local 守卫——本端点只服务本地下载器
	var client model.ClientConfig
	if err := h.db.WithContext(r.Context()).Where("id = ?", req.ClientUID).First(&client).Error; err != nil || !client.IsLocal {
		Error(w, http.StatusBadRequest, 40001, "该下载器非本地（is_local=false 请走源站重获）")
		return
	}

	// 全局单例
	h.capture.mu.Lock()
	if h.capture.active {
		busy := h.capture.name
		h.capture.mu.Unlock()
		Error(w, http.StatusConflict, 40901, "截图任务进行中: "+busy)
		return
	}
	h.capture.active = true
	h.capture.status = "running"
	h.capture.name = req.Name
	h.capture.screenshots = nil
	h.capture.error = ""
	h.capture.mu.Unlock()

	// §59.667 审计72 V-01: 截图任务启动审计（actor 捕获——goroutine 内
	// 完成态审计同源）
	captureActor := actorFromRequest(r)
	auditLog(r, "seeds", "screenshot_capture_start", "torrent", req.InfoHash,
		fmt.Sprintf(`{"name":%.60q,"client_uid":%d}`, req.Name, req.ClientUID), "success")

	go func() {
		// §59.51 审计: panic 防护——CaptureScreenshots panic 会让 active 永久 true（单例死锁），
		// batch-fetch runBatchFetch defer recover 同款
		defer func() {
			if p := recover(); p != nil {
				h.capture.mu.Lock()
				h.capture.active = false
				h.capture.status = "failed"
				h.capture.error = fmt.Sprintf("internal panic: %v", p)
				h.capture.mu.Unlock()
				// §59.667 审计72 V-01: panic 终态审计
				audit.Log(captureActor, "seeds", "screenshot_capture_fail", "torrent", req.InfoHash,
					fmt.Sprintf(`{"name":%.60q,"panic":%v}`, req.Name, p), "fail")
			}
		}()
		// §59.51: 脱离 HTTP 请求生命周期（§59.50 审计根因）——15min
		// （§59.300: DoVi 双流路径每点 IDR 前向解码+reshape 耗时数分钟，5min 不够）
		// §59.562 刀3: Task ctx 派生自 service ctx（baseCtx）——停机 cancel
		// 提前中止·capture 状态 failed·重启后手动重试（可接受：截图=临时工件）。
		ctx, cancel := context.WithTimeout(h.baseCtx, 15*time.Minute)
		defer cancel()

		shots := h.pipeline.CaptureScreenshots(ctx, req.Name, req.SavePath, nil, req.SubtitleSid)

		h.capture.mu.Lock()
		defer h.capture.mu.Unlock()
		h.capture.active = false
		h.capture.screenshots = shots
		if len(shots) > 0 {
			h.capture.status = "done"
			// §59.667 审计72 V-01: 完成态审计
			audit.Log(captureActor, "seeds", "screenshot_capture_done", "torrent", req.InfoHash,
				fmt.Sprintf(`{"name":%.60q,"shots":%d}`, req.Name, len(shots)), "success")
			// §59.63 Q4: 手动捕获行为不变（每次全新截传），结果写穿缓存——
			// 缓存语义 = 簇最新已知好链接，供下轮批量直接复用
			upsertClusterScreenshotCache(h.db, h.logger, h.screenshotCacheDays, req.ClientUID, req.SavePath, req.Name, shots)
		} else {
			h.capture.status = "failed"
			h.capture.error = "mpv 截图失败（本地无可用视频文件或上传全失败）"
			// §59.667 审计72 V-01: 失败态审计
			audit.Log(captureActor, "seeds", "screenshot_capture_fail", "torrent", req.InfoHash,
				fmt.Sprintf(`{"name":%.60q,"error":"mpv 截图失败"}`, req.Name), "fail")
		}

		// 落库（事实源：编辑器重新打开从 detail 读到）
		if len(shots) > 0 && req.InfoHash != "" && h.db != nil {
			data, _ := json.Marshal(shots)
			// §59.566 刀1: 截图落库用任务 ctx（闭包内 15min 任务 ctx 在域——
			// persist 先于 defer cancel·生命周期正确）
			q := h.db.WithContext(ctx).Model(&model.TorrentMetadata{}).Where("info_hash = ?", req.InfoHash)
			if req.SiteName != "" {
				q = q.Where("site_name = ?", req.SiteName)
			}
			if err := q.Update("screenshots", string(data)).Error; err != nil {
				h.logger.Warn("screenshot capture persist failed",
					zap.String("hash", req.InfoHash[:min(10, len(req.InfoHash))]), zap.Error(err))
			}
			// §59.605 刀1: 簇级覆盖替换补空传播——重截=对旧图不满意·簇内
			// 旧链接直接作废（含同 hash 异站行·用户定案「种子信息以簇为单位」）。
			// persist 单行为保底（双保险·幂等）。
			overwriteClusterScreenshotsDB(h.db, h.logger, ctx, req.ClientUID, req.SavePath, req.Name, req.InfoHash, string(data))
			// §59.605 刀3f: 截图落地=完备度变化→物化重算（桥注入）
			if h.onShotsLanded != nil {
				h.onShotsLanded(ctx, []string{req.InfoHash})
			}
		}
	}()

	Success(w, map[string]interface{}{"started": true})
}

// handleScreenshotCaptureProgress §59.51: 轮询任务状态。
func (h *ManualForwardHandler) handleScreenshotCaptureProgress(w http.ResponseWriter, r *http.Request) {
	h.capture.mu.Lock()
	defer h.capture.mu.Unlock()
	Success(w, map[string]interface{}{
		"active":      h.capture.active,
		"status":      h.capture.status,
		"name":        h.capture.name,
		"screenshots": h.capture.screenshots,
		"error":       h.capture.error,
	})
}

func pickNonEmpty(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

func pickNonZero(a, b int) int {
	if a != 0 {
		return a
	}
	return b
}
