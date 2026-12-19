package api

import (
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/ranfish/pt-forward/internal/model"
	"github.com/ranfish/pt-forward/internal/ptgen"
	"github.com/ranfish/pt-forward/internal/util"
	"go.uber.org/zap"
	"gorm.io/gorm"
)

type PTGenHandler struct {
	db           *gorm.DB
	logger       *zap.Logger
	provider     *ptgen.Provider
	settingsRepo ptgen.SettingGetter // §59.656 刀1 回归：TTL 键化
}

func NewPTGenHandler(db *gorm.DB, logger *zap.Logger, settingsRepo ptgen.SettingGetter) *PTGenHandler {
	return &PTGenHandler{
		db:           db,
		logger:       logger,
		provider:     ptgen.NewProvider(db, logger, settingsRepo),
		settingsRepo: settingsRepo,
	}
}

func (h *PTGenHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	path := r.URL.Path
	trimmed := strings.TrimRight(path, "/")

	switch {
	case trimmed == "/api/v1/ptgen/query" || trimmed == "/api/v1/ptgen/query/":
		if r.Method == http.MethodPost {
			h.handleQuery(w, r)
		} else {
			methodNotAllowed(w)
		}
		return

	case trimmed == "/api/v1/ptgen/cache" || trimmed == "/api/v1/ptgen/cache/":
		switch r.Method {
		case http.MethodGet:
			h.handleListCache(w, r)
		case http.MethodDelete:
			h.handleCleanCache(w, r)
		default:
			methodNotAllowed(w)
		}
		return
	}

	Error(w, http.StatusNotFound, 40400, "接口不存在")
}

func (h *PTGenHandler) handleQuery(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Query string `json:"query"`
	}
	if !decodeJSONBody(w, r, &req) {
		return
	}
	if req.Query == "" {
		Error(w, http.StatusBadRequest, 40001, "query 不能为空")
		return
	}

	// §59.677 审计79 V-01：查询审计（外部请求触发器可追溯——查询词截断
	// 〔V-04 脱敏口径〕+成败分流〔78 defer 模式·对齐「业务结论后记账」〕）。
	queryResult := "success"
	defer func() {
		auditLog(r, "ptgen", "query", "query", "", truncate79(req.Query), queryResult)
	}()
	result, err := h.provider.Query(r.Context(), req.Query)
	if err != nil {
		queryResult = "fail"
		// §59.565 刀D1 同款：err 细节入服务端日志·对外收敛（结构化分类
		// 在 provider 错误码族 ErrPTGenRemote/Response——handler 收敛=
		// 透传收敛既有定案）。
		h.logger.Warn("ptgen query failed", zap.String("op", "ptgen_query"), zap.String("query", truncate79(req.Query)), zap.Error(err))
		Error(w, http.StatusBadGateway, 50001, "PTGen 查询失败，请稍后重试")
		return
	}

	Success(w, result)
}

func (h *PTGenHandler) handleListCache(w http.ResponseWriter, r *http.Request) {
	page, pageSize := parsePagination(r) // §59.552 统一（100→200 有意放宽）
	offset := (page - 1) * pageSize

	q := h.db.WithContext(r.Context()).Model(&model.PTGenCache{})
	if keyword := r.URL.Query().Get("keyword"); keyword != "" {
		// 13 刀2（v0.0.1656）: V-02 根修——原 NewReplacer 转义后两条 LIKE
		// 均无 ESCAPE 子句·SQLite 下 \% 是字面两字符·查字面 % 反漏匹配
		// （实测查 100%done 返回空）。收编 util.LikeEscape 公共单点
		// （转义+ESCAPE 成对铁律·13 篇刀1）。
		like := util.LikeContains(keyword)
		q = q.Where("query_key LIKE ?"+util.LikeEscapeSuffix+" OR chinese_title LIKE ?"+util.LikeEscapeSuffix, like, like)
	}

	var total int64
	if err := q.Count(&total).Error; err != nil {
		Error(w, http.StatusInternalServerError, 50000, "查询缓存总数失败")
		return
	}

	var caches []model.PTGenCache
	if err := q.Order("updated_at DESC").Offset(offset).Limit(pageSize).Find(&caches).Error; err != nil {
		Error(w, http.StatusInternalServerError, 50000, "查询缓存失败")
		return
	}

	Success(w, map[string]interface{}{
		"items": caches,
		"total": total,
		"page":  page,
	})
}

func (h *PTGenHandler) handleCleanCache(w http.ResponseWriter, r *http.Request) {
	retainDays := 30
	if d := r.URL.Query().Get("retainDays"); d != "" {
		if v, err := strconv.Atoi(d); err == nil && v > 0 {
			// §59.677 审计79 V-03：范围护栏 [1,365]（原仅 >0——超长
			// 保留期=缓存永不清理的合法配置·异常值〔负数已拒〕+超限
			// 拒绝〔365 天=一年·运维合理上限〕）。
			if v > 365 {
				Error(w, http.StatusBadRequest, 40014, "retainDays 超出范围 [1, 365]")
				return
			}
			retainDays = v
		}
	}

	deleted, err := h.provider.CleanExpiredCache(r.Context(), retainDays)
	if err != nil {
		Error(w, http.StatusInternalServerError, 50000, "清理缓存失败")
		return
	}

	// §59.677 审计79 V-01/V-04：缓存清理审计（范围+影响行数——数据
	// 销毁型操作必留痕）。
	auditLog(r, "ptgen", "clean_cache", "cache", "",
		fmt.Sprintf("retainDays=%d deleted=%d", retainDays, deleted), "success")
	Success(w, map[string]interface{}{
		"deleted":    deleted,
		"retainDays": retainDays,
	})
}

// truncate79 §59.677 审计79：查询词截断（审计 detail/日志——查询词含
// tid/链接等·截断保辨识零全值）。stamp.go [:10] 先例同族。
func truncate79(s string) string {
	if len(s) <= 32 {
		return s
	}
	return s[:32] + "..."
}
