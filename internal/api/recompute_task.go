package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/ranfish/pt-forward/internal/model"
	"github.com/ranfish/pt-forward/internal/publish"
	"go.uber.org/zap"
)

// §59.514 附八 P2: recompute 任务化（方案 A）——原同步端点全量单请求
// HTTP 超时不可靠；复用 batchFetchState 模式（§59.495 先例：异步任务+
// 进度轮询+graceful 停止）。范围（§59.746 附用户定案）：全库——不允许选路径。
type recomputeState struct {
	mu            sync.Mutex
	active        bool
	stopRequested bool
	total         int
	done          int
	failed        int
	startedAt     time.Time
	finishedAt    time.Time
	finished      bool
	error         string
	// §59.661 审计69 V-04: 失败样本（有界 20——原仅日志+计数·排障需翻
	// 日志；进度接口回传样本清单受控可查）
	failSamples []map[string]interface{}
}

// handleRecomputeProfilesTask POST /publish/seeds/recompute-profiles-task
// §59.514 附八 P2: 任务化重建（TechProfile 平铺列+重组标题列 FinalizeTitle
// 单点——逻辑升级后存量刷列的标准运维通道）。
// 行口径（§59.746 附用户定案 2026-12-18：三按钮统一**全库**口径——无需
// 也不允许选路径；原 ?site= 站点参数与 MI 三源筛选退役——无 MI 素材行
// 由 recomputeRow 守卫跳过〔重算无输入·保持原状·行为与原筛选等价〕）。
func (h *PublishTorrentsHandler) handleRecomputeProfilesTask(w http.ResponseWriter, r *http.Request) {
	h.recompute.mu.Lock()
	if h.recompute.active {
		h.recompute.mu.Unlock()
		Error(w, http.StatusConflict, 40901, "已有重建任务在运行")
		return
	}
	var rows []model.TorrentMetadata
	if err := h.db.WithContext(r.Context()).
		Find(&rows).Error; err != nil {
		h.recompute.mu.Unlock()
		// §59.661 审计69 V-04: 错误归一化（原文仅日志——原 err.Error()
		// 直拼回传=内部信息暴露面）
		h.logger.Error("recompute rows query failed", zap.Error(err))
		Error(w, http.StatusInternalServerError, 50000, "查询失败（详情见服务端日志）")
		return
	}
	h.recompute.active = true
	h.recompute.stopRequested = false
	h.recompute.total = len(rows)
	h.recompute.done = 0
	h.recompute.failed = 0
	h.recompute.finished = false
	h.recompute.error = ""
	h.recompute.failSamples = nil
	h.recompute.startedAt = time.Now()
	h.recompute.mu.Unlock()

	go h.runRecomputeTask(rows)
	// §59.661 审计69 V-04: 重建任务启动审计（detail=规模）
	auditLog(r, "seeds", "recompute_start", "torrent", "",
		fmt.Sprintf(`{"total":%d}`, len(rows)), "success")
	Success(w, map[string]interface{}{"message": "已开始", "total": len(rows)})
}

// handleRecomputeProgress GET /publish/seeds/recompute-progress
func (h *PublishTorrentsHandler) handleRecomputeProgress(w http.ResponseWriter, r *http.Request) {
	h.recompute.mu.Lock()
	defer h.recompute.mu.Unlock()
	Success(w, map[string]interface{}{
		"active":         h.recompute.active,
		"total":          h.recompute.total,
		"done":           h.recompute.done,
		"failed":         h.recompute.failed,
		"fail_samples":   h.recompute.failSamples, // §59.661 审计69 V-04: 受控失败样本（有界 20）
		"stop_requested": h.recompute.stopRequested,
		"finished":       h.recompute.finished,
		"error":          h.recompute.error,
		"started_at":     h.recompute.startedAt,
		"finished_at":    h.recompute.finishedAt,
	})
}

// handleRecomputeCancel POST /publish/seeds/recompute-cancel（graceful·§59.495 同款）
func (h *PublishTorrentsHandler) handleRecomputeCancel(w http.ResponseWriter, r *http.Request) {
	h.recompute.mu.Lock()
	h.recompute.stopRequested = true
	// §59.661 审计69 V-04: 停止审计（detail=停止时进度）
	detail := fmt.Sprintf(`{"done":%d,"total":%d}`, h.recompute.done, h.recompute.total)
	h.recompute.mu.Unlock()
	auditLog(r, "seeds", "recompute_cancel", "torrent", "", detail, "success")
	Success(w, map[string]interface{}{"message": "停止请求已接受——当前行完成后终止"})
}

// runRecomputeTask 逐行：BuildTechProfile + FinalizeTitle + 平铺列+标题列 Updates。
// torrentData 尽力拉（快照定位·失败降级与 t0 同款）；graceful 检查点每行前。
func (h *PublishTorrentsHandler) runRecomputeTask(rows []model.TorrentMetadata) {
	ctx := context.Background()
	for _, m := range rows {
		h.recompute.mu.Lock()
		stopped := h.recompute.stopRequested
		h.recompute.mu.Unlock()
		if stopped {
			h.recompute.mu.Lock()
			h.recompute.error = "用户取消（已完成 " + strconv.Itoa(h.recompute.done) + "/" + strconv.Itoa(h.recompute.total) + "）"
			h.finishRecompute()
			h.recompute.mu.Unlock()
			return
		}
		// §59.653 刀2：跳过解除——三源任一在场即算（原「mi 空→跳过」
		// 排除 BDI 盘〔MediaInfo/SourceMI 双空但 BDInfo 有——本案形态〕
		// → mi 空也进 recomputeRow〔单点内部统一链读 BDInfo〕）
		mi := m.MediaInfo
		if mi == "" {
			mi = m.SourceMediaInfo
		}
		if mi == "" && m.BDInfo == "" {
			// 真三源全空（无任何技术依据）——跳过语义保留
			h.recompute.mu.Lock()
			h.recompute.done++
			h.recompute.mu.Unlock()
			continue
		}
		h.recomputeRow(ctx, m, mi)
	}
	// §59.661 审计69 V-05: 任务尾物化重算——recompute 改写 reassembled_*
	// 与技术平铺列（title 等可变必填字段的派生源）·字段完整性是 classify
	// 输入·原不重算=状态可能滞留旧值。分批（500）reclassify 全量影响 hash。
	hashes := make([]string, 0, len(rows))
	for _, m := range rows {
		hashes = append(hashes, m.InfoHash)
	}
	for i := 0; i < len(hashes); i += 500 {
		end := i + 500
		if end > len(hashes) {
			end = len(hashes)
		}
		if rerr := h.reclassifySnapshots(ctx, "hash IN ?", hashes[i:end]); rerr != nil && h.logger != nil {
			h.logger.Warn("reclassify after recompute batch failed", zap.Error(rerr))
		}
	}
	h.recompute.mu.Lock()
	h.finishRecompute()
	h.recompute.mu.Unlock()
}

// recomputeRow 单行重建（§59.514 附八 P6 从闭包提取为方法——sqlcheck 闭包
// 合并误报：立即调用闭包是一条 ExprStmt·快照查询 Where("hash") 与 Updates
// 链被 analyzeStmt 合并到 torrent_metadata 报 no such column: hash；
// 提取后各查询是独立语句零合并·行为零变化）。
func (h *PublishTorrentsHandler) recomputeRow(ctx context.Context, m model.TorrentMetadata, mi string) {
	defer func() {
		if p := recover(); p != nil {
			h.logger.Error("recompute panic", zap.String("hash", m.InfoHash), zap.Any("panic", p))
			h.recompute.mu.Lock()
			h.recompute.failed++
			h.recompute.done++
			h.recompute.mu.Unlock()
		}
	}()
	// §59.653 刀2：单点填表人统一（mi 参数保留兼容签名——单点内部
	// 用统一输入链〔BDInfo>MediaInfo>SourceMediaInfo〕+E1a 守卫——
	// 原「mi 参数/DOM」的碎片输入链废弃）
	var torrentData []byte
	// §59.789: snap 提升至函数域〔tags 簇同步消费〕。
	// §59.794 V-2028-01 收口: size 用 COALESCE(MAX(size)) 聚合
	// 〔fetch 同源——原 First 任意行〕+ 查询移出 clientMgr 门控
	// 〔nil 时也取 size——多快照/nil 场景 big_pack 不丢〕。
	var snap model.TorrentSnapshot
	var snapSize int64
	if m.InfoHash != "" {
		h.db.WithContext(ctx).Model(&model.TorrentSnapshot{}).
			Where("hash = ?", m.InfoHash).
			Select("COALESCE(MAX(size),0)").Scan(&snapSize)
		if err := h.db.WithContext(ctx).Where("hash = ?", m.InfoHash).First(&snap).Error; err == nil {
			if h.clientMgr != nil {
				if cl, clErr := h.clientMgr.Get(snap.ClientUID); clErr == nil && cl != nil {
					fCtx, fCancel := context.WithTimeout(ctx, 15*time.Second)
					if b, bErr := cl.ExportTorrent(fCtx, m.InfoHash); bErr == nil {
						torrentData = b
					}
					fCancel()
				}
			}
		}
	}
	derived, _ := h.executor.RefreshDerivedColumns(ctx, &m, torrentData)
	updates := map[string]interface{}{}
	if derived != nil {
		derived.MergeInto(updates)
	}
	// §59.789: tags 权威重算〔B 方案〕——InferFull 同 fetch 构造
	// （miForInfer MI→SourceMI 兜底·Subtitle 必传——scope=title 匹配
	// 面含副标题〔River Wild 实证〕）。空产物防御与 veto 语义在
	// inferRecomputeTags 单点（§59.796 V-2033-01 提取）。
	inferredTags, hasMaterial := inferRecomputeTags(m, snapSize)
	if hasMaterial {
		// §59.794 V-2030-01/§59.796 V-2033-01: nil 归一化走生产单点。
		tagData, _ := json.Marshal(normalizeTagsForStore(inferredTags))
		if string(tagData) != m.Tags {
			updates["tags"] = string(tagData)
		}
	}
	// D4（§59.653 五轮）：recompute 覆盖可观测——notes 列附记刷新
	// 轨迹（「这行的派生列何时被运维重算刷新」——用户手工编辑若被
	// 覆盖·DB 可查·不靠日志级别）。§59.789: tags 变更同记〔D4 通用化〕。
	if _, ok := updates["reassembled_notes"]; ok {
		updates["reassembled_notes"] = fmt.Sprintf("%s [recompute 刷新 %s]",
			updates["reassembled_notes"], time.Now().Format("01-02 15:04"))
	} else if _, ok := updates["tags"]; ok {
		updates["reassembled_notes"] = fmt.Sprintf("[recompute tags 刷新 %s]",
			time.Now().Format("01-02 15:04"))
	}
	if err := h.db.WithContext(ctx).Model(&model.TorrentMetadata{}).
		Where("info_hash = ? AND site_name = ?", m.InfoHash, m.SiteName).
		Updates(updates).Error; err != nil {
		h.logger.Warn("recompute task row failed", zap.String("hash", m.InfoHash[:min(10, len(m.InfoHash))]), zap.Error(err))
		h.recompute.mu.Lock()
		h.recompute.failed++
		h.recompute.done++
		// §59.661 审计69 V-04: 失败样本有界采集（进度接口受控回传——
		// 归一化摘要·原文仅本行日志）
		if len(h.recompute.failSamples) < 20 {
			h.recompute.failSamples = append(h.recompute.failSamples, map[string]interface{}{
				"hash":  m.InfoHash,
				"error": sanitizeBatchItemErr(err),
			})
		}
		h.recompute.mu.Unlock()
		return
	}
	// §59.789: tags 变更时簇同步〔Tags 在 clusterInferredFields 白名单
	// ——副本行同刷；snap 域在上方 torrentData 获取段已查——复用〕
	if _, ok := updates["tags"]; ok && snap.Hash != "" {
		h.propagateClusterMetadata(ctx, snap.ClientUID, snap.SavePath, snap.Name, m.InfoHash, m.SiteName)
	}
	h.recompute.mu.Lock()
	h.recompute.done++
	h.recompute.mu.Unlock()
}

// inferRecomputeTags §59.796 V-2033-01: recompute tags 权威重算单点
// （从 recomputeRow 内联提取为纯函数——测试锚直接调生产路径，原
// 自归一化无效锚根除）。
// 含 §59.791 V-2028-02 空产物两义：素材全缺〔MI/Description/
// Subtitle/NFO 四者皆空〕=hasMaterial=false 防御跳过；有素材但全
// 否决〔diy-only 经 veto 清空〕=hasMaterial=true 权威清空。
func inferRecomputeTags(m model.TorrentMetadata, snapSize int64) ([]string, bool) {
	miForInfer := m.MediaInfo
	if miForInfer == "" {
		miForInfer = m.SourceMediaInfo
	}
	inferred := publish.NewMediaTagInferer().InferFull(publish.TagInput{
		MediaInfo:   miForInfer,
		Title:       m.Title,
		Subtitle:    m.Subtitle,
		Description: m.Description,
		NFO:         m.BDInfo,
		Region:      m.RegionCode,
		Statement:   m.Statement,
		Size:        snapSize, // §59.791/§59.794: big_pack>1TB 判据〔MAX 聚合——fetch 同源〕
	})
	hasMaterial := miForInfer != "" || m.Description != "" || m.Subtitle != "" || m.BDInfo != ""
	return inferred, hasMaterial
}

// normalizeTagsForStore §59.796 V-2033-01: nil 归一化单点——
// json.Marshal(nil) 产 "null"〔消费端反序列化 null→nil〕——归一
// []string{} 落 "[]"（V-2030-01 契约）。
func normalizeTagsForStore(tags []string) []string {
	if tags == nil {
		return []string{}
	}
	return tags
}

func (h *PublishTorrentsHandler) finishRecompute() {
	h.recompute.active = false
	h.recompute.finished = true
	h.recompute.finishedAt = time.Now()
}
