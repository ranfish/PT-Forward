package transmission

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

	"github.com/ranfish/pt-forward/internal/model"
	"go.uber.org/zap"
)

func (c *TRClient) GetTorrentByHash(ctx context.Context, hash string) (*model.TorrentInfo, error) {
	torrents, err := c.getTorrents(ctx, []string{hash}, allFields)
	if err != nil {
		return nil, err
	}
	if len(torrents) == 0 {
		return nil, nil
	}
	return torrents[0].toModel(), nil
}

func (c *TRClient) GetSeedingTorrents(ctx context.Context) ([]*model.TorrentInfo, error) {
	torrents, err := c.getTorrents(ctx, nil, allFields)
	if err != nil {
		return nil, err
	}
	result := make([]*model.TorrentInfo, 0, len(torrents))
	for i := range torrents {
		if isSeedingStatus(torrents[i].Status) {
			result = append(result, torrents[i].toModel())
		}
	}
	return result, nil
}

func (c *TRClient) GetAllTorrents(ctx context.Context) ([]*model.TorrentInfo, error) {
	torrents, err := c.getTorrents(ctx, nil, allFields)
	if err != nil {
		return nil, err
	}
	result := make([]*model.TorrentInfo, 0, len(torrents))
	for i := range torrents {
		result = append(result, torrents[i].toModel())
	}
	return result, nil
}

func (c *TRClient) GetTorrentsByPath(ctx context.Context, savePath string) ([]*model.TorrentInfo, error) {
	torrents, err := c.getTorrents(ctx, nil, allFields)
	if err != nil {
		return nil, err
	}
	result := make([]*model.TorrentInfo, 0)
	for i := range torrents {
		if torrents[i].DownloadDir == savePath {
			result = append(result, torrents[i].toModel())
		}
	}
	return result, nil
}

func (c *TRClient) GetMainData(ctx context.Context) (*model.Maindata, error) {
	torrents, err := c.getTorrents(ctx, nil, allFields)
	if err != nil {
		return nil, err
	}
	torrentMap := make(map[string]model.TorrentInfo, len(torrents))
	var totalSize int64
	var inflightBytes int64
	for _, t := range torrents {
		mt := *t.toModel()
		torrentMap[t.HashString] = mt
		totalSize += mt.TotalSize
		if t.PercentDone < 1.0 {
			inflightBytes += int64(float64(t.TotalSize) * (1.0 - t.PercentDone))
		}
	}
	freeSpace, _ := c.GetFreeSpace(ctx)
	dlSpeed, ulSpeed := c.getSessionStats(ctx)
	return &model.Maindata{
		Torrents:       torrentMap,
		FreeSpace:      freeSpace,
		TotalDiskSpace: freeSpace + totalSize,
		InflightBytes:  inflightBytes,
		ServerState:    model.ServerState{DownloadSpeed: dlSpeed, UploadSpeed: ulSpeed},
	}, nil
}

func (c *TRClient) getSessionStats(ctx context.Context) (int64, int64) {
	resp, err := c.rpcCall(ctx, "session-stats", nil)
	if err != nil {
		return 0, 0
	}
	var stats struct {
		DownloadSpeed int64 `json:"downloadSpeed"`
		UploadSpeed   int64 `json:"uploadSpeed"`
	}
	if err := json.Unmarshal(resp.Arguments, &stats); err != nil {
		return 0, 0
	}
	return stats.DownloadSpeed, stats.UploadSpeed
}

func (c *TRClient) GetMainDataIncremental(ctx context.Context, rid int) (*model.Maindata, int, error) {
	md, err := c.GetMainData(ctx)
	if err != nil {
		return nil, 0, err
	}
	md.FullUpdate = true
	return md, rid + 1, nil
}

func (c *TRClient) AddFromFile(ctx context.Context, data []byte, opts model.AddTorrentOptions) (*model.AddResult, error) {
	metainfo := base64.StdEncoding.EncodeToString(data)

	args := map[string]interface{}{
		"metainfo": metainfo,
		"paused":   opts.Paused,
	}
	if opts.SavePath != "" {
		args["download-dir"] = opts.SavePath
	}
	if opts.Category != "" || len(opts.Tags) > 0 {
		args["labels"] = buildTRLabels(opts.Category, opts.Tags)
	}

	resp, err := c.rpcCall(ctx, "torrent-add", args)
	if err != nil {
		return nil, err
	}

	var addResult struct {
		TorrentAdded *struct {
			HashString string `json:"hashString"`
			Name       string `json:"name"`
			ID         int    `json:"id"`
		} `json:"torrent-added"`
		TorrentDuplicate *struct {
			HashString string `json:"hashString"`
			Name       string `json:"name"`
			ID         int    `json:"id"`
		} `json:"torrent-duplicate"`
	}
	if err := json.Unmarshal(resp.Arguments, &addResult); err != nil {
		return nil, c.wrapErr(11007, "decode torrent-add response", err)
	}

	var hash, name string
	var isDup bool
	switch {
	case addResult.TorrentDuplicate != nil:
		hash = addResult.TorrentDuplicate.HashString
		name = addResult.TorrentDuplicate.Name
		isDup = true
	case addResult.TorrentAdded != nil:
		hash = addResult.TorrentAdded.HashString
		name = addResult.TorrentAdded.Name
	default:
		return nil, c.newErr(11007, "torrent-add returned no hash")
	}

	if !isDup && (opts.UploadLimit > 0 || opts.DownloadLimit > 0 || opts.RatioLimit > 0 || opts.SeedingTimeLimit > 0) {
		setArgs := map[string]interface{}{
			"ids": []string{hash},
		}
		if opts.UploadLimit > 0 {
			setArgs["uploadLimit"] = opts.UploadLimit / 1024
			setArgs["uploadLimited"] = true
		}
		if opts.DownloadLimit > 0 {
			setArgs["downloadLimit"] = opts.DownloadLimit / 1024
			setArgs["downloadLimited"] = true
		}
		if opts.RatioLimit > 0 {
			setArgs["seedRatioLimit"] = opts.RatioLimit
			setArgs["seedRatioMode"] = 1
		}
		if opts.SeedingTimeLimit > 0 {
			setArgs["seedIdleLimit"] = opts.SeedingTimeLimit
			setArgs["seedIdleMode"] = 1
		}
		if _, err := c.rpcCall(ctx, "torrent-set", setArgs); err != nil {
			c.logger.Warn("post-add torrent-set limits failed", zap.String("hash", hash), zap.Error(err))
		}
	}

	// §59.573（用户定案 2026-11-25）：同 info_hash 去重后【不】补挂 tracker——
	// 一个种子条目挂多站 tracker=双站各计满上传（统计双计）=禁止·系统不得
	// 存在此路径（撤 §59.541 附七②的 trackerAdd 补挂——原「0 seeder」根因
	// 已由附七① TorrentData 回填修复承担·干净路径=站方注入 source 后独立
	// 新任务）。isDup 仅如实上报·由消费方显式处置。
	if isDup {
		c.logger.Info("dup-add: torrent already in downloader（同 info_hash·未合并 tracker——一挂多禁用）",
			zap.String("hash", hash))
	}

	return &model.AddResult{
		InfoHash:    hash,
		Name:        name,
		IsDuplicate: isDup,
	}, nil
}

func (c *TRClient) ExportTorrent(ctx context.Context, hash string) ([]byte, error) {
	// §59.710: 移除 L1〔rpc torrentFile 路径直读〕——用户定案「发布即
	// Docker」：容器化部署下 rpc 路径与 PT-Forward 文件系统域不同
	// 〔243 /config vs 22 /home/transmission 实证恒 miss〕——L1 是死
	// 代码。简化为 torrent_dir 单级〔volume 挂载路径——部署必备
	// 配置·三环境实测已全部对齐〕。
	var cfg struct {
		TorrentDir string `json:"torrent_dir"`
	}
	if c.cfg.Config != "" {
		_ = json.Unmarshal([]byte(c.cfg.Config), &cfg)
	}
	if cfg.TorrentDir == "" {
		// §59.519 三态文案：真未配置（区别于文件缺失——Flight/BoyMeetsGirl
		// 案原文案把「文件缺失」谎报成「未配置」·torrent_dir 冤枉背锅）
		return nil, c.newErr(11005, "torrent_dir 未配置（无法从文件系统导出）")
	}
	localPath := filepath.Join(cfg.TorrentDir, hash+".torrent")
	data, err := os.ReadFile(localPath) //nolint:gosec // controlled by admin config
	if err == nil {
		return data, nil
	}
	// §59.519 三态文案：配置在场但文件缺失——TR 4.0.5 对部分种子
	// （Malformed benc·TR 日志可见）不落 .torrent·rpc metainfo 字段亦空。
	return nil, c.newErr(11005, fmt.Sprintf("torrent 文件缺失 %s（TR metainfo 异常——TR 日志 Malformed benc 同案·metainfo rpc 通道亦空）", filepath.Base(localPath)))
}

func (c *TRClient) DeleteTorrent(ctx context.Context, hash string, deleteFiles bool) error {
	_, err := c.rpcCall(ctx, "torrent-remove", map[string]interface{}{
		"ids":               []string{hash},
		"delete-local-data": deleteFiles,
	})
	return err
}

func (c *TRClient) BatchDeleteTorrents(ctx context.Context, hashes []string, deleteFiles bool) error {
	_, err := c.rpcCall(ctx, "torrent-remove", map[string]interface{}{
		"ids":               hashes,
		"delete-local-data": deleteFiles,
	})
	return err
}

func (c *TRClient) PauseTorrent(ctx context.Context, hash string) error {
	return c.torrentAction(ctx, "torrent-stop", []string{hash})
}

func (c *TRClient) ResumeTorrent(ctx context.Context, hash string) error {
	return c.torrentAction(ctx, "torrent-start", []string{hash})
}

func (c *TRClient) Reannounce(ctx context.Context, hash string) error {
	return c.torrentAction(ctx, "torrent-reannounce", []string{hash})
}

func (c *TRClient) Recheck(ctx context.Context, hash string) error {
	return c.torrentAction(ctx, "torrent-verify", []string{hash})
}

func (c *TRClient) SetTorrentTags(ctx context.Context, hash string, tags []string) error {
	current, err := c.getLabels(ctx, hash)
	if err != nil {
		return err
	}
	var category string
	if len(current) > 0 {
		category = current[0]
	}
	return c.setLabels(ctx, hash, mergeLabels(current, category, tags))
}

func (c *TRClient) RemoveTorrentTags(ctx context.Context, hash string, tags []string) error {
	current, err := c.getLabels(ctx, hash)
	if err != nil {
		return err
	}
	return c.setLabels(ctx, hash, removeLabels(current, tags, true))
}

func (c *TRClient) SetCategory(ctx context.Context, hash string, category string) error {
	current, err := c.getLabels(ctx, hash)
	if err != nil {
		return err
	}
	var tags []string
	if len(current) > 1 {
		tags = current[1:]
	}
	return c.setLabels(ctx, hash, mergeLabels(current, category, tags))
}

func (c *TRClient) SetSavePath(ctx context.Context, hash string, savePath string) error {
	_, err := c.rpcCall(ctx, "torrent-set-location", map[string]interface{}{
		"ids":      []string{hash},
		"location": savePath,
		"move":     true,
	})
	return err
}

func (c *TRClient) SetSuperSeeding(ctx context.Context, hash string, enable bool) error {
	priority := "normal"
	if enable {
		priority = "high"
	}
	_, err := c.rpcCall(ctx, "torrent-set", map[string]interface{}{
		"ids":               []string{hash},
		"bandwidthPriority": priority,
	})
	return err
}

func (c *TRClient) SetUploadLimit(ctx context.Context, infoHash string, limitBytesPerSec int64) error {
	_, err := c.rpcCall(ctx, "torrent-set", map[string]interface{}{
		"ids":           []string{infoHash},
		"uploadLimit":   limitBytesPerSec / 1024,
		"uploadLimited": true,
	})
	return err
}

// ClearUploadLimit §59.670 刀1: 解除种子上传限速。
// tr 语义：uploadLimited=false 即解除（与 SetUploadLimit(0) 分叉——后者发
// {uploadLimit:0, uploadLimited:true}=限 0 字节/秒·非解除）。不带 uploadLimit 数值。
func (c *TRClient) ClearUploadLimit(ctx context.Context, infoHash string) error {
	_, err := c.rpcCall(ctx, "torrent-set", map[string]interface{}{
		"ids":           []string{infoHash},
		"uploadLimited": false,
	})
	return err
}

func (c *TRClient) PauseAllDownloads(ctx context.Context) error {
	return c.torrentAction(ctx, "torrent-stop", nil)
}

func (c *TRClient) ResumeAllDownloads(ctx context.Context) error {
	return c.torrentAction(ctx, "torrent-start", nil)
}

func (c *TRClient) GetFreeSpace(ctx context.Context) (int64, error) {
	resp, err := c.rpcCall(ctx, "session-get", map[string]interface{}{
		"fields": []string{"download-dir"},
	})
	if err != nil {
		return 0, err
	}
	var session struct {
		DownloadDir string `json:"download-dir"`
	}
	if err := json.Unmarshal(resp.Arguments, &session); err != nil {
		return 0, c.wrapErr(11002, "decode session-get", err)
	}

	if session.DownloadDir == "" {
		return 0, nil
	}

	resp2, err := c.rpcCall(ctx, "free-space", map[string]interface{}{
		"path": session.DownloadDir,
	})
	if err != nil {
		return 0, err
	}
	var space struct {
		SizeBytes int64 `json:"size-bytes"`
	}
	if err := json.Unmarshal(resp2.Arguments, &space); err != nil {
		return 0, c.wrapErr(11002, "decode free-space", err)
	}
	return space.SizeBytes, nil
}

func (c *TRClient) CheckExists(ctx context.Context, infoHash string) (bool, error) {
	t, err := c.GetTorrentByHash(ctx, infoHash)
	if err != nil {
		return false, err
	}
	return t != nil, nil
}

func (c *TRClient) GetGlobalTransferStats(ctx context.Context) (*model.GlobalTransferStats, error) {
	resp, err := c.rpcCall(ctx, "session-stats", nil)
	if err != nil {
		return nil, fmt.Errorf("session-stats rpc: %w", err)
	}
	var stats struct {
		CumulativeStats struct {
			UploadedBytes   int64 `json:"uploadedBytes"`
			DownloadedBytes int64 `json:"downloadedBytes"`
		} `json:"cumulative-stats"`
	}
	if err := json.Unmarshal(resp.Arguments, &stats); err != nil {
		return nil, fmt.Errorf("decode session-stats: %w", err)
	}
	return &model.GlobalTransferStats{
		AllTimeUpload:   stats.CumulativeStats.UploadedBytes,
		AllTimeDownload: stats.CumulativeStats.DownloadedBytes,
	}, nil
}

// GetTrackerMessagesAll §59.31: 返回种子全部 tracker 的消息（单种子查询形态；
// 轮询批量形态走 TorrentInfo.TrackerMsgs——maindata 时已自带，无需本方法）。
func (c *TRClient) GetTrackerMessagesAll(ctx context.Context, hash string) ([]model.TrackerMessage, error) {
	resp, err := c.rpcCall(ctx, "torrent-get", map[string]interface{}{
		"ids":    []string{hash},
		"fields": []string{"trackerStats"},
	})
	if err != nil {
		return nil, fmt.Errorf("torrent-get rpc: %w", err)
	}
	var wrap struct {
		Torrents []struct {
			TrackerStats []struct {
				Announce           string `json:"announce"`
				LastAnnounceResult string `json:"lastAnnounceResult"`
			} `json:"trackerStats"`
		} `json:"torrents"`
	}
	// §59.810: TR RPC arguments 是 object（{"torrents":[...]}）非裸 array——
	// §59.469 附五 GetTrackers 同型坑（§59.803 首版直解裸数组→28 全环境
	// TR 删前复核 decode error→fail-closed 阻断删种实证）——wrap 形态对齐。
	if err := json.Unmarshal(resp.Arguments, &wrap); err != nil {
		return nil, fmt.Errorf("decode trackerStats: %w", err)
	}
	var out []model.TrackerMessage
	for _, t := range wrap.Torrents {
		for _, ts := range t.TrackerStats {
			if ts.Announce != "" {
				out = append(out, model.TrackerMessage{URL: ts.Announce, Msg: ts.LastAnnounceResult})
			}
		}
	}
	return out, nil
}

func (c *TRClient) GetTrackers(ctx context.Context, hash string) ([]string, error) {
	resp, err := c.rpcCall(ctx, "torrent-get", map[string]interface{}{
		"ids":    []string{hash},
		"fields": []string{"trackers"},
	})
	if err != nil {
		return nil, fmt.Errorf("torrent-get rpc: %w", err)
	}
	// §59.469 附五: arguments 是 object（{"torrents":[...]}）非裸 array——
	// 旧代码直接解 []struct 恒 decode error→§59.337 单颗补拉链静默跳过
	// （transmission 下载器 tracker 行永远不写→S1 无从命中·许景淳案）
	var wrap struct {
		Torrents []struct {
			Trackers []struct {
				Announce string `json:"announce"`
			} `json:"trackers"`
		} `json:"torrents"`
	}
	if err := json.Unmarshal(resp.Arguments, &wrap); err != nil {
		return nil, fmt.Errorf("decode trackers: %w", err)
	}
	var urls []string
	for _, t := range wrap.Torrents {
		for _, tr := range t.Trackers {
			if tr.Announce != "" {
				urls = append(urls, tr.Announce)
			}
		}
	}
	return urls, nil
}

// GetIncompleteDir §59.635: 全局 incomplete-dir（session-get fields 精读·
// 实例缓存——配置级不变量）。返回 (dir, enabled)——enabled=false 或空=无
// 缓存路径（下载直落保存路径·无移动窗口）。
func (c *TRClient) GetIncompleteDir(ctx context.Context) (string, bool, error) {
	c.mu.Lock()
	if c.incompleteLoaded {
		dir, enabled := c.incompleteDir, c.incompleteEnabled
		c.mu.Unlock()
		return dir, enabled, nil
	}
	c.mu.Unlock()

	// raw.Arguments 已是 arguments 对象内容（rpcResponse.Arguments RawMessage）
	// ——resp 直接对应内层结构（勿再包一层 "arguments"：双重包裹字段全空）
	var resp struct {
		IncompleteDir        string `json:"incomplete-dir"`
		IncompleteDirEnabled bool   `json:"incomplete-dir-enabled"`
	}
	raw, err := c.rpcCall(ctx, "session-get", map[string]interface{}{
		"fields": []string{"incomplete-dir", "incomplete-dir-enabled"},
	})
	if err != nil {
		return "", false, fmt.Errorf("session-get incomplete-dir: %w", err)
	}
	if len(raw.Arguments) == 0 {
		return "", false, fmt.Errorf("session-get: empty arguments")
	}
	if err := json.Unmarshal(raw.Arguments, &resp); err != nil {
		return "", false, fmt.Errorf("decode session-get: %w", err)
	}
	dir := resp.IncompleteDir
	enabled := resp.IncompleteDirEnabled && dir != ""

	c.mu.Lock()
	c.incompleteDir, c.incompleteEnabled, c.incompleteLoaded = dir, enabled, true
	c.mu.Unlock()
	return dir, enabled, nil
}

// IsStorageMoving §59.635: tr 存储（incomplete→download）移动中判定。
// tr RPC 无 moving/current_dir 字段（源码实证）——用「源目录消失」判据：
// files().move 全部完成+leftover 清理后 name 目录消失=移动全链完成的原子
// 标志（纯 Stat 零大小计算）。四态：
//
//	未配置/未启用 → false（无缓存路径无移动窗口）
//	映射 miss     → false+warn（探测路径无效——Stat 原路径必不存在会误读就位）
//	同路径        → false（incomplete==save 怪配置——tr is_same 短路零移动）
//	源目录存在    → true（移动中）·消失 → false（就位）
//
// Stat/RPC err 保守等（err 返回上层门按等待处理）。
func (c *TRClient) IsStorageMoving(ctx context.Context, torrent *model.TorrentInfo) (bool, error) {
	if torrent == nil {
		return false, nil
	}
	dir, enabled, err := c.GetIncompleteDir(ctx)
	if err != nil {
		return true, err // 保守等待（配置态未知——RPC 抖动 30s 重试代价小）
	}
	if !enabled || dir == "" {
		return false, nil
	}
	// 映射命中校验（miss 误放防御——MapPath 原样返回致 Stat 必不存在）
	mapped, hit := model.MapPathHit(dir, c.sharedPaths)
	if !hit {
		c.logger.Warn("tr incomplete-dir not in shared path mappings, skip move probe",
			zap.String("incomplete_dir", dir))
		return false, nil
	}
	// 同路径怪配置（incomplete==save·tr is_same 短路零移动——探测恒存在死等）
	saveMapped, _ := model.MapPathHit(torrent.SavePath, c.sharedPaths)
	if mapped == saveMapped {
		return false, nil
	}
	_, statErr := os.Stat(filepath.Join(mapped, torrent.Name))
	if statErr == nil {
		return true, nil // 源目录还在=移动中
	}
	if os.IsNotExist(statErr) {
		return false, nil // 源消失=移动全链完成
	}
	return true, fmt.Errorf("stat source dir: %w", statErr) // 权限等异常保守等
}
