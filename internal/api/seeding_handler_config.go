package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	dbimpl "github.com/ranfish/pt-forward/internal/db"
	"github.com/ranfish/pt-forward/internal/model"
	"github.com/ranfish/pt-forward/internal/patrol"
	"go.uber.org/zap"
)

func (h *SeedingHandler) handleListConfigs(w http.ResponseWriter, r *http.Request) {
	var configs []model.SeedingClientConfig
	// §59.13: 统一表后必须过滤 role=seeding，否则 download 配置也会出现在 /seeding 页面
	if err := h.db.WithContext(r.Context()).Where("role = ? OR role = ?", "seeding", "").Find(&configs).Error; err != nil {
		Error(w, http.StatusInternalServerError, 50000, "查询刷流配置失败")
		return
	}
	Success(w, map[string]interface{}{
		"items": configs,
		"total": len(configs),
	})
}

func (h *SeedingHandler) handleGetConfig(w http.ResponseWriter, r *http.Request, id uint) {
	var config model.SeedingClientConfig
	if err := h.db.WithContext(r.Context()).First(&config, id).Error; err != nil {
		Error(w, http.StatusNotFound, 40400, "配置不存在")
		return
	}
	Success(w, config)
}

func (h *SeedingHandler) handleCreateConfig(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ClientUID          uint    `json:"clientId"`
		Enabled            bool    `json:"enabled"`
		MainDataCron       string  `json:"mainDataCron"`
		DiskProtectEnabled bool    `json:"diskProtectEnabled"`
		MinDiskSpaceGB     float64 `json:"minDiskSpaceGB"`
		MaxActiveUploads   int     `json:"maxActiveUploads"`
		MaxActiveDownloads int     `json:"maxActiveDownloads"`
		// §59.720: EmergencyBuffer/MinDiskSpacePercent 两比例字段已删〔伪容量根除〕
		SpaceAlarmEnabled        bool    `json:"spaceAlarmEnabled"`
		SpaceAlarmGB             float64 `json:"spaceAlarmGb"`
		Scope                    string  `json:"scope"`
		PreFilterEnabled         bool    `json:"preFilterEnabled"`
		EnhancementBatchSize     int     `json:"enhancementBatchSize"`
		EnhancementCacheTTL      int     `json:"enhancementCacheTtl"`
		ActiveTimeWindows        string  `json:"activeTimeWindows"`
		EmaAlpha                 float64 `json:"emaAlpha"`
		CleanupScoreWeights      string  `json:"cleanupScoreWeights"`
		CleanupMinScore          float64 `json:"cleanupMinScore"`    // §59.122: 评分清理阈值(0=默认0.3)
		CleanupMinAgeHours       float64 `json:"cleanupMinAgeHours"` // §59.122: (0=默认48h)
		ArchiveGranularity       string  `json:"archiveGranularity"`
		RejectRuleIDs            string  `json:"rejectRuleIds"`
		ReannounceBefore         bool    `json:"reannounceBefore"`
		ReannounceRetries        int     `json:"reannounceRetries"`
		ReannounceIntervalMs     int     `json:"reannounceIntervalMs"`
		ReannounceWaitMs         int     `json:"reannounceWaitMs"`
		MinSeedHoursBeforeDelete float64 `json:"minSeedHoursBeforeDelete"`
	}
	if !decodeJSONBody(w, r, &req) {
		return
	}
	if req.ClientUID == 0 {
		Error(w, http.StatusBadRequest, 40001, "clientId 为必填项")
		return
	}
	// §55.14 role 校验：/seeding 只接 role=seeding
	var seedClient model.ClientConfig
	if h.db.WithContext(r.Context()).Where("id = ?", req.ClientUID).First(&seedClient).Error == nil {
		if seedClient.Role != "seeding" {
			Error(w, http.StatusBadRequest, 40001, "刷流管理只接受刷流专用(role=seeding)下载器，普通下载器请到下载管理添加")
			return
		}
	}

	var count int64
	if err := h.db.WithContext(r.Context()).Model(&model.SeedingClientConfig{}).Where("client_uid = ?", req.ClientUID).Count(&count).Error; err != nil {
		Error(w, http.StatusInternalServerError, 50000, "查询刷流配置失败")
		return
	}
	if count > 0 {
		Error(w, http.StatusConflict, 40900, "该下载器已有刷流配置")
		return
	}

	// §59.655 刀4：delete_rule_ids/auto_delete_cron/super_seeding_default/
	// fit_time_check_ms 四死列退役（消费面字段删）
	config := model.SeedingClientConfig{
		ClientUID:                req.ClientUID,
		Enabled:                  req.Enabled,
		MainDataCron:             req.MainDataCron,
		DiskProtectEnabled:       req.DiskProtectEnabled,
		MinDiskSpaceGB:           req.MinDiskSpaceGB,
		MaxActiveUploads:         req.MaxActiveUploads,
		MaxActiveDownloads:       req.MaxActiveDownloads,
		SpaceAlarmEnabled:        req.SpaceAlarmEnabled,
		SpaceAlarmGB:             req.SpaceAlarmGB,
		Scope:                    req.Scope,
		PreFilterEnabled:         req.PreFilterEnabled,
		EnhancementBatchSize:     req.EnhancementBatchSize,
		EnhancementCacheTTL:      req.EnhancementCacheTTL,
		ActiveTimeWindows:        req.ActiveTimeWindows,
		EmaAlpha:                 req.EmaAlpha,
		CleanupScoreWeights:      req.CleanupScoreWeights,
		CleanupMinScore:          req.CleanupMinScore,
		CleanupMinAgeHours:       req.CleanupMinAgeHours,
		ArchiveGranularity:       req.ArchiveGranularity,
		RejectRuleIDs:            req.RejectRuleIDs,
		ReannounceBefore:         req.ReannounceBefore,
		ReannounceRetries:        req.ReannounceRetries,
		ReannounceIntervalMs:     req.ReannounceIntervalMs,
		ReannounceWaitMs:         req.ReannounceWaitMs,
		MinSeedHoursBeforeDelete: req.MinSeedHoursBeforeDelete,
	}
	if config.MainDataCron == "" {
		config.MainDataCron = "*/10 * * * *"
	}
	if config.MinDiskSpaceGB == 0 {
		config.MinDiskSpaceGB = 50
	}

	if err := dbimpl.ForceCreate(h.db, &config); err != nil {
		Error(w, http.StatusInternalServerError, 50000, "创建刷流配置失败")
		return
	}
	auditLog(r, "seeding", "create", "config", fmt.Sprintf("%d", config.ID), fmt.Sprintf("client_uid=%d", config.ClientUID), "success")
	Success(w, config)
}

// normalizeRuleIDs 规则 ID 列表归一：JSON 数组（[1,2]）→ 逗号串（"1,2"）——
// 数组直写 TEXT 列会 500/产生 "1.0" float 形态脏数据；字符串原样。
func normalizeRuleIDs(v interface{}) interface{} {
	if arr, ok := v.([]interface{}); ok {
		parts := make([]string, 0, len(arr))
		for _, item := range arr {
			if f, ok := item.(float64); ok {
				parts = append(parts, fmt.Sprintf("%d", int(f)))
			}
		}
		return strings.Join(parts, ",")
	}
	return v
}

func (h *SeedingHandler) handleUpdateConfig(w http.ResponseWriter, r *http.Request, id uint) {
	var config model.SeedingClientConfig
	if err := h.db.WithContext(r.Context()).First(&config, id).Error; err != nil {
		Error(w, http.StatusNotFound, 40400, "配置不存在")
		return
	}

	var req map[string]interface{}
	if !decodeJSONBody(w, r, &req) {
		return
	}

	updates := make(map[string]interface{})
	if v, ok := req["enabled"]; ok {
		updates["enabled"] = v
	}
	// §59.655 刀4：deleteRuleIds/autoDeleteCron 两键退役（列删·透传键忽略）
	if v, ok := req["mainDataCron"]; ok {
		updates["maindata_cron"] = v
	}
	if v, ok := req["diskProtectEnabled"]; ok {
		updates["disk_protect_enabled"] = v
	}
	if v, ok := req["minDiskSpaceGB"]; ok {
		updates["min_disk_space_gb"] = v
	}
	if v, ok := req["maxActiveUploads"]; ok {
		updates["max_active_uploads"] = v
	}
	if v, ok := req["maxActiveDownloads"]; ok {
		updates["max_active_downloads"] = v
	}
	if v, ok := req["maxActiveSeeding"]; ok {
		updates["max_active_seeding"] = v
	}
	// §59.655 刀4：superSeedingDefault/fitTimeCheckMs 两键退役（双死列删）
	// §59.720: emergencyBuffer/minDiskSpacePercent 两比例键退役（伪容量根除）
	if v, ok := req["spaceAlarmEnabled"]; ok {
		updates["space_alarm_enabled"] = v
	}
	if v, ok := req["spaceAlarmGb"]; ok {
		updates["space_alarm_gb"] = v
	}
	if v, ok := req["scope"]; ok {
		updates["scope"] = v
	}
	if v, ok := req["preFilterEnabled"]; ok {
		updates["pre_filter_enabled"] = v
	}
	if v, ok := req["enhancementBatchSize"]; ok {
		updates["enhancement_batch_size"] = v
	}
	if v, ok := req["enhancementCacheTtl"]; ok {
		updates["enhancement_cache_ttl"] = v
	}
	if v, ok := req["activeTimeWindows"]; ok {
		updates["active_time_windows"] = v
	}
	if v, ok := req["emaAlpha"]; ok {
		updates["ema_alpha"] = v
	}
	if v, ok := req["cleanupScoreWeights"]; ok {
		updates["cleanup_score_weights"] = v
	}
	if v, ok := req["cleanupMinScore"]; ok {
		updates["cleanup_min_score"] = v
	}
	if v, ok := req["cleanupMinAgeHours"]; ok {
		updates["cleanup_min_age_hours"] = v
	}
	if v, ok := req["archiveGranularity"]; ok {
		updates["archive_granularity"] = v
	}
	if v, ok := req["rejectRuleIds"]; ok {
		updates["reject_rule_ids"] = normalizeRuleIDs(v)
	}
	if v, ok := req["reannounceBefore"]; ok {
		updates["reannounce_before"] = v
	}
	if v, ok := req["reannounceRetries"]; ok {
		updates["reannounce_retries"] = v
	}
	if v, ok := req["reannounceIntervalMs"]; ok {
		updates["reannounce_interval_ms"] = v
	}
	if v, ok := req["reannounceWaitMs"]; ok {
		updates["reannounce_wait_ms"] = v
	}
	if v, ok := req["minSeedHoursBeforeDelete"]; ok {
		updates["min_seed_hours_before_delete"] = v
	}
	updates["updated_at"] = time.Now()

	if err := h.db.WithContext(r.Context()).Model(&config).Updates(updates).Error; err != nil {
		Error(w, http.StatusInternalServerError, 50000, "更新刷流配置失败")
		return
	}
	if err := h.db.WithContext(r.Context()).First(&config, id).Error; err != nil {
		Error(w, http.StatusInternalServerError, 50000, "查询刷流配置失败")
		return
	}
	auditLog(r, "seeding", "update", "config", fmt.Sprintf("%d", id), fmt.Sprintf("client_uid=%d", config.ClientUID), "success")
	Success(w, config)
}

func (h *SeedingHandler) handleDeleteConfig(w http.ResponseWriter, r *http.Request, id uint) {
	if err := h.db.WithContext(r.Context()).Delete(&model.SeedingClientConfig{}, id).Error; err != nil {
		Error(w, http.StatusInternalServerError, 50000, "删除刷流配置失败")
		return
	}
	auditLog(r, "seeding", "delete", "config", fmt.Sprintf("%d", id), "", "success")
	Success(w, nil)
}

func (h *SeedingHandler) handleScoringConfig(w http.ResponseWriter, r *http.Request) {
	subID := r.URL.Query().Get("subscriptionId")
	if subID == "" {
		if r.Method == http.MethodGet {
			Success(w, map[string]interface{}{"enabled": false, "halfLifeHours": 2.0})
		} else {
			Error(w, http.StatusBadRequest, 40001, "subscriptionId 为必填项")
		}
		return
	}

	var sub model.RSSSubscription
	if err := h.db.WithContext(r.Context()).Where("id = ?", subID).First(&sub).Error; err != nil {
		Error(w, http.StatusNotFound, 40400, "订阅不存在")
		return
	}

	if r.Method == http.MethodPut {
		var req map[string]interface{}
		if !decodeJSONBody(w, r, &req) {
			return
		}
		updates := make(map[string]interface{})
		if v, ok := req["enabled"].(bool); ok {
			sub.ScoringConfig.Enabled = v
			updates["scoring_enabled"] = v
		}
		if v, ok := req["halfLifeHours"].(float64); ok {
			sub.ScoringConfig.HalfLifeHours = v
			updates["half_life_hours"] = v
		}
		if v, ok := req["minScore"].(float64); ok {
			sub.ScoringConfig.MinScore = v
			updates["min_score"] = v
		}
		if v, ok := req["maxCandidates"].(float64); ok && v >= 0 && v <= 10000 {
			sub.ScoringConfig.MaxCandidates = int(v)
			updates["max_candidates"] = int(v)
		}
		if v, ok := req["maxActiveSeeding"].(float64); ok && v >= 0 && v <= 10000 {
			sub.ScoringConfig.MaxActiveSeeding = int(v)
			updates["max_active_seeding"] = int(v)
		}
		if v, ok := req["topNConfirm"].(float64); ok && v >= 0 && v <= 100 {
			sub.ScoringConfig.TopNConfirm = int(v)
			updates["top_n_confirm"] = int(v)
		}
		if v, ok := req["include2xUp"].(bool); ok {
			sub.ScoringConfig.Include2xUp = v
			updates["include2x_up"] = v
		}
		if v, ok := req["siteWeightsJSON"].(string); ok {
			sub.ScoringConfig.SiteWeightsJSON = v
			updates["site_weights_json"] = v
		}
		if v, ok := req["batchLimit"].(float64); ok && v >= 0 && v <= 10000 {
			sub.ScoringConfig.BatchLimit = int(v)
			updates["batch_limit"] = int(v)
		}
		if v, ok := req["pushIntervalMs"].(float64); ok && v >= 0 && v <= 3600000 {
			sub.ScoringConfig.PushIntervalMs = int(v)
			updates["push_interval_ms"] = int(v)
		}
		if len(updates) > 0 {
			if err := h.db.WithContext(r.Context()).Model(&sub).Updates(updates).Error; err != nil {
				Error(w, http.StatusInternalServerError, 50000, "保存评分配置失败")
				return
			}
		}
		// §59.673 附（复审残留①）：评分配置写审计（query 版——订阅级）。
		auditLog(r, "seeding", "scoring_config_update", "subscription", fmt.Sprintf("%d", sub.ID), fmt.Sprintf("fields=%d", len(updates)), "success")
	}

	Success(w, sub.ScoringConfig)
}

func (h *SeedingHandler) handleUnregisteredKeywords(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet {
		var val string
		_ = h.db.WithContext(r.Context()).Raw("SELECT value FROM system_settings WHERE key = 'seeding.unregistered_keywords' LIMIT 1").Row().Scan(&val) // 空表 → 空串
		var keywords []string
		if val != "" {
			_ = json.Unmarshal([]byte(val), &keywords) // 非法 JSON → 空表回退
		}
		if len(keywords) == 0 {
			// §59.799: 默认表单点化（patrol.DefaultKeywords——原双份硬编码消解）
			keywords = patrol.DefaultKeywords
		}
		// §59.802: default_keywords 供前端区分内置词（不可删）与自定义词
		Success(w, map[string]interface{}{"keywords": keywords, "default_keywords": patrol.DefaultKeywords})
		return
	}
	if r.Method == http.MethodPut || r.Method == http.MethodPost {
		var body struct {
			Keywords []string `json:"keywords"`
		}
		if !decodeJSONBody(w, r, &body) {
			return
		}
		// §59.800: 13 条基础关键词锁死——提交列表必须含全部基础词
		// （ToLower+Trim 精确比对，大小写不敏感），缺失→400。
		submitted := make(map[string]bool, len(body.Keywords))
		for _, kw := range body.Keywords {
			submitted[strings.ToLower(strings.TrimSpace(kw))] = true
		}
		for _, base := range patrol.DefaultKeywords {
			if !submitted[strings.ToLower(strings.TrimSpace(base))] {
				Error(w, http.StatusBadRequest, 16009, "基础关键词不可删除: "+base)
				return
			}
		}
		data, _ := json.Marshal(body.Keywords)
		// §59.673 附（复审残留①）：原 Exec 错误静默（附录A 副作用错误不
		// 静默）+补审计。
		if err := h.db.WithContext(r.Context()).Exec("INSERT INTO system_settings (key, value) VALUES (?, ?) ON CONFLICT(key) DO UPDATE SET value = excluded.value",
			"seeding.unregistered_keywords", string(data)).Error; err != nil {
			Error(w, http.StatusInternalServerError, 50000, "保存未注册关键词失败")
			return
		}
		auditLog(r, "seeding", "unregistered_keywords_update", "settings", "seeding.unregistered_keywords", fmt.Sprintf("keywords=%d", len(body.Keywords)), "success")
		Success(w, map[string]interface{}{"keywords": body.Keywords})
		return
	}
	Error(w, http.StatusMethodNotAllowed, 40500, "method not allowed")
}

// handleUnregisteredMarks §59.800: 最近命中（marks 查询+删除——纯记录
// 管理，不影响检测行为；防膨胀+页面整洁）。
func (h *SeedingHandler) handleUnregisteredMarks(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		limit := 50
		if v := r.URL.Query().Get("limit"); v != "" {
			if n, err := strconv.Atoi(v); err == nil && n > 0 && n <= 500 {
				limit = n
			}
		}
		var marks []model.UnregisteredMark
		if err := h.db.WithContext(r.Context()).
			Order("marked_at DESC").Limit(limit).Find(&marks).Error; err != nil {
			Error(w, http.StatusInternalServerError, 50000, "查询删种标记失败")
			return
		}
		// §59.801 V-2039-05: total 改真实总记录数（原是当前页 len）
		var total int64
		h.db.WithContext(r.Context()).Model(&model.UnregisteredMark{}).Count(&total)
		Success(w, map[string]interface{}{"marks": marks, "total": total})
	case http.MethodDelete:
		var body struct {
			IDs []uint `json:"ids"`
			All bool   `json:"all"`
		}
		if !decodeJSONBody(w, r, &body) {
			return
		}
		var deleted int64
		if body.All {
			result := h.db.WithContext(r.Context()).
				Where("1=1").Delete(&model.UnregisteredMark{})
			if result.Error != nil {
				Error(w, http.StatusInternalServerError, 50000, "清空删种标记失败")
				return
			}
			deleted = result.RowsAffected
		} else if len(body.IDs) > 0 {
			result := h.db.WithContext(r.Context()).
				Where("id IN ?", body.IDs).Delete(&model.UnregisteredMark{})
			if result.Error != nil {
				Error(w, http.StatusInternalServerError, 50000, "删除删种标记失败")
				return
			}
			deleted = result.RowsAffected
		} else {
			Error(w, http.StatusBadRequest, 16007, "ids 或 all 必填")
			return
		}
		auditLog(r, "seeding", "unregistered_marks_delete", "marks", "", fmt.Sprintf("deleted=%d", deleted), "success")
		Success(w, map[string]interface{}{"deleted": deleted})
	default:
		methodNotAllowed(w)
	}
}

// handleUnregisteredTest §59.800: 测试端点——msg → 命中关键词列表。
func (h *SeedingHandler) handleUnregisteredTest(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		methodNotAllowed(w)
		return
	}
	var body struct {
		Msg string `json:"msg"`
	}
	if !decodeJSONBody(w, r, &body) {
		return
	}
	if strings.TrimSpace(body.Msg) == "" {
		Error(w, http.StatusBadRequest, 16008, "msg 不能为空")
		return
	}
	// §59.800 附: 关键词加载引用 patrol 单点（原第三份 SQL 拷贝收敛）
	svc := patrol.NewService(h.db, h.logger)
	keywords := svc.LoadKeywords(r.Context())
	matched := patrol.EvaluateMsg(body.Msg, keywords)
	Success(w, map[string]interface{}{
		"msg":           body.Msg,
		"matched":       matched,
		"hit":           len(matched) > 0,
		"keyword_count": len(matched),
	})
}

func (h *SeedingHandler) handleScoringLogs(w http.ResponseWriter, r *http.Request) {
	// §59.565 D2: limit 补上限（parseLimitQuery 单点·原 <1 回落 20 无上限）
	limit, clamped := parseLimitQuery(r)
	if clamped {
		h.logger.Warn("limit clamped to 200", zap.String("op", "scoring_logs"))
	}

	var logs []model.ScoringLog
	if err := h.db.WithContext(r.Context()).Order("created_at DESC").Limit(limit).Find(&logs).Error; err != nil {
		Error(w, http.StatusInternalServerError, 50000, "查询评分日志失败")
		return
	}

	type titleRow struct {
		SiteName  string `json:"site_name"`
		TorrentID string `json:"torrent_id"`
		Title     string `json:"title"`
	}
	var titles []titleRow
	if len(logs) > 0 {
		keys := make([]string, 0, len(logs))
		for _, l := range logs {
			keys = append(keys, l.SiteName+"|"+l.TorrentID)
		}
		h.db.WithContext(r.Context()).Raw(`SELECT site_name, torrent_id, title FROM rss_torrent_seen WHERE site_name || '|' || torrent_id IN (?)`, keys).Scan(&titles)
	}
	titleMap := make(map[string]string, len(titles))
	for _, t := range titles {
		titleMap[t.SiteName+"|"+t.TorrentID] = t.Title
	}

	type siteInfo struct {
		BaseURL   string
		Framework string
	}
	var siteList []model.Site
	if err := h.db.WithContext(r.Context()).Select("name, base_url, framework").Find(&siteList).Error; err != nil {
		h.logger.Warn("query failed", zap.Error(err))
	}

	siteMap := make(map[string]siteInfo, len(siteList))
	for _, s := range siteList {
		siteMap[s.Name] = siteInfo{BaseURL: s.BaseURL, Framework: s.Framework}
	}

	type logItem struct {
		model.ScoringLog
		Title     string `json:"title"`
		DetailURL string `json:"detail_url"`
	}

	items := make([]logItem, len(logs))
	for i := range logs {
		items[i] = logItem{ScoringLog: logs[i]}
		if t, ok := titleMap[logs[i].SiteName+"|"+logs[i].TorrentID]; ok {
			items[i].Title = t
		}
		if si, ok := siteMap[logs[i].SiteName]; ok && si.BaseURL != "" && logs[i].TorrentID != "" {
			items[i].DetailURL = buildDetailURL(si.BaseURL, si.Framework, logs[i].TorrentID)
		}
	}

	Success(w, map[string]interface{}{
		"items": items,
		"total": len(items),
	})
}

func (h *SeedingHandler) handleScoringConfigByID(w http.ResponseWriter, r *http.Request, subID string) {
	var sub model.RSSSubscription
	if err := h.db.WithContext(r.Context()).Where("id = ?", subID).First(&sub).Error; err != nil {
		Error(w, http.StatusNotFound, 40400, "订阅不存在")
		return
	}

	if r.Method == http.MethodPut {
		var req map[string]interface{}
		if !decodeJSONBody(w, r, &req) {
			return
		}
		updates := make(map[string]interface{})
		if v, ok := req["enabled"].(bool); ok {
			sub.ScoringConfig.Enabled = v
			// §59.673 附（复审残留②修复）：列名 scoring_enabled——原写
			// "enabled" 落在 rss_subscriptions.enabled（订阅主开关·embedded
			// 同表列错位）——评分开关实际改了订阅总开关且响应回内存值=双
			// 漂移。query 版（handleScoringConfig）一直是 scoring_enabled
			// 正确形态——本处对齐。
			updates["scoring_enabled"] = v
		}
		if v, ok := req["halfLifeHours"].(float64); ok {
			sub.ScoringConfig.HalfLifeHours = v
			updates["half_life_hours"] = v
		}
		if v, ok := req["minScore"].(float64); ok {
			sub.ScoringConfig.MinScore = v
			updates["min_score"] = v
		}
		if v, ok := req["maxCandidates"].(float64); ok && v >= 0 && v <= 10000 {
			sub.ScoringConfig.MaxCandidates = int(v)
			updates["max_candidates"] = int(v)
		}
		if v, ok := req["maxActiveSeeding"].(float64); ok && v >= 0 && v <= 10000 {
			sub.ScoringConfig.MaxActiveSeeding = int(v)
			updates["max_active_seeding"] = int(v)
		}
		if v, ok := req["topNConfirm"].(float64); ok && v >= 0 && v <= 100 {
			sub.ScoringConfig.TopNConfirm = int(v)
			updates["top_n_confirm"] = int(v)
		}
		if v, ok := req["include2xUp"].(bool); ok {
			sub.ScoringConfig.Include2xUp = v
			updates["include2x_up"] = v
		}
		if v, ok := req["siteWeightsJSON"].(string); ok {
			sub.ScoringConfig.SiteWeightsJSON = v
			updates["site_weights_json"] = v
		}
		if v, ok := req["batchLimit"].(float64); ok && v >= 0 && v <= 10000 {
			sub.ScoringConfig.BatchLimit = int(v)
			updates["batch_limit"] = int(v)
		}
		if v, ok := req["pushIntervalMs"].(float64); ok && v >= 0 && v <= 3600000 {
			sub.ScoringConfig.PushIntervalMs = int(v)
			updates["push_interval_ms"] = int(v)
		}
		if len(updates) > 0 {
			if err := h.db.WithContext(r.Context()).Model(&sub).Updates(updates).Error; err != nil {
				Error(w, http.StatusInternalServerError, 50000, "保存评分配置失败")
				return
			}
		}
		// §59.673 附（复审残留①）：评分配置写审计（by-ID 版——订阅级·subID 字符串）。
		auditLog(r, "seeding", "scoring_config_update", "subscription", subID, fmt.Sprintf("fields=%d", len(updates)), "success")
	}

	Success(w, sub.ScoringConfig)
}
