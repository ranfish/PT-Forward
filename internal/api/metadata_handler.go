package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/ranfish/pt-forward/internal/model"
	"go.uber.org/zap"
	"gorm.io/gorm"
)

type MetadataHandler struct {
	db     *gorm.DB
	logger *zap.Logger
	// §59.598 钩②: meta 审核写点→重算物化状态回调（闭包注入——
	// §59.577 SetGroupKindChecker 先例·PublishTorrentsHandler 装配期注入）
	onMetaChanged func(ctx context.Context, infoHashes []string)
}

func NewMetadataHandler(db *gorm.DB, logger *zap.Logger) *MetadataHandler {
	return &MetadataHandler{db: db, logger: logger}
}

// SetOnMetaChanged §59.598: 审核写点重算回调注入（nil 容忍——单测）。
func (h *MetadataHandler) SetOnMetaChanged(f func(ctx context.Context, infoHashes []string)) {
	h.onMetaChanged = f
}

func (h *MetadataHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	path := strings.TrimRight(r.URL.Path, "/")
	switch {
	case strings.HasSuffix(path, "/metadata/type") && r.Method == http.MethodPut:
		h.handleUpdateType(w, r)
	case strings.HasSuffix(path, "/metadata/review") && r.Method == http.MethodPut:
		h.handleReview(w, r)
	case strings.HasSuffix(path, "/metadata") && r.Method == http.MethodGet:
		h.handleGet(w, r)
	case strings.HasSuffix(path, "/metadata") && r.Method == http.MethodPut:
		h.handleUpdate(w, r)
	case strings.Contains(path, "/metadata/") && r.Method == http.MethodGet:
		h.handleGetByHash(w, r)
	case strings.HasSuffix(path, "/metadata") && r.Method == http.MethodDelete:
		h.handleDelete(w, r)
	default:
		Error(w, http.StatusNotFound, 40400, "接口不存在")
	}
}

func (h *MetadataHandler) handleGet(w http.ResponseWriter, r *http.Request) {
	infoHash := r.URL.Query().Get("info_hash")
	siteName := r.URL.Query().Get("site_name")
	if infoHash == "" {
		Error(w, http.StatusBadRequest, 40001, "info_hash is required")
		return
	}

	query := h.db.WithContext(r.Context()).Model(&model.TorrentMetadata{}).
		Where("info_hash = ?", infoHash)
	if siteName != "" {
		query = query.Where("site_name = ?", siteName)
	}

	var records []model.TorrentMetadata
	if err := query.Order("updated_at DESC").Find(&records).Error; err != nil {
		Error(w, http.StatusInternalServerError, 50000, "查询 metadata 失败")
		return
	}

	type metaItem struct {
		model.TorrentMetadata
		TagsList        []string `json:"tagsList"`
		FlagsList       []string `json:"flagsList"`
		ScreenshotsList []string `json:"screenshotsList"`
	}

	items := make([]metaItem, 0, len(records))
	for _, rec := range records {
		item := metaItem{TorrentMetadata: rec}
		if rec.Tags != "" {
			_ = json.Unmarshal([]byte(rec.Tags), &item.TagsList) // 非法 JSON → 空列表回退（列本可含非 JSON 旧值）
		}
		if rec.Flags != "" {
			_ = json.Unmarshal([]byte(rec.Flags), &item.FlagsList) // 非法 JSON → 空列表回退（列本可含非 JSON 旧值）
		}
		if rec.Screenshots != "" {
			_ = json.Unmarshal([]byte(rec.Screenshots), &item.ScreenshotsList) // 非法 JSON → 空列表回退（列本可含非 JSON 旧值）
		}
		items = append(items, item)
	}

	Success(w, map[string]interface{}{
		"items": items,
		"total": len(items),
	})
}

func (h *MetadataHandler) handleGetByHash(w http.ResponseWriter, r *http.Request) {
	parts := strings.Split(r.URL.Path, "/")
	if len(parts) == 0 {
		Error(w, http.StatusBadRequest, 40001, "缺少 info_hash")
		return
	}
	infoHash := parts[len(parts)-1]

	var meta model.TorrentMetadata
	if err := h.db.WithContext(r.Context()).
		Where("info_hash = ?", infoHash).
		Order("updated_at DESC").
		First(&meta).Error; err != nil {
		Success(w, map[string]interface{}{"exists": false})
		return
	}

	Success(w, map[string]interface{}{"exists": true, "metadata": meta})
}

func (h *MetadataHandler) handleDelete(w http.ResponseWriter, r *http.Request) {
	infoHash := r.URL.Query().Get("info_hash")
	siteName := r.URL.Query().Get("site_name")
	if infoHash == "" {
		Error(w, http.StatusBadRequest, 40001, "info_hash is required")
		return
	}

	query := h.db.WithContext(r.Context()).Where("info_hash = ?", infoHash)
	if siteName != "" {
		query = query.Where("site_name = ?", siteName)
	}

	// §59.603 刀2: 删前取 hash 集（删后行没了拿不到）
	var delHashes []string
	query2 := h.db.WithContext(r.Context()).Model(&model.TorrentMetadata{}).
		Where("info_hash = ?", infoHash)
	if siteName != "" {
		query2 = query2.Where("site_name = ?", siteName)
	}
	query2.Pluck("info_hash", &delHashes)

	if err := query.Delete(&model.TorrentMetadata{}).Error; err != nil {
		Error(w, http.StatusInternalServerError, 50000, "删除 metadata 失败")
		return
	}
	// §59.603 刀2: meta 删除→重算物化（陈旧值防线——删后簇判定输入变化）
	if h.onMetaChanged != nil && len(delHashes) > 0 {
		h.onMetaChanged(r.Context(), delHashes)
	}
	// §59.660 审计68 V-03: 删除审计（detail=影响行数）
	auditLog(r, "metadata", "delete", "torrent", "", fmt.Sprintf(`{"count":%d}`, len(delHashes)), "success")
	Success(w, map[string]interface{}{"success": true})
}

func (h *MetadataHandler) handleUpdateType(w http.ResponseWriter, r *http.Request) {
	var req struct {
		InfoHash     string `json:"infoHash"`
		SiteName     string `json:"siteName"`
		StandardType string `json:"standardType"`
	}
	if !decodeJSONBody(w, r, &req) {
		return
	}
	if req.InfoHash == "" || req.StandardType == "" {
		Error(w, http.StatusBadRequest, 40001, "info_hash 和 standard_type 不能为空")
		return
	}

	validTypes := map[string]bool{
		"category.movie": true, "category.tv_series": true,
		"category.animation": true, "category.documentaries": true,
		"category.tv_shows": true, "category.music": true,
		"category.sports": true,
	}
	if !validTypes[req.StandardType] {
		Error(w, http.StatusBadRequest, 40001, "无效的 standard_type: "+req.StandardType)
		return
	}

	query := h.db.WithContext(r.Context()).Model(&model.TorrentMetadata{}).
		Where("info_hash = ?", req.InfoHash)
	if req.SiteName != "" {
		query = query.Where("site_name = ?", req.SiteName)
	}

	result := query.Update("standard_type", req.StandardType)
	if result.Error != nil {
		Error(w, http.StatusInternalServerError, 50000, "更新失败")
		return
	}
	if result.RowsAffected == 0 {
		meta := &model.TorrentMetadata{
			InfoHash:     req.InfoHash,
			SiteName:     req.SiteName,
			StandardType: req.StandardType,
			FetchSource:  "manual",
		}
		if err := h.db.WithContext(r.Context()).Create(meta).Error; err != nil {
			Error(w, http.StatusInternalServerError, 50000, "创建失败")
			return
		}
	}

	// §59.660 审计68 V-02: 类型更新/创建后触发物化重算（原仅 delete/
	// review 触发——手工修正不反映到种子列表状态）；V-03 审计
	if h.onMetaChanged != nil {
		h.onMetaChanged(r.Context(), []string{req.InfoHash})
	}
	auditLog(r, "metadata", "update_type", "torrent", req.InfoHash, req.StandardType, "success")
	Success(w, map[string]interface{}{"success": true})
}

func (h *MetadataHandler) handleUpdate(w http.ResponseWriter, r *http.Request) {
	var req struct {
		InfoHash     string `json:"infoHash"`
		SiteName     string `json:"siteName"`
		Title        string `json:"title"`
		Subtitle     string `json:"subtitle"`
		StandardType string `json:"standardType"`
		Tags         string `json:"tags"`
		Description  string `json:"description"`
		Screenshots  string `json:"screenshots"`
		// §59.661 审计69 V-01: 审核语义对齐种子 PUT（§59.247——保存≠审核·
		// 显式审核走 9 字段门槛）。原无条件强制 reviewed=true——缺字段素材
		// 可被通用接口直标已审（绕过种子链门槛·口径不对称）。nil=不碰。
		Reviewed *bool `json:"reviewed"`
		Force    bool  `json:"force"`
	}
	if !decodeJSONBody(w, r, &req) {
		return
	}
	if req.InfoHash == "" {
		Error(w, http.StatusBadRequest, 40001, "info_hash 不能为空")
		return
	}

	// §59.661 审计69 V-01: 显式审核前置门槛——按「现有行+请求覆盖」形态
	// 校验必填（与种子 PUT 同一 checkMetadataRequiredFields 单点）；
	// 创建分支按构造行校验。取消审核（false）无需门槛。
	if req.Reviewed != nil && *req.Reviewed {
		merged := &model.TorrentMetadata{
			Title:        req.Title,
			Subtitle:     req.Subtitle,
			Description:  req.Description,
			Screenshots:  req.Screenshots,
		}
		var existing model.TorrentMetadata
		eq := h.db.WithContext(r.Context()).Where("info_hash = ?", req.InfoHash)
		if req.SiteName != "" {
			eq = eq.Where("site_name = ?", req.SiteName)
		}
		if err := eq.First(&existing).Error; err == nil {
			// 空值不覆盖语义（§59.89 同款）——请求空字段沿用现有值
			if merged.Title == "" {
				merged.Title = existing.Title
			}
			if merged.Subtitle == "" {
				merged.Subtitle = existing.Subtitle
			}
			if merged.Description == "" {
				merged.Description = existing.Description
			}
			if merged.Screenshots == "" {
				merged.Screenshots = existing.Screenshots
			}
			merged.Poster = existing.Poster
			merged.MediaInfo = existing.MediaInfo
			merged.SourceMediaInfo = existing.SourceMediaInfo
			merged.BDInfo = existing.BDInfo
			merged.Resolution = existing.Resolution
			merged.DetailSourceJSON = existing.DetailSourceJSON
		}
		if missing := checkMetadataRequiredFields(merged, detailSourceHasMusic(merged.DetailSourceJSON), true); len(missing) > 0 && !req.Force {
			Error(w, http.StatusBadRequest, 40001, fmt.Sprintf("审核失败：仍缺 %d 个字段: %s（如确认站方源数据未提供·可 force=true 强制审核）", len(missing), strings.Join(missing, ", ")))
			return
		}
	}

	updates := map[string]interface{}{
		"fetch_source": "manual",
		"updated_at":   time.Now(),
	}
	if req.Title != "" {
		updates["title"] = req.Title
	}
	if req.Subtitle != "" {
		updates["subtitle"] = req.Subtitle
	}
	if req.StandardType != "" {
		updates["standard_type"] = req.StandardType
	}
	if req.Tags != "" {
		updates["tags"] = req.Tags
	}
	if req.Description != "" {
		updates["description"] = req.Description
	}
	if req.Screenshots != "" {
		updates["screenshots"] = model.NormalizeScreenshotColumn(req.Screenshots) // §59.59 附二: 透传写点归一
	}
	// §59.661 审计69 V-01: reviewed 仅显式请求时写（true 已过门槛/取消审
	// 核 false）·默认不碰（保存≠审核——种子 PUT §59.247 同语义）
	if req.Reviewed != nil {
		updates["reviewed"] = *req.Reviewed
	}

	query := h.db.WithContext(r.Context()).Model(&model.TorrentMetadata{}).
		Where("info_hash = ?", req.InfoHash)
	if req.SiteName != "" {
		query = query.Where("site_name = ?", req.SiteName)
	}

	result := query.Updates(updates)
	if result.Error != nil {
		Error(w, http.StatusInternalServerError, 50000, "更新失败")
		return
	}
	if result.RowsAffected == 0 {
		meta := &model.TorrentMetadata{
			InfoHash:     req.InfoHash,
			SiteName:     req.SiteName,
			Title:        req.Title,
			Subtitle:     req.Subtitle,
			StandardType: req.StandardType,
			Tags:         req.Tags,
			Description:  req.Description,
			Screenshots:  req.Screenshots,
			Reviewed:     false, // §59.661 审计69 V-01: 创建默认待审核（显式 req.Reviewed 已过门槛则下移置位）
			FetchSource:  "manual",
			FetchedAt:    time.Now(),
		}
		if err := h.db.WithContext(r.Context()).Create(meta).Error; err != nil {
			Error(w, http.StatusInternalServerError, 50000, "创建失败")
			return
		}
		if req.Reviewed != nil && *req.Reviewed {
			h.db.WithContext(r.Context()).Model(&model.TorrentMetadata{}).
				Where("id = ?", meta.ID).Update("reviewed", true)
		}
	}

	// §59.661 审计69 V-02: 显式审核/取消审核走簇同步（与种子链 §59.93/94
	// 同一单点——「审核一份数据=审核全簇」；原 /metadata 写行不传播·同簇
	// 兄弟行 reviewed 分叉）
	if req.Reviewed != nil {
		syncClusterReviewedByHashesDB(h.db, h.logger, r.Context(), []string{req.InfoHash}, *req.Reviewed)
	}

	// §59.660 审计68 V-02: 字段更新/创建后触发物化重算（同 update_type
	// ——手工修正必须反映到种子状态）；V-03 审计
	if h.onMetaChanged != nil {
		h.onMetaChanged(r.Context(), []string{req.InfoHash})
	}
	auditLog(r, "metadata", "update", "torrent", req.InfoHash, "", "success")
	Success(w, map[string]interface{}{"success": true})
}

func (h *MetadataHandler) handleReview(w http.ResponseWriter, r *http.Request) {
	var req struct {
		InfoHash string `json:"infoHash"`
		SiteName string `json:"siteName"`
		Reviewed bool   `json:"reviewed"`
	}
	if !decodeJSONBody(w, r, &req) {
		return
	}
	if req.InfoHash == "" {
		Error(w, http.StatusBadRequest, 40001, "info_hash 不能为空")
		return
	}

	query := h.db.WithContext(r.Context()).Model(&model.TorrentMetadata{}).
		Where("info_hash = ?", req.InfoHash)
	if req.SiteName != "" {
		query = query.Where("site_name = ?", req.SiteName)
	}

	result := query.Update("reviewed", req.Reviewed)
	if result.Error != nil {
		Error(w, http.StatusInternalServerError, 50000, "更新失败")
		return
	}
	// §59.661 审计69 V-02: /metadata/review 接入簇同步（原只更新命中行
	// ——与 seeddata/种子 PUT 的「先簇同步再重算」口径不一致·同簇兄弟行
	// reviewed 分叉。§59.93「审核一份数据=审核全簇」单点复用）
	syncClusterReviewedByHashesDB(h.db, h.logger, r.Context(), []string{req.InfoHash}, req.Reviewed)
	// §59.598 钩②: 审核 meta 变更→重算物化状态
	if h.onMetaChanged != nil {
		h.onMetaChanged(r.Context(), []string{req.InfoHash})
	}
	// §59.660 审计68 V-03: 审核动作审计（detail=审核目标态）
	auditLog(r, "metadata", "review", "torrent", req.InfoHash,
		fmt.Sprintf(`{"reviewed":%v}`, req.Reviewed), "success")

	Success(w, map[string]interface{}{"success": true, "affected": result.RowsAffected})
}
