package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/ranfish/pt-forward/internal/coverage"
	"github.com/ranfish/pt-forward/internal/cron5"

	"github.com/ranfish/pt-forward/internal/httpclient"
	"github.com/ranfish/pt-forward/internal/middleware"
	"github.com/ranfish/pt-forward/internal/model"
	"go.uber.org/zap"
	"gorm.io/gorm"
)

type IYUUHandler struct {
	db      *gorm.DB
	logger  *zap.Logger
	iyuuSvc IYUUQueryService
	// §59.535 刀3: 覆盖定时任务——coverage service（run/status 端点）+
	// 配置保存后调度同步回调（main 注入·读配置 Register/Unregister）。
	coverageSvc *coverage.Service
	covSyncFn   func()
}

// SetCoverageService §59.535 刀3: 注入覆盖服务（run/status 端点依赖）。
func (h *IYUUHandler) SetCoverageService(svc *coverage.Service) { h.coverageSvc = svc }

// SetCoverageScheduleSync §59.535 刀3: 配置保存后触发调度重注册。
func (h *IYUUHandler) SetCoverageScheduleSync(fn func()) { h.covSyncFn = fn }

type IYUUQueryService interface {
	QueryReseed(ctx context.Context, infoHashes []string) ([]*model.IYUUReseedResult, error)
	GetSiteList(ctx context.Context) ([]model.IYUUSite, error)
}

func NewIYUUHandler(db *gorm.DB, logger *zap.Logger, iyuuSvc IYUUQueryService) *IYUUHandler {
	return &IYUUHandler{
		db:      db,
		logger:  logger,
		iyuuSvc: iyuuSvc,
	}
}

func (h *IYUUHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	path := r.URL.Path
	trimmed := strings.TrimRight(path, "/")

	switch {
	case trimmed == "/api/v1/iyuu/status" || trimmed == "/api/v1/iyuu/status/":
		if r.Method == http.MethodGet {
			h.handleStatus(w, r)
		} else {
			methodNotAllowed(w)
		}
		return

	case trimmed == "/api/v1/iyuu/config" || trimmed == "/api/v1/iyuu/config/":
		switch r.Method {
		case http.MethodGet:
			h.handleGetConfig(w, r)
		case http.MethodPut:
			h.handleUpdateConfig(w, r)
		default:
			methodNotAllowed(w)
		}
		return

	case trimmed == "/api/v1/iyuu/sites" || trimmed == "/api/v1/iyuu/sites/":
		switch r.Method {
		case http.MethodGet:
			h.handleListSites(w, r)
		case http.MethodPost:
			h.handleSyncSites(w, r)
		default:
			methodNotAllowed(w)
		}
		return

	case trimmed == "/api/v1/iyuu/query" || trimmed == "/api/v1/iyuu/query/":
		if r.Method == http.MethodPost {
			h.handleQuery(w, r)
		} else {
			methodNotAllowed(w)
		}
		return

	case trimmed == "/api/v1/iyuu/test" || trimmed == "/api/v1/iyuu/test/":
		if r.Method == http.MethodPost {
			h.handleTest(w, r)
		} else {
			methodNotAllowed(w)
		}
		return

	case trimmed == "/api/v1/iyuu/coverage/run":
		if r.Method == http.MethodPost {
			h.handleCoverageRun(w, r)
		} else {
			methodNotAllowed(w)
		}
		return

	case trimmed == "/api/v1/iyuu/coverage/status":
		if r.Method == http.MethodGet {
			h.handleCoverageStatus(w, r)
		} else {
			methodNotAllowed(w)
		}
		return

	case trimmed == "/api/v1/iyuu/supported-targets" || trimmed == "/api/v1/iyuu/supported-targets/":
		if r.Method == http.MethodGet {
			h.handleSupportedTargets(w, r)
		} else {
			methodNotAllowed(w)
		}
		return
	}

	Error(w, http.StatusNotFound, 40400, "接口不存在")
}

func (h *IYUUHandler) handleGetConfig(w http.ResponseWriter, r *http.Request) {
	var configs []model.IYUUConfig
	if err := h.db.WithContext(r.Context()).Find(&configs).Error; err != nil {
		Error(w, http.StatusInternalServerError, 50000, "获取配置失败")
		return
	}

	if len(configs) == 0 {
		Success(w, map[string]interface{}{
			"token":             "",
			"enabled":           false,
			"baseUrl":           "https://2025.iyuu.cn",
			"syncIntervalHours": 24,
			"coverageEnabled":   false, // §59.535 刀3 联合回归 P1：GET 回读缺字段→前端刷新回 off 显示假象（DB 实存 1 实证）
			"coverageSchedule":  "",
		})
		return
	}

	cfg := configs[0]
	Success(w, map[string]interface{}{
		"id":                cfg.ID,
		"token":             maskToken(cfg.Token),
		"enabled":           cfg.Enabled,
		"baseUrl":           cfg.BaseURL,
		"isVip":             cfg.IsVIP,
		"version":           cfg.Version,
		"requestTimeoutMs":  cfg.RequestTimeoutSec * 1000,
		"syncIntervalHours": cfg.SyncIntervalHours,
		"coverageEnabled":   cfg.CoverageEnabled, // §59.535 刀3 P1：PUT 已存 GET 漏读=保存不生效假象根修
		"coverageSchedule":  cfg.CoverageSchedule,
	})
}

func (h *IYUUHandler) handleStatus(w http.ResponseWriter, r *http.Request) {
	var cfg model.IYUUConfig
	if err := h.db.WithContext(r.Context()).First(&cfg).Error; err != nil {
		Success(w, map[string]interface{}{
			"available": false,
			"domains":   []string{},
		})
		return
	}

	available := cfg.Enabled && cfg.Token != ""
	if !available {
		Success(w, map[string]interface{}{
			"available": false,
			"domains":   []string{},
		})
		return
	}

	var mappings []model.IYUUSiteMapping
	if err := h.db.WithContext(r.Context()).Find(&mappings).Error; err != nil {
		h.logger.Warn("query failed", zap.Error(err))
	}

	domains := make([]string, 0, len(mappings))
	for _, m := range mappings {
		d := strings.TrimPrefix(m.SiteDomain, "https://")
		d = strings.TrimPrefix(d, "http://")
		d = strings.TrimSuffix(d, "/")
		if d != "" {
			domains = append(domains, d)
		}
	}

	Success(w, map[string]interface{}{
		"available": true,
		"domains":   domains,
	})
}

func (h *IYUUHandler) handleUpdateConfig(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Token             string `json:"token"`
		BaseURL           string `json:"baseUrl"`
		Enabled           *bool  `json:"enabled"`
		IsVIP             *bool  `json:"isVip"`
		RequestTimeoutMs  *int   `json:"requestTimeoutMs"`
		SyncIntervalHours *int   `json:"syncIntervalHours"`
		Version           string `json:"version,omitempty"`
		// §59.535 刀3: 覆盖定时任务（开关+cron）
		CoverageEnabled  *bool  `json:"coverageEnabled"`
		CoverageSchedule string `json:"coverageSchedule,omitempty"`
	}
	if !decodeJSONBody(w, r, &req) {
		return
	}

	var cfg model.IYUUConfig
	result := h.db.WithContext(r.Context()).First(&cfg)
	switch {
	case result.Error != nil && errors.Is(result.Error, gorm.ErrRecordNotFound):
		if req.BaseURL != "" {
			if err := middleware.ValidatePublicURL(req.BaseURL); err != nil {
				Error(w, http.StatusBadRequest, 40001, "baseUrl 不合法: "+err.Error())
				return
			}
		}
		cfg = model.IYUUConfig{
			Token:   req.Token,
			BaseURL: req.BaseURL,
			Version: req.Version,
		}
		if req.Enabled != nil {
			cfg.Enabled = *req.Enabled
		}
		if req.IsVIP != nil {
			cfg.IsVIP = *req.IsVIP
			// VIP 开关变化时自动切换域名
			if *req.IsVIP {
				cfg.BaseURL = "https://vip.iyuu.cn"
			} else {
				cfg.BaseURL = "https://2025.iyuu.cn"
			}
		}
		if req.RequestTimeoutMs != nil {
			cfg.RequestTimeoutSec = *req.RequestTimeoutMs / 1000
			if cfg.RequestTimeoutSec < 1 {
				cfg.RequestTimeoutSec = 1
			}
		}
		if req.SyncIntervalHours != nil && *req.SyncIntervalHours > 0 {
			cfg.SyncIntervalHours = *req.SyncIntervalHours
		}
		if req.CoverageEnabled != nil {
			cfg.CoverageEnabled = *req.CoverageEnabled
		}
		if req.CoverageSchedule != "" {
			// §59.765〔1997 观察项·升级边界〕: 写入口校验+净化值落库
			// （原自由文本——6 位存量 Register 拒致覆盖任务静默停摆；
			// 全角/原始串回显瑕疵一并收敛）
			cleaned, verr := cron5.ValidateCron5(req.CoverageSchedule)
			if verr != nil {
				Error(w, http.StatusBadRequest, 40003, "coverage cron 无效: "+verr.Error())
				return
			}
			cfg.CoverageSchedule = cleaned
		}
		if err := h.db.WithContext(r.Context()).Create(&cfg).Error; err != nil {
			Error(w, http.StatusInternalServerError, 50000, "创建配置失败")
			return
		}
	case result.Error != nil:
		Error(w, http.StatusInternalServerError, 50000, "获取配置失败")
		return
	default:
		if req.Token != "" && !strings.Contains(req.Token, "****") {
			cfg.Token = req.Token
		}
		if req.BaseURL != "" {
			if err := middleware.ValidatePublicURL(req.BaseURL); err != nil {
				Error(w, http.StatusBadRequest, 40001, "baseUrl 不合法: "+err.Error())
				return
			}
			cfg.BaseURL = req.BaseURL
		}
		if req.Enabled != nil {
			cfg.Enabled = *req.Enabled
		}
		if req.IsVIP != nil {
			cfg.IsVIP = *req.IsVIP
			// VIP 开关变化时自动切换域名
			if *req.IsVIP {
				cfg.BaseURL = "https://vip.iyuu.cn"
			} else {
				cfg.BaseURL = "https://2025.iyuu.cn"
			}
		}
		if req.RequestTimeoutMs != nil {
			cfg.RequestTimeoutSec = *req.RequestTimeoutMs / 1000
			if cfg.RequestTimeoutSec < 1 {
				cfg.RequestTimeoutSec = 1
			}
		}
		if req.Version != "" {
			cfg.Version = req.Version
		}
		if req.SyncIntervalHours != nil && *req.SyncIntervalHours > 0 {
			cfg.SyncIntervalHours = *req.SyncIntervalHours
		}
		if req.CoverageEnabled != nil {
			cfg.CoverageEnabled = *req.CoverageEnabled
		}
		if req.CoverageSchedule != "" {
			// §59.765〔1997 观察项〕: 同 Create 路径——校验+净化落库
			cleaned, verr := cron5.ValidateCron5(req.CoverageSchedule)
			if verr != nil {
				Error(w, http.StatusBadRequest, 40003, "coverage cron 无效: "+verr.Error())
				return
			}
			cfg.CoverageSchedule = cleaned
		}
		if err := h.db.WithContext(r.Context()).Save(&cfg).Error; err != nil {
			Error(w, http.StatusInternalServerError, 50000, "保存配置失败")
			return
		}
	}

	h.logger.Info("iyuu config updated", zap.String("component", "iyuu"))
	// §59.675 审计77 V-02：配置变更审计（token 安全口径——只记「是否变更+
	// 掩码」不记明文；启停/baseURL/覆盖调度记前后标志·凭据零暴露）。
	auditDetail := fmt.Sprintf("token_changed=%v token_masked=%s enabled=%v baseURL=%s coverage_enabled=%v",
		req.Token != "" && !strings.Contains(req.Token, "****"),
		maskToken(cfg.Token), cfg.Enabled, cfg.BaseURL, cfg.CoverageEnabled)
	auditLog(r, "iyuu", "update_config", "config", "", auditDetail, "success")

	// §59.675 审计77：nil 守卫（测试实证 goroutine 裸解引用 panic——
	// handleSyncSites 同位有守卫先例〔:353〕·此处对齐；生产 iyuuSvc 恒
	// 非 nil·守卫纯防御一致性）。
	if cfg.Enabled && cfg.Token != "" && h.iyuuSvc != nil {
		go func() {
			// §59.568 刀1: 外部请求类：IYUU 探活 30s——对端 API P99 余量·失败=探活结果非致命
			syncCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			if _, err := h.iyuuSvc.GetSiteList(syncCtx); err != nil {
				h.logger.Warn("auto-sync IYUU sites after config save failed", zap.Error(err))
			} else {
				h.logger.Info("auto-synced IYUU sites after config save")
			}
		}()
	}

	// §59.535 刀3: 覆盖任务配置变化→调度重注册（开关/cron 即时生效）
	if h.covSyncFn != nil && (req.CoverageEnabled != nil || req.CoverageSchedule != "") {
		h.covSyncFn()
	}

	Success(w, map[string]interface{}{"message": "配置已更新"})
}

func (h *IYUUHandler) handleListSites(w http.ResponseWriter, r *http.Request) {
	var mappings []model.IYUUSiteMapping
	if err := h.db.WithContext(r.Context()).Order("site_name ASC").Find(&mappings).Error; err != nil {
		Error(w, http.StatusInternalServerError, 50000, "获取站点映射失败")
		return
	}

	Success(w, map[string]interface{}{
		"items": mappings,
		"total": len(mappings),
	})
}

func (h *IYUUHandler) handleSyncSites(w http.ResponseWriter, r *http.Request) {
	if h.iyuuSvc == nil {
		Error(w, http.StatusServiceUnavailable, 50301, "IYUU 服务未配置")
		return
	}

	sites, err := h.iyuuSvc.GetSiteList(r.Context())
	if err != nil {
		h.logger.Warn("iyuu site sync failed", zap.Error(err))
		Error(w, http.StatusBadGateway, 50001, "站点同步失败，请稍后重试")
		return
	}

	h.logger.Info("iyuu site sync completed", zap.Int("count", len(sites)))
	// §59.675 审计77 V-02/V-04：手动站点同步审计（外部拉取型操作可追溯）。
	auditLog(r, "iyuu", "sync_sites", "sites", "", fmt.Sprintf("count=%d", len(sites)), "success")
	Success(w, map[string]interface{}{
		"message": "站点同步完成",
		"count":   len(sites),
	})
}

func (h *IYUUHandler) handleQuery(w http.ResponseWriter, r *http.Request) {
	var req struct {
		InfoHashes []string `json:"infoHashes"`
	}
	if !decodeJSONBody(w, r, &req) {
		return
	}
	if len(req.InfoHashes) == 0 {
		Error(w, http.StatusBadRequest, 40001, "至少需要一个 infoHash")
		return
	}

	if h.iyuuSvc == nil {
		Error(w, http.StatusServiceUnavailable, 50301, "IYUU 服务未配置")
		return
	}

	results, err := h.iyuuSvc.QueryReseed(r.Context(), req.InfoHashes)
	if err != nil {
		h.logger.Warn("IYUU query failed", zap.Error(err))
		Error(w, http.StatusInternalServerError, 50000, "IYUU 查询失败，请查看服务端日志")
		return
	}

	Success(w, map[string]interface{}{
		"results": results,
		"total":   len(results),
	})
}

func (h *IYUUHandler) handleTest(w http.ResponseWriter, r *http.Request) {
	var cfg model.IYUUConfig
	if err := h.db.WithContext(r.Context()).First(&cfg).Error; err != nil {
		Error(w, http.StatusBadRequest, 40001, "请先配置 IYUU Token")
		return
	}

	if cfg.Token == "" {
		Error(w, http.StatusBadRequest, 40001, "Token 为空")
		return
	}

	req, err := http.NewRequestWithContext(r.Context(), "GET", cfg.BaseURL+"/reseed/sites/index", nil)
	if err != nil {
		Error(w, http.StatusInternalServerError, 50000, "构造请求失败")
		return
	}
	req.Header.Set("Token", cfg.Token)

	// 09 刀3: IYUU 双 client 合并——原 handler 自建 10s client（与
	// iyuu/service 60s 各一套）·改公共工厂（超时由 r.Context 取消链管）
	testClient := httpclient.NewSiteHTTPClient(httpclient.SiteHTTPConfig{
		Timeout: 10 * time.Second,
	})
	resp, err := testClient.Do(req)
	if err != nil {
		Error(w, http.StatusBadGateway, 50001, "IYUU 服务连接失败，请检查网络")
		return
	}
	body, _ := httpclient.ReadBody(resp)
	httpclient.DrainBody(resp)
	if resp.StatusCode != http.StatusOK {
		Error(w, http.StatusBadGateway, 50001, "IYUU 返回 HTTP "+resp.Status)
		return
	}

	var result map[string]interface{}
	if err := json.Unmarshal(body, &result); err != nil {
		Error(w, http.StatusBadGateway, 50001, "IYUU 响应解析失败")
		return
	}

	if code, ok := result["code"].(float64); ok && code == 0 {
		// §59.675 审计77 V-02：连接测试审计（凭据验证型操作——detail 零凭据）。
		auditLog(r, "iyuu", "test", "config", "", "ok", "success")
		Success(w, map[string]interface{}{
			"ok":      true,
			"message": "连接测试成功",
		})
	} else {
		msg := "未知错误"
		if m, ok := result["msg"].(string); ok {
			msg = m
		}
		Error(w, http.StatusBadGateway, 50001, "IYUU 返回: "+msg)
	}
}

func maskToken(token string) string {
	if len(token) <= 8 {
		return "****"
	}
	return token[:4] + "****" + token[len(token)-4:]
}

type iyuuSupportedTarget struct {
	SiteID  uint   `json:"site_id"`
	Name    string `json:"name"`
	Domain  string `json:"domain"`
	IYUUSid int    `json:"iyuu_sid"`
}

func (h *IYUUHandler) handleSupportedTargets(w http.ResponseWriter, r *http.Request) {
	var mappings []model.IYUUSiteMapping
	if err := h.db.WithContext(r.Context()).Where("enabled = ?", true).Find(&mappings).Error; err != nil {
		Error(w, http.StatusInternalServerError, 50000, "查询 IYUU 站点映射失败")
		return
	}

	var sites []model.Site
	if err := h.db.WithContext(r.Context()).Where("enabled = ? AND is_reseed_target = ?", true, true).Find(&sites).Error; err != nil {
		Error(w, http.StatusInternalServerError, 50000, "查询站点列表失败")
		return
	}

	byName := make(map[string]*model.Site, len(sites))
	byDomain := make(map[string]*model.Site, len(sites))
	for i := range sites {
		s := &sites[i]
		byName[s.Name] = s
		for _, d := range buildSiteDomains(s) {
			if _, exists := byDomain[d]; !exists {
				byDomain[d] = s
			}
		}
	}

	var result []iyuuSupportedTarget
	seen := make(map[uint]bool)
	for _, m := range mappings {
		var matched *model.Site
		if s, ok := byName[m.SiteName]; ok {
			matched = s
		} else if d := normalizeIYUUDomain(m.SiteDomain); d != "" {
			if s, ok := byDomain[d]; ok {
				matched = s
			}
		}
		if matched != nil && !seen[matched.ID] {
			seen[matched.ID] = true
			result = append(result, iyuuSupportedTarget{
				SiteID:  matched.ID,
				Name:    matched.Name,
				Domain:  matched.Domain,
				IYUUSid: m.IYUUSid,
			})
		}
	}

	Success(w, map[string]interface{}{
		"sites": result,
		"total": len(result),
	})
}

func buildSiteDomains(s *model.Site) []string {
	domains := []string{normalizeIYUUDomain(s.Domain), normalizeIYUUDomain(s.BaseURL)}
	if s.AlternativeDomains != "" {
		var alts []string
		if err := json.Unmarshal([]byte(s.AlternativeDomains), &alts); err == nil {
			for _, a := range alts {
				domains = append(domains, normalizeIYUUDomain(a))
			}
		}
	}
	return domains
}

func normalizeIYUUDomain(s string) string {
	s = strings.TrimSpace(strings.ToLower(s))
	s = strings.TrimPrefix(s, "https://")
	s = strings.TrimPrefix(s, "http://")
	s = strings.TrimPrefix(s, "www.")
	s = strings.TrimSuffix(s, "/")
	return s
}

// handleCoverageRun §59.535 刀3: 手动触发一轮覆盖同步（异步·防重入 409）。
func (h *IYUUHandler) handleCoverageRun(w http.ResponseWriter, r *http.Request) {
	if h.coverageSvc == nil {
		Error(w, http.StatusServiceUnavailable, 50300, "覆盖服务未就绪")
		return
	}
	// 窗口=当前配置调度周期推导（与定时任务同参——手动触发不烧多余配额）
	window := 24 * time.Hour
	if enabled, schedule, err := h.iyuuSvcCoverageTaskConfig(r); err == nil && enabled {
		window = model.CoverageWindow(schedule)
	}
	go func() {
		// §59.568 刀1: 外部请求类：IYUU 同步 2h——外部批量拉取·中止下轮定时重试（最终一致）
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Hour)
		defer cancel()
		if err := h.coverageSvc.RunCoverageSync(ctx, window); err != nil && !errors.Is(err, coverage.ErrCoverageRunning) {
			h.logger.Warn("manual coverage sync failed", zap.Error(err))
		}
	}()
	// §59.675 审计77 V-02/V-04：手动覆盖触发审计（外部批量拉取型高副作用
	// 操作——goroutine 可观测性由 coverage/status 状态通道+日志承载·审计
	// 锚定触发者与窗口）。
	auditLog(r, "iyuu", "coverage_run", "coverage", "", fmt.Sprintf("window=%s", window), "success")
	Success(w, map[string]interface{}{"message": "覆盖同步已启动（后台执行·状态见 coverage/status）"})
}

// iyuuSvcCoverageTaskConfig: 从 DB 直读覆盖任务配置（iyuuSvc 接口不扩——
// 最小依赖·db 在手）。
func (h *IYUUHandler) iyuuSvcCoverageTaskConfig(r *http.Request) (bool, string, error) {
	var cfg model.IYUUConfig
	if err := h.db.WithContext(r.Context()).First(&cfg).Error; err != nil {
		return false, "", err
	}
	schedule := cfg.CoverageSchedule
	if schedule == "" {
		schedule = "0 */12 * * *"
	}
	return cfg.CoverageEnabled, schedule, nil
}

// handleCoverageStatus §59.535 刀3: 任务状态（running/last_run/last_stats）。
func (h *IYUUHandler) handleCoverageStatus(w http.ResponseWriter, r *http.Request) {
	if h.coverageSvc == nil {
		Error(w, http.StatusServiceUnavailable, 50300, "覆盖服务未就绪")
		return
	}
	Success(w, h.coverageSvc.CoverageStatus())
}
