package api

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"go.uber.org/zap"
	"gorm.io/gorm"

	"github.com/ranfish/pt-forward/internal/compliance"
	"github.com/ranfish/pt-forward/internal/model"
)

type ComplianceHandler struct {
	db      *gorm.DB
	logger  *zap.Logger
	checker *compliance.Checker
}

func NewComplianceHandler(db *gorm.DB, logger *zap.Logger) *ComplianceHandler {
	return &ComplianceHandler{db: db, logger: logger}
}

func (h *ComplianceHandler) SetChecker(c *compliance.Checker) { h.checker = c }

func (h *ComplianceHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if strings.HasSuffix(r.URL.Path, "/compliance/test") {
		if r.Method == http.MethodPost {
			h.handleTest(w, r)
		} else {
			Error(w, http.StatusMethodNotAllowed, 40500, "method not allowed")
		}
		return
	}
	switch r.Method {
	case http.MethodGet:
		h.handleList(w, r)
	case http.MethodPost:
		h.handleCreate(w, r)
	case http.MethodDelete:
		h.handleDelete(w, r)
	case http.MethodOptions:
		w.WriteHeader(http.StatusNoContent)
	default:
		Error(w, http.StatusMethodNotAllowed, 40500, "method not allowed")
	}
}

func (h *ComplianceHandler) handleList(w http.ResponseWriter, r *http.Request) {
	var rules []model.ComplianceRule
	if err := h.db.WithContext(r.Context()).Order("rule_type, source DESC, created_at").Find(&rules).Error; err != nil {
		h.logger.Error("list compliance rules", zap.Error(err))
		Error(w, http.StatusInternalServerError, 50000, "db error")
		return
	}
	Success(w, map[string]interface{}{"items": rules, "total": len(rules)})
}

type createComplianceRuleReq struct {
	RuleType string `json:"rule_type"`
	Pattern  string `json:"pattern"`
	Scope    string `json:"scope"`
}

func (h *ComplianceHandler) handleCreate(w http.ResponseWriter, r *http.Request) {
	var req createComplianceRuleReq
	if !decodeJSONBody(w, r, &req) {
		return
	}
	req.RuleType = strings.TrimSpace(req.RuleType)
	req.Pattern = strings.TrimSpace(req.Pattern)
	if req.RuleType == "" || req.Pattern == "" {
		Error(w, http.StatusBadRequest, 40001, "rule_type and pattern are required")
		return
	}
	switch req.RuleType {
	case model.RuleTypeAdult, model.RuleTypeForbiddenKeyword, model.RuleTypeForbiddenGroup:
	default:
		Error(w, http.StatusBadRequest, 40001, "invalid rule_type")
		return
	}
	if req.Scope == "" {
		req.Scope = model.ScopeShare
	}
	switch req.Scope {
	// §59.606 案B: 白名单收窄去 ScopeDownload——download 档写入侧关门
	// （检查侧 scopeMatch 恒不匹配·配了静默失效；用户裁决不需要该护栏·
	// 下载偏好正确归属=RSS 过滤器）。model 枚举保留·DB 值域不动·
	// 恢复支持时此处加回即可。
	case model.ScopeAll, model.ScopePublish, model.ScopeReseed, model.ScopeShare:
	default:
		Error(w, http.StatusBadRequest, 40001, "invalid scope")
		return
	}
	// §59.662 审计70 V-04: pattern 边界（原仅 TrimSpace 非空——超长串
	// 落库污染规则集·checker 逐行 Contains 匹配面被放大）。checker 是
	// substring 语义〔非 regex·无需编译校验〕·长度上限 200。
	if len(req.Pattern) > 200 {
		Error(w, http.StatusBadRequest, 40001, "pattern 过长（≤200 字符·关键词语义无需超长串）")
		return
	}

	rule := model.ComplianceRule{
		RuleType: req.RuleType,
		Pattern:  req.Pattern,
		Scope:    req.Scope,
		Source:   "user",
	}
	if err := h.db.WithContext(r.Context()).Create(&rule).Error; err != nil {
		if strings.Contains(err.Error(), "UNIQUE") {
			Error(w, http.StatusConflict, 40900, "rule already exists")
			return
		}
		h.logger.Error("create compliance rule", zap.Error(err))
		Error(w, http.StatusInternalServerError, 50000, "db error")
		return
	}
	if h.checker != nil {
		h.checker.InvalidateCache()
	}
	// §59.662 审计70 V-02: 规则创建审计（合规规则集直接改变检查行为）
	auditLog(r, "compliance", "rule_create", "rule", strconv.FormatUint(uint64(rule.ID), 10),
		fmt.Sprintf(`{"rule_type":%q,"scope":%q}`, req.RuleType, req.Scope), "success")
	Success(w, rule)
}

func (h *ComplianceHandler) handleDelete(w http.ResponseWriter, r *http.Request) {
	idStr := strings.TrimPrefix(r.URL.Path, "/api/v1/compliance/rules/")
	idStr = strings.TrimSuffix(idStr, "/")
	if idStr == "" {
		Error(w, http.StatusBadRequest, 40001, "id required")
		return
	}
	var id uint
	parsed, err := strconv.ParseUint(idStr, 10, 64)
	if err != nil || parsed == 0 {
		Error(w, http.StatusBadRequest, 40001, "invalid id")
		return
	}
	id = uint(parsed)

	var rule model.ComplianceRule
	if err := h.db.WithContext(r.Context()).First(&rule, id).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			Error(w, http.StatusNotFound, 40400, "rule not found")
			return
		}
		h.logger.Error("find compliance rule", zap.Error(err))
		Error(w, http.StatusInternalServerError, 50000, "db error")
		return
	}
	if rule.Source == "builtin" {
		Error(w, http.StatusForbidden, 40300, "builtin rule cannot be deleted")
		return
	}
	if err := h.db.WithContext(r.Context()).Delete(&rule).Error; err != nil {
		h.logger.Error("delete compliance rule", zap.Error(err))
		Error(w, http.StatusInternalServerError, 50000, "db error")
		return
	}
	if h.checker != nil {
		h.checker.InvalidateCache()
	}
	// §59.662 审计70 V-02: 规则删除审计
	auditLog(r, "compliance", "rule_delete", "rule", strconv.FormatUint(uint64(id), 10),
		fmt.Sprintf(`{"rule_type":%q}`, rule.RuleType), "success")
	Success(w, map[string]interface{}{"deleted": id})
}

// handleTest §56.40: 规则测试 — 输入标题/副标题/场景，返回命中结果。
func (h *ComplianceHandler) handleTest(w http.ResponseWriter, r *http.Request) {
	if h.checker == nil {
		Error(w, http.StatusInternalServerError, 50000, "checker not initialized")
		return
	}
	var req struct {
		Title    string `json:"title"`
		Subtitle string `json:"subtitle"`
		Scope    string `json:"scope"`
	}
	if !decodeJSONBody(w, r, &req) {
		return
	}
	if req.Title == "" && req.Subtitle == "" {
		Error(w, http.StatusBadRequest, 40001, "title or subtitle required")
		return
	}

	var scope compliance.CheckScope
	switch req.Scope {
	case "publish":
		scope = compliance.ScopePublish
	case "reseed":
		scope = compliance.ScopeReseed
	case "download":
		// §59.606 案B: download 档已收窄——原落 default 被当 share 测试
		// （语义误导：测 download 实际测的是 share）。显式拒绝诚实化口径。
		Error(w, http.StatusBadRequest, 40001, "scope download is not supported")
		return
	default:
		scope = compliance.ScopeShare
	}

	result := h.checker.CheckWithScope(r.Context(), req.Title, req.Subtitle, scope)
	Success(w, result)
}
