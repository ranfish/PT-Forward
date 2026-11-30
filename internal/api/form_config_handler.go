// Package api 站点发布配置中心 handler（§59.147 切片 3：HTML 上传半自动）。
package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"go.uber.org/zap"
	"gorm.io/gorm"

	"github.com/ranfish/pt-forward/internal/model"
	"github.com/ranfish/pt-forward/internal/publish"
	sitepkg "github.com/ranfish/pt-forward/internal/site"
)

// FormConfigHandler 配置中心端点。
type FormConfigHandler struct {
	db *gorm.DB
}

// NewFormConfigHandler 创建 handler。
func NewFormConfigHandler(db *gorm.DB) *FormConfigHandler {
	return &FormConfigHandler{db: db}
}

// ServeHTTP /publish/form-config/{get|parse|apply}
func (h *FormConfigHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	path := r.URL.Path
	switch {
	case strings.HasSuffix(path, "/publish/form-config/get") && r.Method == http.MethodGet:
		h.handleGet(w, r)
	case strings.HasSuffix(path, "/publish/form-config/targets") && r.Method == http.MethodGet:
		h.handleTargets(w, r)
	case strings.HasSuffix(path, "/publish/form-config/parse") && r.Method == http.MethodPost:
		h.handleParse(w, r)
	case strings.HasSuffix(path, "/publish/form-config/apply") && r.Method == http.MethodPost:
		h.handleApply(w, r)
	case strings.HasSuffix(path, "/publish/form-config/set-anonymous") && r.Method == http.MethodPost:
		h.handleSetAnonymous(w, r)
	case strings.HasSuffix(path, "/publish/form-config/set-offer") && r.Method == http.MethodPost:
		h.handleSetOffer(w, r)
	default:
		// §59.607 F-01: 裸信封统一——原 {"error":"not found"}（前端拦截器读
		// message 键·裸 error 键被吞成 axios 通用文案）
		Error(w, http.StatusNotFound, 40400, "not found")
	}
}

// handleGet GET ?site_name= → 当前配置
func (h *FormConfigHandler) handleGet(w http.ResponseWriter, r *http.Request) {
	siteName := r.URL.Query().Get("site_name")
	if siteName == "" {
		// §59.607 F-01: 裸信封统一
		Error(w, http.StatusBadRequest, 40001, "site_name 必填")
		return
	}
	site, err := h.loadSite(r.Context(), siteName)
	if err != nil {
		// §59.607 案A: 404 稳定文案（原裸信封 err.Error()——GORM record not
		// found 等内部细节不外泄·原始 err 只入服务端日志）
		zap.L().Error("form config load site failed", zap.String("op", "form_config_get"), zap.String("site", siteName), zap.Error(err))
		Error(w, http.StatusNotFound, 40401, "站点不存在，请查看服务端日志")
		return
	}
	Success(w, map[string]any{
		"site_name": site.Name,
		"config":    model.ParseFormConfig(site.PublishFormConfig),
	})
}

// handleParse POST {site_name, html} → {draft, merged, diffs}
// HTML 即弃：内存解析，不落库不写日志（L2 敏感信息——表单含 auth/token）。
func (h *FormConfigHandler) handleParse(w http.ResponseWriter, r *http.Request) {
	// §59.157 回归审核：body 上限 5MB（真实发布页 ~50KB，100 倍余量——防误传打爆内存）
	r.Body = http.MaxBytesReader(w, r.Body, 5<<20)
	var req struct {
		SiteName string `json:"site_name"`
		HTML     string `json:"html"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.SiteName == "" || req.HTML == "" {
		// §59.607 F-01: 裸信封统一
		Error(w, http.StatusBadRequest, 40001, "site_name 与 html 必填")
		return
	}
	site, err := h.loadSite(r.Context(), req.SiteName)
	if err != nil {
		// §59.607 案A: 404 稳定文案。HTML 即弃敏感输入——日志只记站点名
		// 与 err·绝不记 body/HTML（表单可能含 auth/token）
		zap.L().Error("form config load site failed", zap.String("op", "form_config_parse"), zap.String("site", req.SiteName), zap.Error(err))
		Error(w, http.StatusNotFound, 40401, "站点不存在，请查看服务端日志")
		return
	}
	current := model.ParseFormConfig(site.PublishFormConfig)
	currentFields := map[string]string{}
	if current != nil {
		currentFields = current.FormFields
	}
	draft := publish.ParsePublishFormHTML(req.HTML, currentFields)
	if draft == nil {
		// §59.607 F-01: 裸信封统一（固定文案——原裸信封被拦截器吞成 axios
		// 通用文案·§59.270 422 静默问题的机制根源·统一后恢复显示）
		Error(w, http.StatusUnprocessableEntity, 40001, "HTML 无可识别发布表单（select/tags checkbox 均未命中）")
		return
	}
	merged, diffs := publish.MergeDraftWithCurrent(model.ParseFormConfig(site.PublishFormConfig), draft)
	Success(w, map[string]any{
		"site_name": site.Name,
		"draft":     draft,
		"merged":    merged,
		"diffs":     diffs,
	})
}

// handleApply POST {site_name, config, note} → 落库 + 审计（diff 确认是唯一写入路径）。
func (h *FormConfigHandler) handleApply(w http.ResponseWriter, r *http.Request) {
	var req struct {
		SiteName string                   `json:"site_name"`
		Config   *model.PublishFormConfig `json:"config"`
		Note     string                   `json:"note"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.SiteName == "" || req.Config == nil {
		// §59.607 F-01: 裸信封统一
		Error(w, http.StatusBadRequest, 40001, "site_name 与 config 必填")
		return
	}
	site, err := h.loadSite(r.Context(), req.SiteName)
	if err != nil {
		// §59.607 案A: 404 稳定文案
		zap.L().Error("form config load site failed", zap.String("op", "form_config_apply"), zap.String("site", req.SiteName), zap.Error(err))
		Error(w, http.StatusNotFound, 40401, "站点不存在，请查看服务端日志")
		return
	}
	// §59.318 D7: 发布适配门槛——未适配站不允许启用发布配置（保存草稿不拦，
	// 拦 enabled=true——适配放开时已配好的草稿一键启用）
	if req.Config.Enabled && !sitepkg.IsPublishSupported(site.Domain) {
		// §59.607 F-01: 裸信封统一（固定文案——原被拦截器吞·恢复显示）
		Error(w, http.StatusForbidden, 40300, "站点未适配发布，无法启用发布配置")
		return
	}
	prev := site.PublishFormConfig
	if err := h.db.WithContext(r.Context()).Model(&model.Site{}).
		Where("id = ?", site.ID).
		Update("publish_form_config", req.Config.Serialize()).Error; err != nil {
		// §59.607 案A: 500 稳定文案（原裸信封 err.Error()——SQL 细节不外泄）
		zap.L().Error("form config apply save failed", zap.String("op", "form_config_apply"), zap.String("site", req.SiteName), zap.Error(err))
		Error(w, http.StatusInternalServerError, 50001, "保存失败，请查看服务端日志")
		return
	}
	// §59.318 D3: is_target 冗余列同步（form_config.enabled 的两个写点之一——
	// 另一写点 site_handler handleUpdate 的 isTarget 翻译）
	_ = h.db.WithContext(context.Background()).Model(&model.Site{}).
		Where("id = ?", site.ID).
		Update("is_target", req.Config.Enabled).Error //nolint:errcheck // 冗余列同步失败不阻断配置保存——两写点语义由 D3 单真相兜底
	// L4 配置审计：变更写 operation_audit_logs（回滚=重上传 HTML 重 diff，不做版本管理）
	audit, _ := json.Marshal(map[string]any{
		"site": site.Name, "note": req.Note,
		"domains":  len(req.Config.FormFields),
		"prev_len": len(prev), "new_len": len(req.Config.Serialize()),
	})
	h.db.WithContext(context.Background()).Create(&model.OperationAuditLog{
		Actor: "user", Module: "publish", Action: "form_config_apply",
		TargetType: "site", TargetID: site.Name,
		Detail:    string(audit),
		CreatedAt: time.Now(),
	})
	Success(w, map[string]any{"ok": true})
}

func (h *FormConfigHandler) loadSite(ctx context.Context, name string) (*model.Site, error) {
	var site model.Site
	if err := h.db.WithContext(ctx).Where("name = ?", name).First(&site).Error; err != nil {
		return nil, err
	}
	return &site, nil
}

// handleTargets §59.156 切片 3.5: 可发布目标站列表（publish_form_config enabled 的站）。
// 选站发布入口数据源——只回名字+预检能力，轻量。
func (h *FormConfigHandler) handleTargets(w http.ResponseWriter, r *http.Request) {
	var sites []model.Site
	if err := h.db.WithContext(r.Context()).Find(&sites).Error; err != nil {
		// §59.607 案A: 500 稳定文案（原 err.Error()——SQL 细节不外泄）
		zap.L().Error("form config list targets failed", zap.String("op", "form_config_targets"), zap.Error(err))
		Error(w, http.StatusInternalServerError, 500, "查询站点列表失败，请查看服务端日志")
		return
	}
	type target struct {
		Name        string `json:"name"`
		HasPreAudit bool   `json:"has_pre_audit"`
	}
	out := make([]target, 0, 8)
	for _, s := range sites {
		cfg := model.ParseFormConfig(s.PublishFormConfig)
		if cfg == nil || !cfg.Enabled {
			continue
		}
		out = append(out, target{Name: s.Name, HasPreAudit: cfg.PreAuditURL != ""})
	}
	Success(w, out)
}

// handleSetAnonymous §59.159: 匿名发布站点默认开关（即时保存+审计——独立小端点：
// 非 HTML 来源配置项，不走 diff 确认流）。
func (h *FormConfigHandler) handleSetAnonymous(w http.ResponseWriter, r *http.Request) {
	var req struct {
		SiteName  string `json:"site_name"`
		Anonymous bool   `json:"anonymous"`
	}
	if !decodeJSONBody(w, r, &req) {
		return
	}
	if req.SiteName == "" {
		Error(w, http.StatusBadRequest, 40001, "site_name 必填")
		return
	}
	site, err := h.loadSite(r.Context(), req.SiteName)
	if err != nil {
		// §59.607 案A: 404 稳定文案
		zap.L().Error("form config load site failed", zap.String("op", "form_config_set_anonymous"), zap.String("site", req.SiteName), zap.Error(err))
		Error(w, http.StatusNotFound, 40401, "站点不存在，请查看服务端日志")
		return
	}
	cfg := model.ParseFormConfig(site.PublishFormConfig)
	if cfg == nil {
		Error(w, http.StatusBadRequest, 40002, "站点未配置发布表单——先完成 HTML 接入")
		return
	}
	// §59.422 附三：开启但站点无 uplver 字段映射——保存意向+warning（对齐
	// set-offer 模式；executor/adapter 消费点走 form_fields["uplver"]，无映射不生效）
	warn := ""
	if req.Anonymous {
		if _, ok := cfg.FormFields[model.FieldDomainUplver]; !ok {
			warn = "站点无匿名发布字段映射（uplver）——开关已保存，字段映射补齐后生效"
		}
	}
	cfg.Anonymous = req.Anonymous
	if err := h.db.WithContext(r.Context()).Model(&model.Site{}).
		Where("id = ?", site.ID).
		Update("publish_form_config", cfg.Serialize()).Error; err != nil {
		// §59.607 案A: 500 稳定文案
		zap.L().Error("form config anonymous save failed", zap.String("op", "form_config_set_anonymous"), zap.String("site", req.SiteName), zap.Error(err))
		Error(w, http.StatusInternalServerError, 50001, "保存失败，请查看服务端日志")
		return
	}
	h.db.WithContext(context.Background()).Create(&model.OperationAuditLog{
		Actor: "user", Module: "publish", Action: "form_config_anonymous",
		TargetType: "site", TargetID: site.Name,
		Detail:    fmt.Sprintf(`{"anonymous":%v}`, req.Anonymous),
		CreatedAt: time.Now(),
	})
	Success(w, map[string]any{"ok": true, "warning": warn})
}

// handleSetOffer §59.421: 候选发布站点默认开关（即时保存+审计——独立小端点：
// 非 HTML 来源配置项，不走 diff 确认流；照抄 setAnonymous 模式）。
// 语义：勾选=该站发布提交时勾选站方候选 checkbox（优堡 asoffer/家园
// offers——字段名走 form_fields["offer"] 映射）；默认不勾=直接发布。
func (h *FormConfigHandler) handleSetOffer(w http.ResponseWriter, r *http.Request) {
	var req struct {
		SiteName string `json:"site_name"`
		Offer    bool   `json:"offer"`
	}
	if !decodeJSONBody(w, r, &req) {
		return
	}
	if req.SiteName == "" {
		Error(w, http.StatusBadRequest, 40001, "site_name 必填")
		return
	}
	site, err := h.loadSite(r.Context(), req.SiteName)
	if err != nil {
		// §59.607 案A: 404 稳定文案
		zap.L().Error("form config load site failed", zap.String("op", "form_config_set_offer"), zap.String("site", req.SiteName), zap.Error(err))
		Error(w, http.StatusNotFound, 40401, "站点不存在，请查看服务端日志")
		return
	}
	cfg := model.ParseFormConfig(site.PublishFormConfig)
	if cfg == nil {
		Error(w, http.StatusBadRequest, 40002, "站点未配置发布表单——先完成 HTML 接入")
		return
	}
	cfg.Offer = req.Offer
	if err := h.db.WithContext(r.Context()).Model(&model.Site{}).
		Where("id = ?", site.ID).
		Update("publish_form_config", cfg.Serialize()).Error; err != nil {
		// §59.607 案A: 500 稳定文案（原 "保存失败: "+err.Error()——拼接细节不外泄）
		zap.L().Error("form config offer save failed", zap.String("op", "form_config_set_offer"), zap.String("site", req.SiteName), zap.Error(err))
		Error(w, http.StatusInternalServerError, 50001, "保存失败，请查看服务端日志")
		return
	}
	warn := ""
	if req.Offer {
		if _, ok := cfg.FormFields[model.FieldDomainOffer]; !ok {
			// 开启但站点无 offer 字段映射——保存意向，配置补映射后生效
			warn = "站点无候选发布字段映射（offers/asoffer）——开关已保存，字段映射补齐后生效"
		}
	}
	h.db.WithContext(context.Background()).Create(&model.OperationAuditLog{
		Actor: "user", Module: "publish", Action: "form_config_offer",
		TargetType: "site", TargetID: site.Name,
		Detail:    fmt.Sprintf(`{"offer":%v}`, req.Offer),
		CreatedAt: time.Now(),
	})
	Success(w, map[string]any{"ok": true, "warning": warn})
}
