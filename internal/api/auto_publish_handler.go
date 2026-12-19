package api

// §59.630 刀3：自动发布任务 CRUD+记录查询+重试 API。
//
// REST（对齐 delete_rule_handler 先例形态）：
//   GET    /api/v1/publish/auto-publish/tasks            任务列表
//   POST   /api/v1/publish/auto-publish/tasks            创建（校验：client
//          存在/path 非空/target_sites JSON 数组/UNIQUE 冲突 409）
//   PUT    /api/v1/publish/auto-publish/tasks/{id}       更新（字段级
//          presence；enabled true→刷 enabled_at 水位线〔定案 14：开始〕）
//   DELETE /api/v1/publish/auto-publish/tasks/{id}       删除（登记表悬空
//          容忍〔§59.251〕——历史记录是资产）
//   GET    /api/v1/publish/auto-publish/records          记录列表（分页+
//          status 筛选+task 筛选——站级明细在 detail JSON）
//   POST   /api/v1/publish/auto-publish/records/{id}/retry  重试（幂等再
//          执行：failed/pending_human/done 行重置 waiting_artifacts→
//          worker 复查轮接手重走链）

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"go.uber.org/zap"
	"gorm.io/gorm"

	"github.com/ranfish/pt-forward/internal/model"
)

type AutoPublishHandler struct {
	db     *gorm.DB
	logger *zap.Logger
}

func NewAutoPublishHandler(db *gorm.DB, logger *zap.Logger) *AutoPublishHandler {
	return &AutoPublishHandler{db: db, logger: logger}
}

func (h *AutoPublishHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	path := strings.TrimPrefix(r.URL.Path, "/api/v1/publish/auto-publish")
	switch {
	case path == "/tasks" && r.Method == http.MethodGet:
		h.handleListTasks(w, r)
	case path == "/tasks" && r.Method == http.MethodPost:
		h.handleCreateTask(w, r)
	case strings.HasPrefix(path, "/tasks/") && r.Method == http.MethodPut:
		h.handleUpdateTask(w, r, parseID(path, "/tasks/"))
	case strings.HasPrefix(path, "/tasks/") && r.Method == http.MethodDelete:
		h.handleDeleteTask(w, r, parseID(path, "/tasks/"))
	case path == "/records" && r.Method == http.MethodGet:
		h.handleListRecords(w, r)
	case strings.HasPrefix(path, "/records/") && strings.HasSuffix(path, "/retry") && r.Method == http.MethodPost:
		h.handleRetryRecord(w, r, parseID(strings.TrimSuffix(path, "/retry"), "/records/"))
	default:
		Error(w, http.StatusNotFound, 40400, "接口不存在")
	}
}

func parseID(path, prefix string) uint {
	idStr := strings.TrimPrefix(path, prefix)
	if idx := strings.Index(idStr, "/"); idx >= 0 {
		idStr = idStr[:idx]
	}
	id, _ := strconv.ParseUint(idStr, 10, 64)
	return uint(id)
}

// handleListTasks 任务列表（含每任务的记录统计——last_run/counts）。
func (h *AutoPublishHandler) handleListTasks(w http.ResponseWriter, r *http.Request) {
	var tasks []model.AutoPublishTask
	if err := h.db.WithContext(r.Context()).Order("created_at DESC").Find(&tasks).Error; err != nil {
		Error(w, http.StatusInternalServerError, 50000, "查询失败")
		return
	}
	// 记录统计（按 task 聚合一轮——任务量小·逐任务 count 可接受）。
	type taskWithStats struct {
		model.AutoPublishTask
		RecordTotal  int64 `json:"record_total"`
		RecordDone   int64 `json:"record_done"`
		RecordFailed int64 `json:"record_failed"`
		RecordActive int64 `json:"record_active"`
	}
	out := make([]taskWithStats, 0, len(tasks))
	for i := range tasks {
		t := taskWithStats{AutoPublishTask: tasks[i]}
		h.db.WithContext(r.Context()).Model(&model.AutoPublishRecord{}).
			Where("task_id = ?", tasks[i].ID).Count(&t.RecordTotal)
		h.db.WithContext(r.Context()).Model(&model.AutoPublishRecord{}).
			Where("task_id = ? AND status = ?", tasks[i].ID, "done").Count(&t.RecordDone)
		h.db.WithContext(r.Context()).Model(&model.AutoPublishRecord{}).
			Where("task_id = ? AND status = ?", tasks[i].ID, "failed").Count(&t.RecordFailed)
		h.db.WithContext(r.Context()).Model(&model.AutoPublishRecord{}).
			Where("task_id = ? AND status IN ?", tasks[i].ID,
				[]string{"discovered", "fetching", "waiting_artifacts", "classified", "publishing"}).
			Count(&t.RecordActive)
		out = append(out, t)
	}
	Success(w, map[string]interface{}{"items": out, "total": len(out)})
}

// handleCreateTask 创建（定案 8/13：下载器单选+路径精确+目标站 JSON 多选）。
func (h *AutoPublishHandler) handleCreateTask(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name        string   `json:"name"`
		Enabled     bool     `json:"enabled"`
		ClientUID   uint     `json:"client_uid"`
		SavePath    string   `json:"save_path"`
		TargetSites []string `json:"target_sites"`
		RuleIDs     []uint   `json:"rule_ids"`
		// §59.728: 推种分类/标签（任务级）
		PushCategory string   `json:"push_category"`
		PushTags     []string `json:"push_tags"`
	}
	if !decodeJSONBody(w, r, &req) {
		return
	}
	if strings.TrimSpace(req.Name) == "" {
		Error(w, http.StatusBadRequest, 40001, "任务名必填")
		return
	}
	if req.ClientUID == 0 {
		Error(w, http.StatusBadRequest, 40002, "下载器必选")
		return
	}
	// 下载器存在性校验（空态三问：不存在=报错非静默）。
	var client model.ClientConfig
	if err := h.db.WithContext(r.Context()).Where("id = ?", req.ClientUID).First(&client).Error; err != nil {
		Error(w, http.StatusBadRequest, 40003, "下载器不存在")
		return
	}
	if strings.TrimSpace(req.SavePath) == "" {
		Error(w, http.StatusBadRequest, 40004, "发布路径必填")
		return
	}
	if len(req.TargetSites) == 0 {
		Error(w, http.StatusBadRequest, 40005, "目标站必选（至少一个）")
		return
	}
	sitesJSON, err := json.Marshal(req.TargetSites)
	if err != nil {
		Error(w, http.StatusBadRequest, 40006, "目标站序列化失败")
		return
	}
	rulesJSON := "[]"
	if len(req.RuleIDs) > 0 {
		b, err := json.Marshal(req.RuleIDs)
		if err != nil {
			Error(w, http.StatusBadRequest, 40007, "规则 ID 序列化失败")
			return
		}
		rulesJSON = string(b)
	}

	pushTagsJSON := "[]"
	if len(req.PushTags) > 0 {
		if b, err := json.Marshal(req.PushTags); err == nil {
			pushTagsJSON = string(b)
		}
	}
	task := model.AutoPublishTask{
		Name:         strings.TrimSpace(req.Name),
		Enabled:      req.Enabled,
		ClientUID:    req.ClientUID,
		SavePath:     strings.TrimSpace(req.SavePath),
		TargetSites:  string(sitesJSON),
		RuleIDs:      rulesJSON,
		PushCategory: req.PushCategory,
		PushTags:     pushTagsJSON,
	}
	// 定案 14：开始=刷水位线 T0（创建即 enabled 也刷）。
	if req.Enabled {
		now := time.Now()
		task.EnabledAt = &now
	}
	if err := h.db.WithContext(r.Context()).Create(&task).Error; err != nil {
		// UNIQUE 冲突（簇单任务命中——同下载器同路径已存在）。
		Error(w, http.StatusConflict, 40901, "该下载器+路径已有任务（簇单任务命中约束）")
		return
	}
	// §59.671 审计73 V-01：写操作审计（高副作用链可追溯——对齐 delete_rule 惯例）。
	auditLog(r, "auto_publish", "create", "task", fmt.Sprintf("%d", task.ID), task.Name, "success")
	Success(w, task)
}

// handleUpdateTask 更新（字段级 presence·对齐 DeleteRule handleUpdate 先例）。
// enabled true 过渡=刷水位线（定案 14：开始）；false=停止（worker 不再消费
// 新簇·在途簇跑完=graceful〔§59.495〕——worker 侧天然支持）。
func (h *AutoPublishHandler) handleUpdateTask(w http.ResponseWriter, r *http.Request, id uint) {
	var task model.AutoPublishTask
	if err := h.db.WithContext(r.Context()).First(&task, id).Error; err != nil {
		Error(w, http.StatusNotFound, 40400, "任务不存在")
		return
	}
	var req map[string]interface{}
	if !decodeJSONBody(w, r, &req) {
		return
	}
	updates := map[string]interface{}{}
	if v, ok := req["name"].(string); ok && strings.TrimSpace(v) != "" {
		updates["name"] = strings.TrimSpace(v)
	}
	if v, ok := req["enabled"].(bool); ok {
		updates["enabled"] = v
		if v && !task.Enabled {
			// false→true 过渡=开始：刷水位线 T0（关闭期间落入的簇不触发）。
			now := time.Now()
			updates["enabled_at"] = &now
		}
	}
	if v, ok := req["client_uid"].(float64); ok && uint(v) != 0 {
		var client model.ClientConfig
		if err := h.db.WithContext(r.Context()).Where("id = ?", uint(v)).First(&client).Error; err != nil {
			Error(w, http.StatusBadRequest, 40003, "下载器不存在")
			return
		}
		updates["client_uid"] = uint(v)
	}
	if v, ok := req["save_path"].(string); ok && strings.TrimSpace(v) != "" {
		updates["save_path"] = strings.TrimSpace(v)
	}
	if v, ok := req["target_sites"].([]interface{}); ok {
		sites := make([]string, 0, len(v))
		for _, s := range v {
			if str, ok := s.(string); ok && str != "" {
				sites = append(sites, str)
			}
		}
		if len(sites) == 0 {
			Error(w, http.StatusBadRequest, 40005, "目标站不能为空")
			return
		}
		// §59.671 审计73 V-02：marshal 错误显式处理（原 `b, _ :=` 静默丢弃——
		// 失败时落空串=worker 解析脏 JSON 的不稳定源）。
		b, err := json.Marshal(sites)
		if err != nil {
			Error(w, http.StatusBadRequest, 40006, "目标站序列化失败")
			return
		}
		updates["target_sites"] = string(b)
	}
	if v, ok := req["rule_ids"].([]interface{}); ok {
		ids := make([]uint, 0, len(v))
		for _, raw := range v {
			if f, ok := raw.(float64); ok && f > 0 {
				ids = append(ids, uint(f))
			}
		}
		// §59.671 审计73 V-02：同上（原 `b, _ :=` 静默丢弃）。
		b, err := json.Marshal(ids)
		if err != nil {
			Error(w, http.StatusBadRequest, 40007, "规则 ID 序列化失败")
			return
		}
		updates["rule_ids"] = string(b)
	}
	// §59.728: 推种分类/标签更新（camel 遗留例外——本 handler map 形态
	// 用 snake 键对齐前端 payload）
	if v, ok := req["push_category"].(string); ok {
		updates["push_category"] = v
	}
	if v, ok := req["push_tags"].([]interface{}); ok {
		tags := make([]string, 0, len(v))
		for _, raw := range v {
			if s, ok := raw.(string); ok && s != "" {
				tags = append(tags, s)
			}
		}
		if b, err := json.Marshal(tags); err == nil {
			updates["push_tags"] = string(b)
		}
	}
	if len(updates) == 0 {
		Error(w, http.StatusBadRequest, 40008, "无可更新字段")
		return
	}
	if err := h.db.WithContext(r.Context()).Model(&task).Where("id = ?", id).
		Updates(updates).Error; err != nil {
		Error(w, http.StatusConflict, 40901, "更新失败（下载器+路径冲突？）")
		return
	}
	h.db.WithContext(r.Context()).First(&task, id)
	// §59.671 审计73 V-01：写操作审计。
	auditLog(r, "auto_publish", "update", "task", fmt.Sprintf("%d", id), task.Name, "success")
	Success(w, task)
}

// handleDeleteTask 删除（定案 14：登记表悬空容忍〔§59.251〕——历史是资产）。
func (h *AutoPublishHandler) handleDeleteTask(w http.ResponseWriter, r *http.Request, id uint) {
	// §59.671 审计73 V-02：先查存在（原裸 Delete 对不存在 ID 静默返回成功——
	// GORM Delete 不返回 not found·接口语义与实际状态脱节）+ 取 name 供审计。
	var task model.AutoPublishTask
	if err := h.db.WithContext(r.Context()).First(&task, id).Error; err != nil {
		Error(w, http.StatusNotFound, 40400, "任务不存在")
		return
	}
	if err := h.db.WithContext(r.Context()).Delete(&model.AutoPublishTask{}, id).Error; err != nil {
		Error(w, http.StatusInternalServerError, 50000, "删除失败")
		return
	}
	// §59.671 审计73 V-01：写操作审计。
	auditLog(r, "auto_publish", "delete", "task", fmt.Sprintf("%d", id), task.Name, "success")
	Success(w, map[string]interface{}{"message": "已删除（历史记录保留）"})
}

// handleListRecords 记录列表（分页+status 筛选+task 筛选——记录页数据源）。
func (h *AutoPublishHandler) handleListRecords(w http.ResponseWriter, r *http.Request) {
	page, pageSize := parsePaginationWith(r, 50, 100, 10000)
	q := h.db.WithContext(r.Context()).Model(&model.AutoPublishRecord{})
	if status := r.URL.Query().Get("status"); status != "" {
		q = q.Where("status = ?", status)
	}
	if taskID := r.URL.Query().Get("task_id"); taskID != "" {
		if tid, err := strconv.ParseUint(taskID, 10, 64); err == nil && tid > 0 {
			q = q.Where("task_id = ?", uint(tid))
		}
	}
	var total int64
	if err := q.Count(&total).Error; err != nil {
		Error(w, http.StatusInternalServerError, 50000, "查询失败")
		return
	}
	var records []model.AutoPublishRecord
	if err := q.Order("updated_at DESC").
		Limit(pageSize).Offset((page - 1) * pageSize).
		Find(&records).Error; err != nil {
		Error(w, http.StatusInternalServerError, 50000, "查询失败")
		return
	}
	// 任务名联查（悬空 task_id 显示「已删除任务」——§59.251 容忍形态）。
	taskNames := map[uint]string{}
	seen := map[uint]bool{}
	for _, rec := range records {
		if !seen[rec.TaskID] {
			seen[rec.TaskID] = true
			var t model.AutoPublishTask
			if err := h.db.WithContext(r.Context()).Select("name").First(&t, rec.TaskID).Error; err == nil {
				taskNames[rec.TaskID] = t.Name
			} else {
				taskNames[rec.TaskID] = fmt.Sprintf("已删除任务 #%d", rec.TaskID)
			}
		}
	}
	type recordWithTask struct {
		model.AutoPublishRecord
		TaskName string `json:"task_name"`
	}
	out := make([]recordWithTask, 0, len(records))
	for _, rec := range records {
		out = append(out, recordWithTask{AutoPublishRecord: rec, TaskName: taskNames[rec.TaskID]})
	}
	Success(w, map[string]interface{}{"items": out, "total": total})
}

// handleRetryRecord 重试（定案 7：人工幂等再执行——failed/pending_human/
// done 行重置 waiting_artifacts→worker 复查轮接手重走链〔预判层幂等只补
// 没做完的〕）。
func (h *AutoPublishHandler) handleRetryRecord(w http.ResponseWriter, r *http.Request, id uint) {
	var rec model.AutoPublishRecord
	if err := h.db.WithContext(r.Context()).First(&rec, id).Error; err != nil {
		Error(w, http.StatusNotFound, 40400, "记录不存在")
		return
	}
	switch rec.Status {
	case "failed", "pending_human", "done", "skipped":
		// 可重试态：重置 waiting→复查轮重新分流（获取幂等/盖章幂等/预判
		// 幂等——整簇重走零副作用）。
	default:
		Error(w, http.StatusBadRequest, 40009, fmt.Sprintf("当前状态 %s 无需重试", rec.Status))
		return
	}
	// §59.671 审计73 V-01：重试审计（谁触发+旧状态）。旧状态须在 Updates 前
	// 捕获（GORM Model(&rec).Updates 原地改写字段——之后读为突变后值）。
	oldStatus := rec.Status
	if err := h.db.WithContext(r.Context()).Model(&rec).
		Updates(map[string]interface{}{
			"status": "waiting_artifacts",
			// §59.689：人工重试=新周期——清零双计数（retry_count+waiting_rounds：
			// 人工介入后自动额度重新起算·瞬态自愈额度同步重置。用户意志
			// 覆盖策略：人工重试不套站级过滤〔浓度升了/换账号了用户自判〕）。
			"retry_count":    0,
			"waiting_rounds": 0,
			"updated_at":     time.Now(),
		}).Error; err != nil {
		Error(w, http.StatusInternalServerError, 50000, "重试失败")
		return
	}
	auditLog(r, "auto_publish", "retry", "record", fmt.Sprintf("%d", id),
		fmt.Sprintf("status %s→waiting_artifacts（双计数清零 retry=%d rounds=%d）",
			oldStatus, rec.RetryCount, rec.WaitingRounds), "success")
	Success(w, map[string]interface{}{"message": "已重置·worker 复查轮将重新处理"})
}
