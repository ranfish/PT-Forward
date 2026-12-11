package api

import (
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/ranfish/pt-forward/internal/middleware"
	"github.com/ranfish/pt-forward/internal/model"
	"go.uber.org/zap"
	"gorm.io/gorm"
)

type CloudFPHandler struct {
	db      *gorm.DB
	logger  *zap.Logger
	breaker func() bool
}

func NewCloudFPHandler(db *gorm.DB, logger *zap.Logger) *CloudFPHandler {
	return &CloudFPHandler{db: db, logger: logger}
}

func (h *CloudFPHandler) SetBreakerFn(fn func() bool) {
	h.breaker = fn
}

func (h *CloudFPHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	path := strings.TrimRight(r.URL.Path, "/")
	switch {
	case path == "/api/v1/cloud-fp/config":
		switch r.Method {
		case http.MethodGet:
			h.handleGetConfig(w, r)
		case http.MethodPut:
			h.handleUpdateConfig(w, r)
		default:
			methodNotAllowed(w)
		}
	case path == "/api/v1/cloud-fp/test":
		if r.Method == http.MethodPost {
			h.handleTest(w, r)
		} else {
			methodNotAllowed(w)
		}
	case path == "/api/v1/cloud-fp/status":
		if r.Method == http.MethodGet {
			h.handleStatus(w, r)
		} else {
			methodNotAllowed(w)
		}
	default:
		Error(w, http.StatusNotFound, 40400, "路径不存在")
	}
}

func (h *CloudFPHandler) handleGetConfig(w http.ResponseWriter, r *http.Request) {
	var cfg model.CloudFPConfig
	if err := h.db.WithContext(r.Context()).First(&cfg, 1).Error; err != nil {
		cfg = model.CloudFPConfig{ID: 1, RequestTimeoutSec: 10}
	}
	cfg.APIToken = maskCloudFPToken(cfg.APIToken)
	Success(w, cfg)
}

func (h *CloudFPHandler) handleUpdateConfig(w http.ResponseWriter, r *http.Request) {
	var input model.CloudFPConfig
	if !decodeJSONBody(w, r, &input) {
		return
	}
	// §59.676 审计78 V-03：BaseURL scheme 校验（76 定案 A 口径——
	// ValidateSafeURL=scheme+host 非空。私网放行：PT-IDX=用户自研自托管
	// 服务〔skill 实证 29 本机路径+用户级 systemd〕·localhost/内网是天然
	// 主流量形态——与 CookieCloud 双形态同款·按地址类别拦截必误伤）。
	if input.BaseURL != "" {
		if err := middleware.ValidateSafeURL(input.BaseURL); err != nil {
			Error(w, http.StatusBadRequest, 40013, "baseUrl 仅支持 http/https 且 host 非空")
			return
		}
	}
	input.ID = 1
	if input.RequestTimeoutSec <= 0 {
		input.RequestTimeoutSec = 10
	}
	// §59.676 审计78 V-02：token 变更标志须在 *** 保留解析【前】计算
	// （原在解析后——*** 保留形态下 input.APIToken 已被还原为旧真值·
	// 标志误判 true。变更语义=用户显式提交了非 *** 非空 token）。
	tokenChanged := input.APIToken != "" && input.APIToken != "***"
	if input.APIToken == "***" {
		var existing model.CloudFPConfig
		if err := h.db.WithContext(r.Context()).First(&existing, 1).Error; err == nil {
			input.APIToken = existing.APIToken
		}
	}
	if err := h.db.WithContext(r.Context()).Save(&input).Error; err != nil {
		Error(w, http.StatusInternalServerError, 50001, "保存配置失败")
		return
	}
	// §59.676 审计78 V-01/V-02：配置变更审计（token 安全口径——同 77：
	// 变更标志+掩码·永不明文；baseURL 变更可追溯=凭据外送面的高亮审计）。
	auditLog(r, "cloud_fp", "update_config", "config", "1",
		fmt.Sprintf("token_changed=%v token_masked=%s baseURL=%s enabled=%v",
			tokenChanged, maskCloudFPToken(input.APIToken),
			input.BaseURL, input.Enabled), "success")
	input.APIToken = maskCloudFPToken(input.APIToken)
	Success(w, input)
}

func (h *CloudFPHandler) handleTest(w http.ResponseWriter, r *http.Request) {
	var cfg model.CloudFPConfig
	if err := h.db.WithContext(r.Context()).First(&cfg, 1).Error; err != nil {
		Error(w, http.StatusBadRequest, 40001, "请先保存配置")
		return
	}
	if !cfg.Enabled || cfg.BaseURL == "" {
		Error(w, http.StatusBadRequest, 40001, "服务未启用或未配置 URL")
		return
	}
	if cfg.APIToken == "" {
		Error(w, http.StatusBadRequest, 40001, "API Token 未配置")
		return
	}
	// §59.676 审计78 V-03：测试路径存量兜底（同 76 双点形态——update
	// 拦新增/变更·此处拦存量未校验旧值）。
	if err := middleware.ValidateSafeURL(cfg.BaseURL); err != nil {
		Error(w, http.StatusBadRequest, 40013, "baseUrl 仅支持 http/https 且 host 非空")
		return
	}
	// §59.676 附（复审 V-01 残留）：test 审计移到结果判定后并区分成败
	// （原在 client.Do 前固定 success——连接失败/401 也留「成功」记录·
	// 结果字段失真。对齐 77 篇 IYUU：业务结论后记账）。
	testResult := "success"
	testNote := func() {
		auditLog(r, "cloud_fp", "test", "config", "1", cfg.BaseURL, testResult)
	}
	defer testNote()
	client := &http.Client{Timeout: time.Duration(cfg.RequestTimeoutSec) * time.Second}
	req, err := http.NewRequestWithContext(r.Context(), "GET", cfg.BaseURL+"/api/v1/fingerprints/contribute", nil)
	if err != nil {
		testResult = "fail"
		Error(w, http.StatusInternalServerError, 50001, "构造请求失败")
		return
	}
	req.Header.Set("Authorization", "Bearer "+cfg.APIToken)
	resp, err := client.Do(req)
	if err != nil {
		// §59.565 刀D1: 5xx 透传收敛——err 只入服务端日志（审计 04 §3.4）
		h.logger.Error("cloud fp connect failed", zap.String("op", "cloud_fp_connect"), zap.Error(err))
		testResult = "fail"
		Error(w, http.StatusBadGateway, 50201, "连接云端指纹服务失败，请查看服务端日志")
		return
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode == http.StatusUnauthorized {
		testResult = "fail"
		Error(w, http.StatusBadGateway, 50201, "API Token 无效")
		return
	}
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusMethodNotAllowed {
		testResult = "fail"
		Error(w, http.StatusBadGateway, 50201, fmt.Sprintf("HTTP %d", resp.StatusCode))
		return
	}
	Success(w, map[string]interface{}{"status": "ok"})
}

func (h *CloudFPHandler) handleStatus(w http.ResponseWriter, r *http.Request) {
	var cfg model.CloudFPConfig
	if err := h.db.WithContext(r.Context()).First(&cfg, 1).Error; err != nil {
		Success(w, map[string]interface{}{"configured": false, "enabled": false})
		return
	}
	breakerOpen := false
	if h.breaker != nil {
		breakerOpen = h.breaker()
	}
	Success(w, map[string]interface{}{
		"configured":          true,
		"enabled":             cfg.Enabled,
		"base_url":            cfg.BaseURL,
		"request_timeout_sec": cfg.RequestTimeoutSec,
		"breaker_open":        breakerOpen,
	})
}

func maskCloudFPToken(token string) string {
	if token == "" {
		return ""
	}
	if len(token) <= 4 {
		return "***"
	}
	return token[:2] + "***" + token[len(token)-2:]
}
