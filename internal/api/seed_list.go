package api

// §59.558 PR-2: handleListSeeds 拆分产物——种子列表子域（编排+阶段 helper）。
// 原 682 行单函数按 12 阶段抽：参数解析/发布簇集/快照装载/元数据装载/
// 簇索引构建/覆盖四色装载/副本计数/行组装循环/尾段收尾。
// 行为锚：seed_list_filter_test.go 九态+observing（拆分前后同绿）。

import (
	"github.com/ranfish/pt-forward/internal/compliance"
	"context"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"time"
	"unicode"

	"github.com/ranfish/pt-forward/internal/model"
	"github.com/ranfish/pt-forward/internal/publish"
	"github.com/ranfish/pt-forward/internal/titleparser"
	"github.com/ranfish/pt-forward/internal/util"
	"go.uber.org/zap"
	"gorm.io/gorm"

	"github.com/ranfish/pt-forward/internal/site"
)

// listSeedsQuery 种子列表筛选参数聚合（§59.558 PR-2 抽取自 handleListSeeds 头部）。
type listSeedsQuery struct {
	clientUID         uint
	savePath          string
	statusFilter      string
	search            string
	readyFilter       string // §59.131 ②: ready 过滤（簇级=reviewed）
	excludeForbidden  bool   // §59.143: 发布页排除源站禁转
	publishState      string // §59.166: publishable/published
	publishTargetSite string
	page, pageSize    int
}

// parseListSeedsQuery 参数解析与默认值。
func parseListSeedsQuery(r *http.Request) listSeedsQuery {
	q := listSeedsQuery{}
	q.clientUID = parseUintQuery(r, "client_id", 0) // §59.559 PR-D
	q.savePath = r.URL.Query().Get("save_path")
	q.statusFilter = r.URL.Query().Get("status")
	q.search = strings.TrimSpace(r.URL.Query().Get("search"))
	q.readyFilter = r.URL.Query().Get("ready")
	q.excludeForbidden = parseBoolQuery(r, "exclude_forbidden", false) // §59.559 PR-D
	q.publishState = r.URL.Query().Get("publish_state")
	q.publishTargetSite = r.URL.Query().Get("target_site")
	// §59.552 变体：默认 50+上限 100 为 §59.166 单批发布业务定案（不迁标准 200）
	q.page, q.pageSize = parsePaginationWith(r, 50, 100, 10000)
	return q
}

// loadPublishedClusterSet §59.166/§59.547: 目标站已发布簇集合（终态记录面）。
// 填充条件宽化为 target 在场（§59.547——target+无 state 时 site_tags 选中站
// 置顶判断不漏记录面）。
func (h *PublishTorrentsHandler) loadPublishedClusterSet(ctx context.Context, targetSite string) map[string]bool {
	if targetSite == "" {
		return nil
	}
	var pubHashes []string
	h.db.WithContext(ctx).
		Table("publish_result_records").
		Where("target_site = ? AND source_info_hash != '' AND status IN ?",
			targetSite, model.PublishedListStatuses).
		Distinct("source_info_hash").
		Pluck("source_info_hash", &pubHashes)
	publishedClusters := make(map[string]bool)
	if len(pubHashes) > 0 {
		type ckRow struct {
			ClientUID uint
			SavePath  string
			Name      string
		}
		var cks []ckRow
		h.db.WithContext(ctx).
			Table("torrent_snapshots").
			Select("DISTINCT client_uid, save_path, name").
			Where("hash IN ? AND is_hidden = 0 AND name != ''", pubHashes).
			Find(&cks)
		for _, c := range cks {
			publishedClusters[fmt.Sprintf("%d|%s|%s", c.ClientUID, c.SavePath, c.Name)] = true
		}
	}
	return publishedClusters
}

// loadSeedSnapshots §59.26/§59.29/§59.537: 快照主查询（SQL 分组去重+进度门+
// 搜索三域下推）+ Go 层双保险去重。
// seedDedupSubquery §59.600 C2 刀1: 幸存行去重子查询单点（三元组
// MAX(id)——行=簇=一项）。loadSeedSnapshots（全量）与快路径 COUNT/PAGE
// 共用——防双轨 SQL 漂移。搜索条件（§59.138 三域）随子查询下推（与
// 原实现同位）。**status 谓词永不进子查询**：三元组幸存行=MAX(id) 行——
// 旧行状态不代表簇现状（快路径 status 只加外层·防旧行跨桶泄漏）。
func (h *PublishTorrentsHandler) seedDedupSubquery(ctx context.Context, q listSeedsQuery) *gorm.DB {
	sub := h.db.WithContext(ctx).
		Table("torrent_snapshots").
		Select("MAX(id) AS id").
		Where("is_hidden = ?", false).
		Where("progress >= ?", 1.0)
	if q.clientUID != 0 {
		sub = sub.Where("client_uid = ?", q.clientUID)
	}
	if q.savePath != "" {
		sub = sub.Where("save_path = ?", q.savePath)
	}
	// §59.138: 三域搜索——CJK 词跨表扩 title/subtitle；拉丁词纯 name LIKE。
	searchHasCJK := false
	for _, r := range q.search {
		if unicode.Is(unicode.Han, r) {
			searchHasCJK = true
			break
		}
	}
	var searchConds []string
	var searchArgs []interface{}
	if q.search != "" {
		// 13 刀1（v0.0.1656）: 用户输入 LIKE 转义收编（V-01——原裸拼
		// "%"+search+"%"·输入 %/_ 命中全表劫持过滤）。每个 LIKE ? 配
		// ESCAPE 子句（含子查询内两处）。
		if searchHasCJK {
			searchConds = []string{"name LIKE ?" + util.LikeEscapeSuffix, "OR name IN (SELECT s2.name FROM torrent_snapshots s2 JOIN torrent_metadata m ON m.info_hash = s2.hash WHERE m.title LIKE ?" + util.LikeEscapeSuffix + " OR m.subtitle LIKE ?" + util.LikeEscapeSuffix + ")"}
			esc := util.LikeContains(q.search)
			searchArgs = []interface{}{esc, esc, esc}
		} else {
			searchConds = []string{"name LIKE ?" + util.LikeEscapeSuffix}
			searchArgs = []interface{}{util.LikeContains(q.search)}
		}
		sub = sub.Where(strings.Join(searchConds, " "), searchArgs...)
	}
	return sub.Group("client_uid, save_path, CASE WHEN name = '' THEN hash ELSE name END")
}

// seedOuterScope §59.600: 外层 scope 谓词单点（全量/快路径共用·别名 s）。
func seedOuterScope(db *gorm.DB, q listSeedsQuery) *gorm.DB {
	if q.clientUID != 0 {
		db = db.Where("s.client_uid = ?", q.clientUID)
	}
	if q.savePath != "" {
		db = db.Where("s.save_path = ?", q.savePath)
	}
	return db
}

// seedFastStatusWhere §59.600 裁决点1（方案 A）: 快路径 status 谓词——
// 空值行随桶拉取（status IN (?, ”)）·Go 兜底分类后行级过滤自然归位
// （稳态空行≈0·B2 语义一致）。excludeForbidden 不排空行（”≠forbidden
// 自然通过——兜底分类 forbidden 由行级过滤丢弃）。
func seedFastStatusWhere(db *gorm.DB, q listSeedsQuery) *gorm.DB {
	if q.statusFilter != "" {
		db = db.Where("s.status IN ?", []string{q.statusFilter, ""})
	}
	if q.excludeForbidden {
		db = db.Where("s.status != ?", "forbidden")
	}
	return db
}

func (h *PublishTorrentsHandler) loadSeedSnapshots(ctx context.Context, q listSeedsQuery) []model.TorrentSnapshot {
	snapQuery := h.db.WithContext(ctx).
		Table("torrent_snapshots AS s").
		Select("s.*").
		Where("s.is_hidden = ?", false).
		Where("s.progress >= ?", 1.0)
	snapQuery = seedOuterScope(snapQuery, q)
	var rawSnapshots []model.TorrentSnapshot
	if err := snapQuery.
		Where("s.id IN (?)", h.seedDedupSubquery(ctx, q)).
		Order("s.updated_at DESC").
		Find(&rawSnapshots).Error; err != nil {
		return nil
	}
	// §59.26/§59.29: Go 层去重双保险 + 保序。
	return util.DedupByKey(rawSnapshots, func(s model.TorrentSnapshot) string {
		if s.Name != "" {
			return fmt.Sprintf("%d|%s", s.ClientUID, s.SavePath) + "|" + s.Name
		}
		return s.Hash
	})
}

// seedMusicInfo §59.469 附七/附九: 音乐批量预查行（artist/album）。
type seedMusicInfo struct {
	InfoHash string
	Artist   string
	Album    string
}

// loadSeedMetas §59.29/§59.316 附 C/§59.469: 簇关联元数据（紧键三元组子查询）
// + 音乐 hash 批量预查。返回 metas 与 musicMeta（info_hash→artist/album）。
func (h *PublishTorrentsHandler) loadSeedMetas(ctx context.Context, snapshots []model.TorrentSnapshot) ([]model.TorrentMetadata, map[string]seedMusicInfo) {
	snapIDs := make([]uint, 0, len(snapshots))
	for _, s := range snapshots {
		snapIDs = append(snapIDs, s.ID)
	}
	keySub := h.db.WithContext(ctx).
		Table("torrent_snapshots").
		Select("client_uid, save_path, name").
		Where("id IN ?", snapIDs)
	var metas []model.TorrentMetadata
	// §59.593（刀 3）: 排序确定性——原 Find 无 Order（DB 返回序未定义）
	// selectSourceMeta 的 best=&metas[0] 依赖未定义行为。updated_at DESC
	// 对齐发布门口径（重获新行优先——与 §59.548 复检实态化哲学一致）。
	if err := h.db.WithContext(ctx).
		Where("info_hash IN (SELECT hash FROM torrent_snapshots WHERE (client_uid, save_path, name) IN (?) AND is_hidden = 0)", keySub).
		Order("updated_at DESC").
		Find(&metas).Error; err != nil {
		if h.logger != nil {
			h.logger.Error("listSeeds metas join failed", zap.Error(err))
		}
		metas = nil
	}
	var musicRows []seedMusicInfo
	musicMeta := make(map[string]seedMusicInfo)
	if len(metas) > 0 {
		hashes := make([]string, 0, len(metas))
		for _, m := range metas {
			hashes = append(hashes, m.InfoHash)
		}
		if err := h.db.WithContext(ctx).Model(&model.TorrentMetadata{}).
			Select("info_hash, json_extract(detail_source_json, '$.music.artist') AS artist, json_extract(detail_source_json, '$.music.album') AS album").
			Where("info_hash IN ? AND detail_source_json LIKE ?", hashes, `%"music":{%`).
			Scan(&musicRows).Error; err != nil && h.logger != nil {
			h.logger.Warn("listSeeds music hash precheck failed, fallback to video gate", zap.Error(err))
		}
		for _, row := range musicRows {
			musicMeta[row.InfoHash] = row
		}
	}
	return metas, musicMeta
}

// seedClusterIndex 簇索引三表（§59.38/§59.521）。
type seedClusterIndex struct {
	tripleByHash    map[string]string                  // hash→紧键（域放宽到 (client,path) 全部活跃行）
	domainByCluster map[string][]string                // 紧键→tracker 域名聚合（做种面）
	metaByCluster   map[string][]model.TorrentMetadata // 紧键→簇元数据行
}

// buildSeedClusterIndex §59.38/§59.521: hashQ 映射域构建 + meta 簇关联。
// seedHashKeyRow §59.600: 簇索引 hashQ 行（全量/页模式共用）。
type seedHashKeyRow struct {
	Hash          string
	ClientUID     uint
	SavePath      string
	Name          string
	TrackerDomain string
}

// buildClusterIndexFromRows §59.600: 簇索引尾段单点（hash→紧键映射+域
// 聚合+meta 簇关联）——全量/页模式共用（防双轨聚合漂移）。
func buildClusterIndexFromRows(idx *seedClusterIndex, hashKeyRows []seedHashKeyRow, metas []model.TorrentMetadata) *seedClusterIndex {
	for _, r := range hashKeyRows {
		key := fmt.Sprintf("%d|%s|%s", r.ClientUID, r.SavePath, r.Name)
		idx.tripleByHash[r.Hash] = key
		if r.TrackerDomain != "" {
			idx.domainByCluster[key] = append(idx.domainByCluster[key], r.TrackerDomain)
		}
	}
	for _, m := range metas {
		if key, ok := idx.tripleByHash[m.InfoHash]; ok {
			idx.metaByCluster[key] = append(idx.metaByCluster[key], m)
		}
	}
	return idx
}

func (h *PublishTorrentsHandler) buildSeedClusterIndex(ctx context.Context, q listSeedsQuery, metas []model.TorrentMetadata) *seedClusterIndex {
	idx := &seedClusterIndex{
		tripleByHash:    make(map[string]string),
		domainByCluster: make(map[string][]string),
		metaByCluster:   make(map[string][]model.TorrentMetadata),
	}
	var hashKeyRows []seedHashKeyRow
	hashQ := h.db.WithContext(ctx).
		Table("torrent_snapshots").
		Select("hash, client_uid, save_path, name, tracker_domain").
		Where("is_hidden = ? AND name != ''", false)
	if q.clientUID != 0 {
		hashQ = hashQ.Where("client_uid = ?", q.clientUID)
	}
	if q.savePath != "" {
		hashQ = hashQ.Where("save_path = ?", q.savePath)
	}
	if q.search != "" {
		searchHasCJK := false
		for _, r := range q.search {
			if unicode.Is(unicode.Han, r) {
				searchHasCJK = true
				break
			}
		}
		var searchConds []string
		var searchArgs []interface{}
		if searchHasCJK {
			// 13 刀1（v0.0.1656）: 同上组——转义+ESCAPE 成对收编。
			searchConds = []string{"name LIKE ?" + util.LikeEscapeSuffix, "OR name IN (SELECT s2.name FROM torrent_snapshots s2 JOIN torrent_metadata m ON m.info_hash = s2.hash WHERE m.title LIKE ?" + util.LikeEscapeSuffix + " OR m.subtitle LIKE ?" + util.LikeEscapeSuffix + ")"}
			esc := util.LikeContains(q.search)
			searchArgs = []interface{}{esc, esc, esc}
		} else {
			searchConds = []string{"name LIKE ?" + util.LikeEscapeSuffix}
			searchArgs = []interface{}{util.LikeContains(q.search)}
		}
		hashQ = hashQ.Where(strings.Join(searchConds, " "), searchArgs...)
	}
	hashQ.Find(&hashKeyRows)
	return buildClusterIndexFromRows(idx, hashKeyRows, metas)
}

// buildSeedClusterIndexPage §59.600: 簇索引页模式——谓词换「页三元组
// row-value 子查询」（loadSeedMetas 同款已证形态·SQLite 3.15+）·聚合
// 尾段与全量共用单点。页行已过 SQL 直筛+搜索前置——无需重复搜索谓词。
func (h *PublishTorrentsHandler) buildSeedClusterIndexPage(ctx context.Context, rows []model.TorrentSnapshot, metas []model.TorrentMetadata) *seedClusterIndex {
	idx := &seedClusterIndex{
		tripleByHash:    make(map[string]string),
		domainByCluster: make(map[string][]string),
		metaByCluster:   make(map[string][]model.TorrentMetadata),
	}
	pageIDs := make([]uint, 0, len(rows))
	for _, s := range rows {
		pageIDs = append(pageIDs, s.ID)
	}
	var hashKeyRows []seedHashKeyRow
	// 子查询拼写进 WHERE 字符串（loadSeedMetas 同款已证形态——builder
	// 子查询实参会被 sqlcheck 合成占位符破坏行值元数·§59.316 假阳性族）
	h.db.WithContext(ctx).
		Table("torrent_snapshots").
		Select("hash, client_uid, save_path, name, tracker_domain").
		Where("is_hidden = ? AND name != ''", false).
		Where("(client_uid, save_path, name) IN (SELECT client_uid, save_path, name FROM torrent_snapshots WHERE id IN ?)", pageIDs).
		Find(&hashKeyRows)
	return buildClusterIndexFromRows(idx, hashKeyRows, metas)
}

// seedCoverageData §59.547 三态筛选覆盖面 + 四色数据。
type seedCoverageData struct {
	coverageTarget   map[string]bool            // 紧键→目标站覆盖面命中（筛选面2）
	oursByCluster    map[string]map[string]bool // 四色绿（我们发过的站）
	coveredByCluster map[string]map[string]bool // 四色黄（覆盖面站集合）
}

// loadSeedCoverage §59.547: 覆盖面预查（500/批）+ 四色绿预查。
func (h *PublishTorrentsHandler) loadSeedCoverage(ctx context.Context, idx *seedClusterIndex, targetSite string) *seedCoverageData {
	cd := &seedCoverageData{
		coverageTarget:   map[string]bool{},
		oursByCluster:    map[string]map[string]bool{},
		coveredByCluster: map[string]map[string]bool{},
	}
	if targetSite == "" {
		return cd
	}
	domainHashes := make([]string, 0, len(idx.tripleByHash))
	for hh := range idx.tripleByHash {
		domainHashes = append(domainHashes, hh)
	}
	if len(domainHashes) == 0 {
		return cd
	}
	type covRow struct {
		InfoHash string
		SiteName string
	}
	var covRows []covRow
	for _, batch := range util.ChunkStrings(domainHashes, 500) {
		var br []covRow
		h.db.WithContext(ctx).
			Table("site_coverage_cache").
			Select("info_hash, site_name").
			Where("info_hash IN ? AND status IN ?", batch, model.CoverageHasStatuses).
			Find(&br)
		covRows = append(covRows, br...)
	}
	for _, cr := range covRows {
		key := idx.tripleByHash[cr.InfoHash]
		if key == "" {
			continue
		}
		if cd.coveredByCluster[key] == nil {
			cd.coveredByCluster[key] = map[string]bool{}
		}
		cd.coveredByCluster[key][cr.SiteName] = true
		if cr.SiteName == targetSite {
			cd.coverageTarget[key] = true
		}
	}
	type oursRow struct {
		SourceInfoHash string
		TargetSite     string
	}
	var oursRows []oursRow
	for _, batch := range util.ChunkStrings(domainHashes, 500) {
		var br []oursRow
		h.db.WithContext(ctx).
			Table("publish_result_records").
			Select("source_info_hash, target_site").
			Where("source_info_hash IN ? AND target_site != '' AND status IN ?",
				batch, model.PublishSkipStatuses).
			Find(&br)
		oursRows = append(oursRows, br...)
	}
	for _, or := range oursRows {
		key := idx.tripleByHash[or.SourceInfoHash]
		if key == "" {
			continue
		}
		if cd.oursByCluster[key] == nil {
			cd.oursByCluster[key] = map[string]bool{}
		}
		cd.oursByCluster[key][or.TargetSite] = true
	}
	return cd
}

// loadClusterCopyCounts §59.131 ②: 簇副本数（簇成员数与搜索无关）。
// seedClusterCountRow §59.600: 副本计数行（全量/页模式共用）。
type seedClusterCountRow struct {
	ClientUID uint
	SavePath  string
	Name      string
	Cnt       int
}

// copyCountMapFromRows §59.600: 副本计数尾段单点（三元组→计数 map）——
// 全量/页模式共用（防双轨聚合漂移）。
func copyCountMapFromRows(countRows []seedClusterCountRow) map[string]int {
	copyCountByKey := make(map[string]int, len(countRows))
	for _, cr := range countRows {
		copyCountByKey[fmt.Sprintf("%d|%s|%s", cr.ClientUID, cr.SavePath, cr.Name)] = cr.Cnt
	}
	return copyCountByKey
}

func (h *PublishTorrentsHandler) loadClusterCopyCounts(ctx context.Context, q listSeedsQuery) map[string]int {
	var countRows []seedClusterCountRow
	countQ := h.db.WithContext(ctx).
		Table("torrent_snapshots").
		Select("client_uid, save_path, name, COUNT(*) AS cnt").
		Where("is_hidden = ? AND name != ''", false)
	if q.clientUID != 0 {
		countQ = countQ.Where("client_uid = ?", q.clientUID)
	}
	if q.savePath != "" {
		countQ = countQ.Where("save_path = ?", q.savePath)
	}
	countQ.Group("client_uid, save_path, name").Find(&countRows)
	return copyCountMapFromRows(countRows)
}

// loadClusterCopyCountsPage §59.600: 副本计数页模式——GROUP BY 聚合与
// 全量共用尾段单点·谓词换页三元组 row-value 子查询。计数含三元组全部
// 行（progress<1 同计——与全量口径一致）。
func (h *PublishTorrentsHandler) loadClusterCopyCountsPage(ctx context.Context, rows []model.TorrentSnapshot) map[string]int {
	pageIDs := make([]uint, 0, len(rows))
	for _, s := range rows {
		pageIDs = append(pageIDs, s.ID)
	}
	var countRows []seedClusterCountRow
	// 子查询拼写进 WHERE 字符串（同上——sqlcheck 行值元数假阳性规避）
	h.db.WithContext(ctx).
		Table("torrent_snapshots").
		Select("client_uid, save_path, name, COUNT(*) AS cnt").
		Where("is_hidden = ? AND name != ''", false).
		Where("(client_uid, save_path, name) IN (SELECT client_uid, save_path, name FROM torrent_snapshots WHERE id IN ?)", pageIDs).
		Group("client_uid, save_path, name").Find(&countRows)
	return copyCountMapFromRows(countRows)
}

// seedListContext 行组装循环的全部上下文（阶段数据汇聚）。
type seedListContext struct {
	q                 listSeedsQuery
	publishedClusters map[string]bool
	snapshots         []model.TorrentSnapshot
	idx               *seedClusterIndex
	musicMeta         map[string]seedMusicInfo
	coverage          *seedCoverageData
	copyCountByKey    map[string]int
	trackerMatcher    *site.TrackerMatcher
}

// buildSeedListItems §59.29/§59.131/§59.143/§59.166/§59.547: 行组装 + 行级过滤
// （excludeForbidden/ready/publishState/status/search 五级·过滤即组装的一部分）。
// 返回过滤后 items 与簇音乐判定闭包（尾段 compliance 消费）。
func (h *PublishTorrentsHandler) buildSeedListItems(r *http.Request, sc *seedListContext) ([]map[string]interface{}, func(map[string]interface{}) bool) {
	q := sc.q
	clusterIsMusic := func(item map[string]interface{}) bool {
		key := fmt.Sprintf("%d|%s|%s", item["client_id"], item["save_path"], item["name"])
		for _, m := range sc.idx.metaByCluster[key] {
			if _, ok := sc.musicMeta[m.InfoHash]; ok {
				return true
			}
		}
		return false
	}
	items := make([]map[string]interface{}, 0, len(sc.snapshots))
	for _, snap := range sc.snapshots {
		item := map[string]interface{}{
			"hash":      snap.Hash,
			"name":      snap.Name,
			"size":      snap.Size,
			"client_id": snap.ClientUID,
			"save_path": snap.SavePath,
		}
		clusterKey := fmt.Sprintf("%d|%s|%s", snap.ClientUID, snap.SavePath, snap.Name)
		var meta *model.TorrentMetadata
		if metas, ok := sc.idx.metaByCluster[clusterKey]; ok && len(metas) > 0 {
			meta = h.selectSourceMeta(metas)
		}
		if meta != nil {
			item["site_name"] = meta.SiteName
			item["douban_url"] = meta.DoubanURL // §59.638: compliance 豆瓣判据数据传递
			item["title"] = meta.Title
			item["subtitle"] = meta.Subtitle
			item["poster"] = meta.Poster
			item["reviewed"] = meta.Reviewed
			item["flags"] = meta.Flags
			item["source_category"] = meta.SourceCategory
			item["fetch_source"] = meta.FetchSource
			// §59.613: 入口段分集判定行字段（meta 直查·与发布链 v2 兜底直查
			// 同源——列表拦→发布必拦）。消费：publish/data+publish/torrents
			// 红标禁选（行级发布按钮同禁）；publish/seeds 种配页不渲染（数据
			// 维护可见）——展示差异在前端组件层。
			if blocked, reason := publish.MetaEpisodeBlocked(meta); blocked {
				item["episode_blocked"] = true
				item["episode_block_reason"] = reason
			}
			item["has_mediainfo"] = meta.MediaInfo != "" || meta.SourceMediaInfo != "" || meta.BDInfo != ""
			// §59.653 追记四（案 B'）：is_disc 双源 OR——bd_info（本地）OR
			// JSON.bdinfo（源站·LIKE 预判防列表页逐行 Unmarshal 性能冲击）
			item["is_disc"] = meta.BDInfo != "" ||
				strings.Contains(meta.DetailSourceJSON, `"bdinfo":"`) && !strings.Contains(meta.DetailSourceJSON, `"bdinfo":""`)
			discOnDisk := h.bdinfoScanner != nil &&
				h.bdinfoScanner.DetectDiscPath(snap.SavePath, snap.Name) != ""
			item["disc_scan_failed"] = meta.BDScanFailedAt != nil && meta.BDInfo == ""
			item["disc_scan_error"] = meta.BDScanError
			if meta.BDScanFailedAt != nil {
				item["disc_scan_failed_at"] = meta.BDScanFailedAt
			}
			item["disc_scan_pending"] = meta.BDInfo == "" && discOnDisk &&
				meta.BDScanFailedAt == nil
			item["has_description"] = meta.Description != ""
			item["has_screenshots"] = meta.Screenshots != ""
			item["fetched_at"] = meta.FetchedAt
			item["resolution"] = meta.Resolution
			item["video_codec"] = meta.VideoCodec
			item["audio_codec"] = meta.AudioCodec
			item["audio_channels"] = meta.AudioChannels
			item["audio_tech"] = meta.AudioTech
			item["hdr"] = meta.HDR
			item["source_type"] = meta.SourceType
			item["specification"] = meta.Specification
			encProfile := titleparser.TechProfile{
				SourceType:    meta.SourceType,
				Specification: meta.Specification,
				VideoCodec:    meta.VideoCodec,
				RawTitle:      meta.Title,
			}
			miText := meta.BDInfo
			if miText == "" {
				miText = meta.MediaInfo
			}
			if miText != "" {
				miTech := titleparser.ExtractMediaInfo(miText)
				encProfile.MIEncoded = miTech.Encoded
				encProfile.VideoWLPresent = miTech.VideoWLPresent // §59.626: IsEncode spec 复合传播
				encProfile.MIHasVideo = miTech.Encoded || miTech.Resolution != "" || miTech.VideoCodec != ""
				encProfile.MIWebVerdict = miTech.WEBVerdict
				encProfile.MIWebRule = miTech.WEBRule
				if strings.Contains(miText, "QUICK SUMMARY:") {
					encProfile.FromBDInfo = true
				}
			}
			item["encode"] = titleparser.IsEncode(encProfile)
			item["category"] = meta.Category
			item["form"] = meta.Form
		} else {
			item["reviewed"] = false
			item["fetched"] = false
			item["title"] = ""
		}
		mr := seedMusicInfo{}
		if meta != nil {
			mr = sc.musicMeta[meta.InfoHash]
		}
		isMusic := mr.InfoHash != ""
		// §59.598（classify 物化·直筛根修）: 读物化列——classifySeedStatusLite
		// 唯一判定源·物化=其缓存结果。原现场 classify（24606 行×regex+gate+
		// detector 查询=30s 挂死）改为 reclassifySnapshots 八钩子+自愈通道
		// 维护列·查询路径零计算（O(C1)：22 量级 30s→~200ms）。列空兜底=
		// 自愈已在 handleListSeeds 前置补算（B2）·此处的空值仅出现在
		// reclassifyRows 失败残留行——保留现场计算兜底防该行从所有筛选
		// 桶消失（诚实：计算值不落库·仅本次响应）。
		status := snap.Status
		if status == "" {
			status = h.classifySeedStatusLite(r.Context(), snap.Name, meta, isMusic, snap.FetchFailedAt != nil)
		}
		item["status"] = status
		// §59.578 刀3: 烙印原因透出（可解释性——unsupported② 颗用户须能
		// 查「为什么不支持」：tooltip 消费）
		if snap.FetchFailedAt != nil {
			item["fetch_failed_at"] = snap.FetchFailedAt
			item["fetch_error"] = snap.FetchError
		}
		// §59.577 刀2: 外站组身份并行字段（已获取态状态流后·身份从状态剥离）
		itemExternal := h.seedExternalGroupFlag(r.Context(), meta)
		item["external_group"] = itemExternal
		item["is_music"] = isMusic
		if isMusic {
			item["music_artist"] = mr.Artist
			item["music_album"] = mr.Album
		}
		cc := sc.copyCountByKey[clusterKey]
		if cc == 0 {
			cc = 1
		}
		item["copy_count"] = cc
		if sc.trackerMatcher == nil {
			sc.trackerMatcher = site.NewTrackerMatcher(h.db)
		}
		siteSet := make(map[string]bool)
		if sc.trackerMatcher != nil {
			for _, d := range sc.idx.domainByCluster[clusterKey] {
				if sn := sc.trackerMatcher.Match(d); sn != "" {
					siteSet[sn] = true
				}
			}
		}
		sites := make([]string, 0, len(siteSet))
		for s := range siteSet {
			sites = append(sites, s)
		}
		sort.Strings(sites)
		item["sites"] = sites

		if q.publishTargetSite != "" {
			type siteTagRow struct {
				Name    string `json:"name"`
				Ours    bool   `json:"ours"`
				Seeded  bool   `json:"seeded"`
				Covered bool   `json:"covered"`
			}
			tags := make([]siteTagRow, 0, len(sites)+2)
			seen := map[string]bool{}
			addTag := func(name string) {
				if name == "" || seen[name] {
					return
				}
				seen[name] = true
				tags = append(tags, siteTagRow{
					Name:    name,
					Ours:    sc.coverage.oursByCluster[clusterKey][name],
					Seeded:  siteSet[name],
					Covered: sc.coverage.coveredByCluster[clusterKey][name],
				})
			}
			if sc.publishedClusters[clusterKey] || sc.coverage.coverageTarget[clusterKey] || siteSet[q.publishTargetSite] {
				addTag(q.publishTargetSite)
			}
			for _, s := range sites {
				addTag(s)
			}
			for s := range sc.coverage.coveredByCluster[clusterKey] {
				addTag(s)
			}
			for s := range sc.coverage.oursByCluster[clusterKey] {
				addTag(s)
			}
			item["site_tags"] = tags
		}

		// —— 行级过滤五级（§59.143/§59.131/§59.166/§59.29）——
		if q.excludeForbidden && status == "forbidden" {
			continue
		}
		if q.readyFilter != "" {
			isReady := meta != nil && meta.Reviewed
			if q.readyFilter == "true" && !isReady {
				continue
			}
			if q.readyFilter == "false" && isReady {
				continue
			}
		}
		if (q.publishState == "publishable" || q.publishState == "published") && q.publishTargetSite != "" {
			isHas := sc.publishedClusters[clusterKey] ||
				sc.coverage.coverageTarget[clusterKey] ||
				siteSet[q.publishTargetSite]
			if q.publishState == "published" && !isHas {
				continue
			}
			if q.publishState == "publishable" {
				if isHas || meta == nil || !meta.Reviewed {
					continue
				}
			}
		}
		if q.statusFilter != "" && q.statusFilter != "system_forbidden" {
			// §59.578: issues/external_group 特判删除——前端 value 改
			// forbidden/unsupported 直通 status === filter（前后端同版本
			// embed 部署·无兼容负担）。已获取外站组 tag 颗不入筛选桶
			// （状态流桶消费——外站组概念收回系统内部）。
			if status != q.statusFilter {
				continue
			}
		}
		if q.search != "" {
			sLower := strings.ToLower(q.search)
			subtitle := ""
			if meta != nil {
				subtitle = meta.Subtitle
			}
			if !strings.Contains(strings.ToLower(snap.Name), sLower) &&
				!strings.Contains(strings.ToLower(item["title"].(string)), sLower) &&
				!strings.Contains(strings.ToLower(subtitle), sLower) {
				continue
			}
		}
		items = append(items, item)
	}
	return items, clusterIsMusic
}

// refinePageCompliance §59.600: 页级 compliance 精化——从 finalizeSeedList
// 抽出共用（快路径 SQL 已分页·全量路径切片后调用）。守卫与原逻辑一致：
// system_forbidden 态跳过（该态 finalize 全量重筛分支处理）+ 禁转/不
// 支持跳过（§59.578——防双重覆盖）。
func (h *PublishTorrentsHandler) refinePageCompliance(ctx context.Context, items []map[string]interface{}, clusterIsMusic func(map[string]interface{}) bool, q listSeedsQuery) {
	if q.statusFilter == "system_forbidden" || h.complianceChecker == nil {
		return
	}
	for _, item := range items {
		name, _ := item["name"].(string)
		siteName, _ := item["site_name"].(string)
		status, _ := item["status"].(string)
		// §59.578: 跳过清单=禁转+不支持（原 no_mapping 位——
		// compliance 精化跳过未获取族·防双重覆盖）
		if status != "forbidden" && status != "unsupported" {
			// §59.638: 豆瓣判据（item 的 meta.DoubanURL 传递——无 meta 行
			// 为空串=hasDouban false=保守拦·等同现状零回归）
			douban, _ := item["douban_url"].(string)
			if r2 := h.complianceChecker.CheckWithSiteOpts(ctx, name, siteName, CheckOpts(clusterIsMusic(item), douban)); r2 != nil && !r2.Passed {
				item["status"] = "system_forbidden"
			}
		}
	}
}

// finalizeSeedList §59.29 尾段：system_forbidden 全量补跑（筛选该态时）+
// total+分页+当前页 compliance 精化（未筛选时）。
func (h *PublishTorrentsHandler) finalizeSeedList(r *http.Request, items []map[string]interface{}, clusterIsMusic func(map[string]interface{}) bool, q listSeedsQuery) []map[string]interface{} {
	if q.statusFilter == "system_forbidden" {
		filtered := items[:0]
		for _, item := range items {
			name, _ := item["name"].(string)
			siteName, _ := item["site_name"].(string)
			// §59.638: 豆瓣判据（同 refine）
			douban, _ := item["douban_url"].(string)
			if r2 := h.complianceChecker.CheckWithSiteOpts(r.Context(), name, siteName, CheckOpts(clusterIsMusic(item), douban)); r2 != nil && !r2.Passed {
				item["status"] = "system_forbidden"
				filtered = append(filtered, item)
			}
		}
		items = filtered
	}
	start := (q.page - 1) * q.pageSize
	if start > len(items) {
		items = nil
	} else {
		end := start + q.pageSize
		if end > len(items) {
			end = len(items)
		}
		items = items[start:end]
	}
	h.refinePageCompliance(r.Context(), items, clusterIsMusic, q)
	return items
}

// handleListSeeds §59.558 PR-2 拆分后编排 + §59.600 C2 双轨：
// 解析→observing 短路→快路径判定→快/全路径分派。
func (h *PublishTorrentsHandler) handleListSeeds(w http.ResponseWriter, r *http.Request) {
	q := parseListSeedsQuery(r)

	// §59.38: 观察期视图独立分支短路
	if q.statusFilter == "observing" {
		h.handleListObserving(w, r, q.clientUID, q.savePath, q.search)
		return
	}

	// §59.600 C2 刀1: 可推形态走快路径（SQL 直筛+分页+页级辅助——
	// 22 量级 scoped 4.16s→亚秒目标）；复杂过滤组合（meta JOIN/内存
	// 集合/compliance 全量重筛依赖）走全量路径（正确性优先）。
	if isPushableSeedQuery(q) {
		h.handleListSeedsFast(w, r, q)
		return
	}
	h.handleListSeedsFull(w, r, q)
}

// isPushableSeedQuery §59.600: 快路径判定——参数完备枚举（parseListSeedsQuery
// 九参数对照·防漏筛）：
//
//	statusFilter: 任意（observing 前置短路已排除；system_forbidden 走全量
//	  ——该态需 compliance 全量重筛语义）
//	clientUID / savePath / excludeForbidden / page / pageSize: 任意（谓词可推）
//	search: 空或非 CJK（CJK 跨表扩行+Go 复查有稀疏页风险→全量）
//	readyFilter / publishState / publishTargetSite: 必须空（meta JOIN 选择
//	  语义/内存集合依赖→全量）
func isPushableSeedQuery(q listSeedsQuery) bool {
	if q.readyFilter != "" || q.publishState != "" || q.publishTargetSite != "" {
		return false
	}
	if q.statusFilter == "system_forbidden" {
		return false
	}
	if q.search != "" {
		for _, r := range q.search {
			if unicode.Is(unicode.Han, r) {
				return false
			}
		}
	}
	return true
}

// handleListSeedsFast §59.600 C2 刀1: 快路径——SQL 直筛+分页+页级辅助。
// 语义等价全量路径（等价锚双路对拍锁定）：排序同 updated_at DESC·status
// 谓词只加外层（幸存行语义·旧行不跨桶）。ε 偏差（文档化）：空值行分类
// 走他桶时 total 计入而 items 不计（稳态空行≈0·B2 自愈收敛）。
// coverage/publishedClusters 整体跳过：快路径必 targetSite=""——
// loadSeedCoverage("")=空 map+消费点全在 gated 块（实读核实）。
func (h *PublishTorrentsHandler) handleListSeedsFast(w http.ResponseWriter, r *http.Request, q listSeedsQuery) {
	// 自愈前置共用（B2 语义两路径一致——空值行现场补算落库）
	if n := h.selfHealPending(r.Context(), q); n > 0 {
		h.logger.Info("seed_list self-heal reclassified", zap.Int("rows", n))
	}
	total, err := h.countSeedsFast(r.Context(), q)
	if err != nil {
		h.logger.Warn("seed_list fast count failed, fallback to full path", zap.Error(err))
		h.handleListSeedsFull(w, r, q)
		return
	}
	if total == 0 {
		Success(w, map[string]interface{}{"items": []interface{}{}, "total": 0})
		return
	}
	rows, err := h.loadSeedSnapshotsPage(r.Context(), q)
	if err != nil {
		h.logger.Warn("seed_list fast page load failed, fallback to full path", zap.Error(err))
		h.handleListSeedsFull(w, r, q)
		return
	}
	if len(rows) == 0 {
		// 页超界（SQL OFFSET 越过 total）——与全量路径 items=nil 同形
		Success(w, map[string]interface{}{"items": []interface{}{}, "total": total})
		return
	}
	// 辅助装载页级化：metas/music 原样复用（三元组元组子查询——页行传入
	// 即精确等价·loadSeedMetas 实读核实）；clusterIndex/copyCounts 页模式。
	metas, musicMeta := h.loadSeedMetas(r.Context(), rows)
	sc := &seedListContext{q: q, snapshots: rows, musicMeta: musicMeta}
	sc.idx = h.buildSeedClusterIndexPage(r.Context(), rows, metas)
	sc.copyCountByKey = h.loadClusterCopyCountsPage(r.Context(), rows)
	items, clusterIsMusic := h.buildSeedListItems(r, sc)
	// compliance 页精化（refine 内部守卫与 finalize 原逻辑一致；快路径
	// 无 system_forbidden 形态——isPushableQuery 已排除）
	h.refinePageCompliance(r.Context(), items, clusterIsMusic, q)
	Success(w, map[string]interface{}{"items": items, "total": total})
}

// countSeedsFast §59.600: 快路径 COUNT——与 PAGE 同 WHERE（去重子查询+
// 外层谓词+status 谓词）。scoped 形态走 idx_snapshots_status 复合索引。
func (h *PublishTorrentsHandler) countSeedsFast(ctx context.Context, q listSeedsQuery) (int64, error) {
	db := h.db.WithContext(ctx).
		Table("torrent_snapshots AS s").
		Where("s.id IN (?)", h.seedDedupSubquery(ctx, q)).
		Where("s.is_hidden = ? AND s.progress >= ?", false, 1.0)
	db = seedOuterScope(db, q)
	db = seedFastStatusWhere(db, q)
	var total int64
	if err := db.Count(&total).Error; err != nil {
		return 0, err
	}
	return total, nil
}

// loadSeedSnapshotsPage §59.600: 快路径页行——同 count WHERE +
// updated_at DESC（与全量路径同排序键——排序语义零变更）+ LIMIT/OFFSET。
func (h *PublishTorrentsHandler) loadSeedSnapshotsPage(ctx context.Context, q listSeedsQuery) ([]model.TorrentSnapshot, error) {
	db := h.db.WithContext(ctx).
		Table("torrent_snapshots AS s").
		Select("s.*").
		Where("s.id IN (?)", h.seedDedupSubquery(ctx, q)).
		Where("s.is_hidden = ? AND s.progress >= ?", false, 1.0)
	db = seedOuterScope(db, q)
	db = seedFastStatusWhere(db, q)
	var rows []model.TorrentSnapshot
	if err := db.
		Order("s.updated_at DESC").
		Limit(q.pageSize).
		Offset((q.page - 1) * q.pageSize).
		Find(&rows).Error; err != nil {
		return nil, err
	}
	// §59.26/§59.29: Go 层去重双保险 + 保序（与全量路径同型）
	return util.DedupByKey(rows, func(s model.TorrentSnapshot) string {
		if s.Name != "" {
			return fmt.Sprintf("%d|%s", s.ClientUID, s.SavePath) + "|" + s.Name
		}
		return s.Hash
	}), nil
}

// handleListSeedsFull §59.600: 全量路径（§59.558 编排原样——抽出为可直调
// 形态供等价锚双路对拍与快路径错误回退）。
func (h *PublishTorrentsHandler) handleListSeedsFull(w http.ResponseWriter, r *http.Request, q listSeedsQuery) {
	sc := &seedListContext{q: q}

	// §59.598（classify 物化·直筛根修）: 自愈通道——待算行（新建/漏网
	// 钩子/名称变更）现场补算落库（B2）。22 量级（24606 行/路径）下此查询
	// 有 status 索引（空态行数极少·首次自愈后清零）。限 client/path 域内
	// 避免全表扫。
	if n := h.selfHealPending(r.Context(), q); n > 0 {
		h.logger.Info("seed_list self-heal reclassified", zap.Int("rows", n))
	}

	sc.publishedClusters = h.loadPublishedClusterSet(r.Context(), q.publishTargetSite)
	sc.snapshots = h.loadSeedSnapshots(r.Context(), q)
	if len(sc.snapshots) == 0 {
		Success(w, map[string]interface{}{"items": []interface{}{}, "total": 0})
		return
	}
	metas, musicMeta := h.loadSeedMetas(r.Context(), sc.snapshots)
	sc.musicMeta = musicMeta
	sc.idx = h.buildSeedClusterIndex(r.Context(), q, metas)
	sc.coverage = h.loadSeedCoverage(r.Context(), sc.idx, q.publishTargetSite)
	sc.copyCountByKey = h.loadClusterCopyCounts(r.Context(), q)

	items, clusterIsMusic := h.buildSeedListItems(r, sc)
	total := int64(len(items))
	items = h.finalizeSeedList(r, items, clusterIsMusic, q)

	Success(w, map[string]interface{}{
		"items": items,
		"total": total,
	})
}

// selfHealRowLimit §59.599 刀2: 单轮补算上限（残量 trickle 尺寸——原 5000
// 在 bulk 空值时=请求内重算风暴·22 复验 120s 超时实锤）。
const selfHealRowLimit = 200

// selfHealGateThreshold §59.599 刀2: 余量闸门——同域空值 > 阈值时跳过请求
// 内自愈（bulk 归 backfill 责任域·防「backfill 死亡→请求内风暴重演」的
// 纵深；闸门 Info 日志指向 backfill 日志排障）。
const selfHealGateThreshold = 1000

// selfHealPending §59.598 B2 + §59.599 刀2: 域内待算行（status=”）补算——
// O3 覆盖 syncer 新建行（跨包·不走钩子）+ 漏网钩子 + name 变更。幂等（算
// 完写回后下次查询零命中）。闸门+上限双控：同域空值 >1000 跳过（backfill
// 全权批量·请求路径零写风暴）；≤1000 时单轮 ≤200 行（trickle 尺寸）。
func (h *PublishTorrentsHandler) selfHealPending(ctx context.Context, q listSeedsQuery) int {
	// 闸门前置 count（走 idx_snapshots_status 复合索引·§59.599 刀3 交付）
	gate := h.db.WithContext(ctx).Model(&model.TorrentSnapshot{}).
		Where("status = '' AND is_hidden = ?", false)
	if q.clientUID != 0 {
		gate = gate.Where("client_uid = ?", q.clientUID)
	}
	if q.savePath != "" {
		gate = gate.Where("save_path = ?", q.savePath)
	}
	var emptyCount int64
	if err := gate.Count(&emptyCount).Error; err != nil {
		h.logger.Warn("self-heal gate count failed", zap.Error(err))
		return 0
	}
	if emptyCount == 0 {
		return 0
	}
	if emptyCount > selfHealGateThreshold {
		h.logger.Info("self-heal skipped: bulk pending rows belong to backfill",
			zap.Int64("empty", emptyCount))
		return 0
	}
	heal := h.db.WithContext(ctx).Model(&model.TorrentSnapshot{}).
		Where("status = '' AND is_hidden = ?", false)
	if q.clientUID != 0 {
		heal = heal.Where("client_uid = ?", q.clientUID)
	}
	if q.savePath != "" {
		heal = heal.Where("save_path = ?", q.savePath)
	}
	var rows []model.TorrentSnapshot
	if err := heal.Limit(selfHealRowLimit).Find(&rows).Error; err != nil || len(rows) == 0 {
		return 0
	}
	// 限时禁转到期行（⑧ 轻校验）：status=forbidden 且 no_transfer_until
	// 已过期→一并重算（查询时发现过期→顺手重算写回——B2 自愈）·上限同
	// selfHealRowLimit（对称防风暴）
	var expired []model.TorrentSnapshot
	if err := h.db.WithContext(ctx).Model(&model.TorrentSnapshot{}).
		Where("status = 'forbidden' AND no_transfer_until IS NOT NULL AND no_transfer_until < ?",
			time.Now()).
		Limit(selfHealRowLimit).Find(&expired).Error; err != nil {
		h.logger.Warn("self-heal expired load failed", zap.Error(err))
	}
	rows = append(rows, expired...)
	if err := h.reclassifyRows(ctx, rows); err != nil {
		h.logger.Warn("seed_list self-heal failed", zap.Error(err))
		return 0
	}
	return len(rows)
}

// CheckOpts §59.638: compliance 检查项构造（音乐+豆瓣判据）。
func CheckOpts(isMusic bool, doubanURL string) compliance.CheckOptions {
	return compliance.CheckOptions{
		IsMusic:   isMusic,
		HasDouban: doubanURL != "",
	}
}
