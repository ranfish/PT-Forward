package api

import (
	"errors"
	"net/http"
	"strings"

	"github.com/ranfish/pt-forward/internal/cookiecloud"
	"github.com/ranfish/pt-forward/internal/middleware"
	"github.com/ranfish/pt-forward/internal/model"
	"go.uber.org/zap"
	"gorm.io/gorm"
)

type CookieCloudHandler struct {
	db     *gorm.DB
	logger *zap.Logger
}

func NewCookieCloudHandler(db *gorm.DB, logger *zap.Logger) *CookieCloudHandler {
	return &CookieCloudHandler{db: db, logger: logger}
}

func (h *CookieCloudHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	path := r.URL.Path
	trimmed := strings.TrimRight(path, "/")

	switch {
	case trimmed == "/api/v1/cookiecloud/config" || trimmed == "/api/v1/cookiecloud/config/":
		switch r.Method {
		case http.MethodGet:
			h.handleGetConfig(w, r)
		case http.MethodPut:
			h.handleUpdateConfig(w, r)
		default:
			methodNotAllowed(w)
		}
		return

	case trimmed == "/api/v1/cookiecloud/sync" || trimmed == "/api/v1/cookiecloud/sync/":
		if r.Method == http.MethodPost {
			h.handleSync(w, r)
		} else {
			methodNotAllowed(w)
		}
		return

	case trimmed == "/api/v1/cookiecloud/history" || trimmed == "/api/v1/cookiecloud/history/":
		if r.Method == http.MethodGet {
			h.handleListHistory(w, r)
		} else {
			methodNotAllowed(w)
		}
		return

	case trimmed == "/api/v1/cookiecloud/test" || trimmed == "/api/v1/cookiecloud/test/":
		if r.Method == http.MethodPost {
			h.handleTest(w, r)
		} else {
			methodNotAllowed(w)
		}
		return
	}

	Error(w, http.StatusNotFound, 40400, "接口不存在")
}

func (h *CookieCloudHandler) handleGetConfig(w http.ResponseWriter, r *http.Request) {
	var cfg model.CookieCloudConfig
	err := h.db.WithContext(r.Context()).First(&cfg).Error
	if err != nil && err == gorm.ErrRecordNotFound {
		Success(w, map[string]interface{}{
			"serverUrl":    "",
			"uuid":         "",
			"syncEnabled":  false,
			"syncInterval": 60,
			"cryptoType":   "legacy",
		})
		return
	}
	if err != nil {
		Error(w, http.StatusInternalServerError, 50000, "获取配置失败")
		return
	}

	Success(w, map[string]interface{}{
		"id":           cfg.ID,
		"mode":         cfg.Mode,
		"serverUrl":    cfg.ServerURL,
		"uuid":         cfg.UUID,
		"syncEnabled":  cfg.SyncEnabled,
		"syncInterval": cfg.SyncInterval,
		"cryptoType":   cfg.CryptoType,
		"lastSyncAt":   cfg.LastSyncAt,
		"hasPassword":  cfg.Password != "",
		// §59.645 V-5: 明文 password 行删除（组合链钥匙口——config 一次
		// 回 uuid+password 两要素+V-04 匿名 /cookiecloud/get 拿密文=应用
		// 层三步取全部站点 cookie；sites 侧已 CookieMasked 全脱敏——本
		// 链是应用层拿凭证明文唯一路径）。脱敏回显复用同包
		// maskSensitiveValue（settings github_token 先例·§59.367 附六）。
		"passwordMasked": maskSensitiveValue(cfg.Password),
		"hasEncrypted":   cfg.LastEncrypted != "",
	})
}

func (h *CookieCloudHandler) handleUpdateConfig(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Mode         string `json:"mode"`
		ServerURL    string `json:"serverUrl"`
		UUID         string `json:"uuid"`
		Password     string `json:"password"`
		CryptoType   string `json:"cryptoType"`
		SyncEnabled  *bool  `json:"syncEnabled"`
		SyncInterval *int   `json:"syncInterval"`
	}
	if !decodeJSONBody(w, r, &req) {
		return
	}

	// §59.674 审计76 V-05：SSRF 边界（原「trusted input, skip」——管理面被
	// 滥用时可向内网/metadata 探测。复用公共校验器 middleware.ValidatePublicURL
	// 〔§59.568 先例·scheme+私网/loopback/内网域名+DNS 解析全检〕——配置期
	// 拦截（写入口）薄于请求期。builtin 模式无 ServerURL·仅 remote 校验）。
	if req.Mode == "remote" || (req.Mode == "" && req.ServerURL != "") {
		if req.ServerURL != "" {
			if err := middleware.ValidatePublicURL(req.ServerURL); err != nil {
				Error(w, http.StatusBadRequest, 40012, "serverUrl 不允许指向内网/本地/保留地址（仅公网 http/https）")
				return
			}
		}
	}

	var cfg model.CookieCloudConfig
	result := h.db.WithContext(r.Context()).First(&cfg)
	wasEnabled := result.Error == nil && cfg.SyncEnabled
	switch {
	case result.Error != nil && errors.Is(result.Error, gorm.ErrRecordNotFound):
		cfg = model.CookieCloudConfig{
			Mode:       req.Mode,
			ServerURL:  req.ServerURL,
			UUID:       req.UUID,
			Password:   req.Password,
			CryptoType: req.CryptoType,
		}
		if cfg.Mode == "" {
			cfg.Mode = "remote"
		}
		if req.SyncEnabled != nil {
			cfg.SyncEnabled = *req.SyncEnabled
		}
		if req.SyncInterval != nil {
			cfg.SyncInterval = *req.SyncInterval
		}
		if cfg.CryptoType == "" {
			cfg.CryptoType = "legacy"
		}
		if cfg.SyncInterval <= 0 {
			cfg.SyncInterval = 60
		}
		if err := h.db.WithContext(r.Context()).Create(&cfg).Error; err != nil {
			Error(w, http.StatusInternalServerError, 50000, "创建配置失败")
			return
		}
	case result.Error != nil:
		Error(w, http.StatusInternalServerError, 50000, "获取配置失败")
		return
	default:
		if req.Mode != "" {
			cfg.Mode = req.Mode
		}
		if req.ServerURL != "" {
			cfg.ServerURL = req.ServerURL
		}
		if req.UUID != "" {
			cfg.UUID = req.UUID
		}
		if req.Password != "" {
			cfg.Password = req.Password
		}
		if req.CryptoType != "" {
			cfg.CryptoType = req.CryptoType
		}
		if req.SyncEnabled != nil {
			cfg.SyncEnabled = *req.SyncEnabled
		}
		if req.SyncInterval != nil {
			cfg.SyncInterval = *req.SyncInterval
		}
		if err := h.db.WithContext(r.Context()).Save(&cfg).Error; err != nil {
			Error(w, http.StatusInternalServerError, 50000, "保存配置失败")
			return
		}
	}

	if req.SyncEnabled != nil && *req.SyncEnabled && !wasEnabled {
		// §59.542 追记十: 精确更新（替代 Where("1 = 1")·同类收敛第三处）
		h.db.WithContext(r.Context()).Model(&cfg).Update("last_sync_at", nil)
	}

	h.logger.Info("cookiecloud config updated", zap.String("component", "cookiecloud"))
	auditLog(r, "cookiecloud", "update_config", "config", "", "", "success")
	Success(w, map[string]interface{}{"message": "配置已更新"})
}

func (h *CookieCloudHandler) handleSync(w http.ResponseWriter, r *http.Request) {
	svc := cookiecloud.NewSyncService(h.db, h.logger)
	history, err := svc.SyncAll(r.Context())
	if err != nil {
		h.logger.Error("cookiecloud sync failed", zap.Error(err))
		Error(w, http.StatusInternalServerError, 50001, "CookieCloud 同步失败，请检查配置")
		return
	}
	auditLog(r, "cookiecloud", "sync", "config", "", "", "success")
	Success(w, history)
}

func (h *CookieCloudHandler) handleListHistory(w http.ResponseWriter, r *http.Request) {
	page, pageSize := parsePagination(r) // §59.552 统一（100→200 有意放宽）
	offset := (page - 1) * pageSize

	var total int64
	if err := h.db.WithContext(r.Context()).Model(&model.CookieCloudSyncHistory{}).Count(&total).Error; err != nil {
		h.logger.Warn("query failed", zap.Error(err))
	}

	var histories []model.CookieCloudSyncHistory
	if err := h.db.WithContext(r.Context()).Order("created_at DESC").Offset(offset).Limit(pageSize).Find(&histories).Error; err != nil {
		Error(w, http.StatusInternalServerError, 50000, "查询同步历史失败")
		return
	}

	Success(w, map[string]interface{}{
		"items": histories,
		"total": total,
		"page":  page,
	})
}

func (h *CookieCloudHandler) handleTest(w http.ResponseWriter, r *http.Request) {
	var cfg model.CookieCloudConfig
	if err := h.db.WithContext(r.Context()).First(&cfg).Error; err != nil {
		Error(w, http.StatusBadRequest, 40001, "请先配置 CookieCloud")
		return
	}

	// §59.542 追记十: 按模式分流——builtin 模式无 ServerURL·原实现无条件
	// FetchAndDecrypt 必然 400 误导运维。builtin 下用本地持久化密文验证
	// 配置凭据可解密性（uuid+password 与密文成对匹配的本地验证）。
	if cfg.Mode == "builtin" {
		if cfg.UUID == "" || cfg.Password == "" {
			Error(w, http.StatusBadRequest, 40001, "配置不完整（需要 uuid/password）")
			return
		}
		if cfg.LastEncrypted == "" {
			Error(w, http.StatusBadRequest, 40001, "尚无内置服务端推送数据——请先用浏览器插件推送一次再测试")
			return
		}
		if _, err := cookiecloud.DecryptFromEncrypted(cfg.LastEncrypted, cfg.UUID, cfg.Password); err != nil {
			h.logger.Error("cookiecloud builtin decrypt test failed", zap.Error(err))
			Error(w, http.StatusBadGateway, 50001, "本地密文解密失败——请检查插件端 uuid/密码与配置是否一致")
			return
		}
		Success(w, map[string]interface{}{
			"ok":      true,
			"message": "本地密文解密测试成功（uuid/密码与插件端一致）",
		})
		return
	}

	if cfg.ServerURL == "" || cfg.UUID == "" || cfg.Password == "" {
		Error(w, http.StatusBadRequest, 40001, "配置不完整（需要 serverUrl/uuid/password）")
		return
	}

	// §59.674 审计76 V-05：测试路径同校验（存量配置可能含未校验的旧 URL
	// ——update 入口校验只拦新增/变更·此处兜底存量）。
	if err := middleware.ValidatePublicURL(cfg.ServerURL); err != nil {
		h.logger.Warn("cookiecloud test blocked by SSRF guard", zap.String("op", "cookiecloud_test"))
		Error(w, http.StatusBadRequest, 40012, "serverUrl 不允许指向内网/本地/保留地址（仅公网 http/https）")
		return
	}

	_, err := cookiecloud.FetchAndDecrypt(cfg.ServerURL, cfg.UUID, cfg.Password)
	if err != nil {
		h.logger.Error("cookiecloud test connection failed", zap.Error(err))
		Error(w, http.StatusBadGateway, 50001, "CookieCloud 连接失败，请检查服务器地址和密码")
		return
	}

	Success(w, map[string]interface{}{
		"ok":      true,
		"message": "连接测试成功",
	})
}
