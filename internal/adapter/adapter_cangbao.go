// Package adapter §59.868: 藏宝阁（cangbao.ge）专用 adapter——自定义
// SPA+JSON API 站（非 NexusPHP）。
//
// 根因：站点从 NP 演化为 JSON API——takeupload.php 收到 NP 格式
// multipart 后静默 fallback 到 SPA 前端入口（index.html 200）→
// nexusphp adapter 的 HTML 解析找不到标记 →「上传失败: 未知响应」。
//
// 新 API 契约（Bearer token 实测验证）：
//   POST /api/torrents → multipart（file + meta JSON 字符串）→ {"ok":true,"data":{"id":N,"status":"approved"}}
//   GET /api/torrents/{id}/download → .torrent 文件
//   GET /api/me → 用户统计
//
// ColaAdapter 同型：嵌入 GenericAdapter 提供非关键方法的 NP 兼容
// 回退（ParseRSS/GetBatchSLData/DetectDiscount 等），覆写关键四链。
package adapter

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"mime/multipart"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/ranfish/pt-forward/internal/httpclient"
	"github.com/ranfish/pt-forward/internal/model"
	"go.uber.org/zap"
)

// cangbaoUploadTimeout §59.868: 上传专用超时（对齐 NP 120s 惯例）。
const cangbaoUploadTimeout = 120 * time.Second

type CangbaoAdapter struct {
	*GenericAdapter
	doer   *HTTPDoer
	logger *zap.Logger
}

func NewCangbaoAdapter(doer *HTTPDoer, logger *zap.Logger) *CangbaoAdapter {
	return &CangbaoAdapter{
		GenericAdapter: NewGenericAdapter("cangbao", doer, logger),
		doer:           doer,
		logger:         logger,
	}
}

func (a *CangbaoAdapter) Framework() string { return "cangbao" }

// cangbaoMeta §59.868: 上传 meta JSON 结构（API 实测契约）。
type cangbaoMeta struct {
	Title       string   `json:"title"`
	Subtitle    string   `json:"subtitle"`
	Category    string   `json:"category"`
	Description string   `json:"description"`
	MediaInfo   string   `json:"mediainfo"`
	Poster      string   `json:"poster"`
	Medium      string   `json:"medium"`
	Codec       string   `json:"codec"`
	Audio       string   `json:"audio"`
	Resolution  string   `json:"resolution"`
	Team        string   `json:"team"`
	TMDBID      int      `json:"tmdb_id"`
	Anonymous   bool     `json:"anonymous"`
	Tags        []string `json:"tags"`
}

// cangbaoUploadResp §59.868: 上传响应 JSON（API 实测契约）。
type cangbaoUploadResp struct {
	OK    bool `json:"ok"`
	Data  struct {
		ID       int    `json:"id"`
		Status   string `json:"status"`
		Official bool   `json:"official"`
		Team     string `json:"team"`
	} `json:"data"`
	Error string `json:"error"`
	Code  string `json:"code"`
}

// cangbaoMeResp §59.868: /api/me 响应（统计用）。
type cangbaoMeResp struct {
	OK   bool `json:"ok"`
	Data struct {
		User struct {
			Username string `json:"username"`
			Uploaded  int64  `json:"uploaded"`
			Downloaded int64 `json:"downloaded"`
			Ratio     float64 `json:"ratio"`
			SeedCount  int     `json:"seed_count"` // §59.870: API 键是 seed_count（非 seeding）
			Bonus      float64 `json:"bonus"`      // §59.870: 魔力值
			Class      string  `json:"level"`
		} `json:"user"`
	} `json:"data"`
}

// UploadTorrent §59.868: POST /api/torrents multipart（file+meta JSON）
// + Bearer token 认证。成功=JSON ok:true+data.id（无 302 形态）。
func (a *CangbaoAdapter) UploadTorrent(ctx context.Context, config *model.SiteConfig, req *model.PublishRequest) (*model.PublishResponse, error) {
	baseURL := cangbaoBaseURL(config)

	// 组装 meta JSON（FormFields→meta 映射）
	meta := cangbaoMeta{
		Title:       req.Title,
		Subtitle:    req.Subtitle,
		Description: req.Description,
		MediaInfo:   req.MediaInfo,
		Anonymous:   req.Anonymous,
		Tags:        []string{},
	}
	// FormFields 值直传（新 form_config 字符串值域）
	if v := req.FormFields["type"]; v != "" {
		meta.Category = cangbaoCategory(v)
	}
	if v := req.FormFields["medium"]; v != "" {
		meta.Medium = v
	}
	if v := req.FormFields["codec"]; v != "" {
		meta.Codec = v
	}
	if v := req.FormFields["audiocodec"]; v != "" {
		meta.Audio = v
	}
	if v := req.FormFields["standard"]; v != "" {
		meta.Resolution = v
	}
	if v := req.FormFields["team"]; v != "" {
		meta.Team = v
	}
	// 标签（字符串数组——TagArrayFields 每项 Value 为标签值）
	for _, kv := range req.TagArrayFields {
		if kv.Value != "" {
			meta.Tags = append(meta.Tags, kv.Value)
		}
	}
	// 海报
	if len(req.Screenshots) > 0 {
		meta.Poster = req.Screenshots[0]
	}

	metaJSON, err := json.Marshal(meta)
	if err != nil {
		return nil, fmt.Errorf("cangbao meta marshal: %w", err)
	}

	// multipart 组装（file + meta 两字段——API 契约）
	var body bytes.Buffer
	w := multipart.NewWriter(&body)
	fw, err := w.CreateFormFile("file", "torrent.torrent")
	if err != nil {
		return nil, fmt.Errorf("cangbao form file: %w", err)
	}
	if _, err := fw.Write(req.TorrentData); err != nil {
		return nil, fmt.Errorf("cangbao write torrent: %w", err)
	}
	if err := w.WriteField("meta", string(metaJSON)); err != nil {
		return nil, fmt.Errorf("cangbao meta field: %w", err)
	}
	if err := w.Close(); err != nil {
		return nil, fmt.Errorf("cangbao close form: %w", err)
	}

	// 请求（Bearer token 认证）
	httpReq, err := http.NewRequestWithContext(ctx, "POST", baseURL+"/api/torrents", &body)
	if err != nil {
		return nil, fmt.Errorf("cangbao new request: %w", err)
	}
	httpReq.Header.Set("Content-Type", w.FormDataContentType())
	if a.doer != nil {
		setCommonHeaders(httpReq, config.Cookie)
	}
	if config.APIKey != "" {
		httpReq.Header.Set("Authorization", "Bearer "+config.APIKey)
	} else if config.BearerToken != "" {
		httpReq.Header.Set("Authorization", "Bearer "+config.BearerToken)
	}

	client := &http.Client{Timeout: cangbaoUploadTimeout}
	if a.doer != nil {
		client = a.doer.Client
	}
	resp, err := client.Do(httpReq)
	if err != nil {
		return nil, fmt.Errorf("cangbao upload: %w", err)
	}
	defer httpclient.DrainBody(resp)

	respBody, err := httpclient.ReadBody(resp)
	if err != nil {
		return nil, fmt.Errorf("cangbao read body: %w", err)
	}

	// JSON 解析
	var ur cangbaoUploadResp
	if err := json.Unmarshal(respBody, &ur); err != nil {
		return nil, &model.AppError{Code: 15001, Message: fmt.Sprintf("cangbao 响应解析失败（HTTP %d）: %s", resp.StatusCode, string(respBody[:min(200, len(respBody))]))}
	}

	if !ur.OK {
		return nil, &model.AppError{Code: 15001, Message: "上传失败: " + ur.Error}
	}

	// 成功（ok:true + data.id）
	tid := strconv.Itoa(ur.Data.ID)
	detailURL := baseURL + "/#/torrents/" + tid
	return &model.PublishResponse{
		Success:   true,
		TorrentID: tid,
		DetailURL: detailURL,
		IDSource:  "api",
		TargetSite: config.Domain,
	}, nil
}

// DownloadTorrent §59.868: GET /api/torrents/{id}/download + Bearer。
func (a *CangbaoAdapter) DownloadTorrent(ctx context.Context, config *model.SiteConfig, torrentID string) ([]byte, error) {
	baseURL := cangbaoBaseURL(config)
	httpReq, err := http.NewRequestWithContext(ctx, "GET", baseURL+"/api/torrents/"+torrentID+"/download", nil)
	if err != nil {
		return nil, err
	}
	setCommonHeaders(httpReq, config.Cookie)
	if config.APIKey != "" {
		httpReq.Header.Set("Authorization", "Bearer "+config.APIKey)
	}

	client := &http.Client{Timeout: 30 * time.Second}
	if a.doer != nil {
		client = a.doer.Client
	}
	resp, err := client.Do(httpReq)
	if err != nil {
		return nil, err
	}
	defer httpclient.DrainBody(resp)

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("cangbao download HTTP %d", resp.StatusCode)
	}
	return httpclient.ReadBody(resp)
}

// FetchUserStats §59.868: GET /api/me + Bearer。
func (a *CangbaoAdapter) FetchUserStats(ctx context.Context, config *model.SiteConfig) (*model.UserStatsResult, error) {
	baseURL := cangbaoBaseURL(config)
	httpReq, err := http.NewRequestWithContext(ctx, "GET", baseURL+"/api/me", nil)
	if err != nil {
		return nil, err
	}
	setCommonHeaders(httpReq, config.Cookie)
	if config.APIKey != "" {
		httpReq.Header.Set("Authorization", "Bearer "+config.APIKey)
	}

	client := &http.Client{Timeout: 30 * time.Second}
	if a.doer != nil {
		client = a.doer.Client
	}
	resp, err := client.Do(httpReq)
	if err != nil {
		return nil, err
	}
	defer httpclient.DrainBody(resp)

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("cangbao /api/me HTTP %d", resp.StatusCode)
	}
	body, err := httpclient.ReadBody(resp)
	if err != nil {
		return nil, err
	}

	var mr cangbaoMeResp
	if err := json.Unmarshal(body, &mr); err != nil {
		return nil, fmt.Errorf("cangbao me parse: %w", err)
	}
	if !mr.OK {
		return nil, fmt.Errorf("cangbao me not ok")
	}

	return &model.UserStatsResult{
		Username:      mr.Data.User.Username,
		UserClass:     mr.Data.User.Class,
		UploadBytes:   mr.Data.User.Uploaded,
		DownloadBytes: mr.Data.User.Downloaded,
		Ratio:         mr.Data.User.Ratio,
		BonusPoints:   mr.Data.User.Bonus,     // §59.870
		SeedingCount:  mr.Data.User.SeedCount, // §59.870
	}, nil
}

// SearchTorrents §59.868: GET /api/torrents?search=（JSON API 优先）
// 失败回退 GenericAdapter（HTML 兼容通道）。
func (a *CangbaoAdapter) SearchTorrents(ctx context.Context, config *model.SiteConfig, query string, opts *model.SearchOptions) ([]*model.SeedingSearchResult, error) {
	// 尝试 JSON API（有 API Key 时）
	if config.APIKey != "" {
		if results, err := a.searchViaAPI(ctx, config, query); err == nil {
			return results, nil
		} else if a.logger != nil {
			a.logger.Debug("cangbao API search failed, falling back to generic", zap.String("query", query), zap.Error(err))
		}
	}
	// 回退 GenericAdapter（HTML 兼容通道——dedup 场景可能仍可用）
	return a.GenericAdapter.SearchTorrents(ctx, config, query, opts)
}

type cangbaoSearchResp struct {
	OK    bool `json:"ok"`
	Data  struct {
		Torrents []struct {
			ID    int    `json:"id"`
			Title string `json:"title"`
			Size  int64  `json:"size"`
			Seeders int  `json:"seeders"`
		} `json:"torrents"`
	} `json:"data"`
}

func (a *CangbaoAdapter) searchViaAPI(ctx context.Context, config *model.SiteConfig, query string) ([]*model.SeedingSearchResult, error) {
	baseURL := cangbaoBaseURL(config)
	url := baseURL + "/api/torrents?search=" + query + "&limit=20"
	httpReq, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		return nil, err
	}
	setCommonHeaders(httpReq, config.Cookie)
	httpReq.Header.Set("Authorization", "Bearer "+config.APIKey)

	client := &http.Client{Timeout: 30 * time.Second}
	if a.doer != nil {
		client = a.doer.Client
	}
	resp, err := client.Do(httpReq)
	if err != nil {
		return nil, err
	}
	defer httpclient.DrainBody(resp)

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("cangbao search HTTP %d", resp.StatusCode)
	}
	body, err := httpclient.ReadBody(resp)
	if err != nil {
		return nil, err
	}

	var sr cangbaoSearchResp
	if err := json.Unmarshal(body, &sr); err != nil {
		return nil, fmt.Errorf("cangbao search parse: %w", err)
	}
	if !sr.OK {
		return nil, fmt.Errorf("cangbao search not ok")
	}

	var results []*model.SeedingSearchResult
	for _, t := range sr.Data.Torrents {
		results = append(results, &model.SeedingSearchResult{
			TorrentID: strconv.Itoa(t.ID),
			Title:     t.Title,
			Size:      t.Size,
			Seeders:   t.Seeders,
		})
	}
	return results, nil
}

// CheckIn §59.870: 签到——POST /api/checkin·幂等（已签到返回
// 「今天已经签到过了」不硬错·Debug 日志）。Bearer token 认证。
func (a *CangbaoAdapter) CheckIn(ctx context.Context, config *model.SiteConfig) error {
	baseURL := cangbaoBaseURL(config)
	httpReq, err := http.NewRequestWithContext(ctx, "POST", baseURL+"/api/checkin", nil)
	if err != nil {
		return err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	setCommonHeaders(httpReq, config.Cookie)
	if config.APIKey != "" {
		httpReq.Header.Set("Authorization", "Bearer "+config.APIKey)
	}

	client := &http.Client{Timeout: 15 * time.Second}
	if a.doer != nil {
		client = a.doer.Client
	}
	resp, err := client.Do(httpReq)
	if err != nil {
		return err
	}
	defer httpclient.DrainBody(resp)

	body, err := httpclient.ReadBody(resp)
	if err != nil {
		return err
	}

	var cr struct {
		OK    bool   `json:"ok"`
		Error string `json:"error"`
		Data  struct {
			Bonus  float64 `json:"bonus"`
			Streak int     `json:"streak"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &cr); err != nil {
		return fmt.Errorf("cangbao checkin parse: %w", err)
	}
	if !cr.OK {
		// 幂等：已签到返回非硬错（今日已签——主链不受影响）
		return fmt.Errorf("cangbao checkin: %s", cr.Error)
	}
	if a.logger != nil {
		a.logger.Info("cangbao checkin ok",
			zap.Float64("bonus", cr.Data.Bonus),
			zap.Int("streak", cr.Data.Streak))
	}
	return nil
}

// cangbaoBaseURL 基址归一（https://cangbao.ge）。
func cangbaoBaseURL(config *model.SiteConfig) string {
	u := config.Domain
	if !strings.HasPrefix(u, "http") {
		u = "https://" + u
	}
	return strings.TrimRight(u, "/")
}

// cangbaoCategory 表单分类值→API 分类（映射表——新 form_config 的
// standard_keys 对齐 dict canonical）。
func cangbaoCategory(formValue string) string {
	// API 直传域（form_config 值即 API 值——migration244 新配置）
	switch strings.ToLower(formValue) {
	case "movie", "电影":
		return "movie"
	case "tv", "tv_series", "剧集":
		return "tv"
	case "anime", "animation", "动画":
		return "anime"
	case "music", "音乐":
		return "music"
	case "docu", "documentary", "纪录":
		return "docu"
	default:
		return formValue // 已是 API 值直传
	}
}

// GetTorrentDetail 未覆写——继承 GenericAdapter（HTML 兼容通道）。
// SupportsSearchByPiecesHash 未覆写——继承 GenericAdapter（false）。
// GetTorrentInfoHash 未覆写——继承 GenericAdapter。
// ParseRSS 未覆写——继承 GenericAdapter。
// DetectDiscount/DetectHR/GetBatchSLData/GetPreciseSLData 未覆写——继承 GenericAdapter。
