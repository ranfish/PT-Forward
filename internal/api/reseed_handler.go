package api

import (
	"context"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	audit "github.com/ranfish/pt-forward/internal/audit"
	"github.com/ranfish/pt-forward/internal/model"
	"github.com/ranfish/pt-forward/internal/reseed"
	"github.com/ranfish/pt-forward/internal/util"
	"go.uber.org/zap"
)

type ReseedHandler struct {
	engine *reseed.Engine
	logger *zap.Logger
}

func NewReseedHandler(engine *reseed.Engine, logger *zap.Logger) *ReseedHandler {
	return &ReseedHandler{engine: engine, logger: logger}
}

func (h *ReseedHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	path := r.URL.Path
	trimmed := strings.TrimRight(path, "/")

	if trimmed == "/api/v1/reseed/tasks" || trimmed == "/api/v1/reseed/tasks/" {
		switch r.Method {
		case http.MethodGet:
			h.handleList(w, r)
		case http.MethodPost:
			h.handleCreate(w, r)
		default:
			methodNotAllowed(w)
		}
		return
	}

	remaining := strings.TrimPrefix(trimmed, "/api/v1/reseed/tasks/")
	if remaining == "" {
		h.handleList(w, r)
		return
	}

	parts := strings.SplitN(remaining, "/", 3)
	idStr := parts[0]

	id, err := strconv.ParseUint(parts[0], 10, 64)
	if err != nil {
		Error(w, http.StatusBadRequest, 40001, "无效的任务 ID")
		return
	}
	taskID := uint(id)

	if len(parts) == 1 {
		switch r.Method {
		case http.MethodGet:
			h.handleGet(w, r, taskID)
		case http.MethodPut:
			h.handleUpdate(w, r, taskID)
		case http.MethodDelete:
			h.handleDelete(w, r, taskID)
		default:
			methodNotAllowed(w)
		}
		return
	}

	subResource := parts[1]
	switch subResource {
	case "trigger":
		h.handleTrigger(w, r, taskID)
	case "cancel":
		h.handleCancel(w, r, taskID)
	case "matches":
		if len(parts) == 3 && parts[2] != "" {
			if parts[2] == "batch-retry" {
				h.handleBatchRetryMatches(w, r, taskID)
				return
			}
			if parts[2] == "batch-delete" {
				h.handleBatchDeleteMatches(w, r, taskID)
				return
			}
			if parts[2] == "clear" {
				h.handleClearMatches(w, r, taskID)
				return
			}
			subParts := strings.SplitN(parts[2], "/", 2)
			if len(subParts) == 2 && subParts[1] == "retry" {
				matchID, retryErr := parseMatchID(subParts[0])
				if retryErr != nil {
					Error(w, http.StatusBadRequest, 40001, "无效的匹配 ID")
					return
				}
				h.handleRetryMatch(w, r, matchID)
			} else {
				h.handleGetMatch(w, r, idStr, parts[2])
			}
		} else {
			h.handleListMatches(w, r, taskID)
		}
	case "negative-cache":
		h.handleNegativeCache(w, r, taskID)
	case "feature-logs":
		h.handleListFeatureLogs(w, r, taskID)
	case "iyuu-logs":
		h.handleListIYUULogs(w, r, taskID)
	default:
		Error(w, http.StatusNotFound, 40400, "路径不存在")
	}
}

func (h *ReseedHandler) handleList(w http.ResponseWriter, r *http.Request) {
	tasks, err := h.engine.ListTasks(r.Context())
	if err != nil {
		Error(w, http.StatusInternalServerError, 50000, "查询辅种任务失败")
		return
	}
	Success(w, map[string]interface{}{
		"items": tasks,
		"total": len(tasks),
	})
}

func (h *ReseedHandler) handleGet(w http.ResponseWriter, r *http.Request, id uint) {
	task, err := h.engine.GetTask(r.Context(), id)
	if err != nil {
		if strings.Contains(err.Error(), "not found") {
			Error(w, http.StatusNotFound, 40400, "辅种任务不存在")
		} else {
			Error(w, http.StatusInternalServerError, 50000, "查询辅种任务失败")
		}
		return
	}
	Success(w, task)
}

// validateReseedNumeric §59.672 审计74 V-03：数值范围护栏（create/update 双侧
// 共用——原可保存任意值·负数/爆表值直接入调度与并发参数面）。
// 范围口径：调度压力类（scanConcurrency ≤64）+ 重试类（≤50）+ 间隔类
// （秒 ≤3600/时 ≤720）+ 比率类（tolerance ≤100%/confidence ≤1.0）。
func validateReseedNumeric(t *model.ReseedTask) error {
	type bound struct {
		name string
		val  int
		lo   int
		hi   int
	}
	for _, b := range []bound{
		{"scanConcurrency", t.ScanConcurrency, 0, 64},
		{"maxRetries", t.MaxRetries, 0, 50},
		{"maxFallbacks", t.MaxFallbacks, 0, 50},
		{"maxInjectionsPerRun", t.MaxInjectionsPerRun, 0, 1000},
		{"injectionIntervalS", t.InjectionIntervalS, 0, 3600},
		{"injectionJitterS", t.InjectionJitterS, 0, 3600},
		{"retryIntervalH", t.RetryIntervalH, 0, 720},
	} {
		if b.val < b.lo || b.val > b.hi {
			return fmt.Errorf("%s 超出范围 [%d, %d]（当前 %d）", b.name, b.lo, b.hi, b.val)
		}
	}
	if t.SizeTolerancePercent < 0 || t.SizeTolerancePercent > 100 {
		return fmt.Errorf("sizeTolerancePercent 超出范围 [0, 100]（当前 %v）", t.SizeTolerancePercent)
	}
	if t.ConfidenceThreshold < 0 || t.ConfidenceThreshold > 1 {
		return fmt.Errorf("confidenceThreshold 超出范围 [0, 1]（当前 %v）", t.ConfidenceThreshold)
	}
	return nil
}

func (h *ReseedHandler) handleCreate(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name                 string  `json:"name"`
		Enabled              bool    `json:"enabled"`
		ClientIDs            string  `json:"clientIds"`
		SourceSiteIDs        string  `json:"sourceSiteIds"`
		TargetSiteIDs        string  `json:"targetSiteIds"`
		SizeTolerancePercent float64 `json:"sizeTolerancePercent"`
		ConfidenceThreshold  float64 `json:"confidenceThreshold"`
		Schedule             string  `json:"schedule"`
		MaxInjectionsPerRun  int     `json:"maxInjectionsPerRun"`
		ReseedCategory       string  `json:"reseedCategory"`
		ReseedTags           string  `json:"reseedTags"`
		TargetSiteExcludes   string  `json:"targetSiteExcludes"`
		ReleaseGroupExcludes string  `json:"releaseGroupExcludes"`
		CategoryExcludes     string  `json:"categoryExcludes"`
		TitleKeywordExcludes string  `json:"titleKeywordExcludes"`
		MatchMethods         string  `json:"matchMethods"`
		FallbackEnabled      bool    `json:"fallbackEnabled"`
		MaxFallbacks         int     `json:"maxFallbacks"`
		EngineMode           string  `json:"engineMode"`
		InjectionIntervalS   int     `json:"injectionIntervalS"`
		InjectionJitterS     int     `json:"injectionJitterS"`
		ScanConcurrency      int     `json:"scanConcurrency"`
		MaxRetries           int     `json:"maxRetries"`
		RetryIntervalH       int     `json:"retryIntervalH"`
	}
	if !decodeJSONBody(w, r, &req) {
		return
	}
	if req.Name == "" {
		Error(w, http.StatusBadRequest, 40001, "name 为必填项")
		return
	}

	task := &model.ReseedTask{
		Name:                 req.Name,
		Enabled:              req.Enabled,
		ClientIDs:            req.ClientIDs,
		SourceSiteIDs:        req.SourceSiteIDs,
		TargetSiteIDs:        req.TargetSiteIDs,
		SizeTolerancePercent: req.SizeTolerancePercent,
		ConfidenceThreshold:  req.ConfidenceThreshold,
		Schedule:             req.Schedule,
		MaxInjectionsPerRun:  req.MaxInjectionsPerRun,
		ReseedCategory:       req.ReseedCategory,
		ReseedTags:           req.ReseedTags,
		TargetSiteExcludes:   req.TargetSiteExcludes,
		ReleaseGroupExcludes: req.ReleaseGroupExcludes,
		CategoryExcludes:     req.CategoryExcludes,
		TitleKeywordExcludes: req.TitleKeywordExcludes,
		MatchMethods:         req.MatchMethods,
		FallbackEnabled:      req.FallbackEnabled,
		MaxFallbacks:         req.MaxFallbacks,
		EngineMode:           req.EngineMode,
		InjectionIntervalS:   req.InjectionIntervalS,
		InjectionJitterS:     req.InjectionJitterS,
		ScanConcurrency:      req.ScanConcurrency,
		MaxRetries:           req.MaxRetries,
		RetryIntervalH:       req.RetryIntervalH,
	}
	if task.Schedule == "" {
		task.Schedule = "0 */6 * * *"
	}
	if task.SizeTolerancePercent == 0 {
		task.SizeTolerancePercent = 1.0
	}
	if task.ConfidenceThreshold == 0 {
		task.ConfidenceThreshold = 0.7
	}
	if task.ReseedCategory == "" {
		task.ReseedCategory = "cross-seed"
	}
	if task.ReseedTags == "" {
		task.ReseedTags = "reseed,pt-forward"
	}
	if task.EngineMode == "" {
		task.EngineMode = model.ReseedModeSeedFeature
	}
	if !model.ValidReseedMode(task.EngineMode) {
		Error(w, http.StatusBadRequest, 40001, "engineMode 必须为 seed_feature 或 iyuu_cloud")
		return
	}
	if task.MatchMethods == "" {
		task.MatchMethods = model.ReseedModeDefaults[task.EngineMode]
	}
	if task.EngineMode == model.ReseedModeSeedFeature && !strings.Contains(task.MatchMethods, "pieces_hash") {
		task.MatchMethods = "pieces_hash," + task.MatchMethods
	}

	if err := h.engine.ValidateClientRoles(r.Context(), req.ClientIDs); err != nil {
		Error(w, http.StatusBadRequest, 40001, err.Error())
		return
	}
	// §59.672 审计74 V-03：数值范围护栏（create 侧）。
	if err := validateReseedNumeric(task); err != nil {
		Error(w, http.StatusBadRequest, 40010, err.Error())
		return
	}

	if err := h.engine.CreateTask(r.Context(), task); err != nil {
		Error(w, http.StatusInternalServerError, 50000, "创建辅种任务失败")
		return
	}
	h.engine.SyncTaskSchedule(r.Context(), task)
	// §59.672 审计74 V-01：写操作审计（高副作用链可追溯）。
	auditLog(r, "reseed", "create", "task", fmt.Sprintf("%d", task.ID), task.Name, "success")
	Success(w, task)
}

func (h *ReseedHandler) handleUpdate(w http.ResponseWriter, r *http.Request, id uint) {
	task, err := h.engine.GetTask(r.Context(), id)
	if err != nil {
		Error(w, http.StatusNotFound, 40400, "辅种任务不存在")
		return
	}

	var req map[string]interface{}
	if !decodeJSONBody(w, r, &req) {
		return
	}

	if v, ok := req["name"].(string); ok {
		task.Name = v
	}
	if v, ok := req["enabled"].(bool); ok {
		task.Enabled = v
	}
	if v, ok := req["clientIds"].(string); ok {
		task.ClientIDs = v
	}
	if v, ok := req["sourceSiteIds"].(string); ok {
		task.SourceSiteIDs = v
	}
	if v, ok := req["targetSiteIds"].(string); ok {
		task.TargetSiteIDs = v
	}
	if v, ok := req["sizeTolerancePercent"].(float64); ok {
		task.SizeTolerancePercent = v
	}
	if v, ok := req["confidenceThreshold"].(float64); ok {
		task.ConfidenceThreshold = v
	}
	if v, ok := req["schedule"].(string); ok {
		task.Schedule = v
	}
	if v, ok := req["maxInjectionsPerRun"].(float64); ok {
		task.MaxInjectionsPerRun = int(v)
	}
	if v, ok := req["reseedCategory"].(string); ok {
		task.ReseedCategory = v
	}
	if v, ok := req["reseedTags"].(string); ok {
		task.ReseedTags = v
	}
	if v, ok := req["targetSiteExcludes"].(string); ok {
		task.TargetSiteExcludes = v
	}
	if v, ok := req["releaseGroupExcludes"].(string); ok {
		task.ReleaseGroupExcludes = v
	}
	if v, ok := req["categoryExcludes"].(string); ok {
		task.CategoryExcludes = v
	}
	if v, ok := req["titleKeywordExcludes"].(string); ok {
		task.TitleKeywordExcludes = v
	}
	if v, ok := req["matchMethods"].(string); ok {
		task.MatchMethods = v
	}
	if v, ok := req["fallbackEnabled"].(bool); ok {
		task.FallbackEnabled = v
	}
	if v, ok := req["maxFallbacks"].(float64); ok {
		task.MaxFallbacks = int(v)
	}
	if v, ok := req["engineMode"].(string); ok {
		if v != "" && !model.ValidReseedMode(v) {
			Error(w, http.StatusBadRequest, 40001, "engineMode 必须为 seed_feature 或 iyuu_cloud")
			return
		}
		task.EngineMode = v
		if task.EngineMode != "" && task.MatchMethods == "" {
			task.MatchMethods = model.ReseedModeDefaults[task.EngineMode]
		}
	}
	if task.EngineMode == model.ReseedModeSeedFeature && task.MatchMethods != "" && !strings.Contains(task.MatchMethods, "pieces_hash") {
		task.MatchMethods = "pieces_hash," + task.MatchMethods
	}
	if v, ok := req["injectionIntervalS"].(float64); ok {
		task.InjectionIntervalS = int(v)
	}
	if v, ok := req["injectionJitterS"].(float64); ok {
		task.InjectionJitterS = int(v)
	}
	if v, ok := req["scanConcurrency"].(float64); ok {
		task.ScanConcurrency = int(v)
	}
	if v, ok := req["maxRetries"].(float64); ok {
		task.MaxRetries = int(v)
	}
	if v, ok := req["retryIntervalH"].(float64); ok {
		task.RetryIntervalH = int(v)
	}

	if err := h.engine.ValidateClientRoles(r.Context(), task.ClientIDs); err != nil {
		Error(w, http.StatusBadRequest, 40001, err.Error())
		return
	}
	// §59.672 审计74 V-03：数值范围护栏（update 侧——patch 后合并值全量校验）。
	if err := validateReseedNumeric(task); err != nil {
		Error(w, http.StatusBadRequest, 40010, err.Error())
		return
	}

	if err := h.engine.UpdateTask(r.Context(), task); err != nil {
		Error(w, http.StatusInternalServerError, 50000, "更新辅种任务失败")
		return
	}
	h.engine.SyncTaskSchedule(r.Context(), task)
	// §59.672 审计74 V-01：写操作审计。
	auditLog(r, "reseed", "update", "task", fmt.Sprintf("%d", id), task.Name, "success")
	Success(w, task)
}

func (h *ReseedHandler) handleDelete(w http.ResponseWriter, r *http.Request, id uint) {
	// §59.672 审计74 V-03：先查存在（原裸 DeleteTask 对不存在 ID 静默成功）
	// +取 name 供审计。
	task, err := h.engine.GetTask(r.Context(), id)
	if err != nil {
		Error(w, http.StatusNotFound, 40400, "辅种任务不存在")
		return
	}
	h.engine.RemoveTaskSchedule(id)
	if err := h.engine.DeleteTask(r.Context(), id); err != nil {
		Error(w, http.StatusInternalServerError, 50000, "删除辅种任务失败")
		return
	}
	// §59.672 审计74 V-01：写操作审计。
	auditLog(r, "reseed", "delete", "task", fmt.Sprintf("%d", id), task.Name, "success")
	h.logger.Info("reseed task deleted", zap.Uint("id", id))
	Success(w, nil)
}

func (h *ReseedHandler) handleTrigger(w http.ResponseWriter, r *http.Request, id uint) {
	if r.Method != http.MethodPost {
		methodNotAllowed(w)
		return
	}

	task, err := h.engine.GetTask(r.Context(), id)
	if err != nil {
		if strings.Contains(err.Error(), "not found") {
			Error(w, http.StatusNotFound, 40400, "辅种任务不存在")
		} else {
			Error(w, http.StatusInternalServerError, 50000, "查询辅种任务失败")
		}
		return
	}

	if task.Status == model.ReseedTaskRunning {
		Error(w, http.StatusConflict, 40900, "任务正在执行中")
		return
	}

	// §59.672 审计74 V-02：触发前捕获操作者（goroutine 生命周期长于请求——
	// r 不可跨 goroutine 使用·actor 字符串值捕获）。竞态定性：引擎 taskControl
	// 为覆盖式单实例互斥 authority（§59.544 修1——并发触发=后达为终态·先到的
	// 运行被 cancel 重启而非重复执行）；本 409 为入口层乐观判断（非互斥）。
	actor := actorFromRequest(r)
	taskName := task.Name
	go func() {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		result, err := h.engine.RunTask(ctx, task)
		if err != nil {
			h.logger.Warn("reseed task async execution failed",
				zap.Uint("id", id), zap.Error(err))
			// §59.672 审计74 V-05：执行失败审计（操作者+任务归属——
			// 高副作用注入链端到端可追溯）。
			audit.Log(actor, "reseed", "run", "task", fmt.Sprintf("%d", id),
				fmt.Sprintf("%s 执行失败: %v", taskName, err), "fail")
			return
		}
		h.logger.Info("reseed task async completed",
			zap.Uint("id", id),
			zap.Int("matched", result.Matched),
			zap.Int("injected", result.Injected),
			zap.Int("failed", result.Failed),
			zap.Int("blocked", result.Blocked))
		// §59.672 审计74 V-02/V-05：执行完成审计（操作者+结果摘要——
		// 站级明细在 reseed_matches 权威表·本行=触发→结果端到端锚）。
		audit.Log(actor, "reseed", "run", "task", fmt.Sprintf("%d", id),
			fmt.Sprintf("%s matched=%d injected=%d failed=%d blocked=%d",
				taskName, result.Matched, result.Injected, result.Failed, result.Blocked),
			"success")
	}()

	h.logger.Info("reseed task triggered async", zap.Uint("id", id))
	// §59.672 审计74 V-01：触发动作审计（谁触发的本次运行）。
	auditLog(r, "reseed", "trigger", "task", fmt.Sprintf("%d", id), task.Name, "success")
	Success(w, map[string]interface{}{"message": "任务已触发", "status": "running"})
}

func (h *ReseedHandler) handleCancel(w http.ResponseWriter, r *http.Request, id uint) {
	if r.Method != http.MethodPost {
		methodNotAllowed(w)
		return
	}

	_, err := h.engine.GetTask(r.Context(), id)
	if err != nil {
		if strings.Contains(err.Error(), "not found") {
			Error(w, http.StatusNotFound, 40400, "辅种任务不存在")
		} else {
			Error(w, http.StatusInternalServerError, 50000, "查询辅种任务失败")
		}
		return
	}

	h.engine.CancelTask(id)
	h.logger.Info("reseed task cancelled", zap.Uint("id", id))
	// §59.672 审计74 V-01：取消审计 + V-04 受理语义（cancel 是同步 context
	// 取消·运行中任务在下个检查点退出——「已受理」为准确语义非立即终态）。
	auditLog(r, "reseed", "cancel", "task", fmt.Sprintf("%d", id), "", "success")
	Success(w, map[string]interface{}{"message": "取消已受理（运行中任务将在下个检查点退出·状态随后收敛）"})
}

func (h *ReseedHandler) handleListMatches(w http.ResponseWriter, r *http.Request, taskID uint) {
	if r.Method != http.MethodGet {
		methodNotAllowed(w)
		return
	}

	clientUID := uint(0)
	if v := r.URL.Query().Get("client_id"); v != "" {
		if n, err := strconv.ParseUint(v, 10, 64); err == nil {
			clientUID = uint(n)
		}
	}
	site := r.URL.Query().Get("site")
	torrentID := r.URL.Query().Get("torrentId")
	status := r.URL.Query().Get("status")
	videoOnly := parseBoolQuery(r, "video_only", false) // §59.559 PR-D（1/true 双形态）
	orderField := r.URL.Query().Get("orderField")
	order := r.URL.Query().Get("order")
	page, pageSize := parsePagination(r) // §59.552 统一分页契约（补 page>10000 截断）

	query := h.engine.DB().Model(&model.ReseedMatch{}).Where("task_id = ? OR task_id = 0", taskID)

	if clientUID != 0 {
		query = query.Where("client_uid = ?", clientUID)
	}
	if site != "" {
		// §59.506 附: 站点筛选模糊化（与旁边 torrentId LIKE 同款·对齐发布日志
		// 目标站搜索语义——输入不完整站名精确匹配 miss）
		// 13 刀1（v0.0.1656）: LIKE 转义收编（V-01）。
		like := util.LikeContains(site)
		query = query.Where("target_site LIKE ?"+util.LikeEscapeSuffix+" OR source_site LIKE ?"+util.LikeEscapeSuffix, like, like)
	}
	if torrentID != "" {
		like := util.LikeContains(torrentID)
		query = query.Where("source_torrent_id LIKE ?"+util.LikeEscapeSuffix+" OR target_torrent_id LIKE ?"+util.LikeEscapeSuffix, like, like)
	}
	if status != "" {
		query = query.Where("status = ?", status)
	}
	if videoOnly {
		query = query.Where("source_info_hash IN (?)",
			h.engine.DB().Model(&model.TorrentMetadata{}).
				Select("info_hash").
				Where("standard_type IN ?", []string{
					"category.movie", "category.tv_series", "category.animation",
					"category.documentaries", "category.tv_shows",
				}))
	}

	var total int64
	if err := query.Count(&total).Error; err != nil {
		h.logger.Warn("query failed", zap.Error(err))
	}

	allowedOrders := map[string]bool{
		"created_at": true, "status": true, "target_site": true, "source_site": true,
		"client_uid": true, "confidence": true, "source_torrent_id": true,
		"target_torrent_id": true, "directory": true,
	}
	orderClause := "created_at DESC"
	if allowedOrders[orderField] {
		dir := "DESC"
		if strings.ToLower(order) == "asc" {
			dir = "ASC"
		}
		orderClause = orderField + " " + dir
	}

	var matches []model.ReseedMatch
	if err := query.Order(orderClause).Offset((page - 1) * pageSize).Limit(pageSize).Find(&matches).Error; err != nil {
		h.logger.Warn("query failed", zap.Error(err))
	}

	type siteBrief struct {
		BaseURL   string
		Framework string
	}
	siteInfos := make(map[string]siteBrief)
	var sites []model.Site
	h.engine.DB().Select("name, base_url, framework").Find(&sites)
	for _, s := range sites {
		siteInfos[s.Name] = siteBrief{BaseURL: s.BaseURL, Framework: s.Framework}
	}

	type matchWithURL struct {
		model.ReseedMatch
		TargetDetailURL string `json:"target_detail_url"`
	}
	items := make([]matchWithURL, 0, len(matches))
	for _, m := range matches {
		item := matchWithURL{ReseedMatch: m}
		if si, ok := siteInfos[m.TargetSite]; ok && m.TargetTorrentID != "" {
			item.TargetDetailURL = buildDetailURL(si.BaseURL, si.Framework, m.TargetTorrentID)
		}
		items = append(items, item)
	}

	Success(w, map[string]interface{}{
		"items":    items,
		"total":    total,
		"page":     page,
		"pageSize": pageSize,
	})
}

func (h *ReseedHandler) handleListFeatureLogs(w http.ResponseWriter, r *http.Request, taskID uint) {
	if r.Method != http.MethodGet {
		methodNotAllowed(w)
		return
	}
	page, pageSize := parsePagination(r) // §59.552 统一分页契约（补 page>10000 截断）
	query := h.engine.DB().Model(&model.ReseedFeatureLog{}).Where("task_id = ?", taskID)
	var total int64
	if err := query.Count(&total).Error; err != nil {
		h.logger.Warn("query failed", zap.Error(err))
	}

	var logs []model.ReseedFeatureLog
	if err := query.Order("created_at DESC").Offset((page - 1) * pageSize).Limit(pageSize).Find(&logs).Error; err != nil {
		h.logger.Warn("query failed", zap.Error(err))
	}

	type featureStats struct {
		TotalCalls   int64
		TotalQueried int64
		TotalMatched int64
	}
	var stats featureStats
	h.engine.DB().Model(&model.ReseedFeatureLog{}).Where("task_id = ?", taskID).
		Select("COUNT(*) as total_calls, COALESCE(SUM(queried),0) as total_queried, COALESCE(SUM(matched),0) as total_matched").
		Scan(&stats)
	Success(w, map[string]interface{}{
		"items":    logs,
		"total":    total,
		"page":     page,
		"pageSize": pageSize,
		"stats":    stats,
	})
}

func (h *ReseedHandler) handleListIYUULogs(w http.ResponseWriter, r *http.Request, taskID uint) {
	if r.Method != http.MethodGet {
		methodNotAllowed(w)
		return
	}

	page, pageSize := parsePagination(r) // §59.552 统一分页契约（补 page>10000 截断）

	query := h.engine.DB().Model(&model.ReseedIYUULog{}).Where("task_id = ?", taskID)

	var total int64
	if err := query.Count(&total).Error; err != nil {
		h.logger.Warn("query failed", zap.Error(err))
	}

	var logs []model.ReseedIYUULog
	if err := query.Order("created_at DESC").Offset((page - 1) * pageSize).Limit(pageSize).Find(&logs).Error; err != nil {
		h.logger.Warn("query failed", zap.Error(err))
	}

	type iyuuLogStats struct {
		TotalCalls    int64
		SuccessCalls  int64
		ErrorCalls    int64
		TotalRequests int64
		TotalMatched  int64
		TotalTargets  int64
	}
	var stats iyuuLogStats
	h.engine.DB().Model(&model.ReseedIYUULog{}).Where("task_id = ?", taskID).
		Select("COUNT(*) as total_calls, COALESCE(SUM(CASE WHEN status='success' THEN 1 ELSE 0 END),0) as success_calls, COALESCE(SUM(CASE WHEN status='error' THEN 1 ELSE 0 END),0) as error_calls, COALESCE(SUM(request_hashes),0) as total_requests, COALESCE(SUM(matched_hashes),0) as total_matched, COALESCE(SUM(response_targets),0) as total_targets").
		Scan(&stats)

	Success(w, map[string]interface{}{
		"items":    logs,
		"total":    total,
		"page":     page,
		"pageSize": pageSize,
		"stats":    stats,
	})
}

func (h *ReseedHandler) handleGetMatch(w http.ResponseWriter, r *http.Request, taskIDStr string, matchID string) {
	if r.Method != http.MethodGet {
		methodNotAllowed(w)
		return
	}

	id, err := strconv.ParseUint(matchID, 10, 64)
	if err != nil {
		Error(w, http.StatusBadRequest, 40001, "无效的匹配 ID")
		return
	}

	match, err := h.engine.FindMatchByID(r.Context(), uint(id))
	if err != nil {
		Error(w, http.StatusNotFound, 40400, "匹配记录不存在")
		return
	}

	Success(w, match)
}

func (h *ReseedHandler) handleRetryMatch(w http.ResponseWriter, r *http.Request, id uint) {
	if r.Method != http.MethodPost {
		methodNotAllowed(w)
		return
	}

	match, err := h.engine.RetryMatch(r.Context(), id)
	if err != nil {
		if strings.Contains(err.Error(), "只能重试") {
			Error(w, http.StatusBadRequest, 40001, err.Error())
		} else if strings.Contains(err.Error(), "not found") {
			Error(w, http.StatusNotFound, 40400, "匹配记录不存在")
		} else {
			Error(w, http.StatusInternalServerError, 50000, "重试匹配失败")
		}
		return
	}

	h.logger.Info("reseed match retry triggered", zap.Uint("id", id))
	// §59.672 审计74 V-01：匹配重试审计（驱动注入链的单点操作）。
	auditLog(r, "reseed", "retry_match", "match", fmt.Sprintf("%d", id), "", "success")
	Success(w, match)
}

func (h *ReseedHandler) handleBatchRetryMatches(w http.ResponseWriter, r *http.Request, taskID uint) {
	if r.Method != http.MethodPost {
		methodNotAllowed(w)
		return
	}
	var req struct {
		MatchIDs []uint `json:"match_ids"`
	}
	if !decodeJSONBody(w, r, &req) {
		return
	}
	if len(req.MatchIDs) == 0 {
		Error(w, http.StatusBadRequest, 40001, "match_ids 不能为空")
		return
	}
	if len(req.MatchIDs) > 100 {
		Error(w, http.StatusBadRequest, 40001, "单次最多重试 100 条")
		return
	}

	_ = taskID

	var succeeded, failed uint
	var failMsgs []string
	for _, id := range req.MatchIDs {
		if _, err := h.engine.RetryMatch(r.Context(), id); err != nil {
			failed++
			failMsgs = append(failMsgs, fmt.Sprintf("id=%d: %v", id, err))
		} else {
			succeeded++
		}
	}

	h.logger.Info("reseed matches batch retry",
		zap.Uint("task_id", taskID),
		zap.Int("count", len(req.MatchIDs)),
		zap.Uint("succeeded", succeeded),
		zap.Uint("failed", failed))

	// §59.672 审计74 V-01：批量重试审计（范围+成败摘要）。
	auditLog(r, "reseed", "batch_retry", "task", fmt.Sprintf("%d", taskID),
		fmt.Sprintf("count=%d succeeded=%d failed=%d", len(req.MatchIDs), succeeded, failed), "success")

	Success(w, map[string]interface{}{
		"succeeded": succeeded,
		"failed":    failed,
		"messages":  failMsgs,
	})
}

func (h *ReseedHandler) handleBatchDeleteMatches(w http.ResponseWriter, r *http.Request, taskID uint) {
	if r.Method != http.MethodPost {
		methodNotAllowed(w)
		return
	}
	var req struct {
		MatchIDs []uint `json:"match_ids"`
	}
	if !decodeJSONBody(w, r, &req) {
		return
	}
	if len(req.MatchIDs) == 0 {
		Error(w, http.StatusBadRequest, 40001, "match_ids 不能为空")
		return
	}

	_ = taskID

	result := h.engine.DB().Where("id IN ?", req.MatchIDs).Delete(&model.ReseedMatch{})
	if result.Error != nil {
		Error(w, http.StatusInternalServerError, 50000, "删除失败")
		return
	}

	h.logger.Info("reseed matches batch delete",
		zap.Uint("task_id", taskID),
		zap.Int("count", len(req.MatchIDs)),
		zap.Int64("deleted", result.RowsAffected))

	// §59.672 审计74 V-01：批量删除审计（范围+实删数——误删排障凭证）。
	auditLog(r, "reseed", "batch_delete", "task", fmt.Sprintf("%d", taskID),
		fmt.Sprintf("count=%d deleted=%d", len(req.MatchIDs), result.RowsAffected), "success")

	Success(w, map[string]interface{}{
		"deleted": result.RowsAffected,
	})
}

func (h *ReseedHandler) handleClearMatches(w http.ResponseWriter, r *http.Request, taskID uint) {
	if r.Method != http.MethodPost {
		methodNotAllowed(w)
		return
	}
	result := h.engine.DB().Where("task_id = ? OR task_id = 0", taskID).Delete(&model.ReseedMatch{})
	if result.Error != nil {
		Error(w, http.StatusInternalServerError, 50000, "清除失败")
		return
	}
	h.logger.Info("reseed matches cleared", zap.Uint("task_id", taskID), zap.Int64("deleted", result.RowsAffected))
	// §59.672 审计74 V-01：清空审计（范围性销毁操作——必留痕）。
	auditLog(r, "reseed", "clear_matches", "task", fmt.Sprintf("%d", taskID),
		fmt.Sprintf("deleted=%d", result.RowsAffected), "success")
	Success(w, map[string]interface{}{
		"deleted": result.RowsAffected,
	})
}

func (h *ReseedHandler) handleNegativeCache(w http.ResponseWriter, r *http.Request, taskID uint) {
	if r.Method == http.MethodGet {
		page, pageSize := parsePagination(r) // §59.552 统一分页契约（补 page>10000 截断）
		query := h.engine.DB().Model(&model.ReseedNegativeCache{})
		var total int64
		if err := query.Count(&total).Error; err != nil {
			h.logger.Warn("query failed", zap.Error(err))
		}

		var items []model.ReseedNegativeCache
		if err := query.Order("expires_at DESC").Offset((page - 1) * pageSize).Limit(pageSize).Find(&items).Error; err != nil {
			h.logger.Warn("query failed", zap.Error(err))
		}

		Success(w, map[string]interface{}{
			"items":    items,
			"total":    total,
			"page":     page,
			"pageSize": pageSize,
		})
		return
	}
	if r.Method == http.MethodDelete {
		infoHash := r.URL.Query().Get("infoHash")
		site := r.URL.Query().Get("site")
		if infoHash == "" {
			Error(w, http.StatusBadRequest, 40001, "infoHash 为必填项")
			return
		}

		deleted, err := h.engine.DeleteNegativeCache(r.Context(), infoHash, site)
		if err != nil {
			Error(w, http.StatusInternalServerError, 50000, "删除负面缓存失败")
			return
		}

		// §59.672 审计74 V-01：负面缓存删除审计（范围键入 detail）。
		auditLog(r, "reseed", "delete_negative_cache", "cache", infoHash, site, "success")
		Success(w, map[string]interface{}{
			"deleted": deleted,
		})
		return
	}

	methodNotAllowed(w)
}

// parseMatchID §59.552: 委托 parseUintStrict（旧裸 err 改统一错误码——
// 唯一消费方 reseed retry 自包 40001 文案·仅判 err 非空·行为等价）。
func parseMatchID(s string) (uint, error) {
	return parseUintStrict(s)
}
