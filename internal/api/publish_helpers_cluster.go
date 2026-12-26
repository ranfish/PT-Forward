package api

import (
	"context"
	"encoding/json"
	"time"

	"go.uber.org/zap"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/ranfish/pt-forward/internal/comment"
	"github.com/ranfish/pt-forward/internal/model"
	"github.com/ranfish/pt-forward/internal/publish"
	"github.com/ranfish/pt-forward/internal/site"
)

// buildClusterTargets §59.61: 簇副本 comment → 直达候选。
// 数据源管道 b（snapshots.comment，syncer 10min 同步）；tracker 首域取自本副本
// 下载器实时数据不可得时回退缩省形态（仅 URL/ob_tid/HDHx 方言，纯数字方言依赖
// tracker 上下文自动跳过——降级语义安全）。
func (h *PublishTorrentsHandler) buildClusterTargets(ctx context.Context, clientUID uint, savePath, name, selfHash string) []comment.DirectTarget {
	if h.db == nil || clientUID == 0 || savePath == "" || name == "" {
		return nil
	}
	members := publish.GetClusterComments(ctx, h.db, clientUID, savePath, name)
	if len(members) == 0 {
		return nil
	}
	// 域名解析器：全量站点四列域名（domain/alt/tracker/base_url）
	var sites []model.Site
	h.db.WithContext(ctx).Find(&sites)
	resolver := publish.HostResolverFromSites(sites)
	// tracker 首域：本副本 hash 的 TrackerMatcher 解析（快照无 tracker 列，
	// 用覆盖缓存 tracker 来源域近似——仅纯数字/相对路径方言需要，缺失则跳过）
	trackerHost := h.lookupTrackerHost(ctx, selfHash)
	hosts := map[string]string{selfHash: trackerHost}
	targets := publish.BuildClusterTargets(members, resolver, hosts)
	// §59.341 ①: 簇凭证按 fetch_priority 排序（单点——层选②a与执行链簇
	// 循环共用；原快照插入序——From S01 案 PT地带恒先中分叉修复）。
	return publish.SortTargetsByFetchPriority(targets, publish.FetchPriorityList(ctx, h.db))
}

// lookupTrackerHost 从覆盖缓存取该 hash 已知 tracker 域（近似上下文）。
func (h *PublishTorrentsHandler) lookupTrackerHost(ctx context.Context, hash string) string {
	if h.coverage == nil {
		return ""
	}
	cs, err := h.coverage.GetCachedCoverage(ctx, hash)
	if err != nil {
		return ""
	}
	for _, c := range cs {
		if c.Source == model.CoverageSourceTracker && c.SiteName != "" {
			var s model.Site
			if err := h.db.WithContext(ctx).Where("name = ?", c.SiteName).First(&s).Error; err == nil {
				return s.Domain
			}
		}
	}
	return ""
}

var _ = site.NewTrackerMatcher // 保持 site 包引用（HostResolverFromSites 内部使用）

// §59.61 第 4 步: 簇共享三方法——批内跳过 / 元数据传播 / 截图二次传播

// hasCompleteMetadata 该 hash 是否已有完整数据行（poster/description 任一非空）
// ——runBatchFetch 批内跳过判据（簇内先前副本已获取或传播）。
func (h *PublishTorrentsHandler) hasCompleteMetadata(ctx context.Context, hash string) bool {
	if hash == "" {
		return false
	}
	var n int64
	h.db.WithContext(ctx).Model(&model.TorrentMetadata{}).
		Where("info_hash = ? AND (poster != '' OR description != '')", hash).
		Count(&n)
	return n > 0
}

// clusterKey §59.94: 簇键三元组（公共方法统一形态）。
type clusterKey struct {
	clientUID uint
	savePath  string
	name      string
}

// clusterKeyOf §59.94: info_hash → 簇键（快照反查）。公共方法——PUT 保存/
// 批量审核/旧编辑链统一接入，消除三处各自拼装。
func clusterKeyOf(db *gorm.DB, infoHash string) (clusterKey, bool) {
	if db == nil || infoHash == "" {
		return clusterKey{}, false
	}
	var ck clusterKey
	err := db.Model(&model.TorrentSnapshot{}).
		Where("hash = ?", infoHash).
		Select("client_uid, save_path, name").
		Row().Scan(&ck.clientUID, &ck.savePath, &ck.name)
	if err != nil || ck.name == "" {
		return clusterKey{}, false
	}
	return ck, true
}

// syncClusterReviewedByIDs §59.94: 按 metadata ID 批量审核簇同步（batchReview/
// saveSeedData 写点公共接入）——ID→hash→簇键→propagateClusterReviewed。
func (h *PublishTorrentsHandler) syncClusterReviewedByIDs(ctx context.Context, ids []uint, reviewed bool) {
	if h.db == nil || len(ids) == 0 {
		return
	}
	var hashes []string
	h.db.WithContext(ctx).Model(&model.TorrentMetadata{}).
		Where("id IN ?", ids).Pluck("info_hash", &hashes)
	h.syncClusterReviewedByHashes(ctx, hashes, reviewed)
}

func (h *PublishTorrentsHandler) syncClusterReviewedByHashes(ctx context.Context, hashes []string, reviewed bool) {
	syncClusterReviewedByHashesDB(h.db, h.logger, ctx, hashes, reviewed)
}

// syncClusterReviewedByHashesDB §59.661 审计69 V-02: 包级提升（MetadataHandler
// 复用——/metadata/review 接入簇同步·审核簇语义全入口单点）。原方法体搬迁。
func syncClusterReviewedByHashesDB(db *gorm.DB, logger *zap.Logger, ctx context.Context, hashes []string, reviewed bool) {
	seen := map[clusterKey]bool{}
	for _, ih := range hashes {
		ck, ok := clusterKeyOf(db, ih)
		if !ok || seen[ck] {
			continue
		}
		seen[ck] = true
		propagateClusterReviewedDB(db, logger, ctx, ck.clientUID, ck.savePath, ck.name, ih, reviewed)
	}
}

func (h *PublishTorrentsHandler) propagateClusterReviewed(ctx context.Context, clientUID uint, savePath, name, selfHash string, reviewed bool) {
	propagateClusterReviewedDB(h.db, h.logger, ctx, clientUID, savePath, name, selfHash, reviewed)
}

// propagateClusterReviewedDB §59.93/94/605: 审核状态簇同步（包级形态——
// 同簇数据相同，审核一份数据=审核全簇）。仙履奇缘 54 副本实锤：编辑行
// reviewed=1 其余 53 行=0，列表逐快照行展示时其他快照挂的兄弟行仍 pending。
func propagateClusterReviewedDB(db *gorm.DB, logger *zap.Logger, ctx context.Context, clientUID uint, savePath, name, selfHash string, reviewed bool) {
	if db == nil || clientUID == 0 || savePath == "" || name == "" {
		return
	}
	var siblingHashes []string
	db.WithContext(ctx).Model(&model.TorrentSnapshot{}).
		Where("client_uid = ? AND save_path = ? AND name = ? AND is_hidden = 0 AND hash != ?",
			clientUID, savePath, name, selfHash).
		Pluck("hash", &siblingHashes)
	// §59.605 缺口1: siblingHashes 空不再早退——单 hash 簇形态下同 hash
	// 异站行仍需同步（覆盖圈 selfHash 分支兜底；空 slice IN 恒假安全）
	res := db.WithContext(ctx).Model(&model.TorrentMetadata{}).
		// §59.605 缺口1: 覆盖圈含同 hash 异站行（原 `hash != selfHash` 排除致
		// 同 hash 异站行 reviewed 恒 0——243 Inside Out 青蛙行实证；用户定案
		// 「种子信息以簇为单位」——reviewed 也是种子信息·与截图覆盖同口径）
		Where("info_hash IN ? OR info_hash = ?", siblingHashes, selfHash).
		Update("reviewed", reviewed)
	if res.Error != nil {
		if logger != nil {
			logger.Error("cluster reviewed propagate failed", zap.Error(res.Error))
		}
		return
	}
	if res.RowsAffected > 0 && logger != nil {
		logger.Info("cluster reviewed propagated",
			zap.String("hash", selfHash[:min(10, len(selfHash))]),
			zap.Bool("reviewed", reviewed),
			zap.Int64("rows", res.RowsAffected))
	}
}

// upsertClusterScreenshotCache §59.63: 截图链接缓存写穿（自动链成功点 + 手动捕获
// 完成点共用）。ttlDays<=0 视为功能关闭。UPSERT——同簇双 leader 后写赢（第二个
// 本就是缓存命中，链接一致）。
func upsertClusterScreenshotCache(db *gorm.DB, logger *zap.Logger, ttlDays int, clientUID uint, savePath, name string, shots []string) {
	if db == nil || logger == nil || ttlDays <= 0 || clientUID == 0 || savePath == "" || name == "" || len(shots) == 0 {
		return
	}
	data, err := json.Marshal(shots)
	if err != nil {
		return
	}
	row := model.ClusterScreenshotCache{
		ClientUID: clientUID, SavePath: savePath, Name: name,
		Screenshots: string(data), UpdatedAt: time.Now(),
	}
	err = db.Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "client_uid"}, {Name: "save_path"}, {Name: "name"}},
		DoUpdates: clause.AssignmentColumns([]string{"screenshots", "updated_at"}),
	}).Create(&row).Error
	if err != nil {
		logger.Warn("screenshot cache upsert failed", zap.Error(err))
	}
}

// lookupScreenshotCache §59.63: 观察期判定（惰性，Q5——无后台扫描，获取事件时判）。
// 命中且 updated_at + ttlDays > now → 返回缓存链接；否则 miss。
func (h *PublishTorrentsHandler) lookupScreenshotCache(ctx context.Context, clientUID uint, savePath, name string) ([]string, bool) {
	if h.db == nil || h.screenshotCacheDays <= 0 {
		return nil, false
	}
	var row model.ClusterScreenshotCache
	if err := h.db.WithContext(ctx).Where("client_uid = ? AND save_path = ? AND name = ?", clientUID, savePath, name).
		First(&row).Error; err != nil {
		return nil, false
	}
	if time.Since(row.UpdatedAt) > time.Duration(h.screenshotCacheDays)*24*time.Hour {
		return nil, false
	}
	shots := model.ParseScreenshotColumn(row.Screenshots)
	if len(shots) == 0 {
		return nil, false
	}
	return shots, true
}

// finalizeClusterPropagation §59.61 附5: fetch 尾部终局传播。竞态实锤（疯狂动物城2
// BluRay 27/54 行残留站点态）: propagateClusterMetadata 的 INSERT 循环（54 行/178ms，
// src 只读一次）（§59.286 后主链同步写——历史②异步竞态已随下线消解）循环尾段 INSERT 的行
// 携带过期站点态落地，"已有行不覆盖"语义保证无人再修。修复: 等 fallback 终局后
// INSERT（携带终态），再显式回传一次（幂等兜底，覆盖既有传播行）。
// §59.286: fallbackWg 参数移除（②海报链下线——唯一等待者）
func (h *PublishTorrentsHandler) finalizeClusterPropagation(ctx context.Context, clientUID uint, savePath, name, hash, siteName string) {
	h.propagateClusterMetadata(ctx, clientUID, savePath, name, hash, siteName)
	h.propagateClusterPosters(ctx, clientUID, savePath, name, hash)
}

// propagateClusterMetadata 获取成功后（fetchSingleTorrent 末尾）：站点侧数据 + MI
// 复制到簇内无数据副本（已有行不覆盖——尊重显式获取/编辑）。fetch_source=cluster 审计可辨。
func (h *PublishTorrentsHandler) propagateClusterMetadata(ctx context.Context, clientUID uint, savePath, name, selfHash, siteName string) {
	if h.db == nil || clientUID == 0 || savePath == "" || name == "" {
		return
	}
	// 源行（本站数据最全——TechProfile/tags/MI 均已后处理完）
	var src model.TorrentMetadata
	if err := h.db.WithContext(ctx).
		Where("info_hash = ? AND site_name = ?", selfHash, siteName).
		First(&src).Error; err != nil {
		return
	}
	// 簇内缺行副本
	var siblingHashes []string
	h.db.WithContext(ctx).Model(&model.TorrentSnapshot{}).
		Where("client_uid = ? AND save_path = ? AND name = ? AND is_hidden = 0 AND hash != ?",
			clientUID, savePath, name, selfHash).
		Pluck("hash", &siblingHashes)
	if len(siblingHashes) == 0 {
		return
	}
	var have []string
	h.db.WithContext(ctx).Model(&model.TorrentMetadata{}).
		Where("info_hash IN ?", siblingHashes).Pluck("info_hash", &have)
	haveSet := map[string]bool{}
	for _, hh := range have {
		haveSet[hh] = true
	}
	n := 0
	for _, hh := range siblingHashes {
		if haveSet[hh] {
			continue
		}
		cpy := src
		cpy.ID = 0
		cpy.InfoHash = hh
		cpy.FetchSource = "cluster"
		if err := h.db.WithContext(ctx).Create(&cpy).Error; err == nil {
			n++
		}
	}
	if n > 0 {
		h.logger.Info("cluster metadata propagated",
			zap.String("hash", selfHash[:min(10, len(selfHash))]),
			zap.Int("replicas", n))
	}

	// §59.326 附四: 推断产物回传——已有 cluster 副本行用源行终态覆盖
	// （造雨人 40 副本案：副本是一次性快照非引用——force re-fetch 刷新
	// 代表行 tags/subtitle 后 haveSet 跳过不回传，副本持有旧数据，
	// 发布链 ResolveResource 选行分叉"API 新数据/发布旧数据"）。
	// 白名单=fetch 链演化的全部推断产物；排除三类——行身份
	// （id/info_hash/site_name/torrent_id/fetch_source）、reviewed
	// （§59.94 独立簇同步通道——回传会双通道竞争覆盖审核状态）、
	// 时间戳/行级状态（no_transfer_until 等）。幂等 UPDATE。
	if res := h.db.WithContext(ctx).Model(&model.TorrentMetadata{}).
		Where("info_hash IN ? AND fetch_source = ?", siblingHashes, "cluster").
		Select(clusterInferredFields).
		Updates(src); res.Error != nil {
		h.logger.Warn("cluster inferred-fields propagate failed",
			zap.String("hash", selfHash[:min(10, len(selfHash))]),
			zap.Error(res.Error))
	} else if res.RowsAffected > 0 {
		h.logger.Info("cluster inferred-fields propagated",
			zap.String("hash", selfHash[:min(10, len(selfHash))]),
			zap.Int64("rows", res.RowsAffected))
	}
}

// propagateEditedClusterFields §59.328 (#7): PUT 编辑簇传播——编辑
// 字段全簇生效。复用 clusterInferredFields 白名单幂等 UPDATE
// （WHERE fetch_source='cluster'——与 fetch 回传同语义；编辑路由
// 已由 §59.44 ResolveResource 保证写权威行）。
func (h *PublishTorrentsHandler) propagateEditedClusterFields(ctx context.Context, src model.TorrentMetadata) {
	if h.db == nil || src.InfoHash == "" || src.SiteName == "" {
		return
	}
	// 编辑源行的簇兄弟（同下载器簇语义——从快照反查 (client,path,name)）
	var snaps []model.TorrentSnapshot
	h.db.WithContext(ctx).
		Where("hash = ?", src.InfoHash).
		Find(&snaps)
	if len(snaps) == 0 {
		return
	}
	for _, s := range snaps {
		var siblings []string
		h.db.WithContext(ctx).Model(&model.TorrentSnapshot{}).
			Where("client_uid = ? AND save_path = ? AND name = ? AND is_hidden = 0 AND hash != ?",
				s.ClientUID, s.SavePath, s.Name, src.InfoHash).
			Limit(500).
			Pluck("hash", &siblings)
		if len(siblings) == 0 {
			continue
		}
		if res := h.db.WithContext(ctx).Model(&model.TorrentMetadata{}).
			Where("info_hash IN ? AND fetch_source = ?", siblings, "cluster").
			Select(clusterInferredFields).
			Updates(src); res.Error != nil {
			h.logger.Warn("cluster edit propagate failed",
				zap.String("hash", src.InfoHash[:min(10, len(src.InfoHash))]),
				zap.Error(res.Error))
		} else if res.RowsAffected > 0 {
			h.logger.Info("cluster edit propagated",
				zap.String("hash", src.InfoHash[:min(10, len(src.InfoHash))]),
				zap.Int64("rows", res.RowsAffected))
		}
	}
}

// clusterInferredFields §59.326 附四: 簇回传白名单（推断产物 Go 字段
// 名——GORM Select+Updates 自动映射列名，杜绝手写列名漂移）。新推断
// 字段入列时同步此处（README 映射命名铁律同源纪律）。
var clusterInferredFields = []string{
	"Title", "TorrentRawName", "Subtitle", "SourceCategory", "StandardType",
	"Tags", "Flags", "SourceDescription", "Description", "Screenshots",
	"Poster", "MediaInfo", "SourceMediaInfo", "MediaInfoSource",
	"IMDbURL", "DoubanURL", "TMDbURL", "BangumiURL",
	"ChineseTitle", "EnglishTitle", "Genre",
	"DetailSourceJSON", "PTGenSourceJSON", "LocalSourceJSON",
	"MergedJSON", "LastMergeMode", "Statement",
	"Category", "Form", "Resolution", "VideoCodec", "AudioCodec",
	"AudioChannels", "AudioTech", "AudioTracks", "HDR", "BitDepth",
	"SourceType", "Specification", "SourcePlatform", "EditionInfo",
	"RegionCode", "FetchedAt",
}

// propagateClusterScreenshots 截图策略完成后：补簇内空截图行
// （策略是分钟级异步任务，元数据传播时截图未就绪——此为二次传播）。
func (h *PublishTorrentsHandler) propagateClusterScreenshots(ctx context.Context, clientUID uint, savePath, name, selfHash, screenshotsJSON string) {
	propagateClusterScreenshotsDB(h.db, h.logger, ctx, clientUID, savePath, name, selfHash, screenshotsJSON)
}

// overwriteClusterScreenshots §59.605: 强制重截链簇级覆盖（用户定案：重截=
// 对旧图不满意——簇内旧链接直接作废。种子信息以簇为单位·截图也是种子信息）。
// 覆盖范围=簇全部 hash 的全部行（不带 site 条件——含同 hash 异站行）。
// 手动链（Tab3）/自动链 force 分支共用；非 force 链走补空传播（propagate）。
func (h *PublishTorrentsHandler) overwriteClusterScreenshots(ctx context.Context, clientUID uint, savePath, name, selfHash, screenshotsJSON string) {
	overwriteClusterScreenshotsDB(h.db, h.logger, ctx, clientUID, savePath, name, selfHash, screenshotsJSON)
}

// overwriteClusterScreenshotsDB §59.605 包级实现（ManualForwardHandler 手动链
// 共用——propagateClusterScreenshotsDB 同款形态）。快照圈空时 selfHash 保底
// （防新图丢失）；空结果不覆盖（截图失败保留旧图）。
func overwriteClusterScreenshotsDB(db *gorm.DB, logger *zap.Logger, ctx context.Context, clientUID uint, savePath, name, selfHash, screenshotsJSON string) {
	if db == nil || logger == nil || screenshotsJSON == "" || screenshotsJSON == "[]" || selfHash == "" {
		return
	}
	hashes := clusterHashesDB(db, ctx, clientUID, savePath, name)
	found := false
	for _, h := range hashes {
		if h == selfHash {
			found = true
			break
		}
	}
	if !found {
		// 快照圈空/极端场景保底——至少覆盖请求行自身
		hashes = append(hashes, selfHash)
	}
	if len(hashes) == 0 {
		return
	}
	res := db.WithContext(ctx).Model(&model.TorrentMetadata{}).
		Where("info_hash IN ?", hashes).
		Update("screenshots", screenshotsJSON)
	if res.Error != nil {
		logger.Warn("cluster screenshots overwrite failed",
			zap.String("hash", selfHash[:min(10, len(selfHash))]), zap.Error(res.Error))
		return
	}
	if res.RowsAffected > 0 {
		logger.Info("cluster screenshots overwritten",
			zap.String("hash", selfHash[:min(10, len(selfHash))]),
			zap.Int("hashes", len(hashes)),
			zap.Int64("rows", res.RowsAffected))
	}
}

// propagateClusterScreenshotsDB 簇截图二次传播（包级——ManualForwardHandler
// 手动捕获路径共用）。§59.169: 手动截图与策略路径对齐——落库后补簇内空截图行
// （海王2 45 副本实锤：手动修复只写单行，种子中心逐行展示下形成"截图成功→
// 列表仍缺截图→重截"死循环；§59.93 审核簇同步的同型第四写点）。
func propagateClusterScreenshotsDB(db *gorm.DB, logger *zap.Logger, ctx context.Context, clientUID uint, savePath, name, selfHash, screenshotsJSON string) {
	if db == nil || logger == nil || clientUID == 0 || savePath == "" || name == "" || screenshotsJSON == "" || screenshotsJSON == "[]" {
		return
	}
	var siblingHashes []string
	db.WithContext(ctx).Model(&model.TorrentSnapshot{}).
		Where("client_uid = ? AND save_path = ? AND name = ? AND is_hidden = 0 AND hash != ?",
			clientUID, savePath, name, selfHash).
		Pluck("hash", &siblingHashes)
	if len(siblingHashes) == 0 {
		return
	}
	// §59.61 附: 覆盖条件含 cluster 行——站内 2 张部分截图须被策略终态（5 张）覆盖
	// （原仅补空行——243 墓碑镇实锤：簇行残留部分截图不回传）
	res := db.WithContext(ctx).Model(&model.TorrentMetadata{}).
		Where("info_hash IN ? AND (screenshots = '' OR screenshots = '[]' OR fetch_source = 'cluster')", siblingHashes).
		Update("screenshots", screenshotsJSON)
	if res.Error != nil {
		logger.Warn("cluster screenshots propagate failed", zap.Error(res.Error))
		return
	}
	if res.RowsAffected > 0 {
		logger.Info("cluster screenshots propagated",
			zap.String("hash", selfHash[:min(10, len(selfHash))]),
			zap.Int64("rows", res.RowsAffected))
	}
}

// propagateClusterMediainfoDB §59.171: MI 簇传播（与截图 §59.169 同语义）——
// 本地 MI 落库后补簇内空 MI 行。PT31 DouBan 合集实锤：63 副本 mi=0 而源行
// mi=14741（fetch 传播跳过已有行 + MI 无二波机制），列表抽签 63/64 中空行
// → "重获成功却恒红叉"。覆盖条件与截图同：空行 + cluster 行；rss_detail
// 独立获取行不动（尊重显式数据）。
func propagateClusterMediainfoDB(db *gorm.DB, logger *zap.Logger, ctx context.Context, clientUID uint, savePath, name, selfHash, mi string) {
	if db == nil || logger == nil || clientUID == 0 || savePath == "" || name == "" || mi == "" {
		return
	}
	var siblingHashes []string
	db.WithContext(ctx).Model(&model.TorrentSnapshot{}).
		Where("client_uid = ? AND save_path = ? AND name = ? AND is_hidden = 0 AND hash != ?",
			clientUID, savePath, name, selfHash).
		Pluck("hash", &siblingHashes)
	if len(siblingHashes) == 0 {
		return
	}
	// §59.171 附: 标签随货走——media_info_source 一并写（PT31 Bohemian 实证
	// 副本行有 MI 无出处标签；纯诊断字段无行为依赖，挂账后用户要求即修）
	res := db.WithContext(ctx).Model(&model.TorrentMetadata{}).
		Where("info_hash IN ? AND (media_info = '' OR fetch_source = 'cluster')", siblingHashes).
		Updates(map[string]interface{}{
			"media_info":        mi,
			"media_info_source": "local",
		})
	if res.Error != nil {
		logger.Warn("cluster mediainfo propagate failed", zap.Error(res.Error))
		return
	}
	if res.RowsAffected > 0 {
		logger.Info("cluster mediainfo propagated",
			zap.String("hash", selfHash[:min(10, len(selfHash))]),
			zap.Int64("rows", res.RowsAffected))
	}
}

// propagateClusterTitleDB §59.514 附八: 重组标题簇传播——t0 代表行生成
// reassembled_title 后补簇内空行（蓝军⑥：副本行列空→发布消费副本行
// fallback 高频触发——传播堵漏）。覆盖条件与 MI 传播同款：空行 +
// cluster 行（rss_detail 独立获取行不动）。
func propagateClusterTitleDB(db *gorm.DB, logger *zap.Logger, ctx context.Context, clientUID uint, savePath, name, selfHash, title, notes string) {
	if db == nil || logger == nil || clientUID == 0 || savePath == "" || name == "" || selfHash == "" || title == "" {
		return
	}
	var siblingHashes []string
	db.WithContext(ctx).Model(&model.TorrentSnapshot{}).
		Where("client_uid = ? AND save_path = ? AND name = ? AND is_hidden = 0 AND hash != ?",
			clientUID, savePath, name, selfHash).
		Pluck("hash", &siblingHashes)
	if len(siblingHashes) == 0 {
		return
	}
	// P1 修（回归审核）：OR 语义对齐 MI 版先例——cluster 行无条件覆盖
	// （重获场景副本行旧列非空也必须刷新：重获=素材变·陈旧列会被发布
	// 消费）；rss_detail 独立获取行不动（尊重显式数据）。
	res := db.WithContext(ctx).Model(&model.TorrentMetadata{}).
		Where("info_hash IN ? AND (reassembled_title = '' OR fetch_source = 'cluster')", siblingHashes).
		Updates(map[string]interface{}{
			"reassembled_title": title,
			"reassembled_notes": notes,
		})
	if res.Error != nil {
		logger.Warn("cluster title propagate failed", zap.Error(res.Error))
		return
	}
	if res.RowsAffected > 0 {
		logger.Info("cluster title propagated",
			zap.String("hash", selfHash[:min(10, len(selfHash))]),
			zap.Int64("rows", res.RowsAffected))
	}
}

// propagateClusterPosters §59.61 附（传播竞态修复）：异步修复（PTGen 海报/简介）
// 完成后把首副本终态回传簇行——仅覆盖 fetch_source='cluster' 的传播行
// （独立获取行 rss_detail 不动，尊重显式数据）。243 墓碑镇 57 副本裂图根因：
// t1 传播不完整态 → t2 PTGen 只修首副本 → 簇行永久残缺。
func (h *PublishTorrentsHandler) propagateClusterPosters(ctx context.Context, clientUID uint, savePath, name, selfHash string) {
	if h.db == nil || clientUID == 0 || savePath == "" || name == "" {
		return
	}
	var src model.TorrentMetadata
	if err := h.db.WithContext(ctx).
		Where("info_hash = ?", selfHash).First(&src).Error; err != nil {
		return
	}
	if src.Poster == "" && src.Description == "" {
		return
	}
	var siblingHashes []string
	h.db.WithContext(ctx).Model(&model.TorrentSnapshot{}).
		Where("client_uid = ? AND save_path = ? AND name = ? AND is_hidden = 0 AND hash != ?",
			clientUID, savePath, name, selfHash).
		Pluck("hash", &siblingHashes)
	if len(siblingHashes) == 0 {
		return
	}
	updates := map[string]interface{}{}
	if src.Poster != "" {
		updates["poster"] = src.Poster
	}
	if src.Description != "" {
		updates["description"] = src.Description
	}
	// 仅传播行（cluster）——首副本的致谢声明等后处理也会带上（簇共享语义）
	if src.Statement != "" {
		updates["statement"] = src.Statement
	}
	res := h.db.WithContext(ctx).Model(&model.TorrentMetadata{}).
		Where("info_hash IN ? AND fetch_source = 'cluster'", siblingHashes).
		Updates(updates)
	if res.Error != nil {
		h.logger.Error("cluster poster propagate failed", zap.Error(res.Error))
		return
	}
	if res.RowsAffected > 0 {
		h.logger.Info("cluster posters propagated",
			zap.String("hash", selfHash[:min(10, len(selfHash))]),
			zap.Int64("rows", res.RowsAffected))
	}
}

// propagateClusterBDInfo §59.653 追记四（案 B'）：BDI 铁证簇传播
// （对齐 propagateClusterMediainfo 同款语义——补空+cluster 行·
// rss_detail 独立获取行不动）。传播方恒为本地铁证（bd_info 列
// 唯一写入者=onBDInfoScanDone）——无等级门必要。
// 挂点：onBDInfoScanDone 的簇级 Updates 之后（本铁证落列→
// 兄弟行补空——重获场景新行自动恢复铁证）。
func propagateClusterBDInfoDB(db *gorm.DB, logger *zap.Logger, ctx context.Context, clientUID uint, savePath, name, selfHash, bdinfo string) {
	if db == nil || bdinfo == "" || clientUID == 0 || savePath == "" || name == "" {
		return
	}
	var siblingHashes []string
	db.WithContext(ctx).Model(&model.TorrentSnapshot{}).
		Where("client_uid = ? AND save_path = ? AND name = ? AND is_hidden = 0 AND hash != ?",
			clientUID, savePath, name, selfHash).
		Pluck("hash", &siblingHashes)
	if len(siblingHashes) == 0 {
		return
	}
	res := db.WithContext(ctx).Model(&model.TorrentMetadata{}).
		Where("info_hash IN ? AND bd_info = ''", siblingHashes).
		Update("bd_info", bdinfo)
	if res.Error != nil {
		logger.Warn("cluster bdinfo propagate failed", zap.Error(res.Error))
		return
	}
	if res.RowsAffected > 0 {
		logger.Info("cluster bdinfo propagated",
			zap.String("hash", selfHash[:min(10, len(selfHash))]),
			zap.Int64("rows", res.RowsAffected))
	}
}
