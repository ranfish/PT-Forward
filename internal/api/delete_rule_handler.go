package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	dbimpl "github.com/ranfish/pt-forward/internal/db"
	"github.com/ranfish/pt-forward/internal/model"
	"github.com/ranfish/pt-forward/internal/rule"
	"github.com/ranfish/pt-forward/internal/seeding"
	"go.uber.org/zap"
	"gorm.io/gorm"
)

type DeleteRuleHandler struct {
	db        *gorm.DB
	logger    *zap.Logger
	clientMgr ClientManager
}

func NewDeleteRuleHandler(db *gorm.DB, logger *zap.Logger, clientMgr ClientManager) *DeleteRuleHandler {
	return &DeleteRuleHandler{db: db, logger: logger, clientMgr: clientMgr}
}

func (h *DeleteRuleHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	path := r.URL.Path
	trimmed := strings.TrimRight(path, "/")

	var prefix string
	var isRulesPath bool
	switch {
	case strings.HasPrefix(trimmed, "/api/v1/seeding/delete-rules"):
		prefix = "/api/v1/seeding/delete-rules"
	case strings.HasPrefix(trimmed, "/api/v1/seeding/rules"):
		prefix = "/api/v1/seeding/rules"
		isRulesPath = true
	default:
		Error(w, http.StatusNotFound, 40400, "路径不存在")
		return
	}

	if trimmed == prefix || trimmed == prefix+"/" {
		switch r.Method {
		case http.MethodGet:
			h.handleList(w, r)
		case http.MethodPost:
			h.handleCreate(w, r)
		default:
			methodNotAllowed(w)
		}
		return
	}

	remaining := strings.TrimPrefix(trimmed, prefix+"/")
	if remaining == "" {
		h.handleList(w, r)
		return
	}

	parts := strings.SplitN(remaining, "/", 2)
	id, err := parseUintParam(parts[0], "")
	if err != nil {
		Error(w, http.StatusBadRequest, 40001, "无效的规则 ID")
		return
	}

	if len(parts) == 2 && parts[1] == "test" && r.Method == http.MethodPost {
		if isRulesPath {
			h.handleTestRuleDryrun(w, r, id)
		} else {
			h.handleTestRule(w, r, id)
		}
		return
	}

	switch r.Method {
	case http.MethodGet:
		h.handleGet(w, r, id)
	case http.MethodPut:
		h.handleUpdate(w, r, id)
	case http.MethodDelete:
		h.handleDelete(w, r, id)
	default:
		methodNotAllowed(w)
	}
}

func (h *DeleteRuleHandler) handleList(w http.ResponseWriter, r *http.Request) {
	var rules []model.DeleteRule
	if err := h.db.WithContext(r.Context()).Order("priority ASC, id ASC").Find(&rules).Error; err != nil {
		Error(w, http.StatusInternalServerError, 50000, "查询删种规则失败")
		return
	}
	Success(w, map[string]interface{}{
		"items": rules,
		"total": len(rules),
	})
}

func (h *DeleteRuleHandler) handleGet(w http.ResponseWriter, r *http.Request, id uint) {
	var rule model.DeleteRule
	if err := h.db.WithContext(r.Context()).First(&rule, id).Error; err != nil {
		Error(w, http.StatusNotFound, 40400, "规则不存在")
		return
	}
	Success(w, rule)
}

// validateRuleActionConfig §59.652 配置层动作校验：
// ① recheck/set_save_path 已收缩为手动专用（IO 风暴/数据物理移动
//
//	风险——创建即拒绝·存量与 API 直造由执行层兜底拦截）
//
// ② set_category/set_tags 参数必填（「选了动作忘填参数」在创建层
//
//	显性提醒——早于执行层 fail·防静默破坏）
func validateRuleActionConfig(action, actionParams string) error {
	switch action {
	case "recheck", "set_save_path":
		return fmt.Errorf("动作 %s 已收缩为手动专用（由用户自行执行·不支持规则自动执行）", action)
	case "set_category", "set_tags":
		if actionParams == "" {
			return fmt.Errorf("动作 %s 需在动作参数中配置目标值（当前为空——配置好才执行）", action)
		}
		var p struct {
			Category string   `json:"category"`
			Tags     []string `json:"tags"`
		}
		if err := json.Unmarshal([]byte(actionParams), &p); err != nil {
			// §59.607 稳定文案：解析细节不外泄（err 只入调用方日志——与
			// conditions/expr 校验同款 pattern）
			return fmt.Errorf("动作参数格式错误（JSON 解析失败）")
		}
		if action == "set_category" && p.Category == "" {
			return fmt.Errorf("动作 set_category 的 category 参数为必填（当前为空——配置好才执行）")
		}
		if action == "set_tags" && len(p.Tags) == 0 {
			return fmt.Errorf("动作 set_tags 的 tags 参数为必填（当前为空——配置好才执行）")
		}
	}
	return nil
}

func (h *DeleteRuleHandler) handleCreate(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Alias      string `json:"alias"`
		Priority   int    `json:"priority"`
		Enabled    bool   `json:"enabled"`
		Type       string `json:"type"`
		Logic      string `json:"logic"`
		Conditions string `json:"conditions"`
		Action     string `json:"action"`
		// §59.313: 指针形态区分"未填"与"显式 0"——0=不限是合法语义（引擎
		// rule_evaluator DeleteNum>0 才截断；前端提示"0=不限"）。曾用 int 零值
		// 强改 1（创建假 1/编辑正常的不对称根因——update 走 map presence）
		DeleteNum            *int   `json:"delete_num"`
		Expr                 string `json:"expr"`
		FitTime              int    `json:"fit_time"`
		LimitSpeedBytes      int64  `json:"limit_speed_bytes"`
		ReannounceBefore     bool   `json:"reannounce_before"`
		ReannounceWaitMs     int    `json:"reannounce_wait_ms"`
		ReannounceRetries    int    `json:"reannounce_retries"`
		ReannounceIntervalMs int    `json:"reannounce_interval_ms"`
		DeleteCompanions     bool   `json:"delete_companions"`
		// §59.631 刀2（回归审核③修）：新动作参数 JSON（前端已提交——原后端
		// 未接收链路断裂：参数落不了库→执行「参数未配」失败）
		ActionParams string `json:"action_params"`
		// §59.670 刀2：解除条件（结构同 Conditions——实态门 release 方向；
		// 空=不解除〔永久限速·当前行为〕；仅限速类动作生效）
		ReleaseConditions string `json:"release_conditions"`
		ReleaseLogic      string `json:"release_logic"`
	}
	if !decodeJSONBody(w, r, &req) {
		return
	}
	if req.Alias == "" {
		Error(w, http.StatusBadRequest, 40001, "alias 为必填项")
		return
	}

	if req.Type == "expr" && req.Expr != "" {
		if err := seeding.ValidateExpr(req.Expr); err != nil {
			// §59.607 案A: 400 稳定文案（原拼接解析器细节——生产配置端点
			// 收敛·白名单内部文案不外泄·原始 err 只入服务端日志）
			h.logger.Warn("invalid delete rule expr", zap.String("op", "delete_rule_create"), zap.Error(err))
			Error(w, http.StatusBadRequest, 14003, "表达式语法错误，请查看服务端日志")
			return
		}
	}
	// 15 刀3（v0.0.1661）: 声明式条件配置期校验（与 ValidateExpr
	// 对称——拼错字段/操作符当场 400 回显·原零校验直落 DB 运行期
	// 静默失效）。
	if req.Conditions != "" {
		if err := seeding.ValidateConditions(req.Conditions); err != nil {
			// §59.607 案A: 400 稳定文案（原拼接字段白名单内部文案——
			// 如「字段 "no_such_field" 不在支持清单」细节不外泄）
			h.logger.Warn("invalid delete rule conditions", zap.String("op", "delete_rule_create"), zap.Error(err))
			Error(w, http.StatusBadRequest, 14004, "条件校验失败，请查看服务端日志")
			return
		}
	}
	// §59.670 刀2：解除条件校验（与 Conditions 同构同校验器——拼错字段/
	// 操作符当场 400）+ 逻辑值域（and/or）。
	if req.ReleaseConditions != "" {
		if err := seeding.ValidateConditions(req.ReleaseConditions); err != nil {
			h.logger.Warn("invalid delete rule release conditions", zap.String("op", "delete_rule_create"), zap.Error(err))
			Error(w, http.StatusBadRequest, 14006, "解除条件校验失败，请查看服务端日志")
			return
		}
	}
	if req.ReleaseLogic != "" && req.ReleaseLogic != "and" && req.ReleaseLogic != "or" {
		Error(w, http.StatusBadRequest, 14007, "release_logic 仅支持 and/or")
		return
	}

	// §59.652 配置层校验：手动专用动作拒绝+必填参数提醒（显性失败——
	// 「配置好才执行」用户定案·创建层拦截早于执行层 fail）。
	if err := validateRuleActionConfig(req.Action, req.ActionParams); err != nil {
		Error(w, http.StatusBadRequest, 14005, err.Error())
		return
	}

	rule := model.DeleteRule{
		Alias:                req.Alias,
		Priority:             req.Priority,
		Enabled:              req.Enabled,
		Type:                 req.Type,
		Logic:                req.Logic,
		Conditions:           req.Conditions,
		Action:               req.Action,
		Expr:                 req.Expr,
		FitTime:              req.FitTime,
		LimitSpeedBytes:      req.LimitSpeedBytes,
		ReannounceBefore:     req.ReannounceBefore,
		ReannounceWaitMs:     req.ReannounceWaitMs,
		ReannounceRetries:    req.ReannounceRetries,
		ReannounceIntervalMs: req.ReannounceIntervalMs,
		DeleteCompanions:     req.DeleteCompanions,
		// §59.670 刀2：解除字段（空=不解除·Logic 空→or 由 DDL default/求值回退兜底）
		ReleaseConditions: req.ReleaseConditions,
		ReleaseLogic:      req.ReleaseLogic,
	}
	if rule.Type == "" {
		rule.Type = "normal"
	}
	if rule.Logic == "" {
		rule.Logic = "and"
	}
	if rule.Action == "" {
		rule.Action = "delete"
	}
	if req.DeleteNum != nil {
		rule.DeleteNum = *req.DeleteNum
	} else {
		rule.DeleteNum = 1 // 未填默认 1（gorm default tag 仅 DDL 层，ForceCreate 零值直插不走 tag）
	}

	// §59.673 审计75 V-02：type/logic 白名单（原任意字符串透传入库——
	// 非法值到评估期才静默失效）。type 仅 normal/expr·logic 仅 and/or。
	if req.Type != "" && req.Type != "normal" && req.Type != "expr" {
		Error(w, http.StatusBadRequest, 40011, "type 仅支持 normal/expr")
		return
	}
	if req.Logic != "" && req.Logic != "and" && req.Logic != "or" {
		Error(w, http.StatusBadRequest, 40011, "logic 仅支持 and/or")
		return
	}
	// §59.673 审计75 V-02：delete_num 范围护栏（0=不限语义保留〔§59.313〕·
	// 负数/爆表值拒——引擎截断语义的输入面收敛）。
	if req.DeleteNum != nil && (*req.DeleteNum < 0 || *req.DeleteNum > 10000) {
		Error(w, http.StatusBadRequest, 40011, "delete_num 超出范围 [0, 10000]")
		return
	}

	if err := dbimpl.ForceCreate(h.db, &rule); err != nil {
		Error(w, http.StatusInternalServerError, 50000, "创建规则失败")
		return
	}
	auditLog(r, "delete_rule", "create", "rule", fmt.Sprintf("%d", rule.ID), rule.Alias, "success")
	Success(w, rule)
}

func (h *DeleteRuleHandler) handleUpdate(w http.ResponseWriter, r *http.Request, id uint) {
	var rule model.DeleteRule
	if err := h.db.WithContext(r.Context()).First(&rule, id).Error; err != nil {
		Error(w, http.StatusNotFound, 40400, "规则不存在")
		return
	}

	var req map[string]interface{}
	if !decodeJSONBody(w, r, &req) {
		return
	}

	updates := make(map[string]interface{})
	if v, ok := req["alias"].(string); ok {
		updates["alias"] = v
	}
	if v, ok := req["priority"].(float64); ok {
		updates["priority"] = int(v)
	}
	if v, ok := req["enabled"].(bool); ok {
		updates["enabled"] = v
	}
	// §59.673 审计75 V-02：type/logic 白名单（update 侧对称——presence 更新
	// 前拦截非法值）。
	if v, ok := req["type"].(string); ok {
		if v != "" && v != "normal" && v != "expr" {
			Error(w, http.StatusBadRequest, 40011, "type 仅支持 normal/expr")
			return
		}
		updates["type"] = v
	}
	if v, ok := req["logic"].(string); ok {
		if v != "" && v != "and" && v != "or" {
			Error(w, http.StatusBadRequest, 40011, "logic 仅支持 and/or")
			return
		}
		updates["logic"] = v
	}
	if v, ok := req["conditions"].(string); ok {
		// 15 刀3（v0.0.1661）: 更新路径同校验（与 create 对称）。
		if err := seeding.ValidateConditions(v); err != nil {
			// §59.607 案A: 400 稳定文案（与 create 对称）
			h.logger.Warn("invalid delete rule conditions", zap.String("op", "delete_rule_update"), zap.Error(err))
			Error(w, http.StatusBadRequest, 14004, "条件校验失败，请查看服务端日志")
			return
		}
		updates["conditions"] = v
	}
	if v, ok := req["action"].(string); ok {
		updates["action"] = v
	}
	if v, ok := req["delete_num"].(float64); ok {
		// §59.673 审计75 V-02：delete_num 范围护栏（update 侧对称）。
		if v < 0 || v > 10000 {
			Error(w, http.StatusBadRequest, 40011, "delete_num 超出范围 [0, 10000]")
			return
		}
		updates["delete_num"] = int(v)
	}
	if v, ok := req["expr"].(string); ok {
		updates["expr"] = v
	}
	if v, ok := req["fit_time"].(float64); ok {
		updates["fit_time"] = int(v)
	}
	if v, ok := req["limit_speed_bytes"].(float64); ok {
		updates["limit_speed_bytes"] = int64(v)
	}
	if v, ok := req["reannounce_before"].(bool); ok {
		updates["reannounce_before"] = v
	}
	if v, ok := req["reannounce_wait_ms"].(float64); ok {
		updates["reannounce_wait_ms"] = int(v)
	}
	if v, ok := req["reannounce_retries"].(float64); ok {
		updates["reannounce_retries"] = int(v)
	}
	if v, ok := req["reannounce_interval_ms"].(float64); ok {
		updates["reannounce_interval_ms"] = int(v)
	}
	if v, ok := req["delete_companions"].(bool); ok {
		updates["delete_companions"] = v
	}
	// §59.631（回归审核③修）：action_params presence 更新
	if v, ok := req["action_params"].(string); ok {
		updates["action_params"] = v
	}
	// §59.670 刀2：解除字段 presence 更新（校验与 create 对称——
	// 合并原值后校验有效组合：release_conditions 传空串=清除解除配置〔合法
	// 语义=回到永久限速〕）。
	if v, ok := req["release_conditions"].(string); ok {
		if v != "" {
			if err := seeding.ValidateConditions(v); err != nil {
				h.logger.Warn("invalid delete rule release conditions", zap.String("op", "delete_rule_update"), zap.Error(err))
				Error(w, http.StatusBadRequest, 14006, "解除条件校验失败，请查看服务端日志")
				return
			}
		}
		updates["release_conditions"] = v
	}
	if v, ok := req["release_logic"].(string); ok {
		if v != "" && v != "and" && v != "or" {
			Error(w, http.StatusBadRequest, 14007, "release_logic 仅支持 and/or")
			return
		}
		updates["release_logic"] = v
	}
	if exprVal, ok := req["expr"].(string); ok && exprVal != "" {
		effectiveType, _ := req["type"].(string)
		if effectiveType == "" {
			effectiveType = rule.Type
		}
		if effectiveType == "expr" {
			if err := seeding.ValidateExpr(exprVal); err != nil {
				// §59.607 案A: 400 稳定文案（与 create 对称）
				h.logger.Warn("invalid delete rule expr", zap.String("op", "delete_rule_update"), zap.Error(err))
				Error(w, http.StatusBadRequest, 14003, "表达式语法错误，请查看服务端日志")
				return
			}
		}
	}
	// §59.652 配置层校验（与 create 对称——update 的 action/action_params
	// 可能只传其一·合并原值后校验有效组合）。
	effectiveAction, _ := req["action"].(string)
	if effectiveAction == "" {
		effectiveAction = rule.Action
	}
	effectiveParams, _ := req["action_params"].(string)
	if effectiveParams == "" {
		effectiveParams = rule.ActionParams
	}
	if err := validateRuleActionConfig(effectiveAction, effectiveParams); err != nil {
		Error(w, http.StatusBadRequest, 14005, err.Error())
		return
	}
	updates["updated_at"] = time.Now()

	if err := h.db.WithContext(r.Context()).Model(&rule).Updates(updates).Error; err != nil {
		Error(w, http.StatusInternalServerError, 50000, "更新规则失败")
		return
	}
	h.db.WithContext(r.Context()).First(&rule, id)
	auditLog(r, "delete_rule", "update", "rule", fmt.Sprintf("%d", id), rule.Alias, "success")
	Success(w, rule)
}

func (h *DeleteRuleHandler) handleDelete(w http.ResponseWriter, r *http.Request, id uint) {
	// §59.673 审计75 V-02：先查存在（原裸 Delete 对不存在 ID 静默成功且审计
	// "success"——接口语义与实际状态脱节）+取 alias 供审计 detail。
	var rule model.DeleteRule
	if err := h.db.WithContext(r.Context()).First(&rule, id).Error; err != nil {
		Error(w, http.StatusNotFound, 40400, "规则不存在")
		return
	}
	if err := h.db.WithContext(r.Context()).Delete(&model.DeleteRule{}, id).Error; err != nil {
		Error(w, http.StatusInternalServerError, 50000, "删除规则失败")
		return
	}
	// §59.652 附：删除规则同步剥离绑定引用——防悬空 id 残留（CSV 数值
	// 精确匹配：ParseUint 等值比较·'13'/'30' 不误伤；解析失败的项
	// 保留——脏数据不扩损）。覆盖全部绑定行（seeding/download 两域
	// role 均在同一张 seeding_client_configs）。
	// §59.655 刀4：CSV 剥离（SeedingClientConfig.delete_rule_ids）退役——
	// 列已删·绑定统一 rule_tasks+AutoPublishTask（JSON 两处）
	// §59.655 刀1：新绑定面剥离（JSON 数组）——rule_tasks（任务级
	// 绑定新表）+ AutoPublishTask（§59.652 漏网的既有缺口：任务级
	// 绑定建列〔§59.630 刀1〕后剥离未跟上——悬空 id 有 IN 查询兜底·
	// 本刀顺手补齐三处统一）。
	if berr := h.stripRuleIDFromRuleTasks(r.Context(), id); berr != nil {
		h.logger.Warn("strip deleted rule id from rule_tasks failed",
			zap.Uint("rule_id", id), zap.Error(berr))
	}
	if berr := h.stripRuleIDFromAutoPublishTasks(r.Context(), id); berr != nil {
		h.logger.Warn("strip deleted rule id from auto_publish_tasks failed",
			zap.Uint("rule_id", id), zap.Error(berr))
	}
	auditLog(r, "delete_rule", "delete", "rule", fmt.Sprintf("%d", id), rule.Alias, "success")
	Success(w, nil)
}

func (h *DeleteRuleHandler) handleTestRule(w http.ResponseWriter, r *http.Request, id uint) {
	var dr model.DeleteRule
	if err := h.db.WithContext(r.Context()).First(&dr, id).Error; err != nil {
		Error(w, http.StatusNotFound, 40400, "规则不存在")
		return
	}
	// §59.631 刀2：包名 shadow 规避（参数/局部 rule → 判定用 rule2 传 MatchRule）

	var records []model.SeedingTorrentRecord
	if err := h.db.WithContext(r.Context()).Where("status = ?", "seeding").Limit(100).Find(&records).Error; err != nil {
		Error(w, http.StatusInternalServerError, 50000, "查询活跃种子失败")
		return
	}

	type torrentWithClient struct {
		ti        *model.TorrentInfo
		clientUID uint // §59.251: range 变量遮蔽修复占位
	}
	var torrentEntries []torrentWithClient
	if h.clientMgr != nil {
		ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
		defer cancel()
		for _, clientUID := range h.clientMgr.ListClients() {
			dl, err := h.clientMgr.Get(clientUID)
			if err != nil {
				continue
			}
			ts, err := dl.GetAllTorrents(ctx)
			if err != nil {
				continue
			}
			for _, t := range ts {
				torrentEntries = append(torrentEntries, torrentWithClient{ti: t, clientUID: clientUID})
			}
		}
	}

	recordMap := make(map[string]*model.SeedingTorrentRecord, len(records))
	for i := range records {
		recordMap[strings.ToLower(records[i].InfoHash)] = &records[i]
	}

	candidates := make([]struct {
		rec *model.SeedingTorrentRecord
		ti  *model.TorrentInfo
	}, 0)

	seen := make(map[string]bool)
	for _, entry := range torrentEntries {
		ti := entry.ti
		h := strings.ToLower(ti.Hash)
		if seen[h] {
			continue
		}
		seen[h] = true
		rec, hasRec := recordMap[strings.ToLower(ti.Hash)]
		if !hasRec {
			rec = &model.SeedingTorrentRecord{
				ClientUID: entry.clientUID,
				InfoHash:  ti.Hash,
				Status:    model.SeedingStatusSeeding,
				Source:    "sync",
			}
		}
		candidates = append(candidates, struct {
			rec *model.SeedingTorrentRecord
			ti  *model.TorrentInfo
		}{rec: rec, ti: ti})
	}

	for _, rec := range records {
		h := strings.ToLower(rec.InfoHash)
		if seen[h] {
			continue
		}
		seen[h] = true
		candidates = append(candidates, struct {
			rec *model.SeedingTorrentRecord
			ti  *model.TorrentInfo
		}{rec: &rec, ti: nil})
	}

	matched := make([]map[string]interface{}, 0)
	now := time.Now()
	for _, c := range candidates {
		// §59.631 刀2（⑭ 单点化）：测试判定切 rule.MatchRule（生产判定单点——
		// 原 seeding.RuleContext+seeding 族=第三套判定实现·与生产漂移风险
		// 〔用户测试通过·生产不中——⑱ 差集实证〕）。
		rc := testRuleContext(c.rec, c.ti, now)
		hit := rule.MatchRule(rc, &dr)

		if hit {
			title := c.rec.TorrentID
			if c.ti != nil && c.ti.Name != "" {
				title = c.ti.Name
			}
			matched = append(matched, map[string]interface{}{
				"clientUID": c.rec.ClientUID,
				"infoHash":  c.rec.InfoHash,
				"siteName":  c.rec.SiteName,
				"torrentID": c.rec.TorrentID,
				"title":     title,
			})
		}
	}

	// §59.673 审计75 V-01/V-04：规则测试审计（实时扫描型操作可追溯——
	// 15s 超时+100 记录上限边界在实现内·频控由 writeLimitMW 承载）。
	auditLog(r, "delete_rule", "test", "rule", fmt.Sprintf("%d", id), dr.Alias,
		fmt.Sprintf("scanned=%d matched=%d", len(candidates), len(matched)))
	Success(w, map[string]interface{}{
		"matched":      matched,
		"total":        len(matched),
		"totalScanned": len(candidates),
		"rule":         dr,
	})
}

func (h *DeleteRuleHandler) handleTestRuleDryrun(w http.ResponseWriter, r *http.Request, id uint) {
	var dr model.DeleteRule
	if err := h.db.WithContext(r.Context()).First(&dr, id).Error; err != nil {
		Error(w, http.StatusNotFound, 40400, "规则不存在")
		return
	}

	var req struct {
		TorrentName string `json:"torrentName"`
		Size        int64  `json:"size"`
		Seeders     int    `json:"seeders"`
	}
	if !decodeJSONBody(w, r, &req) {
		return
	}

	matched := false
	reason := "未匹配"

	if dr.Type == "expr" && dr.Expr != "" {
		if err := seeding.ValidateExpr(dr.Expr); err != nil {
			// §59.607 案A 裁决: dryrun 测试端点保留详情（调试语义·纯内存构造
			// 不触达真实用户数据·04 §8「调试类可留」）——只补日志不改响应
			h.logger.Warn("delete rule dryrun expr invalid", zap.String("op", "delete_rule_dryrun"), zap.Any("id", dr.ID), zap.Error(err))
			reason = "表达式语法错误: " + err.Error()
		} else {
			rc := &seeding.RuleContext{
				Record: &model.SeedingTorrentRecord{
					SiteName: "test",
					Status:   model.SeedingStatusSeeding,
					Discount: model.DiscountNone,
					HasHR:    false,
					IsFree:   false,
				},
				Torrent: &model.TorrentInfo{
					Name:        req.TorrentName,
					TotalSize:   req.Size,
					NumComplete: req.Seeders,
				},
				FreeSpace: -1,
				Now:       time.Now(),
			}
			ok, err := seeding.EvalExprForTest(dr.Expr, rc)
			if err != nil {
				// §59.607 案A 裁决: dryrun 保留详情（同上）——只补日志
				h.logger.Warn("delete rule dryrun eval failed", zap.String("op", "delete_rule_dryrun"), zap.Any("id", dr.ID), zap.Error(err))
				reason = "表达式求值错误: " + err.Error()
			} else if ok {
				matched = true
				reason = "表达式匹配: " + dr.Expr
			}
		}
	}

	if !matched && dr.Conditions != "" {
		// §59.631 刀2（⑭ 单点化——回归审核 C 修）：dryrun 判定同切 rule.MatchRule
		rc := &rule.Context{
			SiteName:    "test",
			Status:      "seeding",
			Discount:    string(model.DiscountNone),
			ClientUID:   1,
			TorrentID:   "test",
			Name:        req.TorrentName,
			TotalSize:   req.Size,
			NumComplete: req.Seeders,
			FreeSpace:   -1,
			Now:         time.Now(),
		}
		if rule.MatchRule(rc, &dr) {
			matched = true
			conditions := rule.ParseConditions(dr.Conditions)
			reason = fmt.Sprintf("条件匹配: %d 个条件", len(conditions))
		}
	}

	Success(w, map[string]interface{}{
		"matched": matched,
		"reason":  reason,
		"ruleId":  id,
	})
}

// testRuleContext §59.631 刀2（⑭）：测试路径的 rule.Context 构造（生产判定
// 单点对接——字段映射对齐 toRuleContext 同义）。
func testRuleContext(rec *model.SeedingTorrentRecord, ti *model.TorrentInfo, now time.Time) *rule.Context {
	ctx := &rule.Context{
		Now: now,
	}
	if rec != nil {
		ctx.SiteName = rec.SiteName
		ctx.Status = string(rec.Status)
		ctx.IsFree = rec.IsFree
		ctx.HasHR = rec.HasHR
		ctx.HRSeedTimeH = rec.HRSeedTimeH
		ctx.Discount = string(rec.Discount)
		ctx.ClientUID = rec.ClientUID
		ctx.TorrentID = rec.TorrentID
		ctx.FreeLevel = rec.FreeLevel
		ctx.Source = rec.Source
		ctx.LastActionBy = rec.LastActionBy
		ctx.Unregistered = rec.Unregistered
		ctx.UnregisteredMsg = rec.UnregisteredMsg
		ctx.SubscriptionID = rec.SubscriptionID
		ctx.FreeEndAt = rec.FreeEndAt
	}
	if ti != nil {
		ctx.InfoHash = ti.Hash
		ctx.Name = ti.Name
		ctx.SavePath = ti.SavePath
		ctx.TotalSize = ti.TotalSize
		ctx.TrackerURL = ti.TrackerURL
		ctx.Category = ti.Category
		ctx.Tags = ti.Tags
		ctx.Ratio = ti.Ratio
		ctx.Progress = ti.Progress
		ctx.UploadSpeed = ti.UploadSpeed
		ctx.DownloadSpeed = ti.DownloadSpeed
		ctx.Uploaded = ti.Uploaded
		ctx.Downloaded = ti.Downloaded
		ctx.SeedTime = ti.SeedTime
		ctx.State = ti.State
		ctx.ErrorMsg = ti.Error
		ctx.NumComplete = ti.NumComplete
		ctx.NumIncomplete = ti.NumIncomplete
		ctx.IsFinished = ti.IsFinished
		ctx.IsPaused = ti.IsPaused
		ctx.AddedAt = ti.AddedAt
	}
	return ctx
}

// stripRuleIDFromRuleTasks §59.655 刀1：从 rule_tasks 全部的 rule_ids
// JSON 数组中剥离指定 ruleID（数值精确匹配·解析失败行保守跳过——
// 对齐 CSV 剥离历史惯例〔removeRuleIDFromCSV 已退役〕）。剥离后为空数组的任务保留
// （绑定归零而非删行——对齐配置行语义）。
func (h *DeleteRuleHandler) stripRuleIDFromRuleTasks(ctx context.Context, ruleID uint) error {
	var tasks []model.RuleTask
	if err := h.db.WithContext(ctx).Find(&tasks).Error; err != nil {
		return err
	}
	for i := range tasks {
		t := &tasks[i]
		if t.RuleIDs == "" {
			continue
		}
		kept, hit := removeRuleIDFromJSON(t.RuleIDs, ruleID)
		if !hit {
			continue
		}
		if err := h.db.WithContext(ctx).Model(&model.RuleTask{}).
			Where("id = ?", t.ID).
			Update("rule_ids", kept).Error; err != nil {
			return fmt.Errorf("update rule_task %d: %w", t.ID, err)
		}
	}
	return nil
}

// stripRuleIDFromAutoPublishTasks §59.655 刀1：从 AutoPublishTask 全部
// rule_ids JSON 数组中剥离——补 §59.652 漏网的既有缺口（任务级绑定
// 建列〔§59.630 刀1〕后剥离未跟上·悬空 id 此前仅靠 ListRulesByIDs
// IN 查询兜底容忍）。
func (h *DeleteRuleHandler) stripRuleIDFromAutoPublishTasks(ctx context.Context, ruleID uint) error {
	var tasks []model.AutoPublishTask
	if err := h.db.WithContext(ctx).Find(&tasks).Error; err != nil {
		return err
	}
	for i := range tasks {
		t := &tasks[i]
		if t.RuleIDs == "" {
			continue
		}
		kept, hit := removeRuleIDFromJSON(t.RuleIDs, ruleID)
		if !hit {
			continue
		}
		if err := h.db.WithContext(ctx).Model(&model.AutoPublishTask{}).
			Where("id = ?", t.ID).
			Update("rule_ids", kept).Error; err != nil {
			return fmt.Errorf("update auto_publish_task %d: %w", t.ID, err)
		}
	}
	return nil
}

// removeRuleIDFromJSON JSON 数组数值精确剥离：返回（新 JSON·是否命中）。
// 解析失败保守返回原文（脏数据不扩损——CSV 版同款惯例）。
func removeRuleIDFromJSON(raw string, ruleID uint) (string, bool) {
	var ids []int
	if err := json.Unmarshal([]byte(raw), &ids); err != nil {
		return raw, false
	}
	kept := make([]int, 0, len(ids))
	hit := false
	for _, id := range ids {
		if uint(id) == ruleID {
			hit = true
			continue
		}
		kept = append(kept, id)
	}
	if !hit {
		return raw, false
	}
	b, err := json.Marshal(kept)
	if err != nil {
		return raw, false
	}
	return string(b), true
}
