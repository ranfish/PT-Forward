package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"go.uber.org/zap"
	"gorm.io/gorm"

	"github.com/ranfish/pt-forward/internal/download"
	"github.com/ranfish/pt-forward/internal/model"
)

// RuleTaskHandler §59.655 刀1：下载规则任务 CRUD（1:N 任务级绑定）。
//
// 防呆（创建/更新时校验）：
//  ① client 存在性（Where id = uid——§59.251 clients 表查询铁律）
//  ② 任务 role 匹配下载器 role（MatchClientRuleTask：seeding 客户端
//     只能建 seeding 任务·其余只能建 download 任务）
//  ③ name 非空 + UNIQUE(client_uid, name)
type RuleTaskHandler struct {
	db     *gorm.DB
	logger *zap.Logger
}

func NewRuleTaskHandler(db *gorm.DB, logger *zap.Logger) *RuleTaskHandler {
	return &RuleTaskHandler{db: db, logger: logger}
}

func (h *RuleTaskHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	base := "/api/v1/rule-tasks"
	path := strings.TrimPrefix(r.URL.Path, base)
	path = strings.Trim(path, "/")

	switch {
	case path == "" && r.Method == http.MethodGet:
		h.handleList(w, r)
	case path == "" && r.Method == http.MethodPost:
		h.handleCreate(w, r)
	case path != "":
		id, err := strconv.ParseUint(path, 10, 64)
		if err != nil || id == 0 {
			Error(w, http.StatusBadRequest, 40001, "无效任务 ID")
			return
		}
		switch r.Method {
		case http.MethodPut:
			h.handleUpdate(w, r, uint(id))
		case http.MethodDelete:
			h.handleDelete(w, r, uint(id))
		case http.MethodGet:
			h.handleGet(w, r, uint(id))
		default:
			Error(w, http.StatusMethodNotAllowed, 40501, "方法不支持")
		}
	default:
		Error(w, http.StatusNotFound, 40401, "路径不存在")
	}
}

func (h *RuleTaskHandler) handleList(w http.ResponseWriter, r *http.Request) {
	q := h.db.WithContext(r.Context()).Model(&model.RuleTask{})
	if role := r.URL.Query().Get("role"); role != "" {
		q = q.Where("role = ?", role)
	}
	if uidStr := r.URL.Query().Get("client_uid"); uidStr != "" {
		uid, err := strconv.ParseUint(uidStr, 10, 64)
		if err != nil {
			Error(w, http.StatusBadRequest, 40001, "无效 client_uid")
			return
		}
		q = q.Where("client_uid = ?", uint(uid))
	}
	var tasks []model.RuleTask
	if err := q.Order("id ASC").Find(&tasks).Error; err != nil {
		Error(w, http.StatusInternalServerError, 50001, "查询失败")
		return
	}
	Success(w, tasks)
}

func (h *RuleTaskHandler) handleGet(w http.ResponseWriter, r *http.Request, id uint) {
	var task model.RuleTask
	if err := h.db.WithContext(r.Context()).First(&task, id).Error; err != nil {
		Error(w, http.StatusNotFound, 40401, "任务不存在")
		return
	}
	Success(w, task)
}

func (h *RuleTaskHandler) handleCreate(w http.ResponseWriter, r *http.Request) {
	var req model.RuleTask
	if !decodeJSONBody(w, r, &req) {
		return
	}
	if err := h.validateTask(r, &req); err != nil {
		Error(w, http.StatusBadRequest, 40001, err.Error())
		return
	}
	if err := h.db.WithContext(r.Context()).Create(&req).Error; err != nil {
		if strings.Contains(err.Error(), "UNIQUE") {
			Error(w, http.StatusBadRequest, 40002, "同名任务已存在（同一下载器任务名唯一）")
			return
		}
		h.logger.Warn("rule-task create failed", zap.Error(err))
		Error(w, http.StatusInternalServerError, 50001, "创建失败")
		return
	}
	Success(w, req)
}

func (h *RuleTaskHandler) handleUpdate(w http.ResponseWriter, r *http.Request, id uint) {
	var existing model.RuleTask
	if err := h.db.WithContext(r.Context()).First(&existing, id).Error; err != nil {
		Error(w, http.StatusNotFound, 40401, "任务不存在")
		return
	}
	var req model.RuleTask
	if !decodeJSONBody(w, r, &req) {
		return
	}
	// 不变字段：归属（client/role）不可跨迁——防错绑
	req.ID = existing.ID
	req.ClientUID = existing.ClientUID
	req.Role = existing.Role
	if err := h.validateTask(r, &req); err != nil {
		Error(w, http.StatusBadRequest, 40001, err.Error())
		return
	}
	if err := h.db.WithContext(r.Context()).Model(&model.RuleTask{}).
		Where("id = ?", id).
		Updates(map[string]interface{}{
			"name":      req.Name,
			"rule_ids":  req.RuleIDs,
			"enabled":   req.Enabled,
			"eval_cron": req.EvalCron,
			"scope":     req.Scope,
			"save_path": req.SavePath,
		}).Error; err != nil {
		if strings.Contains(err.Error(), "UNIQUE") {
			// 改名撞唯一约束（Create 同款语义·防呆提示而非 500）
			Error(w, http.StatusBadRequest, 40002, "同名任务已存在（同一下载器任务名唯一）")
			return
		}
		h.logger.Warn("rule-task update failed", zap.Error(err))
		Error(w, http.StatusInternalServerError, 50001, "更新失败")
		return
	}
	var updated model.RuleTask
	_ = h.db.WithContext(r.Context()).First(&updated, id).Error
	Success(w, updated)
}

func (h *RuleTaskHandler) handleDelete(w http.ResponseWriter, r *http.Request, id uint) {
	res := h.db.WithContext(r.Context()).Delete(&model.RuleTask{}, id)
	if res.Error != nil {
		Error(w, http.StatusInternalServerError, 50001, "删除失败")
		return
	}
	if res.RowsAffected == 0 {
		Error(w, http.StatusNotFound, 40401, "任务不存在")
		return
	}
	Success(w, nil)
}

// validateTask 三查防呆：name 非空 / rule_ids JSON 合法 / client 存在 +
// role 匹配。
func (h *RuleTaskHandler) validateTask(r *http.Request, req *model.RuleTask) error {
	if strings.TrimSpace(req.Name) == "" {
		return fmt.Errorf("任务名不能为空")
	}
	if req.RuleIDs != "" {
		var ids []int
		if err := json.Unmarshal([]byte(req.RuleIDs), &ids); err != nil {
			return fmt.Errorf("rule_ids 必须是 JSON 数组（如 [3,7]）")
		}
		for _, id := range ids {
			if id <= 0 {
				return fmt.Errorf("rule_ids 含非法 ID（%d）", id)
			}
		}
	}
	if req.Role != model.RuleTaskRoleDownload && req.Role != model.RuleTaskRoleSeeding {
		req.Role = model.RuleTaskRoleDownload // 空值兜底
	}
	if req.Scope != "all" {
		req.Scope = "managed" // 空值兜底（默认保守）
	}
	// §59.657 审计65 V-02 同型顺修：EvalCron 写入口校验——无法解析形态
	// 在 evaluateDueTasks 静默落 30s 默认间隔（与配置行 MainDataCron
	// 同款 cronToInterval 方言·同款脚枪）；空值归默认（Update 路径写空
	// 串会绕过 model default 直落运行时兜底）。
	if req.EvalCron == "" {
		req.EvalCron = "*/30 * * * *"
	}
	if !download.ValidCron(req.EvalCron) {
		return fmt.Errorf("评估周期格式不合法（支持 */N 秒 / 0 */N 分 / 0 0 */N 时三形态）")
	}
	// client 存在性 + role 匹配（§59.251：按 UID 查 clients 必须 Where id）
	var client model.ClientConfig
	if err := h.db.WithContext(r.Context()).
		Where("id = ?", req.ClientUID).First(&client).Error; err != nil {
		return fmt.Errorf("下载器不存在（uid=%d）", req.ClientUID)
	}
	if !model.MatchClientRoleTask(req.Role, client.Role) {
		return fmt.Errorf("任务角色不匹配：下载器 %s 角色（%s）只能建 %s 任务",
			client.Name, client.Role, roleTaskOf(client.Role))
	}
	return nil
}

func roleTaskOf(clientRole string) string {
	if clientRole == "seeding" {
		return model.RuleTaskRoleSeeding
	}
	return model.RuleTaskRoleDownload
}
