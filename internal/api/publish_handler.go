package api

import (
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/ranfish/pt-forward/internal/model"
	"github.com/ranfish/pt-forward/internal/publish"
	"go.uber.org/zap"
	"gorm.io/gorm"
)

type PublishHandler struct {
	pipeline *publish.Pipeline
	db       *gorm.DB
	logger   *zap.Logger
}

func NewPublishHandler(pipeline *publish.Pipeline, logger *zap.Logger, db *gorm.DB) *PublishHandler {
	return &PublishHandler{pipeline: pipeline, logger: logger, db: db}
}

func (h *PublishHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	path := r.URL.Path
	trimmed := strings.TrimRight(path, "/")

	switch {
	case trimmed == "/api/v1/publish/tasks" || trimmed == "/api/v1/publish/tasks/":
		switch r.Method {
		case http.MethodGet:
			h.handleListTasks(w, r)
		case http.MethodPost:
			h.handleCreateTask(w, r)
		default:
			methodNotAllowed(w)
		}
		return

	case trimmed == "/api/v1/publish/candidates" || trimmed == "/api/v1/publish/candidates/":
		if r.Method == http.MethodGet {
			h.handleListCandidates(w, r)
		} else {
			methodNotAllowed(w)
		}
		return

	case trimmed == "/api/v1/publish/results" || trimmed == "/api/v1/publish/results/":
		if r.Method == http.MethodGet {
			h.handleListResults(w, r)
		} else {
			methodNotAllowed(w)
		}
		return

	// §59.506: 目标站搜索自动完成候选源（发布记录出现过的站·去重按量降序）
	case trimmed == "/api/v1/publish/results/target-sites":
		if r.Method == http.MethodGet {
			Success(w, map[string]interface{}{
				"sites": h.pipeline.DistinctTargetSites(r.Context()),
			})
		} else {
			methodNotAllowed(w)
		}
		return

	// 批量删除发布记录（对齐 seed-data/reseed batch-delete 先例——
	// 精确匹配须在下方 Contains(results/) 块之前·否则 ParseUint 400）
	case trimmed == "/api/v1/publish/results/batch-delete":
		if r.Method == http.MethodPost {
			h.handleBatchDeleteResults(w, r)
		} else {
			methodNotAllowed(w)
		}
		return

	// §59.725: 清空发布日志（publish_result_records 全表 DELETE——
	// 簇状态机/候选表/限频表不动；精确匹配须在 Contains 块之前）
	case trimmed == "/api/v1/publish/results/clear":
		if r.Method == http.MethodPost {
			h.handleClearResults(w, r)
		} else {
			methodNotAllowed(w)
		}
		return
	}

	if strings.Contains(trimmed, "/publish/results/") {
		idStr := strings.TrimPrefix(trimmed, "/api/v1/publish/results/")
		id, err := strconv.ParseUint(idStr, 10, 64)
		if err != nil || id == 0 {
			Error(w, http.StatusBadRequest, 40001, "无效的结果 ID")
			return
		}
		if r.Method == http.MethodDelete {
			h.handleDeleteResult(w, r, uint(id))
			return
		}
		methodNotAllowed(w)
		return
	}

	if strings.Contains(trimmed, "/publish/tasks/") {
		remaining := extractLastSegment(trimmed, "/api/v1/publish/tasks/")
		parts := strings.SplitN(remaining, "/", 2)
		id, err := strconv.ParseUint(parts[0], 10, 64)
		if err != nil {
			Error(w, http.StatusBadRequest, 40001, "无效的任务 ID")
			return
		}

		if len(parts) == 2 && parts[1] == "cancel" && r.Method == http.MethodPost {
			h.handleCancelTask(w, r, uint(id))
			return
		}

		switch r.Method {
		case http.MethodGet:
			h.handleGetTask(w, r, uint(id))
		case http.MethodDelete:
			h.handleDeleteTask(w, r, uint(id))
		default:
			methodNotAllowed(w)
		}
		return
	}

	if strings.Contains(trimmed, "/publish/candidates/") {
		remaining := strings.TrimPrefix(trimmed, "/api/v1/publish/candidates/")
		remaining = strings.TrimRight(remaining, "/")

		parts := strings.SplitN(remaining, "/", 2)
		id, err := strconv.ParseUint(parts[0], 10, 64)
		if err != nil {
			Error(w, http.StatusBadRequest, 40001, "无效的候选 ID")
			return
		}

		switch r.Method {
		case http.MethodGet:
			h.handleGetCandidate(w, r, uint(id))
		case http.MethodDelete:
			h.handleDeleteCandidate(w, r, uint(id))
		default:
			methodNotAllowed(w)
		}
		return
	}

	Error(w, http.StatusNotFound, 40400, "接口不存在")
}

func (h *PublishHandler) handleListTasks(w http.ResponseWriter, r *http.Request) {
	page, pageSize := parsePagination(r) // §59.552 统一（100→200 有意放宽）
	offset := (page - 1) * pageSize

	tasks, total, err := h.pipeline.ListTasks(r.Context(), offset, pageSize)
	if err != nil {
		Error(w, http.StatusInternalServerError, 50000, "查询发布任务失败")
		return
	}
	Success(w, map[string]interface{}{
		"items": tasks,
		"total": total,
		"page":  page,
	})
}

func (h *PublishHandler) handleGetTask(w http.ResponseWriter, r *http.Request, id uint) {
	task, err := h.pipeline.GetTask(r.Context(), id)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			Error(w, http.StatusNotFound, 40400, "发布任务不存在")
		} else {
			Error(w, http.StatusInternalServerError, 50000, "查询发布任务失败")
		}
		return
	}
	Success(w, task)
}

func (h *PublishHandler) handleCreateTask(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Type         string   `json:"type"`
		SourceSiteID uint     `json:"sourceSiteId"`
		TargetSites  []string `json:"targetSites"`
		ManualCheck  bool     `json:"manualCheck"`
	}
	if !decodeJSONBody(w, r, &req) {
		return
	}
	if req.SourceSiteID == 0 {
		Error(w, http.StatusBadRequest, 40001, "sourceSiteId 为必填项")
		return
	}
	if len(req.TargetSites) == 0 {
		Error(w, http.StatusBadRequest, 40001, "至少需要一个目标站点")
		return
	}

	task := &model.PublishTask{
		SourceSiteID: req.SourceSiteID,
		TargetSites:  req.TargetSites,
		ManualCheck:  req.ManualCheck,
		Status:       model.PublishTaskPending,
	}
	if req.Type != "" {
		task.Type = model.PublishTaskType(req.Type)
	}

	if err := h.pipeline.CreateTask(r.Context(), task); err != nil {
		Error(w, http.StatusInternalServerError, 50000, "创建发布任务失败")
		return
	}

	h.logger.Info("publish task created", zap.Uint("id", task.ID))
	Success(w, task)
}

func (h *PublishHandler) handleDeleteTask(w http.ResponseWriter, r *http.Request, id uint) {
	if _, err := h.pipeline.GetTask(r.Context(), id); err != nil {
		Error(w, http.StatusNotFound, 40400, "发布任务不存在")
		return
	}
	if err := h.pipeline.DeleteTask(r.Context(), id); err != nil {
		Error(w, http.StatusInternalServerError, 50000, "删除发布任务失败")
		return
	}
	h.logger.Info("publish task deleted", zap.Uint("id", id))
	Success(w, map[string]interface{}{
		"message": "发布任务已删除",
		"id":      id,
	})
}

func (h *PublishHandler) handleDeleteResult(w http.ResponseWriter, r *http.Request, id uint) {
	if err := h.db.WithContext(r.Context()).Delete(&model.PublishResultRecord{}, id).Error; err != nil {
		h.logger.Warn("delete publish result failed", zap.Uint("id", id), zap.Error(err))
		Error(w, http.StatusInternalServerError, 50000, "删除发布记录失败")
		return
	}
	Success(w, map[string]interface{}{"deleted": id})
}

// handleBatchDeleteResults 批量删除发布记录（{ids: []uint}——对齐
// seed-data handleBatchDelete 先例：Where IN 批量 Delete+RowsAffected
// 计数返回·PublishResultRecord 独立表无外键级联删除安全）。
func (h *PublishHandler) handleBatchDeleteResults(w http.ResponseWriter, r *http.Request) {
	var req struct {
		IDs []uint `json:"ids"`
	}
	if !decodeJSONBody(w, r, &req) {
		return
	}
	if len(req.IDs) == 0 {
		Error(w, http.StatusBadRequest, 40001, "ids required")
		return
	}
	result := h.db.WithContext(r.Context()).
		Where("id IN ?", req.IDs).
		Delete(&model.PublishResultRecord{})
	if result.Error != nil {
		h.logger.Warn("batch delete publish results failed", zap.Error(result.Error))
		Error(w, http.StatusInternalServerError, 50000, "db error")
		return
	}
	h.logger.Info("batch delete publish results", zap.Int("count", int(result.RowsAffected)))
	Success(w, map[string]interface{}{"deleted": int(result.RowsAffected)})
}

// handleClearResults §59.725: 清空发布日志——publish_result_records 全表
// DELETE〔簇状态机 auto_publish_records/候选表/限频表不动——清登记表
// = anti-join 视全部为新簇全量重发灾难〕。下游依赖全兜底：dedup 本地
// 记忆/covered 置灰丢失→站方 pieces-hash API 兜底不重复上传；统计归零
// 与可补推历史 tid 丢失=「清历史」预期内。空表 RowsAffected=0 正常。
func (h *PublishHandler) handleClearResults(w http.ResponseWriter, r *http.Request) {
	// GORM 无 WHERE 全表 DELETE 默认被 ErrMissingWhereClause 拦——
	// AllowGlobalUpdate 显式开〔清空语义本就是全表〕。
	result := h.db.WithContext(r.Context()).
		Session(&gorm.Session{AllowGlobalUpdate: true}).
		Delete(&model.PublishResultRecord{})
	if result.Error != nil {
		h.logger.Warn("clear publish results failed", zap.Error(result.Error))
		Error(w, http.StatusInternalServerError, 50000, "db error")
		return
	}
	h.logger.Info("clear publish results", zap.Int64("count", result.RowsAffected))
	Success(w, map[string]interface{}{"deleted": result.RowsAffected})
}

func (h *PublishHandler) handleCancelTask(w http.ResponseWriter, r *http.Request, id uint) {
	task, err := h.pipeline.GetTask(r.Context(), id)
	if err != nil {
		Error(w, http.StatusNotFound, 40400, "发布任务不存在")
		return
	}
	if task.Status != model.PublishTaskPending && task.Status != model.PublishTaskChecked && task.Status != model.PublishTaskPublishing {
		Error(w, http.StatusBadRequest, 40001, "只能取消进行中的任务")
		return
	}
	if err := h.pipeline.UpdateTaskStatus(r.Context(), task.ID, model.PublishTaskFailed); err != nil {
		Error(w, http.StatusInternalServerError, 50000, "取消发布任务失败")
		return
	}
	h.logger.Info("publish task cancelled", zap.Uint("id", id))
	Success(w, map[string]interface{}{
		"message": "发布任务已取消",
		"id":      id,
	})
}

func (h *PublishHandler) handleListCandidates(w http.ResponseWriter, r *http.Request) {
	page, pageSize := parsePagination(r) // §59.552 统一（旧 pageSize 优先+size 回退→size 优先·前端单键传参无触发）

	candidates, total, err := h.pipeline.ListAllCandidates(r.Context(), page, pageSize, r.URL.Query().Get("status"), r.URL.Query().Get("search"))
	if err != nil {
		Error(w, http.StatusInternalServerError, 50000, "查询发布候选失败")
		return
	}
	Success(w, map[string]interface{}{
		"items":    candidates,
		"total":    total,
		"page":     page,
		"pageSize": pageSize,
	})
}

func (h *PublishHandler) handleGetCandidate(w http.ResponseWriter, r *http.Request, id uint) {
	candidate, err := h.pipeline.GetCandidate(r.Context(), id)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			Error(w, http.StatusNotFound, 40400, "发布候选不存在")
		} else {
			Error(w, http.StatusInternalServerError, 50000, "查询发布候选失败")
		}
		return
	}
	Success(w, candidate)
}

func (h *PublishHandler) handleListResults(w http.ResponseWriter, r *http.Request) {
	candidateIDStr := r.URL.Query().Get("candidateId")
	// §59.565 D2: limit 补上限（原 <1 回落 20 无上限——超大 limit 重查询面）
	limit, clamped := parseLimitQuery(r)
	if clamped {
		h.logger.Warn("limit clamped to 200", zap.String("op", "list_results_legacy"))
	}
	status := r.URL.Query().Get("status")
	targetSite := r.URL.Query().Get("target_site")
	trigger := r.URL.Query().Get("trigger")
	startDate := r.URL.Query().Get("start_date")
	endDate := r.URL.Query().Get("end_date")
	// §59.552 保留局部（不迁 parsePagination）：§59.509 附七 clamp 语义定案
	// ——pageSize>200 clamp 到 200（用户显式要大页不能静默缩回比默认小），
	// 与统一契约的"超限回落默认"语义冲突·按 P1 原则 5 契约冲突即停。
	page, _ := strconv.Atoi(r.URL.Query().Get("page"))
	pageSize, _ := strconv.Atoi(r.URL.Query().Get("pageSize"))
	if pageSize == 0 {
		pageSize, _ = strconv.Atoi(r.URL.Query().Get("size"))
	}

	// 新模式：分页 + 筛选
	if page > 0 {
		// §59.509 附七: 上限 clamp 语义（原 >200 重置 20——用户显式要
		// 大页被静默缩到比默认还小·语义反向；clamp 到上限）
		if pageSize < 1 {
			pageSize = 20
		}
		if pageSize > 200 {
			pageSize = 200
		}
		results, total, err := h.pipeline.ListResultsFiltered(r.Context(), page, pageSize, status, targetSite, trigger, startDate, endDate)
		if err != nil {
			Error(w, http.StatusInternalServerError, 50000, "查询发布结果失败")
			return
		}
		Success(w, map[string]interface{}{
			"items":    results,
			"total":    total,
			"page":     page,
			"pageSize": pageSize,
		})
		return
	}

	// 旧模式：candidateId + limit（向后兼容）
	if limit < 1 {
		limit = 20
	}
	if limit > 200 {
		limit = 200
	}

	var candidateID uint
	if candidateIDStr != "" {
		n, err := strconv.ParseUint(candidateIDStr, 10, 64)
		if err != nil {
			Error(w, http.StatusBadRequest, 40001, "无效的 candidateId")
			return
		}
		candidateID = uint(n)
	}

	results, err := h.pipeline.ListResults(r.Context(), candidateID, limit)
	if err != nil {
		Error(w, http.StatusInternalServerError, 50000, "查询发布结果失败")
		return
	}
	Success(w, map[string]interface{}{
		"items": results,
		"total": len(results),
	})
}

func (h *PublishHandler) handleDeleteCandidate(w http.ResponseWriter, r *http.Request, id uint) {
	if err := h.pipeline.DeleteCandidate(r.Context(), id); err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			Error(w, http.StatusNotFound, 40400, "发布候选不存在")
		} else {
			Error(w, http.StatusInternalServerError, 50000, "删除发布候选失败")
		}
		return
	}
	h.logger.Info("publish candidate deleted", zap.Uint("id", id))
	Success(w, map[string]interface{}{
		"message": "发布候选已删除",
		"id":      id,
	})
}
