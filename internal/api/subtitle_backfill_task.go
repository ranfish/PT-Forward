package api

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/ranfish/pt-forward/internal/metadata"
	"github.com/ranfish/pt-forward/internal/model"
	"github.com/ranfish/pt-forward/internal/util"
	"go.uber.org/zap"
)

// §59.746: 副标题存量清洗任务（镜像 declaration_backfill_task §59.516
// 产品化模式——「过滤形态演进 ↔ 获取期过滤」固有时滞的自助闭环：开发者
// 发新过滤词 → 用户 OTA → 点一次原地清洗存量获取数据）。
// 异步任务+进度轮询+graceful 停止+逐行 panic 隔离+幂等（只更新有变化的行）。
// 清洗语义与获取期完全同源：SubtitleFilter.Filter 单点（双层语义+守卫链）。
// 哲学跟随 declaration 先例：清洗直接覆盖·优先于用户手动编辑值（获取数据哲学）。
type subtitleBackfillState struct {
	mu            sync.Mutex
	active        bool
	stopRequested bool
	total         int
	done          int
	failed        int
	changed       int
	startedAt     time.Time
	finishedAt    time.Time
	finished      bool
	error         string
}

// handleSubtitleBackfillTask POST /publish/seeds/subtitle-backfill-task
// 预筛：生效集词任一 LIKE 命中 subtitle 的行（超集——Filter 双层语义为
// 最终仲裁者·命中但不匹配的行零变化）。
func (h *PublishTorrentsHandler) handleSubtitleBackfillTask(w http.ResponseWriter, r *http.Request) {
	if h.subtitleFilter == nil {
		Error(w, http.StatusServiceUnavailable, 50001, "副标题过滤器未初始化")
		return
	}
	h.subtitleBackfill.mu.Lock()
	if h.subtitleBackfill.active {
		h.subtitleBackfill.mu.Unlock()
		Error(w, http.StatusConflict, 40901, "已有清洗任务在运行")
		return
	}
	// 生效集 = 内置 ∪ 自定义（内置词锚定组合形态·自定义词子串删——
	// 预筛 LIKE 超集覆盖两层）。
	words := append(metadata.BuiltinSubtitleWords(), h.subtitleFilter.GetCustomWords(r.Context())...)
	if len(words) == 0 {
		h.subtitleBackfill.mu.Unlock()
		Error(w, http.StatusBadRequest, 40001, "无生效过滤词")
		return
	}
	rows, err := h.subtitleBackfillSelectRows(r.Context(), words)
	if err != nil {
		h.subtitleBackfill.mu.Unlock()
		Error(w, http.StatusInternalServerError, 50000, "查询失败: "+err.Error())
		return
	}
	h.subtitleBackfill.active = true
	h.subtitleBackfill.stopRequested = false
	h.subtitleBackfill.total = len(rows)
	h.subtitleBackfill.done = 0
	h.subtitleBackfill.failed = 0
	h.subtitleBackfill.changed = 0
	h.subtitleBackfill.finished = false
	h.subtitleBackfill.error = ""
	h.subtitleBackfill.startedAt = time.Now()
	h.subtitleBackfill.mu.Unlock()

	custom := h.subtitleFilter.GetCustomWords(r.Context())
	go h.runSubtitleBackfillTask(rows, custom)
	Success(w, map[string]interface{}{"message": "已开始", "total": len(rows)})
}

// handleSubtitleBackfillProgress GET /publish/seeds/subtitle-backfill-progress
func (h *PublishTorrentsHandler) handleSubtitleBackfillProgress(w http.ResponseWriter, r *http.Request) {
	h.subtitleBackfill.mu.Lock()
	defer h.subtitleBackfill.mu.Unlock()
	Success(w, map[string]interface{}{
		"active":         h.subtitleBackfill.active,
		"total":          h.subtitleBackfill.total,
		"done":           h.subtitleBackfill.done,
		"failed":         h.subtitleBackfill.failed,
		"changed":        h.subtitleBackfill.changed,
		"stop_requested": h.subtitleBackfill.stopRequested,
		"finished":       h.subtitleBackfill.finished,
		"error":          h.subtitleBackfill.error,
		"started_at":     h.subtitleBackfill.startedAt,
		"finished_at":    h.subtitleBackfill.finishedAt,
	})
}

// handleSubtitleBackfillCancel POST /publish/seeds/subtitle-backfill-cancel（graceful）
func (h *PublishTorrentsHandler) handleSubtitleBackfillCancel(w http.ResponseWriter, r *http.Request) {
	h.subtitleBackfill.mu.Lock()
	h.subtitleBackfill.stopRequested = true
	h.subtitleBackfill.mu.Unlock()
	Success(w, map[string]interface{}{"message": "停止请求已接受——当前行完成后终止"})
}

// subtitleBackfillSelectRows 预筛（超集——Filter 双层语义为仲裁者）。
// 生效词任一 LIKE 命中 subtitle 的行。Select 精简列（UPDATE 键+清洗对象）。
func (h *PublishTorrentsHandler) subtitleBackfillSelectRows(ctx context.Context, words []string) ([]model.TorrentMetadata, error) {
	conds := make([]string, 0, len(words))
	args := make([]interface{}, 0, len(words))
	for _, w := range words {
		conds = append(conds, "subtitle LIKE ?"+util.LikeEscapeSuffix)
		args = append(args, util.LikeContains(w))
	}
	var rows []model.TorrentMetadata
	if err := h.db.WithContext(ctx).
		Where("subtitle != '' AND ("+strings.Join(conds, " OR ")+")", args...).
		Select("info_hash", "site_name", "subtitle").
		Find(&rows).Error; err != nil {
		return nil, err
	}
	return rows, nil
}

// runSubtitleBackfillTask 逐行清洗（graceful 检查点每行前）。
func (h *PublishTorrentsHandler) runSubtitleBackfillTask(rows []model.TorrentMetadata, custom []string) {
	ctx := context.Background()
	for _, row := range rows {
		h.subtitleBackfill.mu.Lock()
		stopped := h.subtitleBackfill.stopRequested
		h.subtitleBackfill.mu.Unlock()
		if stopped {
			h.subtitleBackfill.mu.Lock()
			h.subtitleBackfill.error = "用户取消（已完成 " + strconv.Itoa(h.subtitleBackfill.done) + "/" + strconv.Itoa(h.subtitleBackfill.total) + "）"
			h.finishSubtitleBackfill()
			h.subtitleBackfill.mu.Unlock()
			return
		}
		h.subtitleBackfillRow(ctx, row, custom)
	}
	h.subtitleBackfill.mu.Lock()
	h.finishSubtitleBackfill()
	h.subtitleBackfill.mu.Unlock()
}

func (h *PublishTorrentsHandler) finishSubtitleBackfill() {
	h.subtitleBackfill.active = false
	h.subtitleBackfill.finished = true
	h.subtitleBackfill.finishedAt = time.Now()
}

// subtitleBackfillRow 单行清洗（§59.514 附八 P6 同款提方法——防闭包
// sqlcheck 合并误报）。Filter 双层语义为仲裁者：预筛命中但形态不匹配
// 的行零变化零 UPDATE（幂等）。panic 隔离计 failed 不中断任务。
func (h *PublishTorrentsHandler) subtitleBackfillRow(ctx context.Context, row model.TorrentMetadata, custom []string) {
	defer func() {
		if p := recover(); p != nil {
			if h.logger != nil {
				h.logger.Error("subtitle-backfill panic", zap.String("hash", row.InfoHash), zap.Any("panic", p))
			}
			h.subtitleBackfill.mu.Lock()
			h.subtitleBackfill.failed++
			h.subtitleBackfill.done++
			h.subtitleBackfill.mu.Unlock()
		}
	}()
	cleaned := h.subtitleFilter.Filter(row.Subtitle, custom)
	if cleaned == row.Subtitle {
		// 零变化（含终态守卫返回原文）——幂等跳过。
		h.subtitleBackfill.mu.Lock()
		h.subtitleBackfill.done++
		h.subtitleBackfill.mu.Unlock()
		return
	}
	if err := h.db.WithContext(ctx).Model(&model.TorrentMetadata{}).
		Where("info_hash = ? AND site_name = ?", row.InfoHash, row.SiteName).
		Update("subtitle", cleaned).Error; err != nil {
		if h.logger != nil {
			h.logger.Error("subtitle-backfill update failed", zap.String("hash", row.InfoHash), zap.Error(err))
		}
		h.subtitleBackfill.mu.Lock()
		h.subtitleBackfill.failed++
		h.subtitleBackfill.done++
		h.subtitleBackfill.mu.Unlock()
		return
	}
	h.subtitleBackfill.mu.Lock()
	h.subtitleBackfill.changed++
	h.subtitleBackfill.done++
	h.subtitleBackfill.mu.Unlock()
}
