package api

import (
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"

	"github.com/ranfish/pt-forward/internal/cron5"
	"github.com/ranfish/pt-forward/internal/rss"
	"github.com/ranfish/pt-forward/internal/setting"
	"go.uber.org/zap"
)

var sensitiveSettingKeys = map[string]bool{
	"jwt_signing_key": true,
	"refresh_tokens":  true,
	// §59.354: OTA GitHub Token——用户身份凭证禁读回显（GET/列表均不返回；
	// 前端已配置态占位提示不回显值）
	"github_token": true,
	// §59.678 附（80 复审 V-02 残留实证）：AGSVPT 密码——图床专用 GET 不
	// 回密码·但通用设置接口单键 GET/列表/备份导出均明文回传（探针实证）。
	// 登记敏感键+只写键（与 github_token 同款：禁读/列表掩码/备份剔除/
	// 允许 PUT 写入）。
	"agsvpt_password": true,
}

func isSensitiveSettingKey(key string) bool {
	if sensitiveSettingKeys[key] {
		return true
	}
	return strings.HasPrefix(key, "auth_") && strings.Contains(key, "secret")
}

type SettingsHandler struct {
	repo      *setting.Repository
	logger    *zap.Logger
	configBus *rss.ConfigEventBus
	// blocklistAutoURL §59.796 V-2031-07: 黑名单自动地址〔main 由
	// cfg.Server 单点计算注入——原 env 复刻函数删除〕。
	blocklistAutoURL string
}

func NewSettingsHandler(repo *setting.Repository, logger *zap.Logger) *SettingsHandler {
	return &SettingsHandler{repo: repo, logger: logger}
}

// SetBlocklistAutoURL §59.796 V-2031-07: main 注入 cfg 推导的端点地址。
func (h *SettingsHandler) SetBlocklistAutoURL(u string) {
	h.blocklistAutoURL = u
}

func (h *SettingsHandler) SetConfigEventBus(bus *rss.ConfigEventBus) {
	h.configBus = bus
}

func (h *SettingsHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	path := r.URL.Path
	trimmed := strings.TrimRight(path, "/")

	if strings.HasSuffix(trimmed, "/settings/backup") {
		if r.Method == http.MethodGet {
			h.handleBackup(w, r)
		} else {
			methodNotAllowed(w)
		}
		return
	}

	if strings.HasSuffix(trimmed, "/settings/restore") {
		if r.Method == http.MethodPost {
			h.handleRestore(w, r)
		} else {
			methodNotAllowed(w)
		}
		return
	}

	if trimmed == "/api/v1/settings" || trimmed == "/api/v1/settings/" {
		if r.Method == http.MethodGet {
			h.handleList(w, r)
		} else {
			methodNotAllowed(w)
		}
		return
	}

	remaining := strings.TrimPrefix(path, "/api/v1/settings/")
	remaining = strings.TrimRight(remaining, "/")

	if remaining == "" {
		h.handleList(w, r)
		return
	}

	switch r.Method {
	case http.MethodGet:
		h.handleGet(w, r, remaining)
	case http.MethodPut:
		h.handleSet(w, r, remaining)
	case http.MethodDelete:
		h.handleDelete(w, r, remaining)
	default:
		methodNotAllowed(w)
	}
}

func (h *SettingsHandler) handleList(w http.ResponseWriter, r *http.Request) {
	prefix := r.URL.Query().Get("prefix")
	settings, err := h.repo.ListByPrefix(r.Context(), prefix)
	if err != nil {
		// §59.564 刀B: 5xx 业务日志（审计 03 §2.3）
		h.logger.Error("list settings failed", zap.String("op", "list_settings"), zap.String("prefix", prefix), zap.Error(err))
		Error(w, http.StatusInternalServerError, 50000, "查询设置失败")
		return
	}

	for k := range settings {
		if isSensitiveSettingKey(k) {
			// §59.367 附六: writeOnly 键（用户自配置凭证）附脱敏回显
			// （ghp_****a1b2——不可重建真值零泄露）——真值仍禁读；
			// 非 writeOnly 的 sensitive（jwt 类系统键）彻底不出现。
			if writeOnlySettingKeys[k] && settings[k] != "" {
				settings[k+"_masked"] = maskSensitiveValue(settings[k])
			}
			delete(settings, k)
		}
	}

	// §59.795/§59.796: 黑名单下载地址自动推导值〔main 由 cfg 注入——
	// 前端 placeholder 动态显示〕。未注入（测试/未装配）时不出键。
	if h.blocklistAutoURL != "" {
		settings["blocklist_download_url_auto"] = h.blocklistAutoURL
	}
	Success(w, map[string]interface{}{
		"items": settings,
	})
}

// maskSensitiveValue §59.367 附六: 凭证脱敏——前 4+****+末 4；
// 短值（≤8）全 ****（防短值碎片泄露）。
// 值域假设（§59.368 摸底定案不修）：writeOnly 键为凭证类，值域 ASCII
// （GitHub token = ghp_/gho_/ghu_ 等 + 36 位 [A-Za-z0-9]）——字节切分=
// 字符切分。若未来 writeOnly 键值域含非 ASCII（中文/emoji），须改
// []rune 切分（字节切会产生破碎 UTF-8 序列显示乱码）。
func maskSensitiveValue(v string) string {
	if len(v) <= 8 {
		return strings.Repeat("*", 8)
	}
	return v[:4] + "****" + v[len(v)-4:]
}

// restartRequiredKeys §59.255: 启动快照注入类 Key（改完需重启——前端提示）
var restartRequiredKeys = map[string]bool{
	setting.KeyPTGenEndpoints:              true,
	setting.KeyTorrentTrafficRetentionDays: true,
}

func (h *SettingsHandler) handleGet(w http.ResponseWriter, r *http.Request, key string) {
	if isSensitiveSettingKey(key) {
		Error(w, http.StatusForbidden, 16003, "该设置项禁止读取")
		return
	}

	value, err := h.repo.Get(r.Context(), key)
	if err != nil {
		Error(w, http.StatusNotFound, 16001, "设置项不存在")
		return
	}

	Success(w, map[string]interface{}{
		"key":              key,
		"restart_required": restartRequiredKeys[key],
		"value":            value,
	})
}

// writeOnlySettingKeys §59.354: 只写键——禁读（防回显泄露）但允许 UI 写入
// （用户自配置凭证：写入走 PUT，读取永不返回——已配置态前端占位提示）。
// 与 sensitiveSettingKeys（禁读+禁改——jwt 等系统管理键）区分。
var writeOnlySettingKeys = map[string]bool{
	"github_token": true,
	// §59.678 附（80 复审 V-02 残留）：同款只写键（禁读+允许 PUT）。
	"agsvpt_password": true,
}

func (h *SettingsHandler) handleSet(w http.ResponseWriter, r *http.Request, key string) {
	if isSensitiveSettingKey(key) && !writeOnlySettingKeys[key] {
		Error(w, http.StatusForbidden, 16003, "该设置项禁止修改")
		return
	}

	var req struct {
		Value string `json:"value"`
	}
	if !decodeJSONBody(w, r, &req) {
		return
	}

	// §59.796 V-2031-06/2032-01: 键域校验（写入入口）——cron 用
	// cron5 域〔原 download.ValidCron 错域〕；黑名单地址 URL 格式。
	switch key {
	case "blocklist_sync_cron":
		if req.Value != "" {
			if _, err := cron5.ValidateCron5(req.Value); err != nil {
				Error(w, http.StatusBadRequest, 16004, "cron 格式不合法（需 5 位）: "+err.Error())
				return
			}
		}
	case "blocklist_download_url":
		if req.Value != "" {
			u, perr := url.Parse(req.Value)
			if perr != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
				Error(w, http.StatusBadRequest, 16005, "黑名单下载地址必须是合法的 http(s) URL")
				return
			}
		}
	}

	if err := h.repo.Set(r.Context(), key, req.Value); err != nil {
		// §59.564 刀B: 5xx 业务日志
		h.logger.Error("set setting failed", zap.String("op", "set_setting"), zap.String("key", key), zap.Error(err))
		Error(w, http.StatusInternalServerError, 50000, "保存设置失败")
		return
	}

	h.logger.Info("setting updated", zap.String("key", key))
	auditLog(r, "settings", "update", "setting", key, "", "success")
	// §56.36: 立即刷新 RuntimeConfig 缓存，使限流等配置热更新
	setting.InvalidateAll()

	if h.configBus != nil {
		h.configBus.Publish(rss.ConfigChangedEvent{
			ChangedKeys: []string{key},
			Version:     time.Now().UnixNano(),
		})
	}
	Success(w, map[string]interface{}{
		"key":              key,
		"restart_required": restartRequiredKeys[key],
		"value":            req.Value,
	})
}

func (h *SettingsHandler) handleDelete(w http.ResponseWriter, r *http.Request, key string) {
	// §59.367 附六: sensitive 且非 writeOnly（jwt 类系统键）禁删；
	// writeOnly 键（github_token 等用户自配置凭证）放行——清除路径
	// （此前 sensitive 一律拒删致 writeOnly 键无清除操作路径）。
	if isSensitiveSettingKey(key) && !writeOnlySettingKeys[key] {
		Error(w, http.StatusForbidden, 16003, "该设置项禁止删除")
		return
	}

	if err := h.repo.Delete(r.Context(), key); err != nil {
		// §59.564 刀B: 5xx 业务日志
		h.logger.Error("delete setting failed", zap.String("op", "delete_setting"), zap.String("key", key), zap.Error(err))
		Error(w, http.StatusInternalServerError, 50000, "删除设置失败")
		return
	}

	h.logger.Info("setting deleted", zap.String("key", key))
	auditLog(r, "settings", "delete", "setting", key, "", "success")
	if h.configBus != nil {
		h.configBus.Publish(rss.ConfigChangedEvent{
			ChangedKeys: []string{key},
			Version:     time.Now().UnixNano(),
		})
	}
	Success(w, nil)
}

func (h *SettingsHandler) handleBackup(w http.ResponseWriter, r *http.Request) {
	settings, err := h.repo.ListAll(r.Context())
	if err != nil {
		// §59.564 刀B: 5xx 业务日志
		h.logger.Error("backup settings failed", zap.String("op", "backup_settings"), zap.Error(err))
		Error(w, http.StatusInternalServerError, 50000, "备份设置失败")
		return
	}

	for k := range settings {
		if isSensitiveSettingKey(k) {
			delete(settings, k)
		}
	}

	Success(w, map[string]interface{}{
		"settings": settings,
		"exported": true,
		"count":    len(settings),
		"backupAt": time.Now().Format(time.RFC3339),
	})
}

func (h *SettingsHandler) handleRestore(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Settings map[string]string `json:"settings"`
	}
	if !decodeJSONBody(w, r, &req) {
		return
	}
	if len(req.Settings) == 0 {
		Error(w, http.StatusBadRequest, 40001, "settings 不能为空")
		return
	}

	allowedPrefixes := []string{
		"general_", "rss_", "publish_", "notification_", "scheduler_",
		"seeding_", "lifecycle_", "iyuu_", "cookiecloud_", "ptgen_",
		// §59.656 刀1：数据清理键前缀放行——11 框从假绿变真
		"data_cleanup_", "screenshot_",
	}
	filtered := make(map[string]string)
	for k, v := range req.Settings {
		allowed := false
		for _, prefix := range allowedPrefixes {
			if strings.HasPrefix(k, prefix) {
				allowed = true
				break
			}
		}
		if !allowed {
			h.logger.Warn("settings restore: skipping disallowed key", zap.String("key", k))
			continue
		}
		filtered[k] = v
	}
	if len(filtered) == 0 {
		Error(w, http.StatusBadRequest, 40001, "无有效设置项")
		return
	}

	if err := h.repo.RestoreAll(r.Context(), filtered); err != nil {
		// §59.564 刀B: 5xx 业务日志
		h.logger.Error("restore settings failed", zap.String("op", "restore_settings"), zap.Int("count", len(filtered)), zap.Error(err))
		// §59.688 审计85 V-04：恢复失败入审计（原静默 500）
		auditLog(r, "settings", "restore", "batch", "",
			fmt.Sprintf("count=%d 失败", len(filtered)), "fail")
		Error(w, http.StatusInternalServerError, 50000, "恢复设置失败")
		return
	}

	h.logger.Info("settings restored", zap.Int("count", len(req.Settings)))
	// §59.688 审计85 V-04：恢复成功入审计（键数量+键名摘要——批量改写
	// 与单键 update/delete（§59.186/:220 审计在位）同等级审计；键名排序
	// 摘要前 10 个·操作者自动）。
	keys := make([]string, 0, len(filtered))
	for k := range filtered {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	if len(keys) > 10 {
		keys = append(keys[:10], fmt.Sprintf("…共 %d 键", len(keys)))
	}
	auditLog(r, "settings", "restore", "batch", "",
		fmt.Sprintf("count=%d keys=%s", len(filtered), strings.Join(keys, ",")), "success")
	Success(w, map[string]interface{}{
		"restored": true,
		"count":    len(req.Settings),
	})
}
