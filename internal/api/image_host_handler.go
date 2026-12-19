package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"github.com/ranfish/pt-forward/internal/imagehost"
	"github.com/ranfish/pt-forward/internal/setting"
	"go.uber.org/zap"
)

type ImageHostHandler struct {
	mgr      *imagehost.Manager
	settings *setting.Repository
	logger   *zap.Logger
}

func NewImageHostHandler(mgr *imagehost.Manager, settings *setting.Repository, logger *zap.Logger) *ImageHostHandler {
	return &ImageHostHandler{mgr: mgr, settings: settings, logger: logger}
}

func (h *ImageHostHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	path := strings.TrimRight(r.URL.Path, "/")
	switch {
	case strings.HasSuffix(path, "/settings/image-host") && r.Method == http.MethodGet:
		h.handleGet(w, r)
	case strings.HasSuffix(path, "/settings/image-host") && r.Method == http.MethodPut:
		h.handlePut(w, r)
	case strings.HasSuffix(path, "/settings/image-host/test") && r.Method == http.MethodPost:
		h.handleTest(w, r)
	default:
		Error(w, http.StatusNotFound, 40400, "接口不存在")
	}
}

func (h *ImageHostHandler) handleGet(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	result := map[string]interface{}{
		"hosts":    h.mgr.ListHosts(),
		"default":  "",
		"strategy": "auto",
	}

	if v, err := h.settings.Get(ctx, setting.KeyImageHostDefault); err == nil {
		result["default"] = v
	}
	if v, err := h.settings.Get(ctx, setting.KeyImageHostStrategy); err == nil {
		result["strategy"] = v
	}
	// §59.699: pixhost 域名偏好（auto/to/cc/st/…-only）
	if v, err := h.settings.Get(ctx, setting.KeyImageHostPixhostDomain); err == nil {
		result["pixhost_domain"] = v
	}
	if v, err := h.settings.Get(ctx, setting.KeyAGSVPTEmail); err == nil {
		result["agsvpt_email"] = v
	}
	result["agsvpt_configured"] = h.isAGSVPTConfigured(ctx)

	health := h.mgr.HealthCheckAll(r.Context())
	healthMap := make(map[string]string)
	for name, err := range health {
		if err != nil {
			// §59.678 审计80 V-04：健康状态只标 unhealthy（err 细节入
			// 日志——原 err.Error() 透传内部细节）。
			h.logger.Debug("image host unhealthy", zap.String("host", name), zap.Error(err))
			healthMap[name] = "unhealthy"
		} else {
			healthMap[name] = "ok"
		}
	}
	result["health"] = healthMap

	Success(w, result)
}

func (h *ImageHostHandler) handlePut(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	var req struct {
		Default        string `json:"default"`
		Strategy       string `json:"strategy"`
		AGSVPTEmail    string `json:"agsvpt_email"`
		AGSVPTPassword string `json:"agsvpt_password"`
		// §59.699: pixhost 域名偏好
		PixhostDomain string `json:"pixhost_domain"`
	}
	if !decodeJSONBody(w, r, &req) {
		return
	}

	// §59.678 附（80 复审观察②）：审计 defer 成败分流（原成功路径记账·
	// 任一 settings.Set 失败提前 return 时无审计——失败变更也应留痕）。
	// 凭据安全口径——只记「已设置」标志·永不落明文。
	// §59.752/V-1894-01: auditDetail 补 pixhost_domain（被拒取值留痕）。
	updateResult := "success"
	auditDetail := "default=" + req.Default + " strategy=" + req.Strategy +
		" agsvpt_email_set=" + fmt.Sprintf("%v", req.AGSVPTEmail != "") +
		" agsvpt_password_set=" + fmt.Sprintf("%v", req.AGSVPTPassword != "") +
		" pixhost_domain=" + req.PixhostDomain
	defer func() {
		auditLog(r, "image_host", "update_config", "settings", "", auditDetail, updateResult)
	}()

	// §59.752/V-1894-02: 入参值域校验前移——所有写入之前统一校验
	// （原 pixhost_domain 校验在 default/strategy 写入后：400 请求已
	// 部分写入——「请求失败实际部分成功」）。校验失败零写入。
	if req.PixhostDomain != "" {
		valid := map[string]bool{
			"auto": true, "to": true, "cc": true, "st": true,
			"to-only": true, "cc-only": true, "st-only": true,
		}
		if !valid[req.PixhostDomain] {
			// V-1894-01: 非法值审计记 fail（原恒 success 与真实结果相反）。
			updateResult = "fail"
			Error(w, http.StatusBadRequest, 40001, "无效的 pixhost 域名偏好: "+req.PixhostDomain)
			return
		}
	}

	// §59.167 PT31 实战修复：AGSVPT 首配链断裂——原顺序 default 先校验
	// mgr.SetDefault("agsvpt") 必失败（host 仅启动时按已有凭证注册；首配时
	// 凭证还没存→未注册→400 早退，邮箱密码也存不上）。修正：凭证先落库+
	// 运行时注册（不存在的 agsvpt 动态 Register），再设默认。
	if req.AGSVPTEmail != "" && req.AGSVPTPassword != "" {
		if _, err := h.mgr.GetHost("agsvpt"); err != nil {
			h.mgr.Register(imagehost.NewAGSVPTHost(req.AGSVPTEmail, req.AGSVPTPassword, h.logger))
		}
	}
	if req.Default != "" {
		if err := h.settings.Set(ctx, setting.KeyImageHostDefault, req.Default); err != nil {
			updateResult = "fail"
			Error(w, http.StatusInternalServerError, 50000, "保存默认图床失败")
			return
		}
		// §59.167 终案（用户定案"没配 agsvpt 保存不该报错"）：default 是期望值
		// 落库——mgr 未注册（如 agsvpt 凭证还没配）不阻断保存，Warn 提示；
		// 凭证配好/重启后启动加载自然生效。
		if err := h.mgr.SetDefault(req.Default); err != nil {
			h.logger.Warn("default image host not yet registered (will apply after credentials/restart)",
				zap.String("host", req.Default), zap.Error(err))
		}
	}

	if req.Strategy != "" {
		if err := h.settings.Set(ctx, setting.KeyImageHostStrategy, req.Strategy); err != nil {
			updateResult = "fail"
			Error(w, http.StatusInternalServerError, 50000, "保存截图策略失败")
			return
		}
	}

	// §59.699: pixhost 域名偏好——落库+运行时热更（值域校验已前移至
	// §59.752/V-1894-02 的统一校验区——此处只写）。
	if req.PixhostDomain != "" {
		if err := h.settings.Set(ctx, setting.KeyImageHostPixhostDomain, req.PixhostDomain); err != nil {
			updateResult = "fail"
			Error(w, http.StatusInternalServerError, 50000, "保存域名偏好失败")
			return
		}
		h.mgr.SetPixhostDomainPreference(req.PixhostDomain)
	}

	if req.AGSVPTEmail != "" {
		if err := h.settings.Set(ctx, setting.KeyAGSVPTEmail, req.AGSVPTEmail); err != nil {
			updateResult = "fail"
			Error(w, http.StatusInternalServerError, 50000, "保存AGSVPT邮箱失败")
			return
		}
	}
	if req.AGSVPTPassword != "" {
		if err := h.settings.Set(ctx, setting.KeyAGSVPTPassword, req.AGSVPTPassword); err != nil {
			updateResult = "fail"
			Error(w, http.StatusInternalServerError, 50000, "保存AGSVPT密码失败")
			return
		}
		if host, err := h.mgr.GetHost("agsvpt"); err == nil {
			if agsvpt, ok := host.(*imagehost.AGSVPTHost); ok {
				agsvpt.SetCredentials(req.AGSVPTEmail, req.AGSVPTPassword)
			}
		}
	}

	// §59.678 审计80 V-05：返回 applied/pending 语义（原无条件 Success
	// ——运行态与配置态可能不一致〔SetDefault 失败仅 Warn〕。显性化
	// 生效状态：default registered=applied·否则 pending〔凭证配好/重启
	// 后启动加载自然生效——§59.167 终案语义保持〕）。
	applied := true
	if req.Default != "" {
		if _, err := h.mgr.GetHost(req.Default); err != nil {
			applied = false
		}
	}
	Success(w, map[string]interface{}{"success": true, "default_applied": applied})
}

func (h *ImageHostHandler) handleTest(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	var req struct {
		Host string `json:"host"`
	}
	_ = json.NewDecoder(r.Body).Decode(&req)

	hostName := req.Host
	if hostName == "" {
		if v, err := h.settings.Get(ctx, setting.KeyImageHostDefault); err == nil {
			hostName = v
		}
	}

	host, err := h.mgr.GetHost(hostName)
	if err != nil {
		// §59.678 审计80 V-02/V-04：err 细节入服务端日志·对外收敛
		// （§59.565 刀D1 同款——原 +err.Error() 透传内部细节）。
		h.logger.Warn("image host not configured", zap.String("op", "image_host_test"), zap.String("host", hostName), zap.Error(err))
		Error(w, http.StatusBadRequest, 40001, "图床未配置，请查看服务端日志")
		return
	}

	// §59.678 审计80 V-01/V-04：测试审计（外部上传动作可追溯——
	// defer 成败分流〔78/79 模式复用〕。频控由 writeLimitMW 承载）。
	testResult := "success"
	testURL := ""
	defer func() {
		auditLog(r, "image_host", "test", "host", hostName, testURL, testResult)
	}()
	testData := []byte{0x89, 0x50, 0x4E, 0x47, 0x0D, 0x0A, 0x1A, 0x0A}
	result, err := host.Upload(ctx, testData, "test.png")
	if err != nil {
		// §59.678 审计80 V-02/V-04：同上收敛。
		h.logger.Warn("image host test upload failed", zap.String("op", "image_host_test"), zap.String("host", hostName), zap.Error(err))
		testResult = "fail"
		Error(w, http.StatusInternalServerError, 50000, "测试上传失败，请查看服务端日志")
		return
	}
	testURL = result.URL

	Success(w, map[string]interface{}{
		"success": true,
		"url":     result.URL,
		"host":    result.HostName,
	})
}

func (h *ImageHostHandler) isAGSVPTConfigured(ctx context.Context) bool {
	email, err := h.settings.Get(ctx, setting.KeyAGSVPTEmail)
	if err != nil || email == "" {
		return false
	}
	pass, err := h.settings.Get(ctx, setting.KeyAGSVPTPassword)
	return err == nil && pass != ""
}
