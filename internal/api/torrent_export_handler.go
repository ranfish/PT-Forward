package api

// §59.710: 种子导出 HTTP handler——级联聚合/搜索/异步任务/产物下载/删除。
// 路由挂 /api/v1/torrents/export[/...]——子路径分发用 strings 标准库
// 〔前缀剥离开关——每 case 恰一条路由·无 fallthrough 双写风险〕。

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/ranfish/pt-forward/internal/model"
	"go.uber.org/zap"
	"gorm.io/gorm"
)

// TorrentExportHandler 导出功能 handler。
type TorrentExportHandler struct {
	exporter *TorrentExporter
	logger   *zap.Logger
}

// NewTorrentExportHandler 构造。
func NewTorrentExportHandler(exporter *TorrentExporter, logger *zap.Logger) *TorrentExportHandler {
	return &TorrentExportHandler{exporter: exporter, logger: logger}
}

// exportRoutePrefix 统一路由前缀。
const exportRoutePrefix = "/api/v1/torrents/export"

// ServeHTTP 路由分发。
//
// 子路径形态: "" / "/options" / "/seeds" / "/tasks"
// "/tasks/{id}" / "/tasks/{id}/download" / "/tasks/{id}/report"。
func (h *TorrentExportHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if !strings.HasPrefix(r.URL.Path, exportRoutePrefix) {
		Error(w, http.StatusNotFound, 40401, "未知的导出端点")
		return
	}
	sub := strings.TrimPrefix(r.URL.Path, exportRoutePrefix)
	switch {
	case sub == "" || sub == "/":
		Error(w, http.StatusNotFound, 40401, "导出端点不完整")
	case sub == "/options" && r.Method == http.MethodGet:
		h.handleOptions(w, r)
	case sub == "/seeds" && r.Method == http.MethodGet:
		h.handleSearch(w, r)
	case sub == "/tasks" && r.Method == http.MethodPost:
		h.handleCreateTask(w, r)
	case sub == "/tasks" && r.Method == http.MethodGet:
		h.handleListTasks(w, r)
	default:
		if id, tail, ok := parseExportTaskPath(sub); ok {
			h.serveTask(w, r, id, tail)
			return
		}
		Error(w, http.StatusNotFound, 40401, "未知的导出端点")
	}
}

// parseExportTaskPath 解析 "/tasks/{id}[/download|/report]"。
func parseExportTaskPath(sub string) (uint, string, bool) {
	rest := strings.TrimPrefix(sub, "/tasks/")
	if rest == "" || rest == sub {
		return 0, "", false
	}
	parts := splitPath(rest)
	if len(parts) == 0 {
		return 0, "", false
	}
	id, err := strconv.ParseUint(parts[0], 10, 64)
	if err != nil {
		return 0, "", false
	}
	tail := ""
	if len(parts) > 1 {
		tail = parts[1]
	}
	return uint(id), tail, true
}

// serveTask 任务子资源分发。
func (h *TorrentExportHandler) serveTask(w http.ResponseWriter, r *http.Request, id uint, sub string) {
	switch {
	case sub == "" && r.Method == http.MethodGet:
		h.handleGetTask(w, r, id)
	case sub == "" && r.Method == http.MethodDelete:
		h.handleDeleteTask(w, r, id)
	case sub == "download" && r.Method == http.MethodGet:
		h.handleDownload(w, r, id)
	case sub == "report" && r.Method == http.MethodGet:
		h.handleReport(w, r, id)
	default:
		Error(w, http.StatusMethodNotAllowed, 40501, "方法不允许")
	}
}

// handleOptions 级联聚合端点。
func (h *TorrentExportHandler) handleOptions(w http.ResponseWriter, r *http.Request) {
	clientUID := parseUintQuery(r, "client_id", 0)
	if clientUID == 0 {
		Error(w, http.StatusBadRequest, 40001, "client_id 必填")
		return
	}
	paths, total, err := h.exporter.CascadeOptions(r.Context(), clientUID)
	if err != nil {
		h.logger.Warn("级联聚合失败", zap.Error(err))
		Error(w, http.StatusInternalServerError, 50001, err.Error())
		return
	}
	Success(w, map[string]interface{}{"paths": paths, "total": total})
}

// handleSearch 搜索端点。
func (h *TorrentExportHandler) handleSearch(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	clientUID := parseUintQuery(r, "client_id", 0)
	if clientUID == 0 {
		Error(w, http.StatusBadRequest, 40001, "client_id 必填")
		return
	}
	items, total, err := h.exporter.SearchSeeds(r.Context(), clientUID,
		q.Get("save_path"), q.Get("site"), q.Get("search"))
	if err != nil {
		h.logger.Warn("搜索失败", zap.Error(err))
		Error(w, http.StatusInternalServerError, 50001, err.Error())
		return
	}
	Success(w, map[string]interface{}{"items": items, "total": total})
}

// handleCreateTask 创建异步任务。
func (h *TorrentExportHandler) handleCreateTask(w http.ResponseWriter, r *http.Request) {
	// 请求 struct camelCase〔§JSON 命名规范——API 专用 struct 惯例〕
	var req struct {
		ClientID uint     `json:"clientId"`
		SavePath string   `json:"savePath"`
		Site     string   `json:"site"`
		Hashes   []string `json:"hashes"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		Error(w, http.StatusBadRequest, 40002, "请求体解码失败: "+err.Error())
		return
	}
	if req.ClientID == 0 {
		Error(w, http.StatusBadRequest, 40001, "client_id 必填")
		return
	}
	taskID, err := h.exporter.StartExportTask(r.Context(), req.ClientID, req.SavePath, req.Site, req.Hashes)
	if err != nil {
		h.logger.Warn("任务创建失败", zap.Error(err))
		Error(w, http.StatusInternalServerError, 50001, err.Error())
		return
	}
	Success(w, map[string]interface{}{"task_id": taskID})
}

// handleListTasks 任务列表。
func (h *TorrentExportHandler) handleListTasks(w http.ResponseWriter, r *http.Request) {
	clientUID := parseUintQuery(r, "client_id", 0)
	tasks, err := h.exporter.ListTasks(r.Context(), clientUID)
	if err != nil {
		Error(w, http.StatusInternalServerError, 50001, err.Error())
		return
	}
	Success(w, map[string]interface{}{"tasks": tasks})
}

// handleGetTask 单任务状态。
func (h *TorrentExportHandler) handleGetTask(w http.ResponseWriter, r *http.Request, id uint) {
	task, err := h.exporter.GetTask(r.Context(), id)
	if err != nil {
		if err == gorm.ErrRecordNotFound {
			Error(w, http.StatusNotFound, 40401, "任务不存在")
			return
		}
		Error(w, http.StatusInternalServerError, 50001, err.Error())
		return
	}
	Success(w, task)
}

// handleDownload zip 产物下载〔流式 io.Copy——零全量内存〕。
func (h *TorrentExportHandler) handleDownload(w http.ResponseWriter, r *http.Request, id uint) {
	f, size, filename, err := h.exporter.OpenZip(id)
	if err != nil {
		Error(w, http.StatusInternalServerError, 50001, err.Error())
		return
	}
	defer func() { _ = f.Close() }()
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Length", strconv.FormatInt(size, 10))
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", filename))
	w.WriteHeader(http.StatusOK)
	_, _ = io.Copy(w, f) //nolint:gosec // 产物文件由服务端写入
}

// handleReport 逐颗报告。
func (h *TorrentExportHandler) handleReport(w http.ResponseWriter, r *http.Request, id uint) {
	task, err := h.exporter.GetTask(r.Context(), id)
	if err != nil {
		if err == gorm.ErrRecordNotFound {
			Error(w, http.StatusNotFound, 40401, "任务不存在")
			return
		}
		Error(w, http.StatusInternalServerError, 50001, err.Error())
		return
	}
	rows := []model.ExportReportRow{}
	if task.ReportJSON != "" {
		_ = json.Unmarshal([]byte(task.ReportJSON), &rows)
	}
	Success(w, map[string]interface{}{"rows": rows})
}

// handleDeleteTask 删除任务+产物。
func (h *TorrentExportHandler) handleDeleteTask(w http.ResponseWriter, r *http.Request, id uint) {
	if err := h.exporter.DeleteTask(r.Context(), id); err != nil {
		Error(w, http.StatusInternalServerError, 50001, err.Error())
		return
	}
	Success(w, map[string]interface{}{"deleted": true})
}
