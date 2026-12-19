package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/ranfish/pt-forward/internal/model"
	"github.com/ranfish/pt-forward/internal/publish"
	"github.com/ranfish/pt-forward/internal/setting"
	"go.uber.org/zap"
	"gorm.io/gorm"
)

type LifecycleHandler struct {
	db     *gorm.DB
	logger *zap.Logger
	// §59.666 审计71 V-01: 背压控制器接线（GET 读真状态·PUT 驱动运行中
	// 配置——原接口只读写 settings 的「配置幻象」）
	backpressureCtrl *publish.BackpressureController
}

func NewLifecycleHandler(db *gorm.DB, logger *zap.Logger) *LifecycleHandler {
	return &LifecycleHandler{db: db, logger: logger}
}

// SetBackpressureController §59.666 审计71 V-01: 控制器注入（main 接线）。
func (h *LifecycleHandler) SetBackpressureController(c *publish.BackpressureController) {
	h.backpressureCtrl = c
}

func (h *LifecycleHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	path := r.URL.Path
	trimmed := strings.TrimRight(path, "/")

	switch {
	case strings.HasSuffix(trimmed, "/lifecycle/config"):
		switch r.Method {
		case http.MethodGet:
			h.handleGetConfig(w, r)
		case http.MethodPut:
			h.handleUpdateConfig(w, r)
		default:
			methodNotAllowed(w)
		}
		return

	case strings.HasSuffix(trimmed, "/lifecycle/backpressure"):
		switch r.Method {
		case http.MethodGet:
			h.handleBackpressure(w, r)
		case http.MethodPut:
			h.handleUpdateBackpressure(w, r)
		default:
			methodNotAllowed(w)
		}
		return
	}

	Error(w, http.StatusNotFound, 40400, "接口不存在")
}

func (h *LifecycleHandler) handleGetConfig(w http.ResponseWriter, r *http.Request) {
	// §59.666 审计71 V-02: 阈值真值回读（引擎 readlifecycle.go 消费的
	// 是 INT 阈值〔parse>0 才生效〕——原接口把 pause/delete 当 bool 回读
	// 「true」→引擎 parseInt=0→恒忽略·页面值从未生效）。checkInterval/
	// maxConcurrentChecks 无任何消费方（调度固定 */30）——摘除（死字段）。
	config := map[string]interface{}{
		"pauseSeeders":    0,
		"deleteSeeders":   0,
		"deleteSeedHours": 720,
	}

	if val, err := h.getSetting(r, "lifecycle.pause_seeders"); err == nil {
		if n, perr := strconv.Atoi(strings.TrimSpace(val)); perr == nil && n >= 0 {
			config["pauseSeeders"] = n
		}
	}
	if val, err := h.getSetting(r, "lifecycle.delete_seeders"); err == nil {
		if n, perr := strconv.Atoi(strings.TrimSpace(val)); perr == nil && n >= 0 {
			config["deleteSeeders"] = n
		}
	}
	if val, err := h.getSetting(r, "lifecycle.delete_seed_hours"); err == nil {
		if n, perr := strconv.Atoi(strings.TrimSpace(val)); perr == nil && n >= 0 {
			config["deleteSeedHours"] = n
		}
	}

	Success(w, config)
}

func (h *LifecycleHandler) handleUpdateConfig(w http.ResponseWriter, r *http.Request) {
	// §59.666 审计71 V-02/V-03/V-04: 阈值模型统一（int·0=不启用）+边界
	// 校验+错误回传+审计。§59.752/V-1917-02: 订阅级三字段已弃用断链
	// 〔json:"-"·getEffectiveConfig 仅全局阈值〕——注释同步。
	var req struct {
		PauseSeeders    *int `json:"pauseSeeders"`
		DeleteSeeders   *int `json:"deleteSeeders"`
		DeleteSeedHours *int `json:"deleteSeedHours"`
	}
	if !decodeJSONBody(w, r, &req) {
		return
	}
	saves := [][3]interface{}{} // key, value, bound
	if req.PauseSeeders != nil {
		if *req.PauseSeeders < 0 || *req.PauseSeeders > 100000 {
			Error(w, http.StatusBadRequest, 40001, "pauseSeeders 需 0-100000（0=不启用·做种人数达到 N 时暂停）")
			return
		}
		saves = append(saves, [3]interface{}{"lifecycle.pause_seeders", strconv.Itoa(*req.PauseSeeders), *req.PauseSeeders})
	}
	if req.DeleteSeeders != nil {
		if *req.DeleteSeeders < 0 || *req.DeleteSeeders > 100000 {
			Error(w, http.StatusBadRequest, 40001, "deleteSeeders 需 0-100000（0=不启用·做种人数低于 N 时阻止删除）")
			return
		}
		saves = append(saves, [3]interface{}{"lifecycle.delete_seeders", strconv.Itoa(*req.DeleteSeeders), *req.DeleteSeeders})
	}
	if req.DeleteSeedHours != nil {
		if *req.DeleteSeedHours < 0 || *req.DeleteSeedHours > 87600 {
			Error(w, http.StatusBadRequest, 40001, "deleteSeedHours 需 0-87600（0=不启用）")
			return
		}
		saves = append(saves, [3]interface{}{"lifecycle.delete_seed_hours", strconv.Itoa(*req.DeleteSeedHours), *req.DeleteSeedHours})
	}
	for _, s := range saves {
		if err := h.saveSetting(r, s[0].(string), s[1].(string)); err != nil {
			Error(w, http.StatusInternalServerError, 50000, "保存失败（详情见服务端日志）")
			return
		}
	}
	if len(saves) > 0 {
		auditLog(r, "lifecycle", "config_update", "lifecycle", "",
			fmt.Sprintf(`{"saves":%d}`, len(saves)), "success")
	}
	Success(w, map[string]interface{}{"saved": true})
}

func (h *LifecycleHandler) handleBackpressure(w http.ResponseWriter, r *http.Request) {
	// §59.666 审计71 V-01: 真状态（控制器接线后——活跃计数/队列深度/
	// 限流判定全部真实；原接口拼 queueDepth=0/maxQueue=256 幻象）。
	if h.backpressureCtrl != nil {
		st := h.backpressureCtrl.Status()
		Success(w, map[string]interface{}{
			"queueDepth":             st.QueueDepth,
			"maxQueueDepth":          st.MaxQueueDepth,
			"activePublishes":        st.ActivePublishes,
			"maxConcurrentPublishes": st.MaxConcurrentPublishes,
			"bandwidthLimitKB":       0,
			"isThrottled":            st.IsThrottled,
			"pauseOnPressure":        st.PauseOnPressure,
		})
		return
	}
	// 控制器未接线形态（测试/降级）——DB 推导兜底（旧形态语义）
	var activePublishes int64
	if err := h.db.WithContext(r.Context()).Model(&model.PublishCandidate{}).Where("publish_status = ?", "publishing").Count(&activePublishes).Error; err != nil {
		h.logger.Warn("query failed", zap.Error(err))
	}
	maxConcurrent := int64(128)
	if val, err := h.getSettingFromDB(r, "lifecycle.max_concurrent_publishes"); err == nil && val != "" {
		if n, err := parseInt64(val); err == nil {
			maxConcurrent = n
		}
	}
	pauseOnPressure := false
	if val, err := h.getSettingFromDB(r, "lifecycle_backpressure"); err == nil && val != "" {
		var cfg map[string]interface{}
		if json.Unmarshal([]byte(val), &cfg) == nil {
			if v, ok := cfg["pause_on_pressure"]; ok {
				if b, ok := v.(bool); ok {
					pauseOnPressure = b
				}
			}
		}
	}
	Success(w, map[string]interface{}{
		"queueDepth":             0,
		"maxQueueDepth":          256,
		"activePublishes":        activePublishes,
		"maxConcurrentPublishes": maxConcurrent,
		"bandwidthLimitKB":       0,
		"isThrottled":            activePublishes >= maxConcurrent,
		"pauseOnPressure":        pauseOnPressure,
	})
}

func (h *LifecycleHandler) handleUpdateBackpressure(w http.ResponseWriter, r *http.Request) {
	// §59.666 审计71 V-01/V-03/V-04: 校验+错误回传+审计+驱动运行中控制器
	var req struct {
		MaxConcurrent   *int  `json:"max_concurrent"`
		PauseOnPressure *bool `json:"pause_on_pressure"`
	}
	if !decodeJSONBody(w, r, &req) {
		return
	}
	if req.MaxConcurrent != nil {
		if *req.MaxConcurrent < 1 || *req.MaxConcurrent > 1024 {
			Error(w, http.StatusBadRequest, 40001, "max_concurrent 需 1-1024（并发满时波次发布/压力拒发）")
			return
		}
	}

	existing := map[string]interface{}{}
	if val, err := h.getSettingFromDB(r, "lifecycle_backpressure"); err == nil && val != "" {
		if jsonErr := json.Unmarshal([]byte(val), &existing); jsonErr != nil {
			h.logger.Warn("parse existing backpressure config failed", zap.Error(jsonErr))
		}
	}

	if req.MaxConcurrent != nil {
		existing["max_concurrent"] = *req.MaxConcurrent
	}
	if req.PauseOnPressure != nil {
		existing["pause_on_pressure"] = *req.PauseOnPressure
	}

	data, err := json.Marshal(existing)
	if err != nil {
		Error(w, http.StatusBadRequest, 400, "failed to marshal backpressure config")
		return
	}
	if err := h.saveSetting(r, "lifecycle_backpressure", string(data)); err != nil {
		Error(w, http.StatusInternalServerError, 50000, "保存失败（详情见服务端日志）")
		return
	}
	// §59.666 审计71 V-01: 驱动运行中控制器（原只写 settings——改完要
	// 重启才「可能」生效〔实际从未生效——无消费方〕）
	if h.backpressureCtrl != nil {
		h.backpressureCtrl.UpdateConfig(publish.LoadBackpressureConfigFromSetting(string(data)))
	}
	auditLog(r, "lifecycle", "backpressure_update", "lifecycle", "",
		fmt.Sprintf(`{"max_concurrent":%v,"pause_on_pressure":%v}`,
			existing["max_concurrent"], existing["pause_on_pressure"]), "success")
	Success(w, existing)
}

func (h *LifecycleHandler) getSetting(r *http.Request, key string) (string, error) {
	var s setting.Setting
	err := h.db.WithContext(r.Context()).Where("key = ?", key).First(&s).Error
	return s.Value, err
}

func (h *LifecycleHandler) getSettingFromDB(r *http.Request, key string) (string, error) {
	var s struct {
		Value string `gorm:"column:value"`
	}
	err := h.db.WithContext(r.Context()).Table("system_settings").Where("key = ?", key).First(&s).Error
	return s.Value, err
}

// saveSetting §59.666 审计71 V-03: 错误上抛（原吞错——DB 写失败接口仍
// 返回成功=「保存成功但没生效」假阳性）。
func (h *LifecycleHandler) saveSetting(r *http.Request, key, value string) error {
	ctx := context.Background()
	if r != nil {
		ctx = r.Context()
	}
	var s setting.Setting
	result := h.db.WithContext(ctx).Where("`key` = ?", key).First(&s)
	if result.Error != nil {
		if err := h.db.WithContext(ctx).Create(&setting.Setting{Key: key, Value: value}).Error; err != nil {
			h.logger.Error("saveSetting: create failed", zap.String("key", key), zap.Error(err))
			return err
		}
	} else {
		if err := h.db.WithContext(ctx).Model(&s).Update("value", value).Error; err != nil {
			h.logger.Error("saveSetting: update failed", zap.String("key", key), zap.Error(err))
			return err
		}
	}
	return nil
}
