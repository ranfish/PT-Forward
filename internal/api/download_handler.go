package api

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/ranfish/pt-forward/internal/client"
	"github.com/ranfish/pt-forward/internal/download"
	"github.com/ranfish/pt-forward/internal/httpclient"
	"github.com/ranfish/pt-forward/internal/middleware"
	"github.com/ranfish/pt-forward/internal/model"
	"github.com/ranfish/pt-forward/internal/util"
	"go.uber.org/zap"
	"gorm.io/gorm"
)

type DownloadHandler struct {
	repo      *download.Repository
	db        *gorm.DB
	clientMgr *client.Manager
	logger    *zap.Logger
}

func NewDownloadHandler(db *gorm.DB, clientMgr *client.Manager, logger *zap.Logger) *DownloadHandler {
	return &DownloadHandler{
		repo:      download.NewRepository(db),
		db:        db,
		clientMgr: clientMgr,
		logger:    logger,
	}
}

// jsonNumberToUint §59.657: JSON 数字（解码为 float64）转 uint——逗号
// ok 语义（非数字/负数/小数均 false）。
func jsonNumberToUint(v interface{}) (uint, bool) {
	f, ok := v.(float64)
	if !ok || f < 0 || f != float64(uint(f)) {
		return 0, false
	}
	return uint(f), true
}

func (h *DownloadHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	path := r.URL.Path
	if path == "/api/v1/downloads" || path == "/api/v1/downloads/" {
		switch r.Method {
		case http.MethodGet:
			h.handleList(w, r)
		case http.MethodPost:
			h.handleAdd(w, r)
		default:
			methodNotAllowed(w)
		}
		return
	}

	// §59.728: 分类列表（qB CategoryMap 下拉源——TR 无分类概念返回空数组，
	// 前端 tags 控件自动退化纯输入）。
	if path == "/api/v1/downloads/categories" {
		if r.Method != http.MethodGet {
			methodNotAllowed(w)
			return
		}
		h.handleCategories(w, r)
		return
	}

	if path == "/api/v1/downloads/bulk-action" || path == "/api/v1/downloads/bulk-action/" {
		if r.Method == http.MethodPost {
			h.handleBulkAction(w, r)
		} else {
			methodNotAllowed(w)
		}
		return
	}

	if strings.HasPrefix(path, "/api/v1/downloads/configs") {
		h.handleConfigs(w, r, strings.TrimPrefix(path, "/api/v1/downloads/configs"))
		return
	}

	if path == "/api/v1/downloads/space-stats" || path == "/api/v1/downloads/space-stats/" {
		if r.Method == http.MethodGet {
			h.handleSpaceStats(w, r)
		} else {
			methodNotAllowed(w)
		}
		return
	}

	if path == "/api/v1/downloads/snapshot-paths" || path == "/api/v1/downloads/snapshot-paths/" {
		if r.Method == http.MethodGet {
			h.handleSnapshotPaths(w, r)
		} else {
			methodNotAllowed(w)
		}
		return
	}

	if path == "/api/v1/downloads/snapshot-unconfigured" || path == "/api/v1/downloads/snapshot-unconfigured/" {
		if r.Method == http.MethodGet {
			h.handleSnapshotUnconfigured(w, r)
		} else {
			methodNotAllowed(w)
		}
		return
	}

	idStr := ""
	for _, seg := range splitPath(path) {
		if _, err := strconv.ParseUint(seg, 10, 32); err == nil {
			idStr = seg
			break
		}
	}
	if idStr == "" {
		Error(w, http.StatusBadRequest, 40001, "无效的路径")
		return
	}

	id, err := strconv.ParseUint(idStr, 10, 32)
	if err != nil {
		Error(w, http.StatusBadRequest, 40001, "无效的 ID")
		return
	}

	rest := path[len("/api/v1/downloads/")+len(idStr):]
	switch {
	case rest == "" || rest == "/":
		switch r.Method {
		case http.MethodGet:
			h.handleGet(w, r, uint(id))
		case http.MethodDelete:
			h.handleDelete(w, r, uint(id))
		default:
			methodNotAllowed(w)
		}
	case rest == "/retry-transfer" || rest == "/retry-transfer/":
		if r.Method == http.MethodPost {
			h.handleRetryTransfer(w, r, uint(id))
		} else {
			methodNotAllowed(w)
		}
	default:
		Error(w, http.StatusNotFound, 40400, "路径不存在")
	}
}

func (h *DownloadHandler) handleList(w http.ResponseWriter, r *http.Request) {
	page, size := parsePagination(r) // §59.552 统一（补 page>10000 截断）
	clientUID := uint(0)
	if v := r.URL.Query().Get("client_id"); v != "" {
		if n, err := strconv.ParseUint(v, 10, 64); err == nil {
			clientUID = uint(n)
		}
	}
	status := r.URL.Query().Get("status")

	tasks, total, err := h.repo.List(r.Context(), page, size, clientUID, status)
	if err != nil {
		Error(w, http.StatusInternalServerError, 50000, "查询失败")
		return
	}
	Success(w, map[string]interface{}{
		"items": tasks,
		"total": total,
		"page":  page,
		"size":  size,
	})
}

func (h *DownloadHandler) handleGet(w http.ResponseWriter, r *http.Request, id uint) {
	task, err := h.repo.GetByID(r.Context(), id)
	if err != nil {
		Error(w, http.StatusNotFound, 40400, "任务不存在")
		return
	}
	Success(w, task)
}

type deleteTaskRequest struct {
	DeleteCompanions bool `json:"deleteCompanions"`
}

func (h *DownloadHandler) handleDelete(w http.ResponseWriter, r *http.Request, id uint) {
	var req deleteTaskRequest
	if r.Body != nil {
		_ = json.NewDecoder(r.Body).Decode(&req)
	}

	task, err := h.repo.GetByID(r.Context(), id)
	if err != nil {
		Error(w, http.StatusNotFound, 40400, "任务不存在")
		return
	}

	if task.Status == model.DownloadStatusDeleted {
		Error(w, http.StatusBadRequest, 40001, "任务已删除")
		return
	}

	action := model.DeleteActionWithCompanions
	if !req.DeleteCompanions {
		action = model.DeleteActionSiteOnly
	}

	if err := h.repo.MarkDeleted(r.Context(), id, action); err != nil {
		Error(w, http.StatusInternalServerError, 50000, "更新任务状态失败")
		return
	}

	Success(w, map[string]interface{}{"id": id, "status": "deleted"})
}

func splitPath(path string) []string {
	var segs []string
	current := ""
	for _, c := range path {
		if c == '/' {
			if current != "" {
				segs = append(segs, current)
				current = ""
			}
		} else {
			current += string(c)
		}
	}
	if current != "" {
		segs = append(segs, current)
	}
	return segs
}

type bulkActionRequest struct {
	IDs              []uint `json:"ids"`
	Action           string `json:"action"` // pause|resume|recheck|delete
	DeleteCompanions *bool  `json:"deleteCompanions,omitempty"`
}

func (h *DownloadHandler) handleBulkAction(w http.ResponseWriter, r *http.Request) {
	var req bulkActionRequest
	if !decodeJSONBody(w, r, &req) {
		return
	}
	if len(req.IDs) == 0 {
		Error(w, http.StatusBadRequest, 40001, "ids 为必填项")
		return
	}

	succeeded := 0
	failed := 0
	for _, id := range req.IDs {
		task, err := h.repo.GetByID(r.Context(), id)
		if err != nil || task == nil {
			failed++
			continue
		}
		if task.Status == model.DownloadStatusDeleted && req.Action != "delete" {
			continue
		}

		switch req.Action {
		case "pause":
			err = h.doPause(r.Context(), task)
		case "resume":
			err = h.doResume(r.Context(), task)
		case "recheck":
			err = h.doRecheck(r.Context(), task)
		case "delete":
			delComp := true
			if req.DeleteCompanions != nil {
				delComp = *req.DeleteCompanions
			}
			action := model.DeleteActionWithCompanions
			if !delComp {
				action = model.DeleteActionSiteOnly
			}
			err = h.repo.MarkDeleted(r.Context(), id, action)
		default:
			Error(w, http.StatusBadRequest, 40001, "不支持的操作: "+req.Action)
			return
		}

		if err != nil {
			h.logger.Warn("bulk action failed",
				zap.Uint("id", id), zap.String("action", req.Action), zap.Error(err))
			failed++
		} else {
			succeeded++
		}
	}

	Success(w, map[string]interface{}{
		"succeeded": succeeded,
		"failed":    failed,
	})
}

func (h *DownloadHandler) doPause(ctx context.Context, task *model.DownloadTask) error {
	c, err := h.clientMgr.Get(task.ClientUID)
	if err != nil {
		return err
	}
	return c.PauseTorrent(ctx, task.InfoHash)
}

func (h *DownloadHandler) doResume(ctx context.Context, task *model.DownloadTask) error {
	c, err := h.clientMgr.Get(task.ClientUID)
	if err != nil {
		return err
	}
	return c.ResumeTorrent(ctx, task.InfoHash)
}

func (h *DownloadHandler) doRecheck(ctx context.Context, task *model.DownloadTask) error {
	c, err := h.clientMgr.Get(task.ClientUID)
	if err != nil {
		return err
	}
	return c.Recheck(ctx, task.InfoHash)
}

type addTaskRequest struct {
	ClientUID uint   `json:"clientId"`
	URL       string `json:"url"`
	Category  string `json:"category"`
	Paused    bool   `json:"paused"`
}

func (h *DownloadHandler) handleAdd(w http.ResponseWriter, r *http.Request) {
	var torrentData []byte
	var clientUID uint
	var category string
	var paused bool

	contentType := r.Header.Get("Content-Type")
	if strings.HasPrefix(contentType, "multipart/form-data") {
		if err := r.ParseMultipartForm(32 << 20); err != nil {
			Error(w, http.StatusBadRequest, 40001, "解析表单失败")
			return
		}
		file, _, err := r.FormFile("torrent")
		if err != nil {
			Error(w, http.StatusBadRequest, 40001, "请上传 .torrent 文件")
			return
		}
		defer func() { _ = file.Close() }()
		torrentData, err = io.ReadAll(file)
		if err != nil {
			Error(w, http.StatusBadRequest, 40001, "读取文件失败")
			return
		}
		if v := r.FormValue("client_id"); v != "" {
			if n, err := strconv.ParseUint(v, 10, 64); err == nil {
				clientUID = uint(n)
			}
		}
		category = r.FormValue("category")
		paused = r.FormValue("paused") == "true"
	} else {
		var req addTaskRequest
		if !decodeJSONBody(w, r, &req) {
			return
		}
		clientUID = req.ClientUID
		category = req.Category
		paused = req.Paused
		if req.URL != "" {
			// §59.657 审计65 V-01: SSRF 校验——外源 URL 走 ValidatePublicURL
			// （site/rss/iyuu 同款惯例：仅 http/https+拒私网/环回/保留段；
			// client_handler 的 ValidateSafeURL 是内网下载器 URL 专用形态）
			if verr := middleware.ValidatePublicURL(req.URL); verr != nil {
				Error(w, http.StatusBadRequest, 40001, "下载链接不合法（仅支持 http/https 公网地址）")
				return
			}
			httpClient := &http.Client{
				Timeout: 30 * time.Second,
				// §59.657: 重定向逐跳复验（防首跳合法→302 跳内网/元数据）
				CheckRedirect: func(cr *http.Request, via []*http.Request) error {
					if verr := middleware.ValidatePublicURL(cr.URL.String()); verr != nil {
						return fmt.Errorf("redirect target not allowed")
					}
					return nil
				},
			}
			// 09 刀2: r.Context() 接入（原裸 Get 无 ctx——请求取消不传播）
			dlReq, reqErr := http.NewRequestWithContext(r.Context(), "GET", req.URL, nil)
			if reqErr != nil {
				Error(w, http.StatusBadRequest, 40001, "下载 .torrent 失败: "+reqErr.Error())
				return
			}
			resp, err := httpClient.Do(dlReq)
			if err != nil {
				Error(w, http.StatusBadRequest, 40001, "下载 .torrent 失败: "+err.Error())
				return
			}
			defer func() { _ = resp.Body.Close() }()
			if resp.StatusCode != 200 {
				Error(w, http.StatusBadRequest, 40001, fmt.Sprintf("下载 .torrent 失败: HTTP %d", resp.StatusCode))
				return
			}
			torrentData, err = httpclient.ReadBody(resp)
			if err != nil {
				Error(w, http.StatusBadRequest, 40001, "读取 .torrent 数据失败")
				return
			}
		}
	}

	if clientUID == 0 {
		Error(w, http.StatusBadRequest, 40001, "client_id 为必填项")
		return
	}
	if len(torrentData) == 0 {
		Error(w, http.StatusBadRequest, 40001, "请提供 .torrent 文件或下载链接")
		return
	}

	c, err := h.clientMgr.Get(clientUID)
	if err != nil {
		// §59.657 审计65 V-03: 区分「不存在」与「未连接（自愈中）」——
		// 原统一"下载器不可用"不指方向（§59.651 自愈在位·未连接是瞬态）
		var cnt int64
		h.db.WithContext(r.Context()).Model(&model.ClientConfig{}).
			Where("id = ?", clientUID).Count(&cnt)
		if cnt == 0 {
			Error(w, http.StatusBadRequest, 40001, "下载器不存在")
		} else {
			Error(w, http.StatusBadRequest, 40001, "下载器未连接（连接池自愈中，请稍后重试）")
		}
		return
	}

	opts := model.AddTorrentOptions{
		Category: category,
		Paused:   paused,
	}
	result, err := c.AddFromFile(r.Context(), torrentData, opts)
	if err != nil {
		Error(w, http.StatusInternalServerError, 50000, "添加种子失败: "+err.Error())
		return
	}

	// §59.657 审计65 V-06: 幂等门——原直接 Create（重复提交产生重复
	// 任务行·审计实证 syncer 侧查重只在导入路径·手动路径零防护）
	task, terr := h.persistManualTask(r.Context(), clientUID, result, category, paused)
	if terr != nil {
		h.logger.Warn("failed to create download task", zap.Error(terr))
	}

	Success(w, task)
}

// persistManualTask §59.657 审计65 V-06: 手动任务落库幂等门——同 client
// 同 hash 已有未删除任务时返回既有行不建新行（FindByClientAndHash 自带
// status != deleted 过滤·与 syncer 导入路径 FindExistingHashes 同语义）；
// 仅历史已删行形态才建新行（与 syncer 导入行为一致——已删行不计存活集）。
func (h *DownloadHandler) persistManualTask(ctx context.Context, clientUID uint, result *model.AddResult, category string, paused bool) (*model.DownloadTask, error) {
	if existing, ferr := h.repo.FindByClientAndHash(ctx, clientUID, result.InfoHash); ferr == nil && existing != nil && existing.ID != 0 {
		return existing, nil
	}
	task := &model.DownloadTask{
		Source:      model.DownloadSourceManual,
		ClientUID:   clientUID,
		InfoHash:    result.InfoHash,
		TorrentName: result.Name,
		Category:    category,
		Status:      model.DownloadStatusDownloading,
	}
	if paused {
		task.Status = model.DownloadStatusPaused
	}
	if err := h.repo.Create(ctx, task); err != nil {
		return task, err
	}
	return task, nil
}

func (h *DownloadHandler) handleRetryTransfer(w http.ResponseWriter, r *http.Request, id uint) {
	task, err := h.repo.GetByID(r.Context(), id)
	if err != nil {
		Error(w, http.StatusNotFound, 40400, "任务不存在")
		return
	}
	if task.TransferStatus != model.TransferStatusFailed && task.TransferStatus != model.TransferStatusPartial {
		Error(w, http.StatusBadRequest, 40001, "仅转移失败或部分转移的任务可重试")
		return
	}

	if err := h.repo.UpdateTransfer(r.Context(), id, model.TransferStatusPending, 0, ""); err != nil {
		h.logger.Warn("retry-transfer: UpdateTransfer failed", zap.Uint("id", id), zap.Error(err))
		Error(w, http.StatusInternalServerError, 50000, "重置转移状态失败")
		return
	}
	Success(w, map[string]interface{}{"id": id, "transfer_status": model.TransferStatusPending})
}

var _ = fmt.Sprintf

type spaceStat struct {
	ClientUID        uint   `json:"clientId"`
	Name             string `json:"name"`
	FreeSpace        int64  `json:"freeSpace"`
	TotalSpace       int64  `json:"totalSpace"`
	PendingBytes     int64  `json:"pendingBytes"`
	EffectiveFree    int64  `json:"effectiveFree"`
	TorrentCount     int    `json:"torrentCount"`
	DownloadingCount int    `json:"downloadingCount"`
}

func (h *DownloadHandler) handleSpaceStats(w http.ResponseWriter, r *http.Request) {
	loadedUIDs := h.clientMgr.ListClients()
	var dbClients []model.ClientConfig
	h.db.WithContext(r.Context()).Select("id, name").Find(&dbClients)
	dbNames := make(map[uint]string, len(dbClients))
	for _, c := range dbClients {
		dbNames[c.ID] = c.Name
	}
	stats := make([]spaceStat, 0, len(loadedUIDs))

	for _, uid := range loadedUIDs {
		c, err := h.clientMgr.Get(uid)
		if err != nil {
			continue
		}
		if c.GetRole() == "seeding" {
			continue
		}

		freeSpace, err := c.GetFreeSpace(r.Context())
		if err != nil {
			continue
		}

		torrents, err := c.GetAllTorrents(r.Context())
		if err != nil {
			continue
		}

		var pending int64
		dlCount := 0
		for _, t := range torrents {
			if !t.IsFinished {
				remaining := t.TotalSize - int64(float64(t.TotalSize)*t.Progress)
				if remaining > 0 {
					pending += remaining
				}
				dlCount++
			}
		}

		effective := freeSpace - pending
		if effective < 0 {
			effective = 0
		}

		totalSpace := int64(0)
		if md, err := c.GetMainData(r.Context()); err == nil {
			totalSpace = md.TotalDiskSpace
		}

		stats = append(stats, spaceStat{
			ClientUID:        uid,
			Name:             dbNames[uid],
			FreeSpace:        freeSpace,
			TotalSpace:       totalSpace,
			PendingBytes:     pending,
			EffectiveFree:    effective,
			TorrentCount:     len(torrents),
			DownloadingCount: dlCount,
		})
	}

	Success(w, stats)
}

func (h *DownloadHandler) handleSnapshotPaths(w http.ResponseWriter, r *http.Request) {
	type pathEntry struct {
		Path  string `json:"path"`
		Count int64  `json:"count"`
	}
	type clientPaths struct {
		ClientUID uint        `json:"clientId"`
		Name      string      `json:"name"`
		Paths     []pathEntry `json:"paths"`
	}

	var snapshots []model.TorrentSnapshot
	h.db.WithContext(r.Context()).
		Select("client_uid, save_path, COUNT(*) as size").
		Where("is_hidden = ? AND save_path != ?", false, "").
		Group("client_uid, save_path").
		Order("client_uid, save_path").
		Find(&snapshots)

	clientMap := make(map[uint][]pathEntry)
	for _, s := range snapshots {
		clientMap[s.ClientUID] = append(clientMap[s.ClientUID], pathEntry{
			Path:  s.SavePath,
			Count: s.Size,
		})
	}

	var clients []model.ClientConfig
	h.db.WithContext(r.Context()).Select("id, name").Find(&clients)
	clientNames := make(map[uint]string, len(clients))
	for _, c := range clients {
		clientNames[c.ID] = c.Name
	}

	result := make([]clientPaths, 0, len(clientMap))
	for cid, paths := range clientMap {
		result = append(result, clientPaths{ClientUID: cid, Name: clientNames[cid], Paths: paths})
	}

	Success(w, result)
}

// handleSnapshotUnconfigured §59.20: 查找快照中有但 torrent_metadata 中无记录的种子（"获取数据"目标）。
func (h *DownloadHandler) handleSnapshotUnconfigured(w http.ResponseWriter, r *http.Request) {
	clientUID := uint(0)
	if v := r.URL.Query().Get("client_id"); v != "" {
		if n, err := strconv.ParseUint(v, 10, 64); err == nil {
			clientUID = uint(n)
		}
	}
	savePath := r.URL.Query().Get("save_path")
	if clientUID == 0 || savePath == "" {
		Error(w, http.StatusBadRequest, 40001, "client_id 和 save_path 为必填")
		return
	}

	type unconfiguredItem struct {
		Hash      string `json:"hash"`
		Name      string `json:"name"`
		Size      int64  `json:"size"`
		ClientUID uint   `json:"clientId"`
		SavePath  string `json:"savePath"`
	}

	// §59.29: 资源级（name）判定"未配置"——同 name 的所有 hash 变体中
	// 只要有一个挂了 metadata 就算已配置（与列表页 name→hash 桥口径一致，
	// 修复 §59.28 H1 在弹窗的体现：按去重保留行 hash 判定会误报已获取资源）。
	// §59.578 刀2: 烙印排除——任一 hash 终态失败烙印 → 整 name 排除
	// （走过获取链的下次不再显示——瞬态不烙故可重试颗保留）。
	var rawItems []unconfiguredItem
	// §59.537: 完成度 100% 边界——未完成种不进弹窗条目清单（数据不完整
	// 不是可获取素材·与列表页 handleListSeeds/弹窗树 handleSeedUniquePaths
	// 三面同滤）。注意 NOT IN 子查询（资源级已配置判定 §59.29）不加此滤：
	// 已配置资源不因完成度回退误现身为未配置。
	h.db.WithContext(r.Context()).
		Table("torrent_snapshots AS s").
		Select("s.hash, s.name, s.size, s.client_uid, s.save_path").
		Where("s.client_uid = ? AND s.save_path = ? AND s.is_hidden = ?", clientUID, savePath, false).
		Where("s.progress >= ?", 1.0).
		Where("s.name NOT IN (?)",
			h.db.WithContext(r.Context()).Table("torrent_snapshots AS s2").
				Joins("INNER JOIN torrent_metadata m ON s2.hash = m.info_hash").
				Where("s2.client_uid = ? AND s2.save_path = ? AND s2.is_hidden = 0 AND s2.name != ''", clientUID, savePath).
				Select("DISTINCT s2.name")).
		Where("s.name NOT IN (?)",
			h.db.WithContext(r.Context()).Table("torrent_snapshots AS s3").
				Where("s3.client_uid = ? AND s3.save_path = ? AND s3.is_hidden = 0 AND s3.fetch_failed_at IS NOT NULL", clientUID, savePath).
				Select("DISTINCT s3.name")).
		Order("s.updated_at DESC").
		Find(&rawItems)

	// §59.26: 按 name 去重（与种子配置页列表一致）
	items := util.DedupByKey(rawItems, func(i unconfiguredItem) string {
		if i.Name != "" {
			return i.Name
		}
		return i.Hash
	})

	Success(w, map[string]interface{}{
		"items": items,
		"total": len(items),
	})
}

func (h *DownloadHandler) handleConfigs(w http.ResponseWriter, r *http.Request, rest string) {
	rest = strings.TrimPrefix(rest, "/")
	switch {
	case rest == "" && r.Method == http.MethodGet:
		var configs []model.SeedingClientConfig
		if err := h.db.WithContext(r.Context()).Where("role = ?", "download").Order("client_uid ASC").Find(&configs).Error; err != nil {
			h.logger.Warn("query failed", zap.Error(err))
		}

		Success(w, configs)
	case rest == "" && r.Method == http.MethodPost:
		// §59.657 审计65 V-02: 专用请求结构体（原 decode 整个 model——
		// 磁盘/刷流域等任意字段可写）+ client 存在性强校验（原 First
		// 失败跳过角色检查——不存在的 client 直接放行建孤儿配置）
		var req struct {
			ClientUID    uint   `json:"client_uid"`
			Enabled      bool   `json:"enabled"`
			MainDataCron string `json:"maindata_cron"`
			Scope        string `json:"scope"`
		}
		if !decodeJSONBody(w, r, &req) {
			return
		}
		if req.ClientUID == 0 {
			Error(w, http.StatusBadRequest, 40001, "client_id 为必填项")
			return
		}
		var dlClient model.ClientConfig
		if err := h.db.WithContext(r.Context()).Where("id = ?", req.ClientUID).First(&dlClient).Error; err != nil {
			Error(w, http.StatusBadRequest, 40001, "下载器不存在")
			return
		}
		// role 校验：/downloads 只接 role≠seeding 的下载器
		if dlClient.Role == "seeding" {
			Error(w, http.StatusBadRequest, 40001, "刷流专用(role=seeding)下载器不能添加到下载管理，请到刷流管理添加")
			return
		}
		// §59.655 刀4：auto_delete_cron 退役（节奏迁任务·此处默认值段删）
		if req.MainDataCron == "" {
			req.MainDataCron = "*/20 * * * *"
		}
		// §59.657 审计65 V-02: cron 写入口校验——无法解析形态在 syncer
		// 静默落 20s 默认间隔（「0 3 * * *」实际每 20 秒同步）
		if !download.ValidCron(req.MainDataCron) {
			Error(w, http.StatusBadRequest, 40001, "同步周期格式不合法（支持 */N 秒 / 0 */N 分 / 0 0 */N 时三形态）")
			return
		}
		if req.Scope == "" {
			req.Scope = "managed"
		}
		if req.Scope != "managed" && req.Scope != "all" {
			Error(w, http.StatusBadRequest, 40001, "scope 仅支持 managed/all")
			return
		}
		cfg := model.SeedingClientConfig{
			ClientUID:    req.ClientUID,
			Role:         "download",
			Enabled:      req.Enabled,
			MainDataCron: req.MainDataCron,
			Scope:        req.Scope,
		}
		// §59.720: max_active_seeding 显式 -1〔不限制〕——原 gorm default 100
		// 在联动建行时静默写入〔242 官种门 100 拦 241 实证——用户从未配过
		// 刷流却被默认值拦截〕。联动建行用户意图=「同步」非「刷流」——不限。
		if err := h.db.WithContext(r.Context()).Create(&cfg).Error; err != nil {
			Error(w, http.StatusInternalServerError, 50000, "创建配置失败")
			return
		}
		if err := h.db.WithContext(r.Context()).Model(&model.SeedingClientConfig{}).
			Where("id = ?", cfg.ID).Update("max_active_seeding", -1).Error; err != nil {
			h.logger.Warn("failed to set max_active_seeding=-1", zap.Uint("id", cfg.ID), zap.Error(err))
		}
		// §59.657 审计65 V-02: Enabled 零值陷阱——gorm default:true 会把
		// 显式 false 吃掉（Create 零值走 DB 默认·client_gate_test 同款
		// 实证）——禁用态须 map Update 显式写
		if !req.Enabled {
			if err := h.db.WithContext(r.Context()).Model(&model.SeedingClientConfig{}).
				Where("id = ?", cfg.ID).Update("enabled", false).Error; err != nil {
				h.logger.Warn("failed to disable config", zap.Uint("id", cfg.ID), zap.Error(err))
			}
			cfg.Enabled = false
		}
		Success(w, cfg)
	default:
		idStr := rest
		if idx := strings.Index(idStr, "/"); idx >= 0 {
			idStr = idStr[:idx]
		}
		id, err := strconv.ParseUint(idStr, 10, 32)
		if err != nil {
			Error(w, http.StatusBadRequest, 40001, "无效的 ID")
			return
		}
		switch r.Method {
		case http.MethodPut:
			var req map[string]interface{}
			if !decodeJSONBody(w, r, &req) {
				return
			}
			var existing model.SeedingClientConfig
			if err := h.db.WithContext(r.Context()).
				Where("id = ? AND role = ?", id, "download").First(&existing).Error; err != nil {
				// §59.403 空态三问：目标不存在显式 404（原 Updates 影响
				// 0 行静默成功+空对象返回——假阳性信号）
				Error(w, http.StatusNotFound, 40401, "配置不存在")
				return
			}
			// §59.657 审计65 V-02: 白名单收敛——原仅删 id/created_at/role
			// （任意列可写+client_uid 可改破坏 1:1 uniqueIndex 归属）。
			// client_uid 不可变：载荷与当前行不同即拒（前端编辑态禁用
			// 但仍回传同值——同值静默忽略）。
			if raw, ok := req["client_uid"]; ok {
				newUID, valid := jsonNumberToUint(raw)
				if !valid || newUID != existing.ClientUID {
					Error(w, http.StatusBadRequest, 40001, "client_uid 不可变更（配置与下载器 1:1 绑定）")
					return
				}
				delete(req, "client_uid")
			}
			// 系统字段（身份/时间戳/域归属）静默忽略——其余未列白名单一律拒
			for _, k := range []string{"id", "created_at", "updated_at", "role"} {
				delete(req, k)
			}
			allowed := map[string]bool{"enabled": true, "maindata_cron": true, "scope": true}
			for k := range req {
				if !allowed[k] {
					Error(w, http.StatusBadRequest, 40001, "不允许更新的字段: "+k+"（可更新: enabled/maindata_cron/scope）")
					return
				}
			}
			if raw, ok := req["enabled"]; ok {
				if _, isBool := raw.(bool); !isBool {
					Error(w, http.StatusBadRequest, 40001, "enabled 必须为布尔值")
					return
				}
			}
			if raw, ok := req["maindata_cron"]; ok {
				cronStr, isStr := raw.(string)
				if !isStr || !download.ValidCron(cronStr) {
					Error(w, http.StatusBadRequest, 40001, "同步周期格式不合法（支持 */N 秒 / 0 */N 分 / 0 0 */N 时三形态）")
					return
				}
			}
			if raw, ok := req["scope"]; ok {
				scopeStr, isStr := raw.(string)
				if !isStr || (scopeStr != "managed" && scopeStr != "all") {
					Error(w, http.StatusBadRequest, 40001, "scope 仅支持 managed/all")
					return
				}
			}
			if len(req) == 0 {
				Success(w, existing)
				return
			}
			req["updated_at"] = time.Now()
			if err := h.db.WithContext(r.Context()).Model(&model.SeedingClientConfig{}).
				Where("id = ?", id).Updates(req).Error; err != nil {
				Error(w, http.StatusInternalServerError, 50000, "更新配置失败")
				return
			}
			var updated model.SeedingClientConfig
			h.db.WithContext(r.Context()).First(&updated, id)
			Success(w, updated)
		case http.MethodDelete:
			if err := h.db.WithContext(r.Context()).Where("role = ?", "download").Delete(&model.SeedingClientConfig{}, id).Error; err != nil {
				Error(w, http.StatusInternalServerError, 50000, "删除配置失败")
				return
			}
			Success(w, map[string]interface{}{"id": id})
		default:
			methodNotAllowed(w)
		}
	}
}

// handleCategories §59.728: 下载器分类列表（qB CategoryMap keys / TR 空）。
// 参数 client_id 指定下载器；缺省=空列表（前端多下载器场景各自拉取）。
func (h *DownloadHandler) handleCategories(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query().Get("client_id")
	if q == "" {
		Success(w, map[string]interface{}{"categories": []string{}})
		return
	}
	uid, err := strconv.ParseUint(q, 10, 32)
	if err != nil || uid == 0 {
		Error(w, http.StatusBadRequest, 40001, "无效的 client_id")
		return
	}
	c, err := h.clientMgr.Get(uint(uid))
	if err != nil || c == nil {
		Success(w, map[string]interface{}{"categories": []string{}})
		return
	}
	md, mdErr := c.GetMainData(r.Context())
	if mdErr != nil || md == nil {
		// TR 无分类注册表/查询失败——退化空列表（非错误：纯输入形态）
		Success(w, map[string]interface{}{"categories": []string{}})
		return
	}
	out := make([]string, 0, len(md.CategoryMap))
	for k := range md.CategoryMap {
		if k != "" {
			out = append(out, k)
		}
	}
	sort.Strings(out)
	Success(w, map[string]interface{}{"categories": out})
}
