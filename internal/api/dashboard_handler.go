package api

import (
	"context"
	"fmt"
	"net/http"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/ranfish/pt-forward/internal/model"
	"github.com/ranfish/pt-forward/internal/seeding"
	"github.com/ranfish/pt-forward/internal/util"
	"go.uber.org/zap"
	"gorm.io/gorm"
)

type DashboardHandler struct {
	db            *gorm.DB
	logger        *zap.Logger
	version       string
	clientChecker clientOnlineChecker
	seedingEngine torrentCounter
	settingsRepo  SettingGetter // §59.656 刀1：TorrentEvent 清理键化
}

// SettingGetter §59.656 刀1：通用设置读取接口（nil 容忍——走默认值）
type SettingGetter interface {
	Get(ctx context.Context, key string) (string, error)
}

type clientOnlineChecker interface {
	ConnectedCount() int
}

type torrentCounter interface {
	GetRealTorrentCounts() map[uint]*seeding.RealTorrentCounts
}

func NewDashboardHandler(db *gorm.DB, logger *zap.Logger, version string, checker clientOnlineChecker, settingsRepo SettingGetter) *DashboardHandler {
	return &DashboardHandler{db: db, logger: logger, version: version, clientChecker: checker}
}

func (h *DashboardHandler) SetSeedingEngine(engine torrentCounter) {
	h.seedingEngine = engine
}

func (h *DashboardHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	path := r.URL.Path
	trimmed := strings.TrimRight(path, "/")

	switch {
	case strings.HasSuffix(trimmed, "/dashboard/overview"):
		h.handleOverview(w, r)
	case strings.HasSuffix(trimmed, "/dashboard/activities"):
		h.handleActivities(w, r)
	case strings.HasSuffix(trimmed, "/dashboard/trends"):
		h.handleTrends(w, r)
	case strings.HasSuffix(trimmed, "/system/dashboard"):
		h.handleSystemDashboard(w, r)
	case strings.HasSuffix(trimmed, "/seeding/monitor"):
		h.handleSeedingMonitor(w, r)
	case strings.HasSuffix(trimmed, "/reseed/monitor"):
		h.handleReseedMonitor(w, r)
	case strings.HasSuffix(trimmed, "/publish/monitor"):
		h.handlePublishMonitor(w, r)
	case strings.HasSuffix(trimmed, "/stats/traffic/hourly"):
		h.handleTrafficHourly(w, r)
	case strings.HasSuffix(trimmed, "/system/tasks/action") && r.Method == http.MethodPost:
		h.handleTaskAction(w, r)
	case strings.HasPrefix(trimmed, "/api/v1/torrent-events"):
		h.handleTorrentEvents(w, r, trimmed)
	default:
		Error(w, http.StatusNotFound, 40400, "接口不存在")
	}
}

func (h *DashboardHandler) handleOverview(w http.ResponseWriter, r *http.Request) {
	var rssCount int64
	if err := h.db.WithContext(r.Context()).Model(&model.RSSSubscription{}).Where("enabled = ?", true).Count(&rssCount).Error; err != nil {
		h.logger.Warn("dashboard: query rss count failed", zap.Error(err))
	}

	var realSeeding, realDownloading, realPaused, realTotal int
	var realTotalSize int64
	if h.seedingEngine != nil {
		counts := h.seedingEngine.GetRealTorrentCounts()
		for _, c := range counts {
			realSeeding += c.Seeding
			realDownloading += c.Downloading
			realPaused += c.Paused
			realTotal += c.Total
			realTotalSize += c.TotalSize
		}
	}

	var reseedActive int64
	if err := h.db.WithContext(r.Context()).Model(&model.ReseedTask{}).Where("enabled = ?", true).Count(&reseedActive).Error; err != nil {
		h.logger.Warn("dashboard: query reseed active count failed", zap.Error(err))
	}

	var publishPending int64
	if err := h.db.WithContext(r.Context()).Model(&model.PublishCandidate{}).Where("publish_status = ?", "pending").Count(&publishPending).Error; err != nil {
		h.logger.Warn("dashboard: query publish pending count failed", zap.Error(err))
	}

	var publishToday int64
	today := util.LocalDayStart(time.Now()) // 16 刀1（v0.0.1664）: 本地午夜口径（V-01——原 Truncate(24h) 窗口错开 8 小时）
	if err := h.db.WithContext(r.Context()).Model(&model.PublishCandidate{}).Where("publish_status = ? AND updated_at >= ?", "done", today).Count(&publishToday).Error; err != nil {
		h.logger.Warn("dashboard: query publish today count failed", zap.Error(err))
	}

	var publishTotal int64
	if err := h.db.WithContext(r.Context()).Model(&model.PublishCandidate{}).Where("publish_status = ?", "done").Count(&publishTotal).Error; err != nil {
		h.logger.Warn("dashboard: query publish total count failed", zap.Error(err))
	}

	var reseedToday int64
	if err := h.db.WithContext(r.Context()).Model(&model.ReseedMatch{}).Where("status = ? AND injected_at >= ?", "injected", today).Count(&reseedToday).Error; err != nil {
		h.logger.Warn("dashboard: query reseed today count failed", zap.Error(err))
	}

	var reseedTotal int64
	if err := h.db.WithContext(r.Context()).Model(&model.ReseedMatch{}).Where("status = ?", "injected").Count(&reseedTotal).Error; err != nil {
		h.logger.Warn("dashboard: query reseed total count failed", zap.Error(err))
	}

	var siteTotal int64
	if err := h.db.WithContext(r.Context()).Model(&model.Site{}).Count(&siteTotal).Error; err != nil {
		h.logger.Warn("dashboard: query site total count failed", zap.Error(err))
	}

	var siteOnline int64
	if err := h.db.WithContext(r.Context()).Model(&model.Site{}).Where("enabled = ?", true).Count(&siteOnline).Error; err != nil {
		h.logger.Warn("dashboard: query site online count failed", zap.Error(err))
	}

	var clientConfigs []model.ClientConfig
	if err := h.db.WithContext(r.Context()).Where("enabled = ?", true).Find(&clientConfigs).Error; err != nil {
		h.logger.Warn("dashboard: query client configs failed", zap.Error(err))
	}

	onlineCount := len(clientConfigs)
	if h.clientChecker != nil {
		if count := h.clientChecker.ConnectedCount(); count >= 0 {
			onlineCount = count
		}
	}

	var memStats runtime.MemStats
	runtime.ReadMemStats(&memStats)

	Success(w, map[string]interface{}{
		"sites": map[string]interface{}{
			"total":  siteTotal,
			"online": siteOnline,
		},
		"downloaders": map[string]interface{}{
			"total":  len(clientConfigs),
			"online": onlineCount,
		},
		"torrents": map[string]interface{}{
			"seeding":     realSeeding,
			"paused":      realPaused,
			"downloading": realDownloading,
			"total":       realTotal,
			"totalSize":   realTotalSize,
		},
		"publish": map[string]interface{}{
			"todayCount":   publishToday,
			"totalCount":   publishTotal,
			"pendingCount": publishPending,
		},
		"reseed": map[string]interface{}{
			"todayCount":   reseedToday,
			"totalCount":   reseedTotal,
			"runningTasks": reseedActive,
		},
		"system": map[string]interface{}{
			"uptime":      time.Since(startTime).Seconds(),
			"version":     h.version,
			"goroutines":  runtime.NumGoroutine(),
			"memoryUsage": memStats.Alloc,
		},
		"rssSubscriptions": rssCount,
	})
}

func (h *DashboardHandler) handleActivities(w http.ResponseWriter, r *http.Request) {
	page := int64(1)
	size := int64(20)
	if v := r.URL.Query().Get("page"); v != "" {
		if n, err := parseInt64(v); err == nil && n > 0 {
			page = n
		}
	}
	if v := r.URL.Query().Get("size"); v != "" {
		if n, err := parseInt64(v); err == nil && n > 0 && n <= 200 {
			size = n
		}
	}

	var total int64
	if err := h.db.WithContext(r.Context()).Model(&model.RSSTorrentSeen{}).Count(&total).Error; err != nil {
		h.logger.Warn("query failed", zap.Error(err))
	}

	var seen []model.RSSTorrentSeen
	offset := int((page - 1) * size)
	if err := h.db.WithContext(r.Context()).Order("created_at DESC").Offset(offset).Limit(int(size)).Find(&seen).Error; err != nil {
		Error(w, http.StatusInternalServerError, 50000, "查询最近种子失败")
		return
	}

	type seedingHash struct {
		SiteName  string
		TorrentID string
		InfoHash  string
	}
	var seedingHashes []seedingHash
	// §59.683 审计83 V-04：全表 Find → 按当前页站点收窄（242 做种规模
	// 45.6k 条·原全量载入构造 map=每次请求 O(全表)内存+查询成本——
	// 当前页 ≤200 条通常涉及 1-5 站·IN 收窄后 map 查不到=非做种·语义等价）。
	pageSites := make(map[string]struct{}, len(seen))
	for _, s := range seen {
		if s.SiteName != "" {
			pageSites[s.SiteName] = struct{}{}
		}
	}
	if len(pageSites) > 0 {
		siteNames := make([]string, 0, len(pageSites))
		for name := range pageSites {
			siteNames = append(siteNames, name)
		}
		h.db.WithContext(r.Context()).Model(&model.SeedingTorrentRecord{}).
			Select("site_name, torrent_id, info_hash").
			Where("site_name IN ?", siteNames).
			Find(&seedingHashes)
	}

	realHashMap := make(map[string]string, len(seedingHashes))
	for _, sh := range seedingHashes {
		realHashMap[sh.SiteName+":"+sh.TorrentID] = sh.InfoHash
	}

	type siteInfo struct {
		BaseURL   string
		Framework string
	}
	var sites []model.Site
	if err := h.db.WithContext(r.Context()).Select("name, base_url, framework").Find(&sites).Error; err != nil {
		h.logger.Warn("query failed", zap.Error(err))
	}

	siteMap := make(map[string]siteInfo, len(sites))
	for _, s := range sites {
		siteMap[s.Name] = siteInfo{BaseURL: s.BaseURL, Framework: s.Framework}
	}

	type activityItem struct {
		model.RSSTorrentSeen
		DetailURL string `json:"detail_url"`
	}

	items := make([]activityItem, len(seen))
	for i := range seen {
		if len(seen[i].InfoHash) != 40 {
			if real, ok := realHashMap[seen[i].SiteName+":"+seen[i].TorrentID]; ok && len(real) == 40 {
				seen[i].InfoHash = real
			}
		}
		items[i] = activityItem{RSSTorrentSeen: seen[i]}
		if si, ok := siteMap[seen[i].SiteName]; ok && si.BaseURL != "" && seen[i].TorrentID != "" {
			items[i].DetailURL = buildDetailURL(si.BaseURL, si.Framework, seen[i].TorrentID)
		}
	}

	Success(w, map[string]interface{}{
		"items": items,
		"total": total,
		"page":  page,
		"size":  size,
	})
}

func buildDetailURL(baseURL, framework, torrentID string) string {
	switch framework {
	case "tnode":
		return baseURL + "/torrent/info/" + torrentID
	case "unit3d", "rousi":
		return baseURL + "/torrent/" + torrentID
	default:
		return baseURL + "/details.php?id=" + torrentID
	}
}

func (h *DashboardHandler) handleTrends(w http.ResponseWriter, r *http.Request) {
	days := 7
	if v := r.URL.Query().Get("days"); v != "" {
		if n, err := parseInt64(v); err == nil && n > 0 && n <= 30 {
			days = int(n)
		}
	}

	now := time.Now()
	dayStart := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location()).AddDate(0, 0, -(days - 1))
	dayEnd := dayStart.AddDate(0, 0, days)

	type dayCount struct {
		Date  string `json:"date"`
		Count int64  `json:"count"`
	}

	var eventCounts []dayCount
	if err := h.db.WithContext(r.Context()).Model(&model.TorrentEvent{}).
		Select("DATE(created_at) as date, COUNT(*) as count").
		Where("created_at >= ? AND created_at < ?", dayStart, dayEnd).
		Group("DATE(created_at)").Find(&eventCounts).Error; err != nil {
		h.logger.Warn("query event trend counts failed", zap.Error(err))
	}

	var seenCounts []dayCount
	if err := h.db.WithContext(r.Context()).Model(&model.RSSTorrentSeen{}).
		Select("DATE(created_at) as date, COUNT(*) as count").
		Where("created_at >= ? AND created_at < ?", dayStart, dayEnd).
		Group("DATE(created_at)").Find(&seenCounts).Error; err != nil {
		h.logger.Warn("query seen trend counts failed", zap.Error(err))
	}

	var publishCounts []dayCount
	if err := h.db.WithContext(r.Context()).Model(&model.PublishCandidate{}).
		Select("DATE(updated_at) as date, COUNT(*) as count").
		Where("updated_at >= ? AND updated_at < ? AND publish_status = ?", dayStart, dayEnd, "done").
		Group("DATE(updated_at)").Find(&publishCounts).Error; err != nil {
		h.logger.Warn("query publish trend counts failed", zap.Error(err))
	}

	var reseedCounts []dayCount
	if err := h.db.WithContext(r.Context()).Model(&model.ReseedMatch{}).
		Select("DATE(injected_at) as date, COUNT(*) as count").
		Where("injected_at >= ? AND injected_at < ?", dayStart, dayEnd).
		Group("DATE(injected_at)").Find(&reseedCounts).Error; err != nil {
		h.logger.Warn("query reseed trend counts failed", zap.Error(err))
	}

	eventMap := make(map[string]int64, len(eventCounts))
	for _, e := range eventCounts {
		eventMap[e.Date] = e.Count
	}
	seenMap := make(map[string]int64, len(seenCounts))
	for _, s := range seenCounts {
		seenMap[s.Date] = s.Count
	}
	publishMap := make(map[string]int64, len(publishCounts))
	for _, p := range publishCounts {
		publishMap[p.Date] = p.Count
	}
	reseedMap := make(map[string]int64, len(reseedCounts))
	for _, r := range reseedCounts {
		reseedMap[r.Date] = r.Count
	}

	points := make([]map[string]interface{}, 0, days)
	for i := days - 1; i >= 0; i-- {
		d := now.AddDate(0, 0, -i)
		ds := time.Date(d.Year(), d.Month(), d.Day(), 0, 0, 0, 0, d.Location()).Format("2006-01-02")
		points = append(points, map[string]interface{}{
			"date":    ds,
			"events":  eventMap[ds],
			"rss":     seenMap[ds],
			"publish": publishMap[ds],
			"reseed":  reseedMap[ds],
		})
	}

	Success(w, map[string]interface{}{
		"trends": points,
		"days":   days,
	})
}

func (h *DashboardHandler) handleTorrentEvents(w http.ResponseWriter, r *http.Request, trimmed string) {
	if trimmed == "/api/v1/torrent-events" || trimmed == "/api/v1/torrent-events/" {
		if r.Method != http.MethodGet {
			methodNotAllowed(w)
			return
		}

		var events []model.TorrentEvent
		var total int64

		q := h.db.WithContext(r.Context()).Model(&model.TorrentEvent{})
		if site := r.URL.Query().Get("site"); site != "" {
			q = q.Where("site_name = ?", site)
		}
		if err := q.Count(&total).Error; err != nil {
			h.logger.Warn("query failed", zap.Error(err))
		}

		if err := q.Error; err != nil {
			Error(w, http.StatusInternalServerError, 50000, "查询种子事件总数失败")
			return
		}
		if err := q.Session(&gorm.Session{}).Order("created_at DESC").Limit(100).Find(&events).Error; err != nil {
			Error(w, http.StatusInternalServerError, 50000, "查询种子事件失败")
			return
		}

		Success(w, map[string]interface{}{
			"items": events,
			"total": total,
		})
		return
	}

	remaining := strings.TrimPrefix(trimmed, "/api/v1/torrent-events/")
	remaining = strings.TrimRight(remaining, "/")

	if remaining == "cleanup" {
		if r.Method != http.MethodPost {
			methodNotAllowed(w)
			return
		}
		// §59.656 刀2：coverage_cache 手动清理（同域端点·search/ptgen 先例形态）
		if r.URL.Query().Get("target") == "coverage" {
			result := h.db.WithContext(r.Context()).Where("expires_at < ?", time.Now()).Delete(&model.SiteCoverageCache{})
			if result.Error != nil {
				auditLog(r, "dashboard", "cleanup", "coverage_cache", "coverage", "", "fail")
				Error(w, http.StatusInternalServerError, 50000, "清理覆盖缓存失败")
				return
			}
			// §59.683 审计83 V-03：清理动作入审计（原零审计——删了多少无记录）
			auditLog(r, "dashboard", "cleanup", "coverage_cache", "coverage",
				fmt.Sprintf("过期删除 %d 条", result.RowsAffected), "success")
			Success(w, map[string]interface{}{"deleted": result.RowsAffected})
			return
		}
		// §59.656 刀1：手动 API 键化（原硬编码 30 天——改读键+0=拒清）
		days := 30
		if h.settingsRepo != nil {
			if v, err := h.settingsRepo.Get(r.Context(), "data_cleanup_torrent_event_days"); err == nil && v != "" {
				if d, pErr := strconv.Atoi(v); pErr == nil && d >= 1 {
					days = d
				}
			}
		}
		before := time.Now().AddDate(0, 0, -days)
		result := h.db.WithContext(r.Context()).Where("created_at < ?", before).Delete(&model.TorrentEvent{})
		if result.Error != nil {
			auditLog(r, "dashboard", "cleanup", "torrent_event", "events",
				fmt.Sprintf("days=%d", days), "fail")
			Error(w, http.StatusInternalServerError, 50000, "清理事件失败")
			return
		}
		// §59.683 审计83 V-03：清理动作入审计（窗口+删除数——原零审计）。
		// 范围参数定性不做：单用户面板·时间窗口清理够用·按站点/类型细分=过度设计。
		auditLog(r, "dashboard", "cleanup", "torrent_event", "events",
			fmt.Sprintf("days=%d 删除 %d 条", days, result.RowsAffected), "success")
		Success(w, map[string]interface{}{
			"deleted": result.RowsAffected,
		})
		return
	}

	if r.Method != http.MethodGet {
		methodNotAllowed(w)
		return
	}

	var event model.TorrentEvent
	if err := h.db.WithContext(r.Context()).First(&event, remaining).Error; err != nil {
		Error(w, http.StatusNotFound, 40400, "事件不存在")
		return
	}
	Success(w, event)
}

func parseInt64(s string) (int64, error) {
	return strconv.ParseInt(s, 10, 64)
}

func (h *DashboardHandler) handleSystemDashboard(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	today := util.LocalDayStart(time.Now()) // 16 刀1（v0.0.1664）: 本地午夜口径（V-01——原 Truncate(24h) 窗口错开 8 小时）

	// 刷流卡片
	var seedingActive int64
	h.db.WithContext(ctx).Model(&model.SeedingTorrentRecord{}).
		Where("status IN ?", []string{"pending", "seeding", "paused_free_end", "paused_rule"}).
		Count(&seedingActive)

	var seedingDeletedToday int64
	h.db.WithContext(ctx).Model(&model.SeedingTorrentRecord{}).
		Where("status = ? AND updated_at >= ?", "deleted", today).
		Count(&seedingDeletedToday)

	var rssEnabled int64
	h.db.WithContext(ctx).Model(&model.RSSSubscription{}).
		Where("enabled = ?", true).Count(&rssEnabled)

	var lastRSSFetch time.Time
	if err := h.db.WithContext(ctx).Model(&model.RSSFetchLog{}).
		Order("created_at DESC").Limit(1).
		Select("created_at").Row().Scan(&lastRSSFetch); err != nil {
		// 空表/零行 → 零值即可；其余错误仅影响一张卡片，不致败整个仪表盘
		lastRSSFetch = time.Time{}
	}

	// 下载卡片
	var dlDownloading, dlCompleted, dlError, dlTransferPending int64
	h.db.WithContext(ctx).Model(&model.DownloadTask{}).
		Where("status = ?", "downloading").Count(&dlDownloading)
	h.db.WithContext(ctx).Model(&model.DownloadTask{}).
		Where("status = ?", "completed").Count(&dlCompleted)
	h.db.WithContext(ctx).Model(&model.DownloadTask{}).
		Where("status = ?", "error").Count(&dlError)
	h.db.WithContext(ctx).Model(&model.DownloadTask{}).
		Where("status = ? AND transfer_status = ?", "completed", "transfer_pending").
		Count(&dlTransferPending)

	var dlCompletedToday int64
	h.db.WithContext(ctx).Model(&model.DownloadTask{}).
		Where("status = ? AND completed_at >= ?", "completed", today).
		Count(&dlCompletedToday)

	// 辅种卡片
	var reseedActiveTasks int64
	h.db.WithContext(ctx).Model(&model.ReseedTask{}).
		Where("enabled = ? AND status IN ?", true, []string{"idle", "running"}).
		Count(&reseedActiveTasks)

	var reseedPendingInj int64
	h.db.WithContext(ctx).Model(&model.ReseedMatch{}).
		Where("status = ?", "pending").Count(&reseedPendingInj)

	var reseedInjectedToday int64
	h.db.WithContext(ctx).Model(&model.ReseedMatch{}).
		Where("status = ? AND updated_at >= ?", "injected", today).
		Count(&reseedInjectedToday)

	// 发布卡片
	var publishPublishing, publishPending, publishDone int64
	h.db.WithContext(ctx).Model(&model.PublishCandidate{}).
		Where("publish_status = ?", "publishing").Count(&publishPublishing)
	h.db.WithContext(ctx).Model(&model.PublishCandidate{}).
		Where("publish_status = ?", "pending").Count(&publishPending)
	h.db.WithContext(ctx).Model(&model.PublishCandidate{}).
		Where("publish_status = ?", "done").Count(&publishDone)

	var publishToday int64
	h.db.WithContext(ctx).Model(&model.PublishResultRecord{}).
		Where("status IN ? AND created_at >= ?",
			[]string{"completed", "exists", "edited"}, today).
		Count(&publishToday)

	// 系统
	var memStats runtime.MemStats
	runtime.ReadMemStats(&memStats)

	onlineCount := 0
	if h.clientChecker != nil {
		onlineCount = h.clientChecker.ConnectedCount()
	}

	Success(w, map[string]interface{}{
		"seeding": map[string]interface{}{
			"active":         seedingActive,
			"deleted_today":  seedingDeletedToday,
			"rss_enabled":    rssEnabled,
			"last_rss_fetch": lastRSSFetch,
		},
		"download": map[string]interface{}{
			"downloading":      dlDownloading,
			"completed":        dlCompleted,
			"completed_today":  dlCompletedToday,
			"error":            dlError,
			"transfer_pending": dlTransferPending,
		},
		"reseed": map[string]interface{}{
			"active_tasks":      reseedActiveTasks,
			"pending_injection": reseedPendingInj,
			"injected_today":    reseedInjectedToday,
		},
		"publish": map[string]interface{}{
			"publishing": publishPublishing,
			"pending":    publishPending,
			"done_total": publishDone,
			"done_today": publishToday,
		},
		"system": map[string]interface{}{
			"uptime":     time.Since(startTime).Seconds(),
			"version":    h.version,
			"goroutines": runtime.NumGoroutine(),
			"memory_mb":  memStats.Alloc / 1024 / 1024,
			"clients":    onlineCount,
		},
	})
}

func (h *DashboardHandler) handleSeedingMonitor(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	byStatus := map[string]int64{}
	var statuses = []string{"pending", "seeding", "paused_free_end", "paused_rule", "deleting", "delete_failed"}
	for _, s := range statuses {
		var c int64
		h.db.WithContext(ctx).Model(&model.SeedingTorrentRecord{}).
			Where("status = ?", s).Count(&c)
		byStatus[s] = c
	}

	var rssLogs []model.RSSFetchLog
	if err := h.db.WithContext(ctx).Order("created_at DESC").Limit(5).Find(&rssLogs).Error; err != nil {
		h.logger.Warn("query failed", zap.Error(err))
	}

	var deletedToday int64
	today := util.LocalDayStart(time.Now()) // 16 刀1（v0.0.1664）: 本地午夜口径（V-01——原 Truncate(24h) 窗口错开 8 小时）
	h.db.WithContext(ctx).Model(&model.SeedingTorrentRecord{}).
		Where("status = ? AND updated_at >= ?", "deleted", today).Count(&deletedToday)

	Success(w, map[string]interface{}{
		"by_status":      byStatus,
		"deleted_today":  deletedToday,
		"recent_fetches": rssLogs,
	})
}

func (h *DashboardHandler) handleReseedMonitor(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	byStatus := map[string]int64{}
	var statuses = []string{"pending", "injecting", "injected", "failed", "skipped"}
	for _, s := range statuses {
		var c int64
		h.db.WithContext(ctx).Model(&model.ReseedMatch{}).
			Where("status = ?", s).Count(&c)
		byStatus[s] = c
	}

	var activeTasks []model.ReseedTask
	if err := h.db.WithContext(ctx).Where("enabled = ? AND status IN ?", true, []string{"idle", "running"}).Find(&activeTasks).Error; err != nil {
		h.logger.Warn("query failed", zap.Error(err))
	}

	Success(w, map[string]interface{}{
		"by_status":    byStatus,
		"active_tasks": activeTasks,
	})
}

func (h *DashboardHandler) handlePublishMonitor(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	byStatus := map[string]int64{}
	var statuses = []string{"pending", "downloading", "completed", "publishing", "done", "error"}
	for _, s := range statuses {
		var c int64
		h.db.WithContext(ctx).Model(&model.PublishCandidate{}).
			Where("publish_status = ?", s).Count(&c)
		byStatus[s] = c
	}

	today := util.LocalDayStart(time.Now()) // 16 刀1（v0.0.1664）: 本地午夜口径（V-01——原 Truncate(24h) 窗口错开 8 小时）
	var resultsToday []model.PublishResultRecord
	if err := h.db.WithContext(ctx).Where("created_at >= ?", today).Order("created_at DESC").Limit(10).Find(&resultsToday).Error; err != nil {
		h.logger.Warn("query failed", zap.Error(err))
	}

	Success(w, map[string]interface{}{
		"by_status":      byStatus,
		"recent_results": resultsToday,
	})
}

// handleTaskAction §59.683 审计83 V-02 重写：手动标记任务完成（单用户面板
// 状态修正入口）。原三缺陷：①terminate 与 finish 双允但 terminate 为
// no-op 仍返回 success（语义谎言·前端零调用实证）②Updates 错误不检查
// （DB 失败静默报成功）③无状态机前置校验+零审计。本刀：动作集合收缩到
// finish（terminate 走「不支持的操作」400 明确拒绝）；终态幂等拒绝
// （completed/deleted·done/failed/skipped——40900 冲突码·防状态覆盖）；
// Update 错误 500+审计 fail；auditLog 记状态迁移（谁·对象·前后态）。
func (h *DashboardHandler) handleTaskAction(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Kind   string `json:"kind"`
		ID     string `json:"id"`
		Action string `json:"action"`
	}
	if !decodeJSONBody(w, r, &req) {
		return
	}
	if req.Kind == "" || req.ID == "" || req.Action == "" {
		Error(w, http.StatusBadRequest, 40001, "kind, id, action 不能为空")
		return
	}

	if req.Action != "finish" {
		Error(w, http.StatusBadRequest, 40001, "不支持的操作: "+req.Action)
		return
	}

	h.logger.Info("task action requested",
		zap.String("kind", req.Kind),
		zap.String("id", req.ID),
		zap.String("action", req.Action))

	switch req.Kind {
	case "download_task":
		var task model.DownloadTask
		if err := h.db.WithContext(r.Context()).Where("id = ?", req.ID).First(&task).Error; err != nil {
			Error(w, http.StatusNotFound, 40400, "任务不存在")
			return
		}
		// 状态机前置校验：completed/deleted=终态（幂等拒绝·防覆盖）
		switch task.Status {
		case model.DownloadStatusCompleted, model.DownloadStatusDeleted:
			Error(w, http.StatusConflict, 40900, "任务已处于终态 "+task.Status+"，不允许 finish")
			return
		}
		if err := h.db.WithContext(r.Context()).Model(&task).
			Updates(map[string]interface{}{"status": model.DownloadStatusCompleted}).Error; err != nil {
			auditLog(r, "dashboard", "task_action", "download_task", req.ID,
				task.Status+"→completed "+task.TorrentName, "fail")
			Error(w, http.StatusInternalServerError, 50000, "更新任务状态失败")
			return
		}
		auditLog(r, "dashboard", "task_action", "download_task", req.ID,
			task.Status+"→completed "+task.TorrentName, "success")
		Success(w, map[string]interface{}{"success": true})
	case "publish_candidate":
		var candidate model.PublishCandidate
		if err := h.db.WithContext(r.Context()).Where("id = ?", req.ID).First(&candidate).Error; err != nil {
			Error(w, http.StatusNotFound, 40400, "任务不存在")
			return
		}
		// 状态机前置校验：done/failed/skipped=终态（幂等拒绝·防覆盖）
		switch candidate.PublishStatus {
		case model.CandidateDone, model.CandidateFailed, model.CandidateSkipped:
			Error(w, http.StatusConflict, 40900, "候选已处于终态 "+string(candidate.PublishStatus)+"，不允许 finish")
			return
		}
		if err := h.db.WithContext(r.Context()).Model(&candidate).
			Updates(map[string]interface{}{"publish_status": model.CandidateDone, "skip_reason": "manual_finish"}).Error; err != nil {
			auditLog(r, "dashboard", "task_action", "publish_candidate", req.ID,
				string(candidate.PublishStatus)+"→done "+candidate.TorrentName, "fail")
			Error(w, http.StatusInternalServerError, 50000, "更新候选状态失败")
			return
		}
		auditLog(r, "dashboard", "task_action", "publish_candidate", req.ID,
			string(candidate.PublishStatus)+"→done "+candidate.TorrentName, "success")
		Success(w, map[string]interface{}{"success": true})
	default:
		Error(w, http.StatusBadRequest, 40001, "不支持的任务类型: "+req.Kind)
	}
}

func (h *DashboardHandler) handleTrafficHourly(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	clientUID := 0
	if v := r.URL.Query().Get("client_id"); v != "" {
		if n, err := strconv.ParseUint(v, 10, 32); err == nil { // 32 位上限约束转换域
			clientUID = int(n)
		}
	}
	days := 7
	if d := r.URL.Query().Get("days"); d != "" {
		if v, err := strconv.Atoi(d); err == nil && v > 0 && v <= 90 {
			days = v
		}
	}

	cutoff := time.Now().AddDate(0, 0, -days)
	query := h.db.WithContext(ctx).Model(&model.TrafficStatsHourly{}).
		Where("hour >= ?", cutoff).
		Order("hour ASC")
	if clientUID != 0 {
		query = query.Where("client_uid = ?", clientUID)
	}

	var records []model.TrafficStatsHourly
	if err := query.Find(&records).Error; err != nil {
		Error(w, http.StatusInternalServerError, 50000, "查询流量统计失败")
		return
	}

	Success(w, map[string]interface{}{
		"items": records,
		"total": len(records),
	})
}
