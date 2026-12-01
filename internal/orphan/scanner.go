package orphan

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/ranfish/pt-forward/internal/model"
	"go.uber.org/zap"
	"gorm.io/gorm"
)

type Scanner struct {
	provider     model.DownloaderProvider
	db           *gorm.DB
	logger       *zap.Logger
	ignoredMu    sync.RWMutex // §59.618（审计 32 F-02·用户裁决并入）：ignoredPaths 专用锁（不与 OrphanHandler.mu 混用·无嵌套）
	ignoredPaths map[string]bool
	scanConfigs  []model.OrphanScanConfig
}

func NewScanner(provider model.DownloaderProvider, db *gorm.DB, logger *zap.Logger) *Scanner {
	return &Scanner{provider: provider, db: db, logger: logger.With(zap.String("component", "orphan"))}
}

// SetIgnoredPaths §59.618: 写侧持 ignoredMu.Lock 构造局部 map 整体替换——
// 不得原地改已发布 map（并发 scan 读快照引用时原地写=写/读竞态；并发
// SetIgnoredPaths 逐 key 原地写=写/写竞态可致 runtime fatal）。
func (s *Scanner) SetIgnoredPaths(paths []string) {
	m := make(map[string]bool, len(paths))
	for _, p := range paths {
		m[filepath.Clean(p)] = true
	}
	s.ignoredMu.Lock()
	s.ignoredPaths = m // 整体替换发布
	s.ignoredMu.Unlock()
}

func (s *Scanner) loadScanConfigs() {
	s.scanConfigs = nil
	if s.db == nil {
		return
	}
	s.db.Where("enabled = ?", true).Find(&s.scanConfigs)
}

// ScanResult §59.314: Orphans + SkippedPaths（客户端不可达被跳过的路径清单——
// 可观测化：曾静默 count:0 致用户误判"无孤儿"实为全路径跳过，28 案 14 路径
// 因 tr 18k 种 RPC 超时全 skip）。
type ScanResult struct {
	Orphans      []Entry
	SkippedPaths []string
}

func (s *Scanner) Scan(ctx context.Context) ([]Entry, error) {
	res, err := s.scan(ctx)
	if err != nil {
		return nil, err
	}
	return res.Orphans, nil
}

// ScanWithSkip §59.314: 完整形态（孤儿 + 跳过路径）——handler 消费。
func (s *Scanner) ScanWithSkip(ctx context.Context) (*ScanResult, error) {
	return s.scan(ctx)
}

func (s *Scanner) scan(ctx context.Context) (*ScanResult, error) {
	if s.provider == nil {
		return &ScanResult{}, nil
	}

	s.loadScanConfigs()

	if len(s.scanConfigs) == 0 {
		return &ScanResult{}, nil
	}

	// 只查询配置的下载器（不遍历全部下载器）
	allSavePaths := make(map[string]bool)
	clientByPath := make(map[uint]map[string][]string) // clientUID → savePath → torrent names
	queriedClients := make(map[uint]bool)
	for _, cfg := range s.scanConfigs {
		queriedClients[cfg.ClientUID] = true
	}
	for clientUID := range queriedClients {
		if ctx.Err() != nil {
			break
		}
		client, err := s.provider.Get(clientUID)
		if err != nil {
			continue
		}
		md, err := client.GetMainData(ctx)
		if err != nil || md == nil {
			s.logger.Debug("orphan scan: get maindata failed",
				zap.Uint("client", clientUID), zap.Error(err))
			continue
		}
		byPath := make(map[string][]string)
		for _, t := range md.Torrents {
			if t.SavePath == "" {
				continue
			}
			sp := filepath.Clean(t.SavePath)
			allSavePaths[sp] = true
			byPath[sp] = append(byPath[sp], t.Name)
		}
		clientByPath[clientUID] = byPath
	}

	// 第二遍：只扫描配置的路径，用配置 client 的种子构建 claimed
	var allOrphans []Entry
	var skippedPaths []string
	for _, cfg := range s.scanConfigs {
		sp := filepath.Clean(cfg.ScanPath)

		byPath, ok := clientByPath[cfg.ClientUID]
		if !ok {
			s.logger.Warn("orphan scan: configured client unreachable, skipping path",
				zap.String("path", sp),
				zap.Uint("client", cfg.ClientUID))
			skippedPaths = append(skippedPaths, sp)
			continue
		}

		// 从配置 client 的种子中，筛出 save_path == sp 的种子名
		claimedNames := make(map[string]bool)
		for _, name := range byPath[sp] {
			claimedNames[name] = true
		}

		before := len(allOrphans)
		orphans := s.scanDirectory(sp, claimedNames, []uint{cfg.ClientUID}, allSavePaths)
		allOrphans = append(allOrphans, orphans...)
		_ = before

		s.logger.Debug("orphan scan: configured path scanned",
			zap.String("path", sp),
			zap.Uint("client", cfg.ClientUID),
			zap.Int("claimed", len(claimedNames)),
			zap.Int("orphans", len(orphans)))
	}

	s.logger.Info("orphan scan completed",
		zap.Int("orphans", len(allOrphans)),
		zap.Int("configured_paths", len(s.scanConfigs)),
		zap.Int("skipped_paths", len(skippedPaths)))

	// §59.359: 跨目录做种标记——读记录表（恢复链 infohash 仲裁持久化）
	// + 清理失效记录
	s.markCrossSeeded(allOrphans, clientByPath)

	return &ScanResult{Orphans: allOrphans, SkippedPaths: skippedPaths}, nil
}

// markCrossSeeded §59.359: 孤儿列表接记录表标记——(orphan_path,
// client_uid ∈ ClientUIDs) 命中的 Entry 标 CrossSeeded + SeededPaths
// （做种路径供用户核对防同名巧合误导）。顺带清理失效记录：成功参与
// 本次扫描的 client（拿到 maindata）中，orphan_path 已不在孤儿列表
// （数据已删）→ 删记录防膨胀。查询失败时跳过清理（避免孤儿列表不完整
// 场景误删有效记录）。
func (s *Scanner) markCrossSeeded(orphans []Entry, scannedClients map[uint]map[string][]string) {
	if s.db == nil || len(scannedClients) == 0 {
		return
	}

	scannedUIDs := make([]uint, 0, len(scannedClients))
	for uid := range scannedClients {
		scannedUIDs = append(scannedUIDs, uid)
	}

	paths := make([]string, 0, len(orphans))
	for i := range orphans {
		paths = append(paths, orphans[i].Path)
	}

	if len(paths) > 0 {
		var records []model.OrphanCrossSeedRecord
		if err := s.db.Where("orphan_path IN ?", paths).Find(&records).Error; err != nil {
			s.logger.Debug("orphan scan: cross-seed records query failed", zap.Error(err))
			return
		}
		byPath := make(map[string][]model.OrphanCrossSeedRecord)
		for _, rec := range records {
			byPath[rec.OrphanPath] = append(byPath[rec.OrphanPath], rec)
		}
		for i := range orphans {
			for _, rec := range byPath[orphans[i].Path] {
				if containsUint(orphans[i].ClientUIDs, rec.ClientUID) {
					orphans[i].CrossSeeded = true
					orphans[i].SeededPaths = append(orphans[i].SeededPaths, rec.SeededPath)
				}
			}
		}
		// 清理：参与扫描的 client 中 orphan_path 已不在当前孤儿列表
		if err := s.db.Where("client_uid IN ? AND orphan_path NOT IN ?", scannedUIDs, paths).
			Delete(&model.OrphanCrossSeedRecord{}).Error; err != nil {
			s.logger.Debug("orphan scan: stale cross-seed records cleanup failed", zap.Error(err))
		}
	} else {
		// 无孤儿=该 client 名下记录全部失效（数据已删光）
		if err := s.db.Where("client_uid IN ?", scannedUIDs).
			Delete(&model.OrphanCrossSeedRecord{}).Error; err != nil {
			s.logger.Debug("orphan scan: stale cross-seed records cleanup failed", zap.Error(err))
		}
	}
}

func containsUint(list []uint, v uint) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

var skipSuffixes = []string{".!qb", ".parts", ".tmp"}
var skipNames = map[string]bool{
	".DS_Store":   true,
	"Thumbs.db":   true,
	"desktop.ini": true,
	".thumbnails": true,
	"__pycache__": true,
}

func shouldSkip(name string) bool {
	if strings.HasPrefix(name, ".") && name != "." && name != ".." {
		return true
	}
	if skipNames[name] {
		return true
	}
	lower := strings.ToLower(name)
	for _, suffix := range skipSuffixes {
		if strings.HasSuffix(lower, suffix) {
			return true
		}
	}
	return false
}

func isClaimedFuzzy(dirName string, claimed map[string]bool) bool {
	stripped := stripChineseBracketPrefix(dirName)
	if stripped != dirName && claimed[stripped] {
		return true
	}
	for cname := range claimed {
		if cname == dirName {
			return true
		}
		if stripChineseBracketPrefix(cname) == stripped && stripped != "" {
			return true
		}
	}
	return false
}

func stripChineseBracketPrefix(s string) string {
	if len(s) == 0 {
		return s
	}
	r := []rune(s)
	if len(r) >= 2 && (r[0] == '[' || r[0] == '【') {
		close := ']'
		if r[0] == '【' {
			close = '】'
		}
		for i := 1; i < len(r); i++ {
			if r[i] == close {
				rest := strings.TrimLeft(string(r[i+1:]), ". ")
				return rest
			}
		}
	}
	return s
}

func (s *Scanner) scanDirectory(savePath string, claimed map[string]bool, clientUIDs []uint, allSavePaths map[string]bool) []Entry {
	// §59.618（审计 32 F-02）：锁内快照 ignoredPaths 引用后解锁——循环内只
	// 读不可变局部 map（写侧整体替换发布·快照引用永不被原地改写）。
	s.ignoredMu.RLock()
	ignored := s.ignoredPaths
	s.ignoredMu.RUnlock()
	entries, err := os.ReadDir(savePath)
	if err != nil {
		s.logger.Debug("orphan scan: cannot read directory",
			zap.String("path", savePath), zap.Error(err))
		return nil
	}

	var orphans []Entry
	now := time.Now()

	for _, entry := range entries {
		name := entry.Name()

		if shouldSkip(name) {
			continue
		}

		if claimed[name] || isClaimedFuzzy(name, claimed) {
			continue
		}

		fullPath := filepath.Join(savePath, name)
		if entry.IsDir() && allSavePaths[fullPath] {
			continue
		}
		if ignored != nil && ignored[fullPath] {
			continue
		}
		size := int64(0)
		if entry.IsDir() {
			size = dirSize(fullPath)
		} else {
			if info, err := entry.Info(); err == nil {
				size = info.Size()
			}
		}

		orphans = append(orphans, Entry{
			Path:       fullPath,
			Name:       name,
			Size:       size,
			IsDir:      entry.IsDir(),
			ClientUIDs: clientUIDs,
			SavePath:   savePath,
			DetectedAt: now,
		})
	}

	return orphans
}

func dirSize(path string) int64 {
	var size int64
	_ = filepath.Walk(path, func(_ string, info os.FileInfo, err error) error {
		if err == nil && !info.IsDir() {
			size += info.Size()
		}
		return nil
	})
	return size
}
