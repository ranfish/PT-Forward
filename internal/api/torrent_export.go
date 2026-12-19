package api

// §59.710: 种子导出——三维单线映射「下载器→路径→站点→种子」。
// 全实时链〔GetAllTorrents RPC→内存过滤——零快照依赖〕；导出引擎：
// qB 混合双级〔文件直读+announce 前缀回填→API fallback〕+ TR 文件直读
// + 归属站重拉兜底；逐颗独立——双败跳过+报告明细。异步任务化〔统一
// zip——一次导出整个目录〕。UI 挂 /downloaders 详情页。

import (
	"archive/zip"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/ranfish/pt-forward/internal/client"
	"github.com/ranfish/pt-forward/internal/model"
	"github.com/ranfish/pt-forward/internal/reseed"
	"go.uber.org/zap"
	"gorm.io/gorm"
)

// torrentExportProvider §59.710: 导出服务的依赖接口〔注入惯例——同
// router :304 siteProvider 形态〕。
type torrentExportProvider interface {
	GetAdapter(ctx context.Context, domain string) (model.SiteAdapter, error)
	GetSiteConfig(ctx context.Context, domain string) (*model.SiteConfig, error)
}

// TorrentExporter §59.710: 导出引擎+级联聚合+任务管理。
type TorrentExporter struct {
	db         *gorm.DB
	clientMgr  *client.Manager
	trackerRes *reseed.TrackerSiteResolver
	siteProv   torrentExportProvider
	logger     *zap.Logger
	mu         sync.Mutex // 任务创建互斥
}

// NewTorrentExporter 构造。
func NewTorrentExporter(db *gorm.DB, clientMgr *client.Manager,
	trackerRes *reseed.TrackerSiteResolver, siteProv torrentExportProvider, logger *zap.Logger) *TorrentExporter {
	return &TorrentExporter{db: db, clientMgr: clientMgr, trackerRes: trackerRes, siteProv: siteProv, logger: logger}
}

// SetTrackerResolver 热更注入〔router 启动后 BuildIndex 完成时〕。
func (e *TorrentExporter) SetTrackerResolver(r *reseed.TrackerSiteResolver) { e.trackerRes = r }

// SetSiteProvider §59.710: siteProvider 后注入〔SetSiteProvider 注入链同款〕。
func (e *TorrentExporter) SetSiteProvider(p torrentExportProvider) { e.siteProv = p }

// resolveSiteName TrackerURL→站名〔TrackerMatcher 统一单点〕。
func (e *TorrentExporter) resolveSiteName(trackerURL string) string {
	if e.trackerRes == nil || trackerURL == "" {
		return ""
	}
	return e.trackerRes.Resolve(trackerURL)
}

// ===== 级联聚合 =====

// unknownSite 未知站归类〔TrackerMatcher 未解析的 tracker——级联/过滤/zip 三处共用〕。
const unknownSite = "未知站"

// filterTorrents 三维过滤公共函数〔SearchSeeds/runExportTask 复用——单一实现防漂移〕。
// savePath/siteName 空=该维不约束；siteName=unknownSite 匹配未解析种子。
func (e *TorrentExporter) filterTorrents(torrents []*model.TorrentInfo, savePath, siteName string) []*model.TorrentInfo {
	filtered := make([]*model.TorrentInfo, 0, len(torrents))
	for _, t := range torrents {
		if savePath != "" && t.SavePath != savePath {
			continue
		}
		if siteName != "" {
			s := e.resolveSiteName(t.TrackerURL)
			// De Morgan 展开〔QF1001〕：不匹配 且 非（未知站过滤+未解析种子）
			if s != siteName && (siteName != unknownSite || s != "") {
				continue
			}
		}
		filtered = append(filtered, t)
	}
	return filtered
}

// exportPathSite 级联聚合节点。
type exportPathSite struct {
	Path  string             `json:"path"`
	Sites []exportSiteCount  `json:"sites"`
	Total int                `json:"total"`
}

// exportSiteCount 站点+计数。
type exportSiteCount struct {
	Site  string `json:"site"`
	Count int    `json:"count"`
}

// CascadeOptions §59.710: 级联聚合〔一次 RPC→内存聚合——方案 a 轻量〕。
// 返回该下载器的全量路径→站点→计数树。
func (e *TorrentExporter) CascadeOptions(ctx context.Context, clientUID uint) ([]exportPathSite, int, error) {
	cl, err := e.clientMgr.Get(clientUID)
	if err != nil {
		return nil, 0, fmt.Errorf("下载器获取失败: %w", err)
	}
	torrents, err := cl.GetAllTorrents(ctx)
	if err != nil {
		return nil, 0, fmt.Errorf("种子列表获取失败: %w", err)
	}
	// 聚合: path → site → count〔嵌套 map——单遍 O(n)〕
	pathSiteCounts := map[string]map[string]int{}
	pathTotals := map[string]int{}
	for _, t := range torrents {
		site := e.resolveSiteName(t.TrackerURL)
		if site == "" {
			site = unknownSite
		}
		sc, ok := pathSiteCounts[t.SavePath]
		if !ok {
			sc = map[string]int{}
			pathSiteCounts[t.SavePath] = sc
		}
		sc[site]++
		pathTotals[t.SavePath]++
	}
	// 构建树〔路径字典序·站点按计数降序〕
	paths := make([]string, 0, len(pathTotals))
	for p := range pathTotals {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	result := make([]exportPathSite, 0, len(paths))
	for _, p := range paths {
		siteSet := pathSiteCounts[p]
		siteNames := make([]string, 0, len(siteSet))
		for s := range siteSet {
			siteNames = append(siteNames, s)
		}
		sort.Slice(siteNames, func(i, j int) bool {
			return siteSet[siteNames[i]] > siteSet[siteNames[j]]
		})
		sites := make([]exportSiteCount, 0, len(siteNames))
		for _, s := range siteNames {
			sites = append(sites, exportSiteCount{Site: s, Count: siteSet[s]})
		}
		result = append(result, exportPathSite{Path: p, Sites: sites, Total: pathTotals[p]})
	}
	return result, len(torrents), nil
}

// ===== 搜索 =====

// exportSeedItem 搜索匹配项〔hash/name 二维——用户裁定〕。
type exportSeedItem struct {
	Hash string `json:"hash"`
	Name string `json:"name"`
}

// SearchSeeds §59.710: 三维+模糊搜索〔实时 RPC→内存过滤〕。
// 返回匹配列表+该维度的种子总数〔计数反馈〕。
func (e *TorrentExporter) SearchSeeds(ctx context.Context, clientUID uint, savePath, siteName, search string) ([]exportSeedItem, int, error) {
	cl, err := e.clientMgr.Get(clientUID)
	if err != nil {
		return nil, 0, fmt.Errorf("下载器获取失败: %w", err)
	}
	torrents, err := cl.GetAllTorrents(ctx)
	if err != nil {
		return nil, 0, fmt.Errorf("种子列表获取失败: %w", err)
	}
	// 三维过滤〔公共函数〕
	filtered := e.filterTorrents(torrents, savePath, siteName)
	total := len(filtered)
	// 模糊搜索〔hash/name 二维 Contains——用户裁定 12·实时内存过滤零 LIKE 注入风险〕
	search = strings.TrimSpace(strings.ToLower(search))
	result := make([]exportSeedItem, 0, len(filtered))
	for _, t := range filtered {
		if search != "" &&
			!strings.Contains(strings.ToLower(t.Name), search) &&
			!strings.Contains(strings.ToLower(t.Hash), search) {
			continue
		}
		result = append(result, exportSeedItem{Hash: t.Hash, Name: t.Name})
	}
	return result, total, nil
}

// ===== 异步任务 =====

// ExportTaskStatus 任务状态机。
const (
	taskPending   = "pending"
	taskRunning   = "running"
	taskCompleted = "completed"
	taskFailed    = "failed"
)

// StartExportTask §59.710: 创建异步任务→后台 goroutine 执行。
// hashes 为空 = 维度全选〔服务端按三维重查——防 UI 数据过期〕。
func (e *TorrentExporter) StartExportTask(ctx context.Context, clientUID uint, savePath, siteName string, hashes []string) (uint, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	task := &model.TorrentExportTask{
		ClientUID: clientUID,
		SavePath:  savePath,
		SiteName:  siteName,
		Status:    taskPending,
	}
	if len(hashes) > 0 {
		b, _ := json.Marshal(hashes)
		task.HashesJSON = string(b)
	}
	if err := e.db.WithContext(ctx).Create(task).Error; err != nil {
		return 0, fmt.Errorf("任务创建失败: %w", err)
	}
	taskID := task.ID
	// 后台 goroutine〔独立 ctx——脱离请求生命周期〕
	go e.runExportTask(taskID, clientUID, savePath, siteName, hashes)
	return taskID, nil
}

// runExportTask 异步执行主体。
func (e *TorrentExporter) runExportTask(taskID uint, clientUID uint, savePath, siteName string, hashes []string) {
	bgCtx := context.Background()
	// 更新状态
	e.db.Model(&model.TorrentExportTask{}).Where("id = ?", taskID).
		Updates(map[string]interface{}{"status": taskRunning, "updated_at": time.Now()})

	failMsg := func(msg string) {
		e.db.Model(&model.TorrentExportTask{}).Where("id = ?", taskID).
			Updates(map[string]interface{}{"status": taskFailed, "error_message": msg, "updated_at": time.Now()})
	}

	// 种子集获取
	cl, err := e.clientMgr.Get(clientUID)
	if err != nil {
		failMsg(fmt.Sprintf("下载器获取失败: %v", err))
		return
	}
	torrents, err := cl.GetAllTorrents(bgCtx)
	if err != nil {
		failMsg(fmt.Sprintf("种子列表获取失败: %v", err))
		return
	}
	// 三维+hash 子集过滤〔公共函数+hash 交集〕
	hashSet := map[string]bool{}
	for _, h := range hashes {
		hashSet[h] = true
	}
	seeds := e.filterTorrents(torrents, savePath, siteName)
	if len(hashSet) > 0 {
		subset := make([]*model.TorrentInfo, 0, len(seeds))
		for _, t := range seeds {
			if hashSet[t.Hash] {
				subset = append(subset, t)
			}
		}
		seeds = subset
	}

	// 逐颗导出〔流式边导边写 zip——O(1) 内存·大库 GB 级全量导出防 OOM〕
	total := len(seeds)
	e.db.Model(&model.TorrentExportTask{}).Where("id = ?", taskID).
		Update("total", total)

	zipDir := "data/exports"
	_ = os.MkdirAll(zipDir, 0o750)
	zipPath := filepath.Join(zipDir, strconv.FormatUint(uint64(taskID), 10)+".zip")
	zf, err := os.Create(zipPath) //nolint:gosec // zipPath 服务端构造（data/exports/{taskID}.zip·零用户输入）
	if err != nil {
		failMsg(fmt.Sprintf("zip 创建失败: %v", err))
		return
	}
	zw := zip.NewWriter(zf)
	// 资源兜底关闭〔正常路径显式 Close+err 检查——defer 只兜异常分支；
	// 形态=errcheck 惯例 defer func() { _ = ... }()〕
	defer func() { _ = zf.Close() }()
	defer func() { _ = zw.Close() }()

	exported, refetched, skipped := 0, 0, 0
	reportRows := make([]model.ExportReportRow, 0, total)
	// §59.752/V-1911-02: 同站重名计数〔重名 entry 追加短 hash〕。
	seenNames := map[string]int{}

	for i, seed := range seeds {
		data, source, errStr := e.exportSingle(bgCtx, clientUID, seed)
		reportRows = append(reportRows, model.ExportReportRow{
			Hash: seed.Hash, Name: seed.Name, SavePath: seed.SavePath,
			Site: e.resolveSiteName(seed.TrackerURL),
			Source: source, Error: errStr,
		})
		switch source {
		case "exported":
			exported++
		case "site_refetch":
			refetched++
		default:
			skipped++
		}
		if data != nil {
			if werr := e.writeZipEntry(zw, seed, data, seenNames); werr != nil {
				failMsg(fmt.Sprintf("zip 写入失败（第 %d/%d 颗 %s）: %v", i+1, total, seed.Hash, werr))
				return
			}
		}
		// 进度节流: 每 10 颗或最后一颗
		if (i+1)%10 == 0 || i+1 == total {
			e.db.Model(&model.TorrentExportTask{}).Where("id = ?", taskID).
				Updates(map[string]interface{}{
					"exported": exported, "refetched": refetched, "skipped": skipped,
					"updated_at": time.Now(),
				})
		}
	}

	// zip 收尾〔Close 刷中央目录——错误显性化〕
	if err := zw.Close(); err != nil {
		failMsg(fmt.Sprintf("zip 关闭失败: %v", err))
		return
	}
	if err := zf.Close(); err != nil {
		failMsg(fmt.Sprintf("zip 文件关闭失败: %v", err))
		return
	}
	if exported+refetched == 0 {
		// 零成功——产物无意义〔空 zip 移除·zip_path 置空〕
		_ = os.Remove(zipPath)
		zipPath = ""
	}

	// 报告落库+终态
	reportJSON, _ := json.Marshal(reportRows)
	e.db.Model(&model.TorrentExportTask{}).Where("id = ?", taskID).
		Updates(map[string]interface{}{
			"status": taskCompleted, "report_json": string(reportJSON),
			"zip_path": zipPath, "exported": exported, "refetched": refetched, "skipped": skipped,
			"updated_at": time.Now(),
		})
	e.logger.Info("导出任务完成",
		zap.Uint("task_id", taskID), zap.Int("total", total),
		zap.Int("exported", exported), zap.Int("refetched", refetched), zap.Int("skipped", skipped))
}

// exportSingle §59.710: 单颗导出〔能力接口优先→普通接口→L2 归属站重拉→跳过〕。
// §59.752/V-1911-01: 失败原因分层串接〔原固定文案丢真实子因——排障
// 无从下手〕。脱敏口径：URL/接口名可留〔不含凭证〕。
func (e *TorrentExporter) exportSingle(ctx context.Context, clientUID uint, seed *model.TorrentInfo) ([]byte, string, string) {
	// 超时控制
	ctx2, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	errParts := []string{}

	cl, err := e.clientMgr.Get(clientUID)
	if err == nil && cl != nil {
		// 能力接口优先〔qB 混合双级〕
		if te, ok := cl.(model.TorrentExporter); ok {
			data, expErr := te.ExportTorrentWithTracker(ctx2, seed.Hash, seed.TrackerURL, seed.TrackersCount)
			if expErr == nil && len(data) > 0 {
				return data, "exported", ""
			}
			if expErr != nil {
				errParts = append(errParts, "L1 能力接口: "+expErr.Error())
			}
		} else {
			// 普通接口〔TR 文件直读等〕
			data, expErr := cl.ExportTorrent(ctx2, seed.Hash)
			if expErr == nil && len(data) > 0 {
				return data, "exported", ""
			}
			if expErr != nil {
				errParts = append(errParts, "L1 普通接口: "+expErr.Error())
			}
		}
	} else {
		errParts = append(errParts, fmt.Sprintf("L1 客户端不可用: %v", err))
	}

	// L2: 归属站重拉〔adapter DownloadTorrent+seeding tid——无 tid 诚实失败〕
	siteName := e.resolveSiteName(seed.TrackerURL)
	if siteName != "" && e.siteProv != nil {
		var rec struct{ TorrentID string }
		e.db.WithContext(ctx2).
			Table("seeding_torrent_records").
			Where("info_hash = ? AND site_name = ?", seed.Hash, siteName).
			Select("torrent_id").Limit(1).Scan(&rec)
		if rec.TorrentID != "" {
			// 站名→domain〔TrackerMatcher.Resolve 产出站名·provider 接口收 domain〕
			var siteDomain string
			e.db.WithContext(ctx2).Model(&model.Site{}).
				Where("name = ?", siteName).Select("domain").Limit(1).Scan(&siteDomain)
			if siteDomain != "" {
				if sc, scErr := e.siteProv.GetSiteConfig(ctx2, siteDomain); scErr == nil && sc != nil {
					if ad, adErr := e.siteProv.GetAdapter(ctx2, siteDomain); adErr == nil && ad != nil {
						data, dlErr := ad.DownloadTorrent(ctx2, sc, rec.TorrentID)
						if dlErr == nil && len(data) > 0 {
							return data, "site_refetch", ""
						}
						if dlErr != nil {
							errParts = append(errParts, "L2 站点重拉: "+dlErr.Error())
						}
					} else {
						errParts = append(errParts, fmt.Sprintf("L2 adapter 不可用: %v", adErr))
					}
				} else {
					errParts = append(errParts, fmt.Sprintf("L2 site config 不可用: %v", scErr))
				}
			} else {
				errParts = append(errParts, "L2 站名→domain 解析失败: "+siteName)
			}
		} else {
			errParts = append(errParts, "L2 无 seeding tid 记录")
		}
	} else {
		errParts = append(errParts, "L2 无归属站或 provider 不可用")
	}
	return nil, "skipped", strings.Join(errParts, "; ")
}

// ===== zip 打包 =====

// sanitizeFileRe 包级编译一次〔性能——大库逐颗调用〕。
var sanitizeFileRe = regexp.MustCompile(`[/\\:*?"<>|]`)

// sanitizeFileName 种子名→zip 安全文件名〔/ 等非法路径符→_〕。
func sanitizeFileName(name string) string {
	return sanitizeFileRe.ReplaceAllString(name, "_")
}

// writeZipEntry §59.710: 单条 zip entry 流式写入〔按站点分目录——
// {site}/{种子名}.torrent〕。§59.752/V-1911-02: 同站重名不再覆盖
// 〔注释原称覆盖但 zip 语义是并存两个 entry〕——重名追加短 hash
// 后缀〔name [abcd1234].torrent〕保逐颗独立。
func (e *TorrentExporter) writeZipEntry(zw *zip.Writer, seed *model.TorrentInfo, data []byte, seenNames map[string]int) error {
	site := e.resolveSiteName(seed.TrackerURL)
	if site == "" {
		site = unknownSite
	}
	name := sanitizeFileName(seed.Name)
	if name == "" {
		name = seed.Hash
	}
	// V-1911-02: 重名去重〔同站计数>0 追加短 hash〕。
	// §59.752 观察项: hash 长度守卫（<8 用完整 hash——防异常短/空 panic）。
	key := site + "/" + name
	seenNames[key]++
	if n := seenNames[key]; n > 1 {
		suffix := seed.Hash
		if len(suffix) >= 8 {
			suffix = suffix[:8]
		}
		name = fmt.Sprintf("%s [%s]", name, suffix)
	}
	entry := site + "/" + name + ".torrent"
	fw, err := zw.Create(entry)
	if err != nil {
		return err
	}
	_, err = fw.Write(data)
	return err
}

// ===== 任务查询 =====

// RecoverOrphans §59.710 启动孤儿恢复——进程重启后 pending/running 态
// 任务的 goroutine 已死永不终态——重置 failed 显性呈现〔§59.182 孤儿
// 恢复线同型：恢复=显性化而非静默残留〕。
func (e *TorrentExporter) RecoverOrphans() {
	res := e.db.Model(&model.TorrentExportTask{}).
		Where("status IN ?", []string{taskPending, taskRunning}).
		Updates(map[string]interface{}{
			"status":        taskFailed,
			"error_message": "服务重启中断（孤儿任务恢复）",
			"updated_at":    time.Now(),
		})
	if res.Error != nil {
		e.logger.Warn("导出任务孤儿恢复失败", zap.Error(res.Error))
		return
	}
	if res.RowsAffected > 0 {
		e.logger.Info("导出任务孤儿恢复", zap.Int64("reset", res.RowsAffected))
	}
}

// ListTasks 任务列表〔按下载器过滤〕。
func (e *TorrentExporter) ListTasks(ctx context.Context, clientUID uint) ([]model.TorrentExportTask, error) {
	q := e.db.WithContext(ctx).Order("id DESC").Limit(50)
	if clientUID > 0 {
		q = q.Where("client_uid = ?", clientUID)
	}
	var tasks []model.TorrentExportTask
	if err := q.Find(&tasks).Error; err != nil {
		return nil, err
	}
	return tasks, nil
}

// GetTask 单任务详情。
func (e *TorrentExporter) GetTask(ctx context.Context, taskID uint) (*model.TorrentExportTask, error) {
	var task model.TorrentExportTask
	if err := e.db.WithContext(ctx).First(&task, taskID).Error; err != nil {
		return nil, err
	}
	return &task, nil
}

// DeleteTask 删除任务+产物文件。
func (e *TorrentExporter) DeleteTask(ctx context.Context, taskID uint) error {
	var task model.TorrentExportTask
	if err := e.db.WithContext(ctx).First(&task, taskID).Error; err != nil {
		return err
	}
	// §59.752/V-1911-03: 运行中任务拒绝删除（goroutine 仍在写 zip——
	// 删除留无主文件+DB 行消失后写路径失控）。
	if task.Status == taskPending || task.Status == taskRunning {
		return &model.AppError{Code: 40001, Message: "任务运行中不可删除（等待完成或失败后删除）"}
	}
	if task.ZipPath != "" {
		_ = os.Remove(task.ZipPath)
	}
	return e.db.WithContext(ctx).Delete(&model.TorrentExportTask{}, taskID).Error
}

// ===== 产物下载 =====

// OpenZip §59.710: 产物文件流式打开〔零全量读内存——大库 GB 级 zip
// OOM 防线·io.Copy 流式下发〕。
func (e *TorrentExporter) OpenZip(taskID uint) (*os.File, int64, string, error) {
	var task model.TorrentExportTask
	if err := e.db.First(&task, taskID).Error; err != nil {
		return nil, 0, "", err
	}
	if task.Status != taskCompleted || task.ZipPath == "" {
		return nil, 0, "", fmt.Errorf("任务未完成或无产物")
	}
	f, err := os.Open(task.ZipPath) //nolint:gosec // ZipPath 服务端写入（零用户输入）
	if err != nil {
		return nil, 0, "", err
	}
	fi, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return nil, 0, "", err
	}
	filename := fmt.Sprintf("torrents-export-%d.zip", taskID)
	return f, fi.Size(), filename, nil
}

// bytes.Buffer 占位消除〔zip 写文件直写〕。
