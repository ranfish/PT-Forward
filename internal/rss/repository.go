package rss

import (
	"context"
	"time"

	dbimpl "github.com/ranfish/pt-forward/internal/db"
	"github.com/ranfish/pt-forward/internal/model"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type Repository struct {
	db *gorm.DB
}

func NewRepository(db *gorm.DB) *Repository {
	return &Repository{db: db}
}

func (r *Repository) List(ctx context.Context) ([]model.RSSSubscription, error) {
	var subs []model.RSSSubscription
	err := r.db.WithContext(ctx).
		Order("name ASC").
		Find(&subs).Error
	return subs, err
}

func (r *Repository) ListActive(ctx context.Context) ([]model.RSSSubscription, error) {
	var subs []model.RSSSubscription
	err := r.db.WithContext(ctx).
		Where("enabled = ? AND paused = ?", true, false).
		Find(&subs).Error
	return subs, err
}

func (r *Repository) GetByID(ctx context.Context, id uint) (*model.RSSSubscription, error) {
	var sub model.RSSSubscription
	err := r.db.WithContext(ctx).First(&sub, id).Error
	if err != nil {
		return nil, err
	}
	return &sub, nil
}

func (r *Repository) Create(ctx context.Context, sub *model.RSSSubscription) error {
	return dbimpl.ForceCreate(r.db.WithContext(ctx), sub)
}

func (r *Repository) Update(ctx context.Context, sub *model.RSSSubscription) error {
	return r.db.WithContext(ctx).Save(sub).Error
}

func (r *Repository) Delete(ctx context.Context, id uint) error {
	return r.db.WithContext(ctx).Delete(&model.RSSSubscription{}, id).Error
}

func (r *Repository) ExistsByName(ctx context.Context, name string, excludeID uint) (bool, error) {
	var count int64
	q := r.db.WithContext(ctx).Model(&model.RSSSubscription{}).
		Where("name = ?", name)
	if excludeID > 0 {
		q = q.Where("id != ?", excludeID)
	}
	err := q.Count(&count).Error
	return count > 0, err
}

func (r *Repository) MarkSeen(ctx context.Context, seen *model.RSSTorrentSeen) error {
	return r.db.WithContext(ctx).Clauses(clause.OnConflict{
		Columns: []clause.Column{
			{Name: "site_name"}, {Name: "torrent_id"}, {Name: "subscription_id"},
		},
		DoUpdates: clause.AssignmentColumns([]string{
			"info_hash", "is_fake_hash", "title", "size",
			"is_free", "free_end_at", "free_level", "discount",
			"has_hr", "hr_seed_time_h", "status", "source_category",
			"updated_at",
		}),
	}).Create(seen).Error
}

func (r *Repository) IsSeen(ctx context.Context, siteName, torrentID, subscriptionID string) (bool, error) {
	// §59.167 修复：原白名单 status IN (pushed,blocked) 与写入侧断裂——全项目
	// MarkSeen/MarkStatus 恒写 "seen"（pushed/blocked 从未被写过）→ 所有订阅
	// 所有种子每轮判"新种"重复分发（憨憨未绑下载器暴露：dispatched 恒 50；
	// 朋友被下载器同 hash 幂等掩盖）。放宽为存在性判定（见过即去重）——重试
	// 语义由 ClearSeen 手动通道承载（§59.33 清 seen 重走完整过滤链）。
	var count int64
	err := r.db.WithContext(ctx).Model(&model.RSSTorrentSeen{}).
		Where("site_name = ? AND torrent_id = ? AND subscription_id = ?",
			siteName, torrentID, subscriptionID).
		Count(&count).Error
	return count > 0, err
}

func (r *Repository) ListSeenBySite(ctx context.Context, siteName string, since time.Time) ([]model.RSSTorrentSeen, error) {
	var seen []model.RSSTorrentSeen
	q := r.db.WithContext(ctx).Where("site_name = ?", siteName)
	if !since.IsZero() {
		q = q.Where("created_at > ?", since)
	}
	err := q.Find(&seen).Error
	return seen, err
}

func (r *Repository) CleanupOldSeen(ctx context.Context, retentionDays int) (int64, error) {
	if retentionDays <= 0 {
		// §59.713: 0=不清理〔防膨胀责任用户自负〕——原 30 默认改由调度层
		// 传入〔rss_cleanup_days setting·default 7〕
		return 0, nil
	}
	cutoff := time.Now().AddDate(0, 0, -retentionDays)
	result := r.db.WithContext(ctx).
		Where("status IN ? AND updated_at < ?",
			// §59.167 回归审核补 "seen"：IsSeen 存在性判定后 seen 是常态态
			// （全量停留）——不清理则无限增长；30 天安全（老种早滑出 RSS 窗口不重现）
			// §59.174 补 "blocked"（超龄终态化由 retryBlocked 7 天兜底，此处物理清理兜底）
			// §59.713 用户定案：blocked 不豁免〔一刀切清——磁盘守卫 7 天不恢复
			// 的重推丢失由用户接受〕
			[]string{"pushed", "expired", "skipped_rule", "seen", "blocked"},
			cutoff,
		).Delete(&model.RSSTorrentSeen{})
	return result.RowsAffected, result.Error
}

// CleanupOldFetchLogs §59.713: 抓取日志清理〔防膨胀——seen 同步节奏。
// 原无清理只增不删〔29 实证 2 个月 16.5 万行〕〕。
func (r *Repository) CleanupOldFetchLogs(ctx context.Context, retentionDays int) (int64, error) {
	if retentionDays <= 0 {
		return 0, nil
	}
	cutoff := time.Now().AddDate(0, 0, -retentionDays)
	result := r.db.WithContext(ctx).
		Where("created_at < ?", cutoff).
		Delete(&model.RSSFetchLog{})
	return result.RowsAffected, result.Error
}

// ListBlocked §59.174: 磁盘守卫拦截的可重试条目（blocked 态——空间恢复后重推）。
// FIFO（最老优先）——先拦截的先重推。
func (r *Repository) ListBlocked(ctx context.Context, subscriptionID string) ([]model.RSSTorrentSeen, error) {
	var rows []model.RSSTorrentSeen
	err := r.db.WithContext(ctx).
		Where("subscription_id = ? AND status = ?", subscriptionID, "blocked").
		Order("updated_at ASC").
		Find(&rows).Error
	return rows, err
}

// MarkStatus §59.120: 订阅隔离——按 (site, tid, subscription_id) 精确更新。
// §59.17 每订阅独立语义的漏改残留（§59.33 审计 #9）：原 WHERE 缺 subscription_id，
// 订阅 A 打 seen 会污染同站同 tid 的订阅 B 的 seen 行 → B 永远静默丢种。
func (r *Repository) MarkStatus(ctx context.Context, subscriptionID, siteName, torrentID, status string) {
	r.db.WithContext(ctx).
		Model(&model.RSSTorrentSeen{}).
		Where("site_name = ? AND torrent_id = ? AND subscription_id = ?", siteName, torrentID, subscriptionID).
		Update("status", status)
}

// ClearSeen §59.33: 清除订阅的 seen 记录（指定 tid 或全部），返回清除数。
// is_fake_hash 侧载记录不清（避免重新侧载风暴）。清后下轮 RSS 视为新种子
// 重走完整过滤链（免费态实时重判，不用 seen 旧值）。
func (r *Repository) ClearSeen(ctx context.Context, subscriptionID string, torrentIDs []string) (int64, error) {
	q := r.db.WithContext(ctx).
		Where("subscription_id = ? AND is_fake_hash = ?", subscriptionID, false)
	if len(torrentIDs) > 0 {
		q = q.Where("torrent_id IN ?", torrentIDs)
	}
	result := q.Delete(&model.RSSTorrentSeen{})
	return result.RowsAffected, result.Error
}

// ListSeenBySubscription §59.33: 订阅的 seen 记录列表（前端历史/清除用）。
func (r *Repository) ListSeenBySubscription(ctx context.Context, subscriptionID string, limit int) ([]model.RSSTorrentSeen, error) {
	if limit <= 0 {
		limit = 200
	}
	var seen []model.RSSTorrentSeen
	err := r.db.WithContext(ctx).
		Where("subscription_id = ?", subscriptionID).
		Order("updated_at DESC").
		Limit(limit).
		Find(&seen).Error
	return seen, err
}
