package api

import (
	"fmt"
	"net/http"
	"strings"

	"github.com/ranfish/pt-forward/internal/model"
	"go.uber.org/zap"
	"gorm.io/gorm"
)

type FingerprintHandler struct {
	db     *gorm.DB
	logger *zap.Logger
}

func NewFingerprintHandler(db *gorm.DB, logger *zap.Logger) *FingerprintHandler {
	return &FingerprintHandler{db: db, logger: logger}
}

func (h *FingerprintHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	path := r.URL.Path
	trimmed := strings.TrimRight(path, "/")

	switch {
	case trimmed == "/api/v1/fingerprints" || trimmed == "/api/v1/fingerprints/":
		if r.Method == http.MethodGet {
			h.handleList(w, r)
		} else {
			methodNotAllowed(w)
		}
		return

	case strings.HasSuffix(trimmed, "/fingerprints/search"):
		h.handleSearch(w, r)
		return

	case strings.HasSuffix(trimmed, "/fingerprints/cache"):
		if r.Method == http.MethodDelete {
			h.handleDeleteCache(w, r)
		} else {
			methodNotAllowed(w)
		}
		return
	}

	if strings.Contains(trimmed, "/fingerprints/") {
		id, err := parseUintParam(trimmed, "/api/v1/fingerprints/")
		if err != nil {
			Error(w, http.StatusBadRequest, 40001, "无效的指纹 ID")
			return
		}
		switch r.Method {
		case http.MethodGet:
			h.handleGet(w, r, id)
		case http.MethodDelete:
			h.handleDelete(w, r, id)
		default:
			methodNotAllowed(w)
		}
		return
	}

	Error(w, http.StatusNotFound, 40400, "接口不存在")
}

func (h *FingerprintHandler) handleList(w http.ResponseWriter, r *http.Request) {
	page, pageSize := parsePagination(r) // §59.552 统一（100→200 有意放宽）
	offset := (page - 1) * pageSize

	q := h.db.WithContext(r.Context()).Model(&model.ContentFingerprint{})
	if siteName := r.URL.Query().Get("siteName"); siteName != "" {
		q = q.Where("site_name = ?", siteName)
	}

	var total int64
	if err := q.Count(&total).Error; err != nil {
		Error(w, http.StatusInternalServerError, 50000, "查询指纹总数失败")
		return
	}

	var fingerprints []model.ContentFingerprint
	if err := q.Order("created_at DESC").Offset(offset).Limit(pageSize).Find(&fingerprints).Error; err != nil {
		Error(w, http.StatusInternalServerError, 50000, "查询指纹失败")
		return
	}

	Success(w, map[string]interface{}{
		"items": fingerprints,
		"total": total,
		"page":  page,
	})
}

func (h *FingerprintHandler) handleGet(w http.ResponseWriter, r *http.Request, id uint) {
	var fp model.ContentFingerprint
	if err := h.db.WithContext(r.Context()).First(&fp, id).Error; err != nil {
		Error(w, http.StatusNotFound, 40400, "指纹不存在")
		return
	}
	Success(w, fp)
}

func (h *FingerprintHandler) handleSearch(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		methodNotAllowed(w)
		return
	}

	q := h.db.WithContext(r.Context()).Model(&model.ContentFingerprint{})
	if infoHash := r.URL.Query().Get("infoHash"); infoHash != "" {
		q = q.Where("info_hash = ?", infoHash)
	} else if piecesHash := r.URL.Query().Get("piecesHash"); piecesHash != "" {
		q = q.Where("pieces_hash = ?", piecesHash)
	} else {
		Error(w, http.StatusBadRequest, 40001, "需要 infoHash 或 piecesHash 参数")
		return
	}

	var fingerprints []model.ContentFingerprint
	if err := q.Find(&fingerprints).Error; err != nil {
		Error(w, http.StatusInternalServerError, 50000, "搜索指纹失败")
		return
	}

	Success(w, map[string]interface{}{
		"items": fingerprints,
		"total": len(fingerprints),
	})
}

func (h *FingerprintHandler) handleDelete(w http.ResponseWriter, r *http.Request, id uint) {
	// §59.676 审计78 V-04：先查存在（原裸 Delete 静默成功——73/74/75 同款
	// 语义收敛）+对象摘要供审计（info_hash 截断=V-05 脱敏口径同款）。
	var fp model.ContentFingerprint
	if err := h.db.WithContext(r.Context()).First(&fp, id).Error; err != nil {
		Error(w, http.StatusNotFound, 40400, "指纹不存在")
		return
	}
	if err := h.db.WithContext(r.Context()).Delete(&model.ContentFingerprint{}, id).Error; err != nil {
		Error(w, http.StatusInternalServerError, 50000, "删除指纹失败")
		return
	}
	// §59.676 审计78 V-04：指纹删除审计（数据资产销毁型操作必留痕——
	// 对象摘要=站点+hash 截断）。
	auditLog(r, "fingerprint", "delete", "fingerprint", fmt.Sprintf("%d", id),
		fmt.Sprintf("%s %s", fp.SiteName, truncateHash78(fp.InfoHash)), "success")
	Success(w, nil)
}

func (h *FingerprintHandler) handleDeleteCache(w http.ResponseWriter, r *http.Request) {
	result := h.db.WithContext(r.Context()).Where("1 = 1").Delete(&model.SearchCache{})
	if result.Error != nil {
		Error(w, http.StatusInternalServerError, 50000, "清理缓存失败")
		return
	}
	// §59.676 审计78 V-04/V-05：缓存清理审计（影响行数——范围性重置操作
	// 必留痕。范围化不预实施：搜索缓存=性能缓存可重建·全表清=合法运维
	// 语义·非数据资产）。
	auditLog(r, "fingerprint", "clear_cache", "cache", "",
		fmt.Sprintf("deleted=%d", result.RowsAffected), "success")
	Success(w, map[string]interface{}{
		"deleted": result.RowsAffected,
	})
}

// truncateHash78 §59.676 审计78：hash 截断（stamp.go [:10] 先例形态——
// 审计 detail 排障可辨认可·全值不落）。
func truncateHash78(h string) string {
	if len(h) <= 10 {
		return h
	}
	return h[:10]
}
