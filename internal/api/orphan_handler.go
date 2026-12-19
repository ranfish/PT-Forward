package api

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/ranfish/pt-forward/internal/model"
	"github.com/ranfish/pt-forward/internal/orphan"
	"github.com/ranfish/pt-forward/internal/setting"
	"go.uber.org/zap"
	"gorm.io/gorm"
)

type OrphanHandler struct {
	scanner     *orphan.Scanner
	recovery    *orphan.Recovery
	logger      *zap.Logger
	db          *gorm.DB
	authManager PasswordVerifier

	mu           sync.RWMutex
	lastResults  []orphan.Entry
	lastSkipped  []string
	scannedAt    time.Time
	recoverStore sync.Map
	recoverSeq   atomic.Int64
}

type PasswordVerifier interface {
	VerifyPassword(ctx context.Context, password string) error
}

func NewOrphanHandler(scanner *orphan.Scanner, recovery *orphan.Recovery, db *gorm.DB, authMgr PasswordVerifier, logger *zap.Logger) *OrphanHandler {
	return &OrphanHandler{
		scanner:     scanner,
		recovery:    recovery,
		db:          db,
		authManager: authMgr,
		logger:      logger,
	}
}

func (h *OrphanHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	path := strings.TrimRight(r.URL.Path, "/")
	switch {
	case strings.HasSuffix(path, "/orphans/scan") && r.Method == http.MethodPost:
		h.handleScan(w, r)
	case strings.HasSuffix(path, "/orphans/recover") && r.Method == http.MethodPost:
		h.handleRecover(w, r)
	case strings.Contains(path, "/orphans/recover/") && r.Method == http.MethodGet:
		h.handlePollRecover(w, r)
	case strings.HasSuffix(path, "/orphans/ignore") && r.Method == http.MethodPost:
		h.handleIgnore(w, r)
	case strings.HasSuffix(path, "/orphans/delete") && r.Method == http.MethodPost:
		h.handleDelete(w, r)
	case strings.HasSuffix(path, "/orphans/ignored") && r.Method == http.MethodGet:
		h.handleListIgnored(w, r)
	case strings.HasSuffix(path, "/orphans/ignored") && r.Method == http.MethodDelete:
		h.handleUnignore(w, r)
	case strings.HasSuffix(path, "/orphans/scan-configs") && r.Method == http.MethodGet:
		h.handleListScanConfigs(w, r)
	case strings.HasSuffix(path, "/orphans/scan-configs") && r.Method == http.MethodPost:
		h.handleAddScanConfig(w, r)
	case strings.HasSuffix(path, "/orphans/scan-configs") && r.Method == http.MethodDelete:
		h.handleDeleteScanConfig(w, r)
	case strings.HasSuffix(path, "/orphans") && r.Method == http.MethodGet:
		h.handleList(w, r)
	default:
		Error(w, http.StatusNotFound, 40400, "接口不存在")
	}
}

func (h *OrphanHandler) handleScan(w http.ResponseWriter, r *http.Request) {
	if h.scanner == nil {
		Error(w, http.StatusServiceUnavailable, 50001, "scanner not configured")
		return
	}

	var ignoredPaths []string
	if h.db != nil {
		var settings []setting.Setting
		h.db.WithContext(r.Context()).Where("key = ?", "orphan_ignored_path").Find(&settings)
		for _, s := range settings {
			ignoredPaths = append(ignoredPaths, s.Value)
		}
	}
	h.scanner.SetIgnoredPaths(ignoredPaths)

	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Minute)
	defer cancel()

	res, err := h.scanner.ScanWithSkip(ctx)
	if err != nil {
		// §59.687（84 篇复审残留）：扫描错误收敛（err.Error() 含本地
		// 路径/目录细节——与删除/网络错误收敛口径一致〔82 篇同型〕）。
		if h.logger != nil {
			h.logger.Warn("orphan scan failed", zap.Error(err))
		}
		auditLog(r, "orphan", "scan", "directory", "", "", "fail")
		Error(w, http.StatusInternalServerError, 50001, "扫描失败，请查看服务端日志")
		return
	}
	orphans := res.Orphans

	// §59.618（审计 32 刀1）：锁内快照 scannedAt——锁外构造响应只读局部值
	// （与 handleList/handleRecover 持锁读同语义·快照必须在 Unlock 之前取值——
	// 后取仍与 :108 写无 happens-before·不算修复）。
	h.mu.Lock()
	h.lastResults = orphans
	h.lastSkipped = res.SkippedPaths
	scannedAt := time.Now()
	h.scannedAt = scannedAt
	h.mu.Unlock()

	// §59.685 审计84 V-01：扫描动作入审计（孤儿数+跳过路径数）
	auditLog(r, "orphan", "scan", "directory", "",
		fmt.Sprintf("orphans=%d skipped=%d", len(orphans), len(res.SkippedPaths)), "success")

	Success(w, map[string]interface{}{
		"orphans":       orphans,
		"count":         len(orphans),
		"scanned_at":    scannedAt,        // 锁外只读局部快照（§59.618）
		"skipped_paths": res.SkippedPaths, // §59.314 客户端不可达跳过的路径（UI 警示）
	})
}

func (h *OrphanHandler) handleList(w http.ResponseWriter, r *http.Request) {
	h.mu.RLock()
	defer h.mu.RUnlock()

	Success(w, map[string]interface{}{
		"orphans":       h.lastResults,
		"count":         len(h.lastResults),
		"scanned_at":    h.scannedAt,
		"skipped_paths": h.lastSkipped, // §59.314
	})
}

func (h *OrphanHandler) handleRecover(w http.ResponseWriter, r *http.Request) {
	if h.recovery == nil {
		Error(w, http.StatusServiceUnavailable, 50001, "recovery not configured")
		return
	}

	var req struct {
		Path      string `json:"path"`
		ClientUID uint   `json:"client_id"`
	}
	if !decodeJSONBody(w, r, &req) {
		return
	}
	if req.Path == "" {
		Error(w, http.StatusBadRequest, 40001, "path 必填")
		return
	}

	h.mu.RLock()
	var target *orphan.Entry
	for i := range h.lastResults {
		if h.lastResults[i].Path == req.Path {
			target = &h.lastResults[i]
			break
		}
	}
	h.mu.RUnlock()

	if target == nil {
		Error(w, http.StatusNotFound, 40400, "未找到该孤儿记录，请先扫描")
		return
	}

	taskID := h.recoverSeq.Add(1)
	h.recoverStore.Store(taskID, &orphan.RecoverResult{Orphan: target, Message: "searching..."})

	// §59.685 审计84 V-04：恢复触发入审计（终态已有 §59.196 附二日志闭环·
	// 瞬时任务设计=§59.568 刀1 定案 Background 5min 批量后台类——
	// 持久化定性不做·单用户面板 10min 轮询窗+日志为终态权威）
	auditLog(r, "orphan", "recover", "orphan", target.Path,
		fmt.Sprintf("task=%d client=%d size=%d", taskID, req.ClientUID, target.Size), "success")

	go func() {
		// §59.568 刀1: 批量后台类：孤儿恢复 5min——单轮恢复预算·失败=下轮扫描重试
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
		defer cancel()
		start := time.Now()
		result := h.recovery.Recover(ctx, target, req.ClientUID)
		h.recoverStore.Store(taskID, result)
		// §59.196 附二: 恢复任务终态必落日志——结果仅存内存 recoverStore
		// （前端轮询消费），轮询丢失/浏览器后台节流时 UI 误标"未恢复"而
		// 服务端零痕迹（SSD5 批 50/50 全成功被报 5 未恢复案）。终态以日志
		// 为准，与 §59.185"失败必落日志"同族闭环。
		h.logger.Info("orphan recover task finished",
			zap.Int64("task_id", taskID),
			zap.String("orphan", target.Name),
			zap.Bool("found", result.Found),
			zap.Int("recovered_count", result.RecoveredCount),
			zap.String("message", result.Message),
			zap.Duration("elapsed", time.Since(start)))
		// 延迟清理任务结果（前端有 100×3s=300s 轮询窗口）
		time.AfterFunc(10*time.Minute, func() { h.recoverStore.Delete(taskID) })
		if result.Found {
			h.mu.Lock()
			var updated []orphan.Entry
			for _, e := range h.lastResults {
				if e.Path != target.Path {
					updated = append(updated, e)
				}
			}
			h.lastResults = updated
			h.mu.Unlock()
		}
	}()

	Success(w, map[string]interface{}{"task_id": taskID})
}

func (h *OrphanHandler) handlePollRecover(w http.ResponseWriter, r *http.Request) {
	parts := strings.Split(strings.TrimRight(r.URL.Path, "/"), "/")
	taskIDStr := parts[len(parts)-1]
	taskID, err := strconv.ParseInt(taskIDStr, 10, 64)
	if err != nil {
		Error(w, http.StatusBadRequest, 40001, "无效的 task_id")
		return
	}

	val, ok := h.recoverStore.Load(taskID)
	if !ok {
		Error(w, http.StatusNotFound, 40400, "恢复任务不存在")
		return
	}
	result := val.(*orphan.RecoverResult)
	Success(w, result)
}

func (h *OrphanHandler) handleIgnore(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Path string `json:"path"`
	}
	if !decodeJSONBody(w, r, &req) {
		return
	}
	if req.Path == "" {
		Error(w, http.StatusBadRequest, 40001, "path 必填")
		return
	}
	// §59.685 审计84 V-05：忽略路径规范化（filepath.Clean——不同表示
	// 形式造成的匹配不一致）+条数上限（防长期堆积无界增长）。
	req.Path = filepath.Clean(req.Path)
	if h.db != nil {
		var count int64
		h.db.WithContext(r.Context()).Model(&setting.Setting{}).
			Where("key = ?", "orphan_ignored_path").Count(&count)
		if count >= 1000 {
			Error(w, http.StatusBadRequest, 40001, "忽略列表已达上限（1000 条）——请先清理失效项")
			return
		}
	}

	if err := h.db.WithContext(r.Context()).Where("key = ? AND value = ?", "orphan_ignored_path", req.Path).
		FirstOrCreate(&setting.Setting{Key: "orphan_ignored_path", Value: req.Path}).Error; err != nil {
		// §59.687（84 篇复审残留）：DB 成败分流（原失败静默+审计恒记
		// success——假成功面）。
		auditLog(r, "orphan", "ignore", "path", req.Path, "", "fail")
		Error(w, http.StatusInternalServerError, 50001, "保存忽略路径失败")
		return
	}

	// §59.685 审计84 V-01：忽略动作入审计
	auditLog(r, "orphan", "ignore", "path", req.Path, "", "success")

	h.mu.Lock()
	var updated []orphan.Entry
	for _, e := range h.lastResults {
		if e.Path != req.Path {
			updated = append(updated, e)
		}
	}
	h.lastResults = updated
	h.mu.Unlock()

	Success(w, map[string]interface{}{"ignored": true})
}

// handleDelete §59.685 审计84 V-02 强化：磁盘删除闸口（原=密码+路径在
// 扫描结果中——审计指缺对象指纹绑定/目录递归确认/审计/err 收敛）。
// 本刀四层：①size 指纹（请求必带·与扫描条目比对——扫描后目标被替换
// =大小漂移即拒）②目录删除显式 recursive=true 确认（RemoveAll 破坏性
// 高——盲删目录必须二次显式）③auditLog 成败（路径摘要+类型+size）
// ④删除失败固定文案+Warn 日志（err.Error() 含系统路径细节——82 篇
// V-03 同型收敛）。
func (h *OrphanHandler) handleDelete(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Path      string `json:"path"`
		Password  string `json:"password"`
		Size      int64  `json:"size"`
		Recursive bool   `json:"recursive"`
	}
	if !decodeJSONBody(w, r, &req) {
		return
	}
	if req.Path == "" {
		Error(w, http.StatusBadRequest, 40001, "path 必填")
		return
	}
	if req.Password == "" {
		Error(w, http.StatusBadRequest, 40001, "删除磁盘文件需要密码确认")
		return
	}

	// 密码验证
	if h.authManager != nil {
		if err := h.authManager.VerifyPassword(r.Context(), req.Password); err != nil {
			auditLog(r, "orphan", "delete", "file", req.Path, "密码校验失败", "fail")
			Error(w, http.StatusForbidden, 40301, "密码错误")
			return
		}
	}

	// 安全校验：路径必须在最近扫描结果中 + size 指纹比对（目标漂移保护）
	h.mu.RLock()
	var target *orphan.Entry
	for i := range h.lastResults {
		if h.lastResults[i].Path == req.Path {
			target = &h.lastResults[i]
			break
		}
	}
	h.mu.RUnlock()
	if target == nil {
		Error(w, http.StatusBadRequest, 40001, "该路径不在扫描结果中，拒绝删除")
		return
	}
	if target.Size != req.Size {
		Error(w, http.StatusBadRequest, 40001,
			fmt.Sprintf("目标大小不匹配（扫描 %d vs 请求 %d）——路径内容可能已变化，请重新扫描后再删", target.Size, req.Size))
		return
	}

	info, err := os.Stat(req.Path)
	if err != nil {
		Error(w, http.StatusNotFound, 40400, "路径不存在")
		return
	}

	// §59.687（84 篇复审残留）：磁盘实时 size 二次指纹（缓存扫描值已比对
	// ——此处对删除时刻的磁盘实际值再比对·堵「扫描后文件被替换」窗口；
	// 目录按扫描口径恒 0 跳过。同大小替换仍不可分〔需 mtime 强化·留观察〕）。
	if !info.IsDir() && info.Size() != req.Size {
		auditLog(r, "orphan", "delete", "file", req.Path,
			fmt.Sprintf("磁盘实时大小不匹配 disk=%d req=%d", info.Size(), req.Size), "fail")
		Error(w, http.StatusBadRequest, 40001,
			fmt.Sprintf("磁盘文件大小已变化（当前 %d），目标可能被替换，请重新扫描后再删", info.Size()))
		return
	}

	if info.IsDir() && !req.Recursive {
		// §59.685 审计84 V-02：目录 RemoveAll 破坏性高——必须显式
		// recursive 确认（防盲删目录全树）。
		Error(w, http.StatusBadRequest, 40001, "删除目录需要显式 recursive=true 确认（将递归删除全部内容）")
		return
	}

	var deleted int64
	if info.IsDir() {
		err = os.RemoveAll(req.Path)
	} else {
		err = os.Remove(req.Path)
	}
	if err != nil {
		// §59.685：err 收敛（原 err.Error() 直传——含系统路径细节）
		if h.logger != nil {
			h.logger.Warn("orphan delete failed", zap.String("path", req.Path), zap.Error(err))
		}
		auditLog(r, "orphan", "delete", targetTypeName(info.IsDir()), req.Path,
			fmt.Sprintf("size=%d", target.Size), "fail")
		Error(w, http.StatusInternalServerError, 50001, "删除失败，请查看服务端日志")
		return
	}
	deleted = 1

	h.mu.Lock()
	var updated []orphan.Entry
	for _, e := range h.lastResults {
		if e.Path != req.Path {
			updated = append(updated, e)
		}
	}
	h.lastResults = updated
	h.mu.Unlock()

	auditLog(r, "orphan", "delete", targetTypeName(info.IsDir()), req.Path,
		fmt.Sprintf("size=%d recursive=%v", target.Size, req.Recursive), "success")
	h.logger.Info("orphan file deleted by user", zap.String("path", req.Path))
	Success(w, map[string]interface{}{
		"deleted": deleted,
		"is_dir":  info.IsDir(),
		"size":    target.Size,
	})
}

// targetTypeName §59.685：审计目标的类型名（file/dir）。
func targetTypeName(isDir bool) string {
	if isDir {
		return "dir"
	}
	return "file"
}

func (h *OrphanHandler) handleListIgnored(w http.ResponseWriter, r *http.Request) {
	var settings []setting.Setting
	h.db.WithContext(r.Context()).Where("key = ?", "orphan_ignored_path").Find(&settings)
	var paths []string
	for _, s := range settings {
		paths = append(paths, s.Value)
	}
	if paths == nil {
		paths = []string{}
	}
	Success(w, map[string]interface{}{"ignored": paths, "count": len(paths)})
}

func (h *OrphanHandler) handleUnignore(w http.ResponseWriter, r *http.Request) {
	path := r.URL.Query().Get("path")
	if path == "" {
		var req struct {
			Path string `json:"path"`
		}
		if !decodeJSONBody(w, r, &req) {
			return
		}
		path = req.Path
	}
	if path == "" {
		Error(w, http.StatusBadRequest, 40001, "path 必填")
		return
	}

	if err := h.db.WithContext(r.Context()).Where("key = ? AND value = ?", "orphan_ignored_path", path).Delete(&setting.Setting{}).Error; err != nil {
		// §59.687（84 篇复审残留）：DB 成败分流（原失败静默+审计恒记 success）。
		auditLog(r, "orphan", "unignore", "path", path, "", "fail")
		Error(w, http.StatusInternalServerError, 50001, "取消忽略失败")
		return
	}
	// §59.685 审计84 V-01：取消忽略入审计
	auditLog(r, "orphan", "unignore", "path", path, "", "success")
	Success(w, map[string]interface{}{"unignored": true})
}

func (h *OrphanHandler) handleListScanConfigs(w http.ResponseWriter, r *http.Request) {
	var configs []model.OrphanScanConfig
	h.db.WithContext(r.Context()).Find(&configs)
	Success(w, configs)
}

func (h *OrphanHandler) handleAddScanConfig(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ClientUID uint   `json:"client_id"`
		ScanPath  string `json:"scan_path"`
		Enabled   bool   `json:"enabled"`
	}
	if !decodeJSONBody(w, r, &req) {
		return
	}
	if req.ClientUID == 0 || req.ScanPath == "" {
		Error(w, http.StatusBadRequest, 40001, "client_id 和 scan_path 必填")
		return
	}
	// §59.685 审计84 V-03：扫描路径边界（原任意字符串直接落库·扫描器按
	// 配置 ReadDir——异常形态路径提前拦截）：
	// ①filepath.Clean 规范化（消 ../ 与重复分隔符形态）
	// ②绝对路径强制（相对路径对进程 CWD 敏感——误扫根源）
	// ③存在且为目录（打字错误/已删目录即时反馈）
	// 归属白名单（save_path 前缀校验）定性不做：单用户面板·扫描配置
	// 本身管理员自建·Clean+Abs+IsDir+审计已收「任意字符串」面。
	req.ScanPath = filepath.Clean(req.ScanPath)
	if !filepath.IsAbs(req.ScanPath) {
		Error(w, http.StatusBadRequest, 40001, "scan_path 必须是绝对路径")
		return
	}
	if info, err := os.Stat(req.ScanPath); err != nil || !info.IsDir() {
		Error(w, http.StatusBadRequest, 40001, "scan_path 不存在或不是目录")
		return
	}

	cfg := model.OrphanScanConfig{
		ClientUID: req.ClientUID,
		ScanPath:  req.ScanPath,
		Enabled:   req.Enabled,
	}
	if err := h.db.WithContext(r.Context()).Where("client_uid = ? AND scan_path = ?", req.ClientUID, req.ScanPath).
		FirstOrCreate(&cfg).Error; err != nil {
		Error(w, http.StatusInternalServerError, 50001, "保存失败")
		return
	}
	if !cfg.Enabled && req.Enabled {
		// §59.687（84 篇复审残留）：enabled 更新补错误检查（原静默失败）
		if err := h.db.WithContext(r.Context()).Model(&cfg).Update("enabled", true).Error; err != nil {
			auditLog(r, "orphan", "add_scan_config", "path", req.ScanPath,
				fmt.Sprintf("client=%d enabled 更新失败", req.ClientUID), "fail")
			Error(w, http.StatusInternalServerError, 50001, "启用扫描配置失败")
			return
		}
	}
	// §59.685 审计84 V-01/V-03：扫描配置新增入审计
	auditLog(r, "orphan", "add_scan_config", "path", req.ScanPath,
		fmt.Sprintf("client=%d enabled=%v", req.ClientUID, req.Enabled), "success")
	Success(w, cfg)
}

func (h *OrphanHandler) handleDeleteScanConfig(w http.ResponseWriter, r *http.Request) {
	idStr := r.URL.Query().Get("id")
	if idStr == "" {
		Error(w, http.StatusBadRequest, 40001, "id 必填")
		return
	}
	id, err := strconv.ParseInt(idStr, 10, 64)
	if err != nil {
		Error(w, http.StatusBadRequest, 40001, "无效的 id")
		return
	}
	if err := h.db.WithContext(r.Context()).Delete(&model.OrphanScanConfig{}, id).Error; err != nil {
		// §59.687（84 篇复审残留）：DB 成败分流（原失败静默+审计恒记 success）。
		auditLog(r, "orphan", "delete_scan_config", "config", idStr, "", "fail")
		Error(w, http.StatusInternalServerError, 50001, "删除扫描配置失败")
		return
	}
	// §59.685 审计84 V-01：扫描配置删除入审计
	auditLog(r, "orphan", "delete_scan_config", "config", idStr, "", "success")
	Success(w, map[string]interface{}{"deleted": true})
}
