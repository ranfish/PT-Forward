package api

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"go.uber.org/zap"
	"gorm.io/gorm"

	"github.com/ranfish/pt-forward/internal/compliance"
	"github.com/ranfish/pt-forward/internal/model"
	"github.com/ranfish/pt-forward/internal/util"
)

// §59.630 刀2：自动盖章四件套公共函数（定案 11/16——人工/自动共用同一实现）。
//
// 四件（代码实证 handlePutSeed §59.247 人工审核的完整动作）：
//  ① 9 字段门槛：调用方保证（自动链=classify pending 态隐含·人工链=显式校验）
//  ② 权威行 reviewed=true
//  ③ 簇同步（syncClusterReviewedByHashes §59.93——缺则簇内 metadata Reviewed
//     分裂→selectSourceMeta 口径分裂·仙履奇缘 54 副本实锤先例）
//  ④ 快照重算（reclassifySnapshots §59.598 钩②——缺则物化列 Status 停留
//     pending·列表 stale）
//
// 自动链唯一入口=自动发布任务作用域（定案 11：域外簇永不走此函数——人工
// 流程零变化）；来源判别=登记表存在性（零新列）。
func (h *PublishTorrentsHandler) stampReviewed(ctx context.Context, infoHash string, logger *zap.Logger) error {
	if h == nil || h.db == nil || infoHash == "" {
		return nil
	}
	// §59.692 刀2：审核门——自动盖章链同样过黑名单〔组名命中→拒绝盖章〕
	// 判定源=Title 提取〔与手动审核同源——classify pending 态已保证字段齐·
	// 组名非空——但黑名单数据可能晚于 pending 物化——此处直判保证门在〕。
	{
		var title string
		h.db.WithContext(ctx).Model(&model.TorrentMetadata{}).
			Where("info_hash = ?", infoHash).Select("title").Limit(1).Scan(&title)
		if bg := util.ExtractGroupName(title); bg != "" && compliance.IsBannedGroup(bg) {
			return fmt.Errorf("审核门：制作组 %s 命中全站劣质黑名单——拒绝盖章", bg)
		}
	}
	// ② 权威行置位（meta 存在性由调用方保证——pending 分流已实证 meta 在）
	if err := h.db.WithContext(ctx).Model(&model.TorrentMetadata{}).
		Where("info_hash = ?", infoHash).
		Update("reviewed", true).Error; err != nil {
		return err
	}
	// ③ 簇同步（§59.93：审核一份数据=审核全簇——含同 hash 异站行 §59.605）
	h.syncClusterReviewedByHashes(ctx, []string{infoHash}, true)
	// ④ 快照重算（§59.598 钩②：Reviewed 变化=判定输入变化→物化列收敛）
	if err := h.reclassifySnapshots(ctx, "hash = ?", infoHash); err != nil {
		if logger != nil {
			logger.Warn("auto-publish stamp: reclassify failed",
				zap.String("hash", infoHash[:min(10, len(infoHash))]), zap.Error(err))
		}
	}
	return nil
}

// autoPublishDetail 站级明细（⑯a：skipped_covered 统一置灰·reason 记来源面）。
// §59.671 审计73 V-05：FinishedAt 结构化时序（每站执行时间——同 hash 多次
// 重试时与 publish_result_records 按时间对齐的排障锚。反查键已存在：
// BatchGroupID="auto-{rec.ID}"〔worker ExecuteInput〕+hash+site 三键）。
type autoPublishSiteDetail struct {
	Site       string    `json:"site"`
	Status     string    `json:"status"`
	Reason     string    `json:"reason,omitempty"`
	FinishedAt time.Time `json:"finished_at"`
}

// recordSiteDetail 登记表 detail 追加一站明细（detail=JSON 数组·幂等追加后落库）。
func recordSiteDetail(db *gorm.DB, rec *model.AutoPublishRecord, d autoPublishSiteDetail, logger *zap.Logger) {
	if db == nil || rec == nil {
		return
	}
	details := []autoPublishSiteDetail{}
	if rec.Detail != "" {
		_ = json.Unmarshal([]byte(rec.Detail), &details)
	}
	// §59.671 审计73 V-05：每站明细打时序戳（零值防御：调用方未传时打当前）。
	if d.FinishedAt.IsZero() {
		d.FinishedAt = time.Now()
	}
	details = append(details, d)
	if b, err := json.Marshal(details); err == nil {
		rec.Detail = string(b)
		// §59.671 审计73 V-04：落库错误闭环（原 Updates 错误静默——同
		// updateStatus 处置：Warn 显性化·流程语义不变）。
		// §59.691（242 实证锁面五处之一）：锁忙重试一次（§59.653 同款
		// 200ms 退避——站级 detail 丢失=R 段站级过滤〔§59.689〕的数据源
		// 缺失·重试把丢失窗压到极端窗）。
		if err := db.Model(&model.AutoPublishRecord{}).Where("id = ?", rec.ID).
			Updates(map[string]interface{}{"detail": rec.Detail, "updated_at": time.Now()}).Error; err != nil {
			time.Sleep(200 * time.Millisecond)
			if rerr := db.Model(&model.AutoPublishRecord{}).Where("id = ?", rec.ID).
				Updates(map[string]interface{}{"detail": rec.Detail, "updated_at": time.Now()}).Error; rerr != nil {
				if logger != nil {
					logger.Warn("auto-publish: recordSiteDetail persist failed (retry exhausted)",
						zap.Uint("record_id", rec.ID), zap.String("site", d.Site), zap.Error(rerr))
				}
			}
		}
	} else if logger != nil {
		logger.Warn("auto-publish: detail marshal failed", zap.Error(err))
	}
}
