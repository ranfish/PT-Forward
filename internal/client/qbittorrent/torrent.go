package qbittorrent

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/ranfish/pt-forward/internal/httpclient"
	"github.com/ranfish/pt-forward/internal/model"
	"go.uber.org/zap"
)

func parseTagsJSON(raw json.RawMessage) []string {
	if len(raw) == 0 {
		return nil
	}
	var arr []string
	if err := json.Unmarshal(raw, &arr); err == nil {
		return arr
	}
	var s string
	if err := json.Unmarshal(raw, &s); err == nil && s != "" {
		return strings.Split(s, ", ")
	}
	return nil
}

func parseCategoriesJSON(raw json.RawMessage) map[string]string {
	if len(raw) == 0 {
		return nil
	}
	var simple map[string]string
	if err := json.Unmarshal(raw, &simple); err == nil {
		return simple
	}
	var nested map[string]struct {
		SavePath string `json:"savePath"`
	}
	if err := json.Unmarshal(raw, &nested); err == nil {
		result := make(map[string]string, len(nested))
		for k, v := range nested {
			result[k] = v.SavePath
		}
		return result
	}
	return nil
}

func (c *QBClient) GetTorrentByHash(ctx context.Context, hash string) (*model.TorrentInfo, error) {
	resp, err := c.get(ctx, "/api/v2/torrents/info?hashes="+url.QueryEscape(hash))
	if err != nil {
		return nil, c.wrapErr(11002, "get torrent by hash", err)
	}
	defer func() { httpclient.DrainBody(resp) }()

	var torrents []qbTorrent
	if err := json.NewDecoder(resp.Body).Decode(&torrents); err != nil {
		return nil, c.wrapErr(11002, "decode torrents", err)
	}
	if len(torrents) == 0 {
		return nil, nil
	}
	info := torrents[0].toModel()
	return info, nil
}

func (c *QBClient) GetSeedingTorrents(ctx context.Context) ([]*model.TorrentInfo, error) {
	resp, err := c.get(ctx, "/api/v2/torrents/info?filter=completed")
	if err != nil {
		return nil, c.wrapErr(11002, "get seeding torrents", err)
	}
	defer func() { httpclient.DrainBody(resp) }()

	var torrents []qbTorrent
	if err := json.NewDecoder(resp.Body).Decode(&torrents); err != nil {
		return nil, c.wrapErr(11002, "decode seeding torrents", err)
	}

	result := make([]*model.TorrentInfo, 0, len(torrents))
	for i := range torrents {
		result = append(result, torrents[i].toModel())
	}
	return result, nil
}

func (c *QBClient) GetAllTorrents(ctx context.Context) ([]*model.TorrentInfo, error) {
	resp, err := c.get(ctx, "/api/v2/torrents/info")
	if err != nil {
		return nil, c.wrapErr(11002, "get all torrents", err)
	}
	defer func() { httpclient.DrainBody(resp) }()

	var torrents []qbTorrent
	if err := json.NewDecoder(resp.Body).Decode(&torrents); err != nil {
		return nil, c.wrapErr(11002, "decode all torrents", err)
	}

	result := make([]*model.TorrentInfo, 0, len(torrents))
	for i := range torrents {
		result = append(result, torrents[i].toModel())
	}
	return result, nil
}

func (c *QBClient) GetTorrentsByPath(ctx context.Context, savePath string) ([]*model.TorrentInfo, error) {
	resp, err := c.get(ctx, "/api/v2/torrents/info")
	if err != nil {
		return nil, c.wrapErr(11002, "get torrents by path", err)
	}
	defer func() { httpclient.DrainBody(resp) }()

	var torrents []qbTorrent
	if err := json.NewDecoder(resp.Body).Decode(&torrents); err != nil {
		return nil, c.wrapErr(11002, "decode torrents", err)
	}

	result := make([]*model.TorrentInfo, 0)
	for i := range torrents {
		if torrents[i].SavePath == savePath {
			result = append(result, torrents[i].toModel())
		}
	}
	return result, nil
}

func (c *QBClient) GetMainData(ctx context.Context) (*model.Maindata, error) {
	resp, err := c.get(ctx, "/api/v2/sync/maindata?rid=0")
	if err != nil {
		return nil, c.wrapErr(11002, "get maindata", err)
	}
	defer func() { httpclient.DrainBody(resp) }()

	var raw struct {
		Torrents    map[string]qbTorrent `json:"torrents"`
		ServerState struct {
			FreeSpaceOnDisk int64 `json:"free_space_on_disk"`
			DlInfoSpeed     int64 `json:"dl_info_speed"`
			UpInfoSpeed     int64 `json:"up_info_speed"`
		} `json:"server_state"`
		Rid        int             `json:"rid"`
		Categories json.RawMessage `json:"categories"`
		Tags       json.RawMessage `json:"tags"`
		FullUpdate bool            `json:"full_update"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&raw); err != nil {
		return nil, c.wrapErr(11002, "decode maindata", err)
	}

	torrents := make(map[string]model.TorrentInfo, len(raw.Torrents))
	var totalSize int64
	var inflightBytes int64
	for hash, t := range raw.Torrents {
		mt := *t.toModel()
		torrents[hash] = mt
		totalSize += mt.TotalSize
		if t.Progress < 1.0 {
			inflightBytes += int64(float64(t.TotalSize) * (1.0 - t.Progress))
		}
	}

	tags := parseTagsJSON(raw.Tags)
	categories := parseCategoriesJSON(raw.Categories)

	return &model.Maindata{
		Torrents:       torrents,
		FreeSpace:      raw.ServerState.FreeSpaceOnDisk,
		TotalDiskSpace: raw.ServerState.FreeSpaceOnDisk + totalSize,
		InflightBytes:  inflightBytes,
		CategoryMap:    categories,
		Tags:           tags,
		ServerState: model.ServerState{
			DownloadSpeed: raw.ServerState.DlInfoSpeed,
			UploadSpeed:   raw.ServerState.UpInfoSpeed,
		},
	}, nil
}

func (c *QBClient) GetMainDataIncremental(ctx context.Context, rid int) (*model.Maindata, int, error) {
	path := fmt.Sprintf("/api/v2/sync/maindata?rid=%d", rid)
	resp, err := c.get(ctx, path)
	if err != nil {
		return nil, 0, c.wrapErr(11002, "get maindata incremental", err)
	}
	defer func() { httpclient.DrainBody(resp) }()

	var raw struct {
		Torrents        map[string]qbTorrent `json:"torrents"`
		TorrentsRemoved []string             `json:"torrents_removed"`
		ServerState     struct {
			FreeSpaceOnDisk int64 `json:"free_space_on_disk"`
		} `json:"server_state"`
		Rid        int             `json:"rid"`
		Categories json.RawMessage `json:"categories"`
		Tags       json.RawMessage `json:"tags"`
		FullUpdate bool            `json:"full_update"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&raw); err != nil {
		return nil, 0, c.wrapErr(11002, "decode maindata incremental", err)
	}

	torrents := make(map[string]model.TorrentInfo, len(raw.Torrents))
	var inflightBytes int64
	for hash, t := range raw.Torrents {
		mt := *t.toModel()
		torrents[hash] = mt
		if t.Progress < 1.0 {
			inflightBytes += int64(float64(t.TotalSize) * (1.0 - t.Progress))
		}
	}

	tags := parseTagsJSON(raw.Tags)
	categories := parseCategoriesJSON(raw.Categories)

	return &model.Maindata{
		Torrents:        torrents,
		FreeSpace:       raw.ServerState.FreeSpaceOnDisk,
		InflightBytes:   inflightBytes,
		CategoryMap:     categories,
		Tags:            tags,
		FullUpdate:      raw.FullUpdate,
		TorrentsRemoved: raw.TorrentsRemoved,
	}, raw.Rid, nil
}

func (c *QBClient) AddFromFile(ctx context.Context, data []byte, opts model.AddTorrentOptions) (*model.AddResult, error) {
	infoHash, err := computeInfoHash(data)
	if err != nil {
		c.logger.Debug("compute info hash failed, will query after add", zap.Error(err))
	}

	body, contentType, err := c.buildMultipartBody(ctx, data, opts)
	if err != nil {
		return nil, c.wrapErr(11007, "build multipart body", err)
	}

	bodyBytes, err := io.ReadAll(io.LimitReader(body, 100<<20))
	if err != nil {
		return nil, c.wrapErr(11007, "read multipart body", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/api/v2/torrents/add", bytes.NewReader(bodyBytes))
	if err != nil {
		return nil, c.wrapErr(11007, "build add request", err)
	}
	req.Header.Set("Content-Type", contentType)
	req.Header.Set("Referer", c.baseURL)
	// §59.752/V-1962-01: API Key 模式 Bearer 注入（原漏——首请求即 401·
	// 探针实证 addHits=1 Authorization=""——与 doRequest/postForm 对齐）。
	c.mu.RLock()
	apiKeyModeFirst := c.apiKeyMode
	c.mu.RUnlock()
	if apiKeyModeFirst {
		req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(c.cfg.Password))
	}

	resp, err := c.client.Do(req)
	if err != nil {
		return nil, c.wrapErr(11002, "add torrent request", err)
	}
	defer func() { httpclient.DrainBody(resp) }()

	// §59.751 V-1957-03: 401/403 认证重试统一门——API Key 模式不 relogin
	// （auth 端点不可用）直接透传错误；重放保留原认证头。
	authRetry := func() (*http.Response, error) {
		c.mu.RLock()
		apiKeyMode := c.apiKeyMode
		c.mu.RUnlock()
		if apiKeyMode {
			return nil, c.newErr(11003, fmt.Sprintf("add torrent auth failed (API Key): HTTP %d", resp.StatusCode))
		}
		if loginErr := c.login(ctx); loginErr != nil {
			return nil, c.wrapErr(11002, "re-login for add torrent", loginErr)
		}
		req2, _ := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/api/v2/torrents/add", bytes.NewReader(bodyBytes))
		req2.Header.Set("Content-Type", contentType)
		req2.Header.Set("Referer", c.baseURL)
		resp2, err := c.client.Do(req2)
		if err != nil {
			return nil, c.wrapErr(11002, "add torrent retry request", err)
		}
		return resp2, nil
	}
	if resp.StatusCode == http.StatusUnauthorized {
		httpclient.DrainBody(resp)
		resp2, rerr := authRetry()
		if rerr != nil {
			return nil, rerr
		}
		resp = resp2
		defer func() { httpclient.DrainBody(resp) }()
	}
	if resp.StatusCode == http.StatusForbidden {
		httpclient.DrainBody(resp)
		c.mu.RLock()
		banned := c.ipBanned && time.Now().Before(c.banUntil)
		c.mu.RUnlock()

		if banned {
			return nil, c.newErr(11003, "qBittorrent IP banned, add torrent skipped")
		}

		c.logger.Debug("session expired during add, re-login", zap.String("client", c.cfg.Name))
		resp2, rerr := authRetry()
		if rerr != nil {
			return nil, rerr
		}
		resp = resp2
		defer func() { httpclient.DrainBody(resp) }()
	}

	if resp.StatusCode == http.StatusUnsupportedMediaType {
		return nil, c.newErr(11007, "invalid torrent file")
	}
	// §59.751 观察项: add 响应 204 兼容（与 login 204 同型——qb 潮向）。
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusNoContent {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		return nil, c.newErr(11007, fmt.Sprintf("add torrent returned %d: %s", resp.StatusCode, string(b)))
	}

	if infoHash == "" {
		infoHash, err = c.queryHashAfterAdd(ctx, data)
		if err != nil {
			return nil, err
		}
	}

	name := ""
	if t, _ := c.GetTorrentByHash(ctx, infoHash); t != nil {
		name = t.Name
	}

	return &model.AddResult{
		InfoHash:    infoHash,
		Name:        name,
		IsDuplicate: false,
	}, nil
}

func (c *QBClient) queryHashAfterAdd(ctx context.Context, data []byte) (string, error) {
	if hash, err := computeInfoHash(data); err == nil {
		return hash, nil
	}

	resp, err := c.get(ctx, "/api/v2/torrents/info?sort=added_on&reverse=true&limit=1")
	if err != nil {
		return "", c.wrapErr(11007, "query recent torrent", err)
	}

	body, _ := httpclient.ReadBody(resp)
	httpclient.DrainBody(resp)
	if resp.StatusCode != http.StatusOK {
		return "", c.newErr(11007, fmt.Sprintf("query recent torrent returned %d", resp.StatusCode))
	}

	var torrents []struct {
		Hash string `json:"hash"`
	}
	if err := json.Unmarshal(body, &torrents); err != nil || len(torrents) == 0 {
		return "", c.newErr(11007, "no torrent found after add")
	}

	return strings.ToLower(torrents[0].Hash), nil
}

func (c *QBClient) ExportTorrent(ctx context.Context, hash string) ([]byte, error) {
	resp, err := c.get(ctx, "/api/v2/torrents/export?hash="+url.QueryEscape(hash))
	if err != nil {
		return nil, c.wrapErr(11002, "export torrent", err)
	}
	defer func() { httpclient.DrainBody(resp) }()

	if resp.StatusCode == http.StatusNotFound {
		// §59.750 ⑨: export 端点 qb 4.x 不存在（WebAPI 2.9+/qb 5.0 引入）
		// ——错误信息明示版本下限。§59.779: 种子不在下载器中前置（242 实证
		// 主因——删除规则刚删种+快照同步滞后窗口，版本正常时 404=种子不在）。
		return nil, c.newErr(11005, "export torrent 404: 种子不在下载器中（常见于删除规则刚删种——快照同步约 3 分钟滞后，请稍后刷新列表确认）或端点不存在（qb<5.0/WebAPI<2.9）")
	}
	if resp.StatusCode != http.StatusOK {
		return nil, c.newErr(11005, fmt.Sprintf("export torrent returned %d", resp.StatusCode))
	}

	b, err := io.ReadAll(io.LimitReader(resp.Body, 50<<20))
	if err != nil {
		return nil, c.wrapErr(11002, "read export response", err)
	}
	return b, nil
}

func (c *QBClient) DeleteTorrent(ctx context.Context, hash string, deleteFiles bool) error {
	data := url.Values{
		"hashes":      {hash},
		"deleteFiles": {strconv.FormatBool(deleteFiles)},
	}
	resp, err := c.postForm(ctx, "/api/v2/torrents/delete", data)
	if err != nil {
		return c.wrapErr(11002, "delete torrent", err)
	}
	defer func() { httpclient.DrainBody(resp) }()
	return nil
}

func (c *QBClient) BatchDeleteTorrents(ctx context.Context, hashes []string, deleteFiles bool) error {
	data := url.Values{
		"hashes":      {strings.Join(hashes, "|")},
		"deleteFiles": {strconv.FormatBool(deleteFiles)},
	}
	resp, err := c.postForm(ctx, "/api/v2/torrents/delete", data)
	if err != nil {
		return c.wrapErr(11002, "batch delete torrents", err)
	}
	defer func() { httpclient.DrainBody(resp) }()
	return nil
}

// checkActionResponse §59.751 V-1957-04: 动作类端点的最终响应校验——
// 非 200 返回错误（原 defer DrainBody 后直接 return nil 吞掉 500/403 等）。
func (c *QBClient) checkActionResponse(resp *http.Response, action string) error {
	if resp == nil {
		return c.newErr(11002, action+": empty response")
	}
	if resp.StatusCode != http.StatusOK {
		return c.newErr(11002, fmt.Sprintf("%s: HTTP %d", action, resp.StatusCode))
	}
	return nil
}

func (c *QBClient) PauseTorrent(ctx context.Context, hash string) error {
	data := url.Values{"hashes": {hash}}
	endpoint := c.pauseEndpoint(ctx)
	resp, err := c.postForm(ctx, endpoint, data)
	if err != nil {
		return c.wrapErr(11002, "pause torrent", err)
	}
	// §59.750 ④: 404 学习式——端点选错（v4 pause 打 qb5）翻转重试。
	if resp.StatusCode == http.StatusNotFound {
		httpclient.DrainBody(resp)
		resp, err = c.flipV5AndRetry(ctx, data, "pause", strings.HasSuffix(endpoint, "/stop"))
		if err != nil {
			return c.wrapErr(11002, "pause torrent retry", err)
		}
	}
	defer func() { httpclient.DrainBody(resp) }()
	return c.checkActionResponse(resp, "pause torrent")
}

func (c *QBClient) ResumeTorrent(ctx context.Context, hash string) error {
	data := url.Values{"hashes": {hash}}
	endpoint := c.resumeEndpoint(ctx)
	resp, err := c.postForm(ctx, endpoint, data)
	if err != nil {
		return c.wrapErr(11002, "resume torrent", err)
	}
	// §59.750 ④: 404 学习式同款。
	if resp.StatusCode == http.StatusNotFound {
		httpclient.DrainBody(resp)
		resp, err = c.flipV5AndRetry(ctx, data, "resume", strings.HasSuffix(endpoint, "/start"))
		if err != nil {
			return c.wrapErr(11002, "resume torrent retry", err)
		}
	}
	defer func() { httpclient.DrainBody(resp) }()
	return c.checkActionResponse(resp, "resume torrent")
}

func (c *QBClient) Reannounce(ctx context.Context, hash string) error {
	data := url.Values{"hashes": {hash}}
	resp, err := c.postForm(ctx, "/api/v2/torrents/reannounce", data)
	if err != nil {
		return c.wrapErr(11002, "reannounce", err)
	}
	defer func() { httpclient.DrainBody(resp) }()
	return nil
}

func (c *QBClient) Recheck(ctx context.Context, hash string) error {
	data := url.Values{"hashes": {hash}}
	resp, err := c.postForm(ctx, "/api/v2/torrents/recheck", data)
	if err != nil {
		return c.wrapErr(11002, "recheck", err)
	}
	defer func() { httpclient.DrainBody(resp) }()
	return nil
}

func (c *QBClient) SetTorrentTags(ctx context.Context, hash string, tags []string) error {
	current, err := c.GetTorrentByHash(ctx, hash)
	if err != nil || current == nil {
		return err
	}
	if len(current.Tags) > 0 {
		removeData := url.Values{
			"hashes": {hash},
			"tags":   {strings.Join(current.Tags, ",")},
		}
		resp, err := c.postForm(ctx, "/api/v2/torrents/removeTags", removeData)
		if err != nil {
			return c.wrapErr(11002, "remove old tags", err)
		}
		httpclient.DrainBody(resp)
	}
	if len(tags) > 0 {
		addData := url.Values{
			"hashes": {hash},
			"tags":   {strings.Join(tags, ",")},
		}
		resp, err := c.postForm(ctx, "/api/v2/torrents/addTags", addData)
		if err != nil {
			return c.wrapErr(11002, "add tags", err)
		}
		httpclient.DrainBody(resp)
	}
	return nil
}

func (c *QBClient) RemoveTorrentTags(ctx context.Context, hash string, tags []string) error {
	data := url.Values{
		"hashes": {hash},
		"tags":   {strings.Join(tags, ",")},
	}
	resp, err := c.postForm(ctx, "/api/v2/torrents/removeTags", data)
	if err != nil {
		return c.wrapErr(11002, "remove tags", err)
	}
	defer func() { httpclient.DrainBody(resp) }()
	return nil
}

func (c *QBClient) SetCategory(ctx context.Context, hash string, category string) error {
	data := url.Values{
		"hashes":   {hash},
		"category": {category},
	}
	resp, err := c.postForm(ctx, "/api/v2/torrents/setCategory", data)
	if err != nil {
		return c.wrapErr(11002, "set category", err)
	}
	defer func() { httpclient.DrainBody(resp) }()
	return nil
}

func (c *QBClient) SetSavePath(ctx context.Context, hash string, savePath string) error {
	data := url.Values{
		"hashes":   {hash},
		"location": {savePath},
	}
	resp, err := c.postForm(ctx, "/api/v2/torrents/setLocation", data)
	if err != nil {
		return c.wrapErr(11002, "set save path", err)
	}
	defer func() { httpclient.DrainBody(resp) }()
	return nil
}

func (c *QBClient) SetSuperSeeding(ctx context.Context, hash string, enable bool) error {
	data := url.Values{
		"hashes": {hash},
		"value":  {strconv.FormatBool(enable)},
	}
	resp, err := c.postForm(ctx, "/api/v2/torrents/setSuperSeeding", data)
	if err != nil {
		return c.wrapErr(11002, "set super seeding", err)
	}
	defer func() { httpclient.DrainBody(resp) }()
	return nil
}

func (c *QBClient) SetUploadLimit(ctx context.Context, infoHash string, limitBytesPerSec int64) error {
	data := url.Values{
		"hashes": {infoHash},
		"limit":  {strconv.FormatInt(limitBytesPerSec, 10)},
	}
	resp, err := c.postForm(ctx, "/api/v2/torrents/setUploadLimit", data)
	if err != nil {
		return c.wrapErr(11002, "set upload limit", err)
	}
	defer func() { httpclient.DrainBody(resp) }()
	return nil
}

// ClearUploadLimit §59.670 刀1: 解除种子上传限速。
// qB 语义：setUploadLimit limit=0 → 内部转 -1 → cleanLimitValue(-1)=0=无限制
// （torrentscontroller.cpp:1616 源码铁证——0 在 qB 侧就是解除·与 tr 语义分叉点）。
func (c *QBClient) ClearUploadLimit(ctx context.Context, infoHash string) error {
	data := url.Values{
		"hashes": {infoHash},
		"limit":  {"0"},
	}
	resp, err := c.postForm(ctx, "/api/v2/torrents/setUploadLimit", data)
	if err != nil {
		return c.wrapErr(11002, "clear upload limit", err)
	}
	defer func() { httpclient.DrainBody(resp) }()
	return nil
}

func (c *QBClient) PauseAllDownloads(ctx context.Context) error {
	data := url.Values{"hashes": {"all"}}
	endpoint := c.pauseEndpoint(ctx)
	resp, err := c.postForm(ctx, endpoint, data)
	if err != nil {
		return c.wrapErr(11002, "pause all", err)
	}
	// §59.750 ④: 404 学习式同款。
	if resp.StatusCode == http.StatusNotFound {
		httpclient.DrainBody(resp)
		resp, err = c.flipV5AndRetry(ctx, data, "pause", strings.HasSuffix(endpoint, "/stop"))
		if err != nil {
			return c.wrapErr(11002, "pause all retry", err)
		}
	}
	defer func() { httpclient.DrainBody(resp) }()
	return c.checkActionResponse(resp, "pause all")
}

func (c *QBClient) ResumeAllDownloads(ctx context.Context) error {
	data := url.Values{"hashes": {"all"}}
	endpoint := c.resumeEndpoint(ctx)
	resp, err := c.postForm(ctx, endpoint, data)
	if err != nil {
		return c.wrapErr(11002, "resume all", err)
	}
	// §59.750 ④: 404 学习式同款。
	if resp.StatusCode == http.StatusNotFound {
		httpclient.DrainBody(resp)
		resp, err = c.flipV5AndRetry(ctx, data, "resume", strings.HasSuffix(endpoint, "/start"))
		if err != nil {
			return c.wrapErr(11002, "resume all retry", err)
		}
	}
	defer func() { httpclient.DrainBody(resp) }()
	return c.checkActionResponse(resp, "resume all")
}

func (c *QBClient) GetFreeSpace(ctx context.Context) (int64, error) {
	md, err := c.GetMainData(ctx)
	if err != nil {
		return 0, err
	}
	return md.FreeSpace, nil
}

func (c *QBClient) CheckExists(ctx context.Context, infoHash string) (bool, error) {
	t, err := c.GetTorrentByHash(ctx, infoHash)
	if err != nil {
		return false, err
	}
	return t != nil, nil
}

func (c *QBClient) GetGlobalTransferStats(ctx context.Context) (*model.GlobalTransferStats, error) {
	resp, err := c.get(ctx, "/api/v2/transfer/info")
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("transfer info returned %d", resp.StatusCode)
	}
	var info struct {
		UpInfoData int64 `json:"up_info_data"`
		DlInfoData int64 `json:"dl_info_data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&info); err != nil {
		return nil, fmt.Errorf("decode transfer info: %w", err)
	}
	return &model.GlobalTransferStats{
		AllTimeUpload:   info.UpInfoData,
		AllTimeDownload: info.DlInfoData,
	}, nil
}

// GetTrackerMessagesAll §59.31: 返回种子全部 http/https tracker 的消息。
// 幽灵种子巡检用：单次 trackers API，逐条返回（排除 ** 前缀的 qb 内置
// tracker：DHT/PEX/LSD 伪条目，它们的 msg 不是站点 tracker 应答）。
func (c *QBClient) GetTrackerMessagesAll(ctx context.Context, hash string) ([]model.TrackerMessage, error) {
	resp, err := c.get(ctx, "/api/v2/torrents/trackers?hash="+url.QueryEscape(hash))
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("trackers API returned %d", resp.StatusCode)
	}
	var trackers []struct {
		URL  string `json:"url"`
		Msg  string `json:"msg"`
		Tier int    `json:"tier"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&trackers); err != nil {
		return nil, fmt.Errorf("decode trackers: %w", err)
	}
	var out []model.TrackerMessage
	for _, t := range trackers {
		if strings.HasPrefix(t.URL, "**") {
			continue // qb 内置伪 tracker（DHT/PEX/LSD）
		}
		if strings.HasPrefix(t.URL, "http://") || strings.HasPrefix(t.URL, "https://") {
			out = append(out, model.TrackerMessage{URL: t.URL, Msg: t.Msg})
		}
	}
	return out, nil
}

func (c *QBClient) GetTrackers(ctx context.Context, hash string) ([]string, error) {
	resp, err := c.get(ctx, "/api/v2/torrents/trackers?hash="+url.QueryEscape(hash))
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("trackers API returned %d", resp.StatusCode)
	}
	var trackers []struct {
		URL  string `json:"url"`
		Msg  string `json:"msg"`
		Tier int    `json:"tier"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&trackers); err != nil {
		return nil, fmt.Errorf("decode trackers: %w", err)
	}
	var urls []string
	for _, t := range trackers {
		if strings.HasPrefix(t.URL, "**") {
			continue
		}
		if strings.HasPrefix(t.URL, "http://") || strings.HasPrefix(t.URL, "https://") {
			urls = append(urls, t.URL)
		}
	}
	return urls, nil
}

// IsStorageMoving §59.635: qb 存储（缓存→保存）移动中判定。
// 主门=content_path≠save+name（即时值零窗口——m_statusUpdatedTriggers 异步
// 队列有秒级 moving 置位延迟·content_path 无队列延迟）；辅门=state=="moving"
// （m_storageIsMoving 全移动场景覆盖〔含下载完成后 AdjustCurrentLocation〕——
// WebAPI 透出 serialize_torrent.cpp:82）。ContentPath 空防御（旧版字段缺失）
// 只走 state 门。
func (c *QBClient) IsStorageMoving(ctx context.Context, torrent *model.TorrentInfo) (bool, error) {
	if torrent == nil {
		return false, nil
	}
	if torrent.State == "moving" {
		return true, nil
	}
	if torrent.ContentPath != "" {
		expected := filepath.Join(torrent.SavePath, torrent.Name)
		if torrent.ContentPath != expected {
			return true, nil
		}
	}
	return false, nil
}

// ExportTorrentWithTracker §59.710: 混合双级导出（能力接口——文件直读快路径
// + API fallback）。
//
// 单 tracker〔count<=1〕→ L1 文件直读+announce 前缀回填：
//
//	·torrent_dir/{hash}.torrent = qB BT_backup 剥离 announce 的存储文件
//	·前缀插入 "d8:announce{len}:{trackerURL}"——bencode dict 键按字典序
//	  announce 恒在最前（BEP3 规范）——文件 bytes[0]='d' 后拼入
//	·字节级正确性 20/20 实证〔回填产物与 API export 完全一致——qB
//	  API 本质=同款拼装〕
//
// 多 tracker〔count>1〕→ 直接 API〔announce-list 完整性保证——文件版
//
//	无 tracker 列表不可恢复〕
//
// 文件缺失/异常 → API fallback
func (c *QBClient) ExportTorrentWithTracker(ctx context.Context, hash string, trackerURL string, trackerCount int) ([]byte, error) {
	// L1: 文件直读+回填〔仅单 tracker〕
	if trackerCount <= 1 && trackerURL != "" {
		if dir := c.GetTorrentDir(); dir != "" { // 复用既有解析（零重复）
			localPath := filepath.Join(dir, hash+".torrent")
			data, err := os.ReadFile(localPath) //nolint:gosec // controlled by admin config
			if err == nil && len(data) > 1 && data[0] == 'd' {
				// 防御：文件版已含 announce 键则直用（形态变化零损）
				// 〔probe 按 len 封顶——data[:32] 在 len<32 时依 cap panic/读越界〕
				probe := data
				if len(probe) > 32 {
					probe = probe[:32]
				}
				if bytes.Contains(probe, []byte("8:announce")) {
					return data, nil
				}
				// 前缀回填：announce 键按字典序恒在最前
				urlB := []byte(trackerURL)
				prefix := append([]byte("d8:announce"), []byte(strconv.Itoa(len(urlB)))...)
				prefix = append(prefix, ':')
				prefix = append(prefix, urlB...)
				// 剥原 d 头拼在后面〔out 独立缓冲——appendAssign 别名防线〕
				out := make([]byte, 0, len(prefix)+len(data)-1)
				out = append(out, prefix...)
				out = append(out, data[1:]...)
				return out, nil
			}
		}
	}
	// L2/fallback: API
	return c.ExportTorrent(ctx, hash)
}
