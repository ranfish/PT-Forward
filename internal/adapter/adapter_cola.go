// ColaAdapter §59.460 附五（刀2）/ §59.838 附: 可乐（reelcore）独立架构 adapter。
//
// 2026-12-29 获取链迁移：官方契约已切换为 www.colapt.com /api/v1/* +
// X-API-Key（/api-docs contract 40.38.0）。搜索/详情/优惠/统计/下载均走
// open API；旧 MoviePilot 兼容面（api.colapt.com /api/*）不再作为
// ColaAdapter 主通道。无 API Key 时保留 Web JSON（cookie）详情/优惠
// 回退与 GenericAdapter fallback。认证头禁止与 Cookie/Authorization/
// Origin 混带。契约与差距见 docs/32-站点适配器设计/cola.md。
package adapter

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/ranfish/pt-forward/internal/httpclient"
	"github.com/ranfish/pt-forward/internal/model"
	"go.uber.org/zap"
)

// ColaAdapter 组合：GenericAdapter（接口默认实现+HTML fallback）+
// 可乐 open API / Web 回退特化方法；不再依赖 mtorrentCore 兼容面协议层。
type ColaAdapter struct {
	*GenericAdapter
	doer   *HTTPDoer
	logger *zap.Logger
}

func NewColaAdapter(doer *HTTPDoer, logger *zap.Logger) *ColaAdapter {
	return &ColaAdapter{
		GenericAdapter: NewGenericAdapter("cola", doer, logger),
		doer:           doer,
		logger:         logger,
	}
}

func (a *ColaAdapter) Framework() string { return "cola" }

// SearchTorrents 走官方 open API listMedia（www 主机·X-API-Key·read）。
// 无 API Key 时回退 GenericAdapter（HTML 解析，保留应急通道）。
func (a *ColaAdapter) SearchTorrents(ctx context.Context, config *model.SiteConfig, keyword string, opts *model.SearchOptions) ([]*model.SeedingSearchResult, error) {
	if config == nil {
		return nil, configError("可乐站点配置为空")
	}
	if config.APIKey != "" {
		return a.searchViaOpenAPI(ctx, config, keyword, opts)
	}
	return a.GenericAdapter.SearchTorrents(ctx, config, keyword, opts)
}

// DownloadTorrent 分发壳（限流+APIKey 判定）——open API createDownloadLink
// 两步下载：POST download-links 取签名 URL → 无 Key/无 Cookie 裸 GET。
func (a *ColaAdapter) DownloadTorrent(ctx context.Context, config *model.SiteConfig, torrentID string) ([]byte, error) {
	if config == nil {
		return nil, configError("可乐站点配置为空")
	}
	domain := strings.TrimSpace(config.BaseURL)
	if domain == "" {
		domain = strings.TrimSpace(config.Domain)
	}
	if err := httpclient.GlobalDownloadLimiter.AcquireWithLimit(domain, config.DownloadHourlyLimit); err != nil {
		return nil, downloadError("下载限流: "+err.Error(), nil)
	}
	if config.APIKey != "" {
		return a.downloadViaOpenAPI(ctx, config, torrentID)
	}
	return a.GenericAdapter.DownloadTorrent(ctx, config, torrentID)
}

// GetTorrentDetail：优先 open API getTorrent（X-API-Key·read）；无 API Key
// 时保留 Web JSON（同路径 cookie 通道）回退；两者都没有则 Generic fallback。
func (a *ColaAdapter) GetTorrentDetail(ctx context.Context, config *model.SiteConfig, torrentID string) (*model.TorrentDetail, error) {
	if config == nil {
		return nil, configError("可乐站点配置为空")
	}
	if config.APIKey != "" {
		return a.detailViaOpenAPI(ctx, config, torrentID)
	}
	if config.Cookie != "" {
		return a.detailViaWebJSON(ctx, config, torrentID)
	}
	return a.GenericAdapter.GetTorrentDetail(ctx, config, torrentID)
}

// DetectDiscount：优先 open API getTorrent.promotion；无 API Key 时保留
// Web JSON promotion 回退。
func (a *ColaAdapter) DetectDiscount(ctx context.Context, config *model.SiteConfig, torrentID string) (*model.DiscountResult, error) {
	if config == nil {
		return nil, configError("可乐站点配置为空")
	}
	if config.APIKey != "" {
		return a.discountViaOpenAPI(ctx, config, torrentID)
	}
	if config.Cookie != "" {
		return a.discountViaWebPromotion(ctx, config, torrentID)
	}
	return a.GenericAdapter.DetectDiscount(ctx, config, torrentID)
}

// FetchUserStats：open API personalStats（/api/v1/me/stats）一次返回
// 身份/流量/积分/等级/做种数/做种体积——不再走旧 compat profile/peer 链。
func (a *ColaAdapter) FetchUserStats(ctx context.Context, config *model.SiteConfig) (*model.UserStatsResult, error) {
	if config == nil {
		return nil, configError("可乐站点配置为空")
	}
	if config.APIKey == "" {
		return a.GenericAdapter.FetchUserStats(ctx, config)
	}
	return a.statsViaOpenAPI(ctx, config)
}

// colaCrossSeedMaxBatch §59.838: 可乐 open API 单请求上限（info_hashes）。
const colaCrossSeedMaxBatch = 500

// BatchCrossSeedHashes §59.838: 可乐官方 cross-seed 批量反查——
// POST https://<domain>/api/v1/torrents/hashes（www 主机·X-API-Key·
// read scope·禁 Cookie/Authorization/Origin）。只回传 via=source_info_hash
// 的辅种目标行：client_hash→QueryHash（源站 info hash）、info_hash→
// TargetInfoHash（可乐自己的 hash）、id→TorrentID、size_bytes→Size。
func (a *ColaAdapter) BatchCrossSeedHashes(ctx context.Context, config *model.SiteConfig, infoHashes []string) ([]*model.CrossSeedMatchResult, error) {
	if len(infoHashes) == 0 {
		return nil, nil
	}
	if config == nil || config.Domain == "" {
		return nil, adapterError(ErrAdapterConfig, "可乐 crossseed/hashes 需要 Domain（www 主机）", nil)
	}
	if config.APIKey == "" {
		return nil, adapterError(ErrAdapterConfig, "可乐 crossseed/hashes 需要 API Key（read scope）", nil)
	}

	var all []*model.CrossSeedMatchResult
	for start := 0; start < len(infoHashes); start += colaCrossSeedMaxBatch {
		end := start + colaCrossSeedMaxBatch
		if end > len(infoHashes) {
			end = len(infoHashes)
		}
		batch := infoHashes[start:end]

		payload, err := json.Marshal(map[string][]string{"info_hashes": batch})
		if err != nil {
			return nil, parseError("构造 crossseed/hashes 请求失败: "+err.Error(), err)
		}
		var data struct {
			Matched []struct {
				ClientHash string `json:"client_hash"`
				ID         int64  `json:"id"`
				InfoHash   string `json:"info_hash"`
				Via        string `json:"via"`
				SizeBytes  string `json:"size_bytes"`
			} `json:"matched"`
		}
		if err := a.colaOpenAPIJSON(ctx, config, http.MethodPost, "/api/v1/torrents/hashes", payload, &data, "crossseed/hashes"); err != nil {
			return nil, err
		}
		for _, row := range data.Matched {
			if row.Via != "source_info_hash" {
				continue
			}
			size, err := strconv.ParseInt(row.SizeBytes, 10, 64)
			if err != nil {
				return nil, parseError("解析 crossseed/hashes size_bytes 失败: "+row.SizeBytes, err)
			}
			all = append(all, &model.CrossSeedMatchResult{
				QueryHash:      strings.ToLower(row.ClientHash),
				TargetInfoHash: strings.ToLower(row.InfoHash),
				TorrentID:      strconv.FormatInt(row.ID, 10),
				Size:           size,
			})
		}
	}
	return all, nil
}

// ── 官方 open API 契约类型与请求骨架 ──

type colaPromotionSide struct {
	Num json.Number `json:"num"`
	Den json.Number `json:"den"`
}

type colaPromotion struct {
	AccountingApplied bool              `json:"accounting_applied"`
	Download          colaPromotionSide `json:"download"`
	Upload            colaPromotionSide `json:"upload"`
	EndsAt            string            `json:"ends_at"`
}

type colaTorrentJSON struct {
	ID           int64           `json:"id"`
	ReleaseName  string          `json:"release_name"`
	Subtitle     string          `json:"subtitle"`
	Description  string          `json:"description"`
	SizeBytes    string          `json:"size_bytes"`
	InfoHash     string          `json:"info_hash"`
	VideoCodec   string          `json:"video_codec"`
	Audio        []string        `json:"audio"`
	Resolution   string          `json:"resolution"`
	Source       string          `json:"source"`
	ReleaseGroup string          `json:"release_group"`
	MediaInfo    string          `json:"media_info"`
	Screenshots  []string        `json:"screenshots"`
	Tags         []string        `json:"tags"`
	PublishedAt  string          `json:"published_at"`
	Promotion    *colaPromotion  `json:"promotion"`
	Seeders      *int            `json:"seeders"`
	Leechers     *int            `json:"leechers"`
	Files        []colaFileEntry `json:"files"`
}

type colaFileEntry struct {
	Path      string `json:"path"`
	SizeBytes string `json:"size_bytes"`
}

type colaMediaListResponse struct {
	Items []struct {
		BestPromotion *colaPromotion    `json:"best_promotion"`
		Media         *colaMediaItem    `json:"media"` // §59.841 附十: category 对齐预查消费
		Versions      []colaTorrentJSON `json:"versions"`
	} `json:"items"`
	Page       int `json:"page"`
	PageSize   int `json:"page_size"`
	Total      int `json:"total"`
	TotalPages int `json:"total_pages"`
}

func colaOpenAPIBase(config *model.SiteConfig) (string, error) {
	if config == nil || strings.TrimSpace(config.Domain) == "" {
		return "", configError("可乐 open API 需要 Domain（www 主机）")
	}
	host := strings.TrimSpace(config.Domain)
	if !strings.HasPrefix(host, "http://") && !strings.HasPrefix(host, "https://") {
		host = "https://" + host
	}
	return strings.TrimRight(host, "/"), nil
}

// colaOpenAPIJSON 统一 open API 请求：www 主机 + X-API-Key + JSON，
// 不发送 Cookie/Authorization/Origin（认证禁忌）。
func (a *ColaAdapter) colaOpenAPIJSON(ctx context.Context, config *model.SiteConfig, method, path string, payload []byte, out interface{}, op string) error {
	return a.colaOpenAPIJSONStatus(ctx, config, method, path, payload, out, []int{http.StatusOK}, op)
}

// colaOpenAPIJSONStatus 多期望成功码变体（§59.841 附五：download-links
// 站方返回 201 Created——REST POST 创建语义·62940 实证；获取链 GET 恒 200
// 保持严格单码）。
func (a *ColaAdapter) colaOpenAPIJSONStatus(ctx context.Context, config *model.SiteConfig, method, path string, payload []byte, out interface{}, okStatuses []int, op string) error {
	base, err := colaOpenAPIBase(config)
	if err != nil {
		return err
	}
	var body io.Reader
	if payload != nil {
		body = bytes.NewReader(payload)
	}
	req, err := http.NewRequestWithContext(ctx, method, base+path, body)
	if err != nil {
		return networkError("构造可乐 open API 请求失败", err)
	}
	req.Header.Set("User-Agent", httpclient.BrowserUserAgent())
	req.Header.Set("Accept", "application/json")
	setXAPIKey(req, config.APIKey)
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}

	resp, err := a.doer.Client.Do(req)
	if err != nil {
		return networkError("可乐 open API 请求失败", err)
	}
	respBody, readErr := readBody(resp)
	drainBody(resp)
	if readErr != nil {
		return readErr
	}
	ok := false
	for _, s := range okStatuses {
		if resp.StatusCode == s {
			ok = true
			break
		}
	}
	if !ok {
		return colaOpenAPIError(resp, respBody, op)
	}
	if out != nil {
		if err := json.Unmarshal(respBody, out); err != nil {
			return parseError("解析可乐 open API 响应失败: "+err.Error(), err)
		}
	}
	return nil
}

func colaAPIErrorDetails(body []byte) (string, string) {
	var env struct {
		Error struct {
			Code    string `json:"code"`
			Message string `json:"message"`
			Reason  string `json:"reason"`
			Fields  map[string][]struct {
				Reason  string `json:"reason"`
				Message string `json:"message"`
			} `json:"fields"`
		} `json:"error"`
	}
	if err := json.Unmarshal(body, &env); err != nil {
		return "", ""
	}
	// §59.841 附三（62932 重放实证）：fields/reason 是站方结构化错误金子
	// （"API uploads need at least 3 screenshots; there are 0" 精确根因/
	// douban_id_taken 的 title #id）——拼进 detail 供错误文案与回退判定消费。
	detail := env.Error.Message
	if env.Error.Reason != "" {
		detail = env.Error.Reason + ": " + detail
	}
	for field, reasons := range env.Error.Fields {
		for _, r := range reasons {
			fr := r.Reason
			if fr == "" {
				fr = "invalid"
			}
			msg := r.Message
			if msg == "" {
				msg = detail
			}
			detail += fmt.Sprintf(" | %s[%s]: %s", field, fr, msg)
		}
	}
	return env.Error.Code, detail
}

func colaAPIErrorDetail(code, message string) string {
	switch {
	case code != "" && message != "":
		return code + ": " + message
	case code != "":
		return code
	default:
		return message
	}
}

func colaOpenAPIError(resp *http.Response, body []byte, op string) *model.AppError {
	code, message := colaAPIErrorDetails(body)
	detail := colaAPIErrorDetail(code, message)
	suffix := ""
	if detail != "" {
		suffix = "（" + detail + "）"
	}
	retryAfter := resp.Header.Get("Retry-After")

	// 按 code 分支（契约要求），HTTP status 只作无信封兜底。
	switch code {
	case "rate_limited":
		return adapterError(ErrAdapterRateLimit,
			fmtES("可乐 %s rate limit 429（Retry-After: %ss）%s", op, retryAfter, detail), nil)
	case "authentication_required", "invalid_credentials", "api_key_scope_denied",
		"origin_denied", "password_change_required", "permission_denied":
		return authError(fmtES("可乐 %s HTTP %d%s", op, resp.StatusCode, suffix), nil)
	case "not_found":
		return notFoundError(fmtES("可乐 %s HTTP %d%s", op, resp.StatusCode, suffix))
	}

	switch resp.StatusCode {
	case http.StatusTooManyRequests:
		return adapterError(ErrAdapterRateLimit,
			fmtES("可乐 %s rate limit 429（Retry-After: %ss）%s", op, retryAfter, detail), nil)
	case http.StatusUnauthorized, http.StatusForbidden:
		return authError(fmtES("可乐 %s HTTP %d%s", op, resp.StatusCode, suffix), nil)
	case http.StatusNotFound:
		return notFoundError(fmtES("可乐 %s HTTP %d%s", op, resp.StatusCode, suffix))
	default:
		return httpError(fmtES("可乐 %s HTTP %d%s", op, resp.StatusCode, suffix), nil)
	}
}

// ── 获取链（open API）──

func (a *ColaAdapter) searchViaOpenAPI(ctx context.Context, config *model.SiteConfig, keyword string, opts *model.SearchOptions) ([]*model.SeedingSearchResult, error) {
	maxResults := 50
	page := 1
	if opts != nil {
		if opts.MaxResults > 0 {
			maxResults = opts.MaxResults
		}
		if opts.Page > 0 {
			page = opts.Page
		}
	}
	pageSize := maxResults
	if pageSize > 25 {
		pageSize = 25
	}
	if pageSize < 1 {
		pageSize = 1
	}

	var results []*model.SeedingSearchResult
	for len(results) < maxResults {
		params := url.Values{}
		params.Set("page", strconv.Itoa(page))
		params.Set("page_size", strconv.Itoa(pageSize))
		params.Set("view", "torrents")
		if kw := strings.TrimSpace(keyword); kw != "" {
			params.Set("q", kw)
		}
		if opts != nil {
			if sort := colaSearchSort(opts.SortBy); sort != "" {
				params.Set("sort", sort)
			}
			if category := colaSearchCategory(opts.Category); category != "" {
				params.Set("category", category)
			}
		}

		var resp colaMediaListResponse
		if err := a.colaOpenAPIJSON(ctx, config, http.MethodGet, "/api/v1/media?"+params.Encode(), nil, &resp, "media"); err != nil {
			return nil, err
		}
		for i := range resp.Items {
			item := &resp.Items[i]
			for j := range item.Versions {
				v := &item.Versions[j]
				promo := v.Promotion
				if promo == nil {
					promo = item.BestPromotion
				}
				r := colaVersionToSearchResult(v, promo)
				if r == nil {
					continue
				}
				if opts != nil && opts.FreeOnly && !r.Discount.IsFree() {
					continue
				}
				results = append(results, r)
				if len(results) >= maxResults {
					break
				}
			}
			if len(results) >= maxResults {
				break
			}
		}
		if len(results) >= maxResults || len(resp.Items) == 0 || resp.TotalPages <= page {
			break
		}
		page++
	}
	return results, nil
}

func colaSearchSort(sortBy string) string {
	switch strings.ToLower(strings.TrimSpace(sortBy)) {
	case "latest", "time", "date", "published", "created":
		return "latest"
	case "title", "name":
		return "title"
	case "year":
		return "year"
	case "size":
		return "size"
	case "seeders", "seeder":
		return "seeders"
	case "leechers":
		return "leechers"
	case "completions":
		return "completions"
	default:
		return ""
	}
}

// colaSearchCategory 把跨站通用分类输入收敛到 open API 的 category 枚举；
// 未知值直接省略（open API 对未知 category 返回 400 invalid_request）。
func colaSearchCategory(category string) string {
	parts := strings.FieldsFunc(category, func(r rune) bool {
		return r == ',' || r == ';' || r == '|'
	})
	mapped := make([]string, 0, len(parts))
	seen := map[string]bool{}
	for _, part := range parts {
		key := strings.ToLower(strings.TrimSpace(part))
		var canonical string
		switch key {
		case "anime", "动画", "动漫":
			canonical = "anime"
		case "movie", "movies", "电影":
			canonical = "movie"
		case "tv", "series", "剧集", "电视剧":
			canonical = "tv"
		case "variety", "综艺":
			canonical = "variety"
		case "documentary", "纪录片":
			canonical = "documentary"
		case "other", "其他":
			canonical = "other"
		}
		if canonical != "" && !seen[canonical] {
			seen[canonical] = true
			mapped = append(mapped, canonical)
		}
	}
	return strings.Join(mapped, ",")
}

func colaVersionToSearchResult(v *colaTorrentJSON, promo *colaPromotion) *model.SeedingSearchResult {
	if v == nil || v.ID == 0 {
		return nil
	}
	r := &model.SeedingSearchResult{
		TorrentID: strconv.FormatInt(v.ID, 10),
		Title:     v.ReleaseName,
		Size:      parseSizeString(v.SizeBytes),
		Discount:  colaPromotionDiscountLevel(promo),
	}
	if v.Seeders != nil {
		r.Seeders = *v.Seeders
	}
	if v.Leechers != nil {
		r.Leechers = *v.Leechers
	}
	if v.PublishedAt != "" {
		if t, err := time.Parse(time.RFC3339, v.PublishedAt); err == nil {
			r.PublishAt = t
		}
	}
	return r
}

func (a *ColaAdapter) statsViaOpenAPI(ctx context.Context, config *model.SiteConfig) (*model.UserStatsResult, error) {
	var p struct {
		User struct {
			Username string `json:"username"`
		} `json:"user"`
		ClassName             *string `json:"class_name"`
		BilledUploadedBytes   string  `json:"billed_uploaded_bytes"`
		BilledDownloadedBytes string  `json:"billed_downloaded_bytes"`
		Ratio                 *string `json:"ratio"`
		PointsBalance         string  `json:"points_balance"`
		Seeding               int     `json:"seeding"`
		SeedingBytes          string  `json:"seeding_bytes"`
	}
	if err := a.colaOpenAPIJSON(ctx, config, http.MethodGet, "/api/v1/me/stats", nil, &p, "me/stats"); err != nil {
		return nil, err
	}
	stats := &model.UserStatsResult{
		Username:      p.User.Username,
		UploadBytes:   parseSizeString(p.BilledUploadedBytes),
		DownloadBytes: parseSizeString(p.BilledDownloadedBytes),
		SeedingCount:  p.Seeding,
		SeedingSize:   parseSizeString(p.SeedingBytes),
	}
	if p.ClassName != nil {
		stats.UserClass = *p.ClassName
	}
	ratioParsed := false
	if p.Ratio != nil && strings.TrimSpace(*p.Ratio) != "" {
		if ratio, err := strconv.ParseFloat(strings.TrimSpace(*p.Ratio), 64); err == nil {
			stats.Ratio = ratio
			ratioParsed = true
		}
	}
	if !ratioParsed && stats.DownloadBytes > 0 {
		stats.Ratio = float64(stats.UploadBytes) / float64(stats.DownloadBytes)
	}
	if strings.TrimSpace(p.PointsBalance) != "" {
		stats.BonusPoints, _ = strconv.ParseFloat(strings.TrimSpace(p.PointsBalance), 64)
	}

	// §59.838 附：做种数优先走 listMySeeding（live peer 总数）；tracker
	// peers 不可读时端点返回 503，按契约回落到 me/stats 的投影值。
	var seeding struct {
		Total int `json:"total"`
	}
	if err := a.colaOpenAPIJSON(ctx, config, http.MethodGet, "/api/v1/me/seeding?page_size=1", nil, &seeding, "me/seeding"); err == nil {
		stats.SeedingCount = seeding.Total
	} else if a.logger != nil {
		a.logger.Debug("cola me/seeding unavailable, fallback to me/stats projection",
			zap.Error(err))
	}
	return stats, nil
}

func (a *ColaAdapter) detailViaOpenAPI(ctx context.Context, config *model.SiteConfig, torrentID string) (*model.TorrentDetail, error) {
	var d colaTorrentJSON
	path := "/api/v1/torrents/" + url.PathEscape(torrentID)
	if err := a.colaOpenAPIJSON(ctx, config, http.MethodGet, path, nil, &d, "getTorrent"); err != nil {
		return nil, err
	}
	return colaTorrentToDetail(&d), nil
}

func (a *ColaAdapter) discountViaOpenAPI(ctx context.Context, config *model.SiteConfig, torrentID string) (*model.DiscountResult, error) {
	var d struct {
		Promotion *colaPromotion `json:"promotion"`
	}
	path := "/api/v1/torrents/" + url.PathEscape(torrentID)
	if err := a.colaOpenAPIJSON(ctx, config, http.MethodGet, path, nil, &d, "getTorrent"); err != nil {
		return nil, err
	}
	return colaDiscountFromPromotion(d.Promotion), nil
}

func (a *ColaAdapter) downloadViaOpenAPI(ctx context.Context, config *model.SiteConfig, torrentID string) ([]byte, error) {
	var lastErr error
	for attempt := 0; attempt < 2; attempt++ {
		var link struct {
			DownloadURL string `json:"download_url"`
		}
		path := "/api/v1/torrents/" + url.PathEscape(torrentID) + "/download-links"
		// §59.841 附五: download-links 成功码 201 Created（REST POST 创建
		// 语义·62940 实证——旧单码 200 判定把 201 当错误→推种三连失败）
		if err := a.colaOpenAPIJSONStatus(ctx, config, http.MethodPost, path, nil, &link,
			[]int{http.StatusOK, http.StatusCreated}, "download-links"); err != nil {
			return nil, err
		}
		if strings.TrimSpace(link.DownloadURL) == "" {
			return nil, downloadError("下载链接为空", nil)
		}

		// 签名下载 URL 自含授权：禁止带 X-API-Key / Cookie（契约明示无需会话）。
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, link.DownloadURL, nil)
		if err != nil {
			return nil, networkError("构造种子下载请求失败", err)
		}
		req.Header.Set("User-Agent", httpclient.BrowserUserAgent())
		resp, err := a.doer.Client.Do(req)
		if err != nil {
			return nil, downloadError("下载种子失败", err)
		}
		body, readErr := io.ReadAll(io.LimitReader(resp.Body, 50*1024*1024))
		drainBody(resp)
		if readErr != nil {
			return nil, downloadError("读取种子数据失败", readErr)
		}
		if resp.StatusCode == http.StatusOK {
			if len(body) == 0 {
				return nil, &model.AppError{Code: 15001, Message: "种子数据为空"}
			}
			return body, nil
		}
		errObj := colaOpenAPIError(resp, body, "download")
		if attempt == 0 && resp.StatusCode == http.StatusUnauthorized {
			lastErr = errObj
			continue
		}
		if resp.StatusCode == http.StatusNotFound {
			return nil, notFoundError("种子不存在或已被删除")
		}
		return nil, errObj
	}
	if lastErr != nil {
		return nil, lastErr
	}
	return nil, downloadError("下载种子失败", nil)
}

// ── promotion → 优惠档位 ──

func colaPromotionRatio(side colaPromotionSide) (float64, bool) {
	den, err := side.Den.Float64()
	if err != nil || den <= 0 {
		return 1, false
	}
	num, err := side.Num.Float64()
	if err != nil || num < 0 {
		return 1, false
	}
	return num / den, true
}

func colaNearRatio(a, b float64) bool {
	return math.Abs(a-b) < 1e-9
}

func colaPromotionDiscountLevel(p *colaPromotion) model.DiscountLevel {
	if p == nil {
		return model.DiscountNone
	}
	down, ok := colaPromotionRatio(p.Download)
	if !ok {
		return model.DiscountNone
	}
	up, _ := colaPromotionRatio(p.Upload)
	switch {
	case down == 0 && up > 1+1e-9:
		return model.Discount2xFree
	case down == 0:
		return model.DiscountFree
	case colaNearRatio(down, 0.5) && up > 1+1e-9:
		return model.Discount2x50
	case colaNearRatio(down, 0.5):
		return model.DiscountPercent50
	case colaNearRatio(down, 0.25):
		return model.DiscountPercent25
	case colaNearRatio(down, 0.3):
		return model.DiscountPercent30
	case colaNearRatio(down, 0.7):
		return model.DiscountPercent70
	case colaNearRatio(down, 0.75):
		return model.DiscountPercent75
	case up > 1+1e-9:
		return model.Discount2xUp
	default:
		return model.DiscountNone
	}
}

func colaDiscountFromPromotion(p *colaPromotion) *model.DiscountResult {
	res := &model.DiscountResult{Level: colaPromotionDiscountLevel(p), Multiplier: 1}
	if p == nil {
		return res
	}
	if down, ok := colaPromotionRatio(p.Download); ok {
		res.Multiplier = down
	}
	if strings.TrimSpace(p.EndsAt) != "" {
		if t, err := time.Parse(time.RFC3339, strings.TrimSpace(p.EndsAt)); err == nil {
			res.FreeEndAt = &t
		}
	}
	return res
}

func colaTorrentToDetail(d *colaTorrentJSON) *model.TorrentDetail {
	detail := &model.TorrentDetail{
		Title:        d.ReleaseName,
		Subtitle:     d.Subtitle,
		Description:  d.Description,
		Size:         parseSizeString(d.SizeBytes),
		InfoHash:     strings.ToLower(d.InfoHash),
		Codec:        d.VideoCodec,
		Resolution:   d.Resolution,
		Source:       d.Source,
		ReleaseGroup: d.ReleaseGroup,
		MediaInfo:    d.MediaInfo,
		Screenshots:  d.Screenshots,
		Tags:         d.Tags,
	}
	if len(d.Audio) > 0 {
		detail.AudioCodec = d.Audio[0]
	}
	if strings.TrimSpace(d.PublishedAt) != "" {
		if t, err := time.Parse(time.RFC3339, strings.TrimSpace(d.PublishedAt)); err == nil {
			detail.PublishedAt = &t
		}
	}
	for _, f := range d.Files {
		detail.FileTree = append(detail.FileTree, model.FileInfo{
			Path: f.Path,
			Size: parseSizeString(f.SizeBytes),
		})
	}
	return detail
}

// discountViaWebPromotion §59.460 附三（无 API Key 的历史回退）: Web 面
// 详情 promotion 结构解析——与 open API promotion 同构，复用统一映射。
func (a *ColaAdapter) discountViaWebPromotion(ctx context.Context, config *model.SiteConfig, torrentID string) (*model.DiscountResult, error) {
	host := config.Domain
	if !strings.HasPrefix(host, "http") {
		host = "https://" + host
	}
	u := strings.TrimRight(host, "/") + "/api/v1/torrents/" + url.PathEscape(torrentID)
	req, err := http.NewRequestWithContext(ctx, "GET", u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", httpclient.BrowserUserAgent())
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Cookie", config.Cookie)

	resp, err := a.doer.Client.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { drainBody(resp) }()
	if resp.StatusCode != http.StatusOK {
		return nil, httpError(fmtES("web promotion HTTP %d", resp.StatusCode), nil)
	}
	body, err := readBody(resp)
	if err != nil {
		return nil, err
	}
	var d struct {
		Promotion *colaPromotion `json:"promotion"`
	}
	if err := json.Unmarshal(body, &d); err != nil {
		return nil, parseError("解析 Web 面优惠失败", err)
	}
	return colaDiscountFromPromotion(d.Promotion), nil
}

// detailViaWebJSON §59.460 附五（无 API Key 的历史回退）: Web 面详情端点
// 直连——GET https://<domain>/api/v1/torrents/{id}（cookie 通道）。Web 面
// 判浏览器请求：带 cookie+浏览器 UA，禁止 x-api-key 混带。
func (a *ColaAdapter) detailViaWebJSON(ctx context.Context, config *model.SiteConfig, torrentID string) (*model.TorrentDetail, error) {
	host := config.Domain
	if !strings.HasPrefix(host, "http") {
		host = "https://" + host
	}
	u := strings.TrimRight(host, "/") + "/api/v1/torrents/" + url.PathEscape(torrentID)
	req, err := http.NewRequestWithContext(ctx, "GET", u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", httpclient.BrowserUserAgent())
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Cookie", config.Cookie)

	resp, err := a.doer.Client.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { drainBody(resp) }()
	if resp.StatusCode != http.StatusOK {
		return nil, httpError(fmtES("web detail HTTP %d", resp.StatusCode), nil)
	}
	body, err := readBody(resp)
	if err != nil {
		return nil, err
	}
	var d colaTorrentJSON
	if err := json.Unmarshal(body, &d); err != nil {
		return nil, parseError("解析 Web 面详情失败", err)
	}
	return colaTorrentToDetail(&d), nil
}
