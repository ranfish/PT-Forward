package api

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"time"

	auditpkg "github.com/ranfish/pt-forward/internal/audit"
	"github.com/ranfish/pt-forward/internal/model"
	"github.com/ranfish/pt-forward/internal/scheduler"
	"go.uber.org/zap"
	"gorm.io/gorm"
)

type SchedulerHandler struct {
	registry *scheduler.Registry
	db       *gorm.DB
	logger   *zap.Logger
}

func NewSchedulerHandler(registry *scheduler.Registry, db *gorm.DB, logger *zap.Logger) *SchedulerHandler {
	return &SchedulerHandler{registry: registry, db: db, logger: logger}
}

func (h *SchedulerHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	path := r.URL.Path
	trimmed := strings.TrimRight(path, "/")

	switch {
	case r.Method == http.MethodGet && strings.HasSuffix(trimmed, "/scheduler/tasks"):
		h.handleList(w, r)
	case r.Method == http.MethodGet && strings.Contains(trimmed, "/scheduler/tasks/"):
		name := h.extractTaskName(trimmed, "/scheduler/tasks/")
		h.handleGet(w, r, name)
	case r.Method == http.MethodPost && strings.Contains(trimmed, "/pause"):
		name := h.extractTaskName(trimmed, "/scheduler/tasks/")
		name = strings.TrimSuffix(name, "/pause")
		h.handlePause(w, r, name)
	case r.Method == http.MethodPost && strings.Contains(trimmed, "/resume"):
		name := h.extractTaskName(trimmed, "/scheduler/tasks/")
		name = strings.TrimSuffix(name, "/resume")
		h.handleResume(w, r, name)
	case r.Method == http.MethodPost && strings.Contains(trimmed, "/trigger"):
		name := h.extractTaskName(trimmed, "/scheduler/tasks/")
		name = strings.TrimSuffix(name, "/trigger")
		h.handleTrigger(w, r, name)
	case r.Method == http.MethodPut && strings.Contains(trimmed, "/schedule"):
		name := h.extractTaskName(trimmed, "/scheduler/tasks/")
		name = strings.TrimSuffix(name, "/schedule")
		h.handleReschedule(w, r, name)
	default:
		Error(w, http.StatusNotFound, 40400, "接口不存在")
	}
}

func (h *SchedulerHandler) handleList(w http.ResponseWriter, r *http.Request) {
	tasks := h.registry.List()
	Success(w, map[string]interface{}{
		"items": tasks,
		"total": len(tasks),
	})
}

func (h *SchedulerHandler) handleGet(w http.ResponseWriter, r *http.Request, name string) {
	if name == "" {
		Error(w, http.StatusBadRequest, 40001, "任务名称不能为空")
		return
	}
	task, err := h.registry.Get(name)
	if err != nil {
		Error(w, http.StatusNotFound, 40400, err.Error())
		return
	}
	Success(w, task)
}

func (h *SchedulerHandler) handlePause(w http.ResponseWriter, r *http.Request, name string) {
	if name == "" {
		Error(w, http.StatusBadRequest, 40001, "任务名称不能为空")
		return
	}
	if err := h.registry.Pause(name); err != nil {
		Error(w, http.StatusNotFound, 40400, err.Error())
		return
	}
	// §59.658 审计66 V-01: 调度管理操作审计（原零落库——谁在何时
	// 暂停/触发/改频不可追溯）
	auditpkg.Log("user", "scheduler", "task_pause", "task", name, "", "success")
	Success(w, map[string]interface{}{"paused": true, "name": name})
}

func (h *SchedulerHandler) handleResume(w http.ResponseWriter, r *http.Request, name string) {
	if name == "" {
		Error(w, http.StatusBadRequest, 40001, "任务名称不能为空")
		return
	}
	if err := h.registry.Resume(name); err != nil {
		Error(w, http.StatusNotFound, 40400, err.Error())
		return
	}
	// §59.658 审计66 V-01
	auditpkg.Log("user", "scheduler", "task_resume", "task", name, "", "success")
	Success(w, map[string]interface{}{"resumed": true, "name": name})
}

func (h *SchedulerHandler) handleTrigger(w http.ResponseWriter, r *http.Request, name string) {
	if name == "" {
		Error(w, http.StatusBadRequest, 40001, "任务名称不能为空")
		return
	}
	// §59.658 审计66 V-02: Trigger 同步执行语义（同步等任务完成才返回
	// ——慢任务占用请求连接是已知设计·审计评估结论：不加统一超时
	// 〔任务时长差异大·一刀切超时反伤长任务〕·审计携带耗时可观测）
	start := time.Now()
	if err := h.registry.Trigger(r.Context(), name); err != nil {
		auditpkg.Log("user", "scheduler", "task_trigger", "task", name,
			fmt.Sprintf(`{"cost_ms":%d}`, time.Since(start).Milliseconds()), "fail")
		Error(w, http.StatusBadRequest, 40002, err.Error())
		return
	}
	// §59.658 审计66 V-01: 审计含耗时（V-02 同步语义的可观测面）
	auditpkg.Log("user", "scheduler", "task_trigger", "task", name,
		fmt.Sprintf(`{"cost_ms":%d}`, time.Since(start).Milliseconds()), "success")
	Success(w, map[string]interface{}{"triggered": true, "name": name})
}

func (h *SchedulerHandler) handleReschedule(w http.ResponseWriter, r *http.Request, name string) {
	if name == "" {
		Error(w, http.StatusBadRequest, 40001, "任务名称不能为空")
		return
	}
	var req struct {
		Schedule string `json:"schedule"`
	}
	if !decodeJSONBody(w, r, &req) {
		return
	}
	if req.Schedule == "" {
		Error(w, http.StatusBadRequest, 40001, "cron 表达式不能为空")
		return
	}
	// §59.658 审计66 V-04: 旧值留痕（审计可追前后状态——原只存新值）
	oldSchedule := ""
	if entry, gerr := h.registry.Get(name); gerr == nil {
		oldSchedule = entry.Schedule
	}
	if err := h.registry.Reschedule(name, req.Schedule); err != nil {
		code := http.StatusBadRequest
		if strings.Contains(err.Error(), "not found") {
			code = http.StatusNotFound
		}
		Error(w, code, 40003, err.Error())
		return
	}
	// §59.658 审计66 V-03: 回显实际生效 schedule（normalize 后值——
	// 原回显用户原始输入·宽松补全改写不可见）
	effective := req.Schedule
	if entry, gerr := h.registry.Get(name); gerr == nil {
		effective = entry.Schedule
	}
	if h.db != nil {
		if err := h.db.WithContext(r.Context()).Save(&model.SchedulerTaskOverride{
			Name: name,
			// §59.759 附三: override 存 display 5 位形态（原存用户原始输入
			// 5/6 位混杂；启动 ApplySchedulerOverrides 读回走 normalize 兼容）
			Schedule: effective,
		}).Error; err != nil {
			h.logger.Warn("failed to persist schedule override", zap.String("name", name), zap.Error(err))
		}
	}
	// §59.658 审计66 V-01: 审计含旧/新值（V-04 建议方向）
	auditpkg.Log("user", "scheduler", "task_reschedule", "task", name,
		fmt.Sprintf(`{"old":%q,"new":%q,"effective":%q}`, oldSchedule, req.Schedule, effective), "success")
	Success(w, map[string]interface{}{"rescheduled": true, "name": name, "schedule": effective})
}

func ApplySchedulerOverrides(ctx context.Context, db *gorm.DB, registry *scheduler.Registry, logger *zap.Logger) {
	var overrides []model.SchedulerTaskOverride
	if err := db.WithContext(ctx).Find(&overrides).Error; err != nil {
		logger.Warn("failed to load scheduler overrides", zap.Error(err))
		return
	}
	for _, o := range overrides {
		if err := registry.Reschedule(o.Name, o.Schedule); err != nil {
			// §59.658 审计66 V-04: 错误分类——「任务不存在（历史残留
			// override·删除即净）」与「表达式非法（须修正）」两种处置
			// 路径分清（原统一 Warn 排障不可辨）
			reason := "表达式非法"
			if strings.Contains(err.Error(), "not found") {
				reason = "任务不存在（历史残留 override·可删除该行清理）"
			}
			logger.Warn("failed to apply schedule override",
				zap.String("name", o.Name),
				zap.String("schedule", o.Schedule),
				zap.String("reason", reason),
				zap.Error(err))
			continue
		}
		logger.Info("applied schedule override",
			zap.String("name", o.Name),
			zap.String("schedule", o.Schedule))
	}
}

func (h *SchedulerHandler) extractTaskName(trimmed, prefix string) string {
	idx := strings.Index(trimmed, prefix)
	if idx < 0 {
		return ""
	}
	return trimmed[idx+len(prefix):]
}
