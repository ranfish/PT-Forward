package api

import (
	"bufio"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/ranfish/pt-forward/internal/client"
	"github.com/ranfish/pt-forward/internal/model"
	"github.com/ranfish/pt-forward/internal/notification"
	"github.com/ranfish/pt-forward/internal/setting"
	"go.uber.org/zap"
	"gorm.io/gorm"
)

type SystemHandler struct {
	version       string
	db            *gorm.DB
	clientMgr     *client.Manager
	logger        *zap.Logger
	seedingEngine torrentCounter

	// busyChecker §59.281: OTA 退出前任务门控——返回运行中长任务描述（""=空闲）。
	// main 接线（批量获取/发布活跃态），防 os.Exit 腰斩在跑批次（pt29 部署
	// 重启杀批量获取同型事故的 OTA 版）。
	busyChecker func() string

	// notifyService §59.759 刀E: 通知服务（auto_update handler 消费——
	// Router 构造接线 SetNotifyService，SetBusyChecker §59.281 同模式）。
	notifyService *notification.Service
	// autoNotify §59.759 刀E: 自动更新通知节流状态（nil=未接线不通知）。
	autoNotify *autoUpdateNotifyState

	// checkUpdateCache §59.354: 检查更新结果内存缓存（10 分钟——多环境
	// 频繁轮询不再每次打 GitHub API；仅缓存终态成功响应，错误即时重试）
	// §59.759 刀C: 载体核化为 checkUpdateCacheEntry（结构体 respMap——
	// 与 HTTP 响应字段演进单点）。
	checkCacheMu sync.Mutex
	checkCache   *checkUpdateCacheEntry
	checkCacheAt time.Time
}

func NewSystemHandler(version string, db *gorm.DB, clientMgr *client.Manager, logger *zap.Logger) *SystemHandler {
	return &SystemHandler{version: version, db: db, clientMgr: clientMgr, logger: logger}
}

// SetBusyChecker §59.281: OTA 任务门控注入。
func (h *SystemHandler) SetBusyChecker(fn func() string) { h.busyChecker = fn }

func (h *SystemHandler) SetSeedingEngine(engine torrentCounter) {
	h.seedingEngine = engine
}

func (h *SystemHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	path := r.URL.Path
	trimmed := strings.TrimRight(path, "/")

	switch {
	case strings.HasSuffix(trimmed, "/system/ping"):
		h.handlePing(w, r)
	case strings.HasSuffix(trimmed, "/system/health"):
		h.handleHealth(w, r)
	case strings.HasSuffix(trimmed, "/system/info"):
		h.handleInfo(w, r)
	case strings.HasSuffix(trimmed, "/system/logs"):
		switch r.Method {
		case http.MethodGet:
			h.handleListLogs(w, r)
		case http.MethodDelete:
			h.handleClearLogs(w, r)
		default:
			methodNotAllowed(w)
		}
	case strings.HasSuffix(trimmed, "/system/audit-logs"):
		h.handleListAuditLogs(w, r)
	case strings.HasSuffix(trimmed, "/system/check-update"):
		h.handleCheckUpdate(w, r)
	case strings.HasSuffix(trimmed, "/system/update"):
		if r.Method == http.MethodPost {
			h.handleUpdate(w, r)
		} else {
			methodNotAllowed(w)
		}
	case strings.HasSuffix(trimmed, "/system/encryption-key"):
		h.handleEncryptionKey(w, r)
	default:
		Error(w, http.StatusNotFound, 40400, "接口不存在")
	}
}

func (h *SystemHandler) HandlePing(w http.ResponseWriter, r *http.Request) {
	h.handlePing(w, r)
}

// handleEncryptionKey §59.688 审计85 V-02 重写：加密密钥管理（原 GET
// 明文回读+POST 裸替换仅 warn 日志——审计指「可读可改·破坏性不可逆
// 窗口完全暴露」）。本刀三层：
// ①GET 不回明文——仅返回 configured+指纹（sha256 前 8 位·非密钥
//
//	本体·运维核对用）——明文回读面清零
//
// ②POST 需 confirm=true 显式确认（密钥替换=旧密文永久不可解——
//
//	高破坏操作必须二次确认·前端零调用实证〔纯 API 面〕零兼容破坏）
//
// ③auditLog 成败（操作者+指纹——触发可追溯）
// 密钥轮换流程（密文迁移）超本刀范围——破坏性警示文案保留。
func (h *SystemHandler) handleEncryptionKey(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		var s setting.Setting
		h.db.WithContext(r.Context()).Where("`key` = ?", "encryption_key").First(&s)
		// §59.688: 明文零回读——指纹=sha256(key) 前 8 位（核对用途）
		fp := ""
		if s.Value != "" {
			sum := sha256.Sum256([]byte(s.Value))
			fp = hex.EncodeToString(sum[:])[:8]
		}
		Success(w, map[string]interface{}{
			"configured":  s.Value != "",
			"fingerprint": fp,
		})
	case http.MethodPost:
		var req struct {
			Key     string `json:"key"`
			Confirm bool   `json:"confirm"`
		}
		if !decodeJSONBody(w, r, &req) {
			return
		}
		if req.Key == "" {
			Error(w, http.StatusBadRequest, 40001, "key 不能为空")
			return
		}
		// §59.688: 二次确认（缺 confirm=误触/脚本盲调——高破坏操作
		// 不可静默通过）
		if !req.Confirm {
			Error(w, http.StatusBadRequest, 40001,
				"需要 confirm=true 确认：旧密钥加密的数据将无法用新密钥解密（不可逆）")
			return
		}
		sum := sha256.Sum256([]byte(req.Key))
		fp := hex.EncodeToString(sum[:])[:8]
		s := setting.Setting{Key: "encryption_key", Value: req.Key}
		if err := h.db.WithContext(r.Context()).Save(&s).Error; err != nil {
			auditLog(r, "system", "update", "encryption_key", fp, "", "fail")
			Error(w, http.StatusInternalServerError, 50001, "保存失败")
			return
		}
		auditLog(r, "system", "update", "encryption_key", fp,
			"密钥已更换·旧密文将不可解·需重启生效", "success")
		h.logger.Warn("encryption key updated via API",
			zap.String("actor", actorFromRequest(r)), zap.String("fingerprint", fp))
		Success(w, map[string]interface{}{"message": "密钥已更新,请重启服务生效;注意:旧密钥加密的数据无法用新密钥解密"})
	default:
		methodNotAllowed(w)
	}
}

func (h *SystemHandler) handlePing(w http.ResponseWriter, r *http.Request) {
	Success(w, map[string]interface{}{
		"status":    "ok",
		"timestamp": time.Now().Unix(),
	})
}

func (h *SystemHandler) handleHealth(w http.ResponseWriter, r *http.Request) {
	dbOK := true
	sqlDB, err := h.db.DB()
	if err != nil {
		dbOK = false
	} else if err := sqlDB.Ping(); err != nil {
		dbOK = false
	}

	status := "healthy"
	if !dbOK {
		status = "unhealthy"
	}

	Success(w, map[string]interface{}{
		"status":  status,
		"version": h.version,
		"database": map[string]interface{}{
			"ok": dbOK,
		},
	})
}

func (h *SystemHandler) handleInfo(w http.ResponseWriter, r *http.Request) {
	connectedClients := 0
	if h.clientMgr != nil {
		connectedClients = h.clientMgr.ConnectedCount()
	}

	var rssCount int64
	if err := h.db.WithContext(r.Context()).Model(&model.RSSSubscription{}).Where("enabled = ?", true).Count(&rssCount).Error; err != nil {
		h.logger.Warn("query rss subscription count failed", zap.Error(err))
	}

	seedingActive := 0
	if h.seedingEngine != nil {
		for _, rc := range h.seedingEngine.GetRealTorrentCounts() {
			seedingActive += rc.Seeding
		}
	}

	uptime := time.Since(startTime)

	var memStats runtime.MemStats
	runtime.ReadMemStats(&memStats)

	Success(w, map[string]interface{}{
		"version":          h.version,
		"uptime":           uptime.String(),
		"goVersion":        runtime.Version(),
		"os":               runtime.GOOS,
		"arch":             runtime.GOARCH,
		"cpuCount":         runtime.NumCPU(),
		"goroutines":       runtime.NumGoroutine(),
		"memAlloc":         memStats.Alloc,
		"heapAlloc":        memStats.HeapAlloc,
		"connectedClients": connectedClients,
		"rssSubscriptions": rssCount,
		"seedingActive":    seedingActive,
		"status":           "running",
	})
}

func (h *SystemHandler) handleListLogs(w http.ResponseWriter, r *http.Request) {
	limit := int64(100)
	if v := r.URL.Query().Get("limit"); v != "" {
		n, err := parseInt64(v)
		if err == nil && n > 0 && n <= 1000 {
			limit = n
		}
	}

	level := r.URL.Query().Get("level")
	if level != "" {
		validLevels := map[string]bool{"debug": true, "info": true, "warn": true, "error": true, "dpanic": true, "panic": true, "fatal": true}
		if !validLevels[level] {
			level = ""
		}
	}

	logDir := "logs"
	entries := []map[string]interface{}{}

	if _, err := os.Stat(logDir); os.IsNotExist(err) {
		Success(w, map[string]interface{}{"items": entries, "total": 0})
		return
	}

	matches, _ := filepath.Glob(filepath.Join(logDir, "pt-forward-*.log"))
	matches2, _ := filepath.Glob(filepath.Join(logDir, "pt-forward-*.log.gz"))
	matches = append(matches, matches2...)
	if len(matches) == 0 {
		Success(w, map[string]interface{}{"items": entries, "total": 0})
		return
	}
	sort.Sort(sort.Reverse(sort.StringSlice(matches)))

	count := int64(0)
	// §59.608 刀1（审计 24）：循环体收进立即执行的局部闭包，使 defer 在每轮
	// 迭代结束即触发（原函数级 defer 令 N 份日志 fd 挂到请求返回——limit 可
	// 到 1000·并发放大）；闭包内 return 等价原 continue（跳过当前文件）。
	for i := 0; i < len(matches) && count < limit; i++ {
		func(path string) {
			var scanner *bufio.Scanner
			if strings.HasSuffix(path, ".gz") {
				gf, err := os.Open(path) //nolint:gosec // 日志目录内部文件
				if err != nil {
					return
				}
				// §59.608 刀1：gz 底层句柄显式关闭（gzip.Reader.Close 不关底层
				// reader——标准库 gunzip.go:287 明示·原成功路径永不显式关闭）。
				// defer 后进先出：先注册 gf 后注册 gz → 先关 gz 再关 gf。
				defer func() { _ = gf.Close() }()
				gz, err := gzip.NewReader(gf)
				if err != nil {
					return // gf 已由 defer 关闭（原 :239 手动 Close 随之删除）
				}
				defer func() { _ = gz.Close() }()
				scanner = bufio.NewScanner(gz)
			} else {
				f, err := os.Open(path) //nolint:gosec // 日志目录内部文件
				if err != nil {
					return
				}
				defer func() { _ = f.Close() }()
				scanner = bufio.NewScanner(f)
			}
			scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)
			var allLines []string
			for scanner.Scan() {
				allLines = append(allLines, scanner.Text())
			}

			for j := len(allLines) - 1; j >= 0 && count < limit; j-- {
				line := strings.TrimSpace(allLines[j])
				if line == "" {
					continue
				}
				if level != "" && !strings.Contains(line, `"level":"`+level+`"`) {
					continue
				}
				var logEntry map[string]interface{}
				if json.Unmarshal([]byte(line), &logEntry) == nil {
					entries = append(entries, logEntry)
				} else {
					entries = append(entries, map[string]interface{}{"message": line})
				}
				count++
			}
		}(matches[i])
	}

	Success(w, map[string]interface{}{
		"items": entries,
		"total": len(entries),
	})
}

func (h *SystemHandler) handleClearLogs(w http.ResponseWriter, r *http.Request) {
	logDir := "logs"
	if _, err := os.Stat(logDir); os.IsNotExist(err) {
		Success(w, map[string]interface{}{"deleted": 0})
		return
	}

	matches, _ := filepath.Glob(filepath.Join(logDir, "pt-forward-*.log"))
	matches2, _ := filepath.Glob(filepath.Join(logDir, "pt-forward-*.log.gz"))
	matches = append(matches, matches2...)
	deleted := 0
	for _, f := range matches {
		if err := os.Truncate(f, 0); err != nil {
			h.logger.Warn("truncate log failed", zap.String("file", f), zap.Error(err))
		} else {
			deleted++
		}
	}
	auditLog(r, "system", "clear", "log", "", fmt.Sprintf("cleared=%d", deleted), "success")
	Success(w, map[string]interface{}{"deleted": deleted})
}

func (h *SystemHandler) handleListAuditLogs(w http.ResponseWriter, r *http.Request) {
	page, size := parsePagination(r)

	query := h.db.WithContext(r.Context()).Model(&model.OperationAuditLog{})

	if module := r.URL.Query().Get("module"); module != "" {
		query = query.Where("module = ?", module)
	}
	if action := r.URL.Query().Get("action"); action != "" {
		query = query.Where("action = ?", action)
	}
	if actor := r.URL.Query().Get("actor"); actor != "" {
		query = query.Where("actor = ?", actor)
	}
	if startDate := r.URL.Query().Get("start_date"); startDate != "" {
		if t, err := time.Parse("2006-01-02", startDate); err == nil {
			query = query.Where("created_at >= ?", t)
		}
	}
	if endDate := r.URL.Query().Get("end_date"); endDate != "" {
		if t, err := time.Parse("2006-01-02", endDate); err == nil {
			query = query.Where("created_at < ?", t.AddDate(0, 0, 1))
		}
	}

	var total int64
	if err := query.Count(&total).Error; err != nil {
		h.logger.Warn("query failed", zap.Error(err))
	}

	var logs []model.OperationAuditLog
	if err := query.Order("created_at DESC").Offset((page - 1) * size).Limit(size).Find(&logs).Error; err != nil {
		Error(w, http.StatusInternalServerError, 50000, "查询审计日志失败")
		return
	}

	Success(w, map[string]interface{}{
		"items": logs,
		"total": total,
		"page":  page,
		"size":  size,
	})
}

var startTime = time.Now()
