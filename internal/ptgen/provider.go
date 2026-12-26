package ptgen

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/ranfish/pt-forward/internal/httpclient"
	"github.com/ranfish/pt-forward/internal/middleware"
	"github.com/ranfish/pt-forward/internal/model"
	"go.uber.org/zap"
	"gorm.io/gorm"
)

type Provider struct {
	db           *gorm.DB
	logger       *zap.Logger
	client       *http.Client
	endpoints    []string
	apiKey       string
	cacheMaxDays int
	settingsRepo SettingGetter // §59.656 刀1：TTL 键化（读侧）
}

var defaultPTGenEndpoints = []string{}

// SettingGetter §59.656 刀1：ptgen TTL 键化（读侧）——设置读取接口
type SettingGetter interface {
	Get(ctx context.Context, key string) (string, error)
}

const defaultPTGenCacheDays = 30

func NewProvider(db *gorm.DB, logger *zap.Logger, settingsRepo SettingGetter) *Provider {
	return &Provider{
		db:           db,
		logger:       logger,
		client:       &http.Client{Timeout: 30 * time.Second},
		endpoints:    defaultPTGenEndpoints,
		cacheMaxDays: defaultPTGenCacheDays,
	}
}

func (p *Provider) SetEndpoints(raw string) {
	if raw == "" {
		return
	}
	parts := strings.Split(raw, "#")
	var eps []string
	for _, s := range parts {
		s = strings.TrimSpace(s)
		if s != "" {
			eps = append(eps, s)
		}
	}
	if len(eps) > 0 {
		p.endpoints = eps
	}
}

func (p *Provider) SetCacheMaxDays(days int) {
	if days > 0 {
		p.cacheMaxDays = days
	}
}

func (p *Provider) SetAPIKey(key string) {
	p.apiKey = strings.TrimSpace(key)
}

// SetHTTPClientForTest 测试注入自定义 http.Client（代理等）
func (p *Provider) SetHTTPClientForTest(c *http.Client) { p.client = c }

// Query §59.173: 缓存优先查询（30 天 TTL 内命中不外呼 API）。
func (p *Provider) Query(ctx context.Context, query string) (*model.PTGenResult, error) {
	return p.query(ctx, query, false)
}

// QueryForce §59.173: 强制刷新——绕缓存直连 API，结果写穿缓存（TTL 重计）。
// "点了重获就要新的"按钮语义；失败不回退缓存（错误直达用户，旧数据仍在库）。
func (p *Provider) QueryForce(ctx context.Context, query string) (*model.PTGenResult, error) {
	return p.query(ctx, query, true)
}

func (p *Provider) query(ctx context.Context, query string, force bool) (*model.PTGenResult, error) {
	if query == "" {
		return nil, &model.AppError{Code: 40001, Message: "query is empty"}
	}

	if !force {
		cached, err := p.getCache(ctx, query)
		if err == nil && cached != nil {
			result := &model.PTGenResult{
				ChineseTitle: cached.ChineseTitle,
				PosterURL:    cached.PosterURL,
				DoubanURL:    cached.DoubanURL,
				IMDBURL:      cached.IMDbURL,
				RawBBCode:    cached.BBCode,
				Source:       cached.Source,
				Cached:       true,
			}
			if cached.JSONData != "" {
				if jsonErr := json.Unmarshal([]byte(cached.JSONData), result); jsonErr != nil {
					return nil, fmt.Errorf("parse cached ptgen data: %w", jsonErr)
				}
				result.Cached = true
			}
			// §59.237 附: 缓存路径同样 enrich——旧缓存 JSONData 无 translated_titles
			// 键（v0.0.974 前落盘），TranslatedTitles 丢失致译名恒空（fnos 5/862）。
			// RawBBCode 缓存有——enrich 无条件补提（免疫 JSONData 覆盖）。
			enrichFromBBCode(result)
			return result, nil
		}
	}

	result, err := p.queryRemote(ctx, query)
	if err != nil {
		return nil, err
	}

	// §56.16: 用 ParseBBCodeFormat 从 RawBBCode 补充空字段
	if result != nil && result.RawBBCode != "" {
		enrichFromBBCode(result)
	}

	if err := p.saveCache(ctx, query, result); err != nil {
		p.logger.Warn("ptgen cache save failed", zap.Error(err))
	}

	return result, nil
}

func (p *Provider) SupportsNameSearch() bool {
	return true
}

// reTranslatedNamesLine §59.237: ◎译名行完整内容（[\s　] 全角空格字符类——
// §59.168 U+3000 教训）。
var reTranslatedNamesLine = regexp.MustCompile(`◎译[\s　]*名[\s　　]*([^\n]+)`)

// enrichFromBBCode §56.16: 用 ParseBBCodeFormat 从 RawBBCode 补充 PTGenResult 空字段。
func enrichFromBBCode(result *model.PTGenResult) {
	parsed := ParseBBCodeFormat(result.RawBBCode)
	if parsed == nil {
		return
	}
	// §59.237: TranslatedTitles 独立行提取——◎译名行完整内容是唯一真源。
	// 不复用 parsed.ForeignTitle：bbcode_parser 的 字段映射是 kdouban
	// 反置语义（片名→Foreign/译名→Chinese——朋友站卡片惯例），doubaninfo
	// PTGen 是正置（片名=中文）——同一解析器两种端点语义，独立正则免疫。
	if m := reTranslatedNamesLine.FindStringSubmatch(result.RawBBCode); m != nil {
		result.TranslatedTitles = strings.TrimSpace(m[1])
	}
	if result.ChineseTitle == "" {
		result.ChineseTitle = parsed.ChineseTitle
	}
	if result.Year == "" {
		result.Year = parsed.Year
	}
	if result.Playdate == "" {
		result.Playdate = parsed.Playdate
	}
	if len(result.Region) == 0 {
		result.Region = parsed.Region
	}
	if len(result.Genre) == 0 {
		result.Genre = parsed.Genre
	}
	if result.Duration == "" {
		result.Duration = parsed.Duration
	}
	if result.IMDBRating == "" {
		result.IMDBRating = parsed.IMDBRating
	}
	if result.DoubanRating == "" {
		result.DoubanRating = parsed.DoubanRating
	}
	if result.PosterURL == "" {
		result.PosterURL = parsed.PosterURL
	}
	if len(result.Director) == 0 {
		result.Director = parsed.Director
	}
	if len(result.Cast) == 0 {
		result.Cast = parsed.Cast
	}
	if result.Introduction == "" {
		result.Introduction = parsed.Introduction
	}
}

func (p *Provider) queryRemote(ctx context.Context, query string) (*model.PTGenResult, error) {
	endpoints := p.endpoints
	if len(endpoints) == 0 {
		endpoints = defaultPTGenEndpoints
	}
	if len(endpoints) == 0 && p.db != nil {
		var epVal, keyVal string
		p.db.WithContext(ctx).Raw("SELECT value FROM system_settings WHERE key = 'ptgen_endpoints' LIMIT 1").Scan(&epVal)
		p.db.WithContext(ctx).Raw("SELECT value FROM system_settings WHERE key = 'ptgen_api_key' LIMIT 1").Scan(&keyVal)
		if keyVal != "" && p.apiKey == "" {
			p.apiKey = keyVal
		}
		for _, s := range strings.Split(epVal, "#") {
			s = strings.TrimSpace(s)
			if s != "" {
				endpoints = append(endpoints, s)
			}
		}
	}
	if len(endpoints) == 0 {
		return nil, ptgenError(ErrPTGenResponse, "no PTGen endpoint configured", nil)
	}

	var lastErr error
	for _, endpointLine := range endpoints {
		result, err := p.queryEndpoint(ctx, endpointLine, query)
		if err != nil {
			// §59.677 附（复审泄漏①）：日志记净化值（原 endpoint 变量=
			// 原始配置行含 |key——拆分在 queryEndpoint 内·调用方日志曾落
			// 全值。探针实证「endpoint":"http://x|SECRET_KEY"」）。
			clean, _, _ := parseEndpointLine(endpointLine, "")
			p.logger.Debug("ptgen endpoint failed",
				zap.String("endpoint", clean),
				zap.Error(err),
			)
			lastErr = err
			continue
		}
		return result, nil
	}

	return nil, ptgenError(ErrPTGenRemote, "all PTGen endpoints failed", lastErr)
}

// parseEndpointLine §59.677 附（复审 V-02 残留+泄漏①③）：行内 key 拆分+
// scheme 校验单点（queryEndpoint 与 QueryIMDbForEnglish 两消费路径共用）。
// 返回净化 endpoint（日志安全——调用方日志/错误消息零 |key/userinfo 回填）。
func parseEndpointLine(endpointLine, fallbackKey string) (endpoint, key string, vErr error) {
	endpoint = endpointLine
	key = fallbackKey
	if idx := strings.Index(endpointLine, "|"); idx >= 0 {
		endpoint = strings.TrimSpace(endpointLine[:idx])
		key = strings.TrimSpace(endpointLine[idx+1:])
	}
	endpoint = strings.TrimRight(endpoint, "/")
	// §59.677 审计79 V-02：endpoint scheme 校验（76 定案 A 口径——
	// ValidateSafeURL=scheme+host+userinfo 拒绝〔78 观察①收口〕。私网
	// 放行=PTGen 开源可自建；行内 key 经 | 拆分已剥离——校验作用于纯
	// endpoint 零冲突）。
	if err := middleware.ValidateSafeURL(endpoint); err != nil {
		// §59.677 附（复审泄漏③）：错误消息不回填 endpoint 全值（userinfo
		// 形态下=URL 内嵌凭据入日志）——ValidateSafeURL 自身的 err 已含
		// 拒绝原因且不含 URL 值。
		return "", "", fmt.Errorf("endpoint 被安全策略拒绝: %w", err)
	}
	return endpoint, key, nil
}

// sanitizeURLError79 §59.677 附（复审泄漏②）：url.Error 剥离 URL 部分
// （URL 字符串可能携带 path 内凭据——cspt token 形态）。保留底层错误
// （dial tcp/timeout——排障类别信息）。
func sanitizeURLError79(err error) error {
	var ue *url.Error
	if errors.As(err, &ue) {
		return ue.Err
	}
	return err
}

func (p *Provider) queryEndpoint(ctx context.Context, endpointLine, query string) (*model.PTGenResult, error) {
	endpoint, key, err := parseEndpointLine(endpointLine, p.apiKey)
	if err != nil {
		return nil, ptgenError(ErrPTGenEndpoint, err.Error(), nil)
	}

	if strings.Contains(endpoint, "doubaninfo") {
		return p.queryDoubanInfo(ctx, endpoint, key, query)
	}
	if strings.Contains(endpoint, "cspt.top") {
		return p.queryCspt(ctx, endpoint, key, query)
	}
	return p.queryStandard(ctx, endpoint, query)
}

func (p *Provider) queryStandard(ctx context.Context, endpoint, query string) (*model.PTGenResult, error) {
	payload := map[string]string{"query": query}
	body, _ := json.Marshal(payload)

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := p.client.Do(req)
	if err != nil {
		return nil, ptgenError(ErrPTGenRemote, fmt.Sprintf("request %s", endpoint), err)
	}
	respBody, err := httpclient.ReadBody(resp)
	httpclient.DrainBody(resp)
	if err != nil {
		return nil, ptgenError(ErrPTGenResponse, "read response", err)
	}

	if resp.StatusCode != http.StatusOK {
		return nil, ptgenError(ErrPTGenResponse, fmt.Sprintf("HTTP %d: %s", resp.StatusCode, string(respBody)), nil)
	}

	var raw map[string]any
	if err := json.Unmarshal(respBody, &raw); err != nil {
		return nil, ptgenError(ErrPTGenResponse, "decode response", err)
	}

	result := &model.PTGenResult{Source: endpoint}

	if title, ok := raw["chinese_title"].(string); ok {
		result.ChineseTitle = title
	}
	if title, ok := raw["foreign_title"].(string); ok {
		result.ForeignTitle = title
	}
	if year, ok := raw["year"].(string); ok {
		result.Year = year
	}
	if poster, ok := raw["poster"].(string); ok {
		result.PosterURL = poster
	}
	if douban, ok := raw["douban_url"].(string); ok {
		result.DoubanURL = douban
	}
	if imdb, ok := raw["imdb_url"].(string); ok {
		result.IMDBURL = imdb
	}
	if imdbID, ok := raw["imdb_id"].(string); ok {
		result.IMDBID = imdbID
	}
	if doubanRating, ok := raw["douban_rating"].(string); ok {
		result.DoubanRating = doubanRating
	}
	if imdbRating, ok := raw["imdb_rating"].(string); ok {
		result.IMDBRating = imdbRating
	}
	if intro, ok := raw["introduction"].(string); ok {
		result.Introduction = intro
	}
	if bbcode, ok := raw["bbcode"].(string); ok {
		result.RawBBCode = bbcode
	}
	if region, ok := raw["region"].([]any); ok {
		for _, r := range region {
			if s, ok := r.(string); ok {
				result.Region = append(result.Region, s)
			}
		}
	}
	if genre, ok := raw["genre"].([]any); ok {
		for _, g := range genre {
			if s, ok := g.(string); ok {
				result.Genre = append(result.Genre, s)
			}
		}
	}
	if director, ok := raw["director"].([]any); ok {
		for _, d := range director {
			if s, ok := d.(string); ok {
				result.Director = append(result.Director, s)
			}
		}
	}

	return result, nil
}

// isIMDbQuery §59.815: 检测 query 是否 IMDb 形态——tt 前缀 ID（如 tt9603208）
// 或含 imdb.com 的 URL（如 https://www.imdb.com/title/tt9603208/）。
// 豆影对 IMDb 输入默认返回英文；调用方据此追加 &douban=1 强制中文。
func isIMDbQuery(query string) bool {
	q := strings.ToLower(query)
	return strings.HasPrefix(q, "tt") || strings.Contains(q, "imdb.com")
}

func (p *Provider) queryDoubanInfo(ctx context.Context, endpoint, key, query string) (*model.PTGenResult, error) {
	sep := "?"
	if strings.Contains(endpoint, "?") {
		sep = "&"
	}
	params := url.Values{}
	params.Set("url", query)

	// §59.815: IMDb 输入追加 &douban=1 强制中文模式——豆影对 IMDb 默认
	// 返回英文原始数据（Mode B）；&douban 反推豆瓣返回中文（冷门条目 TMDB
	// 中文兜底）。豆瓣/TMDB/片名查询不加（本来就中文/自匹配）。
	if isIMDbQuery(query) {
		params.Set("douban", "1")
	}

	reqURL := endpoint + sep + params.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, reqURL, nil)
	if err != nil {
		return nil, err
	}
	if key != "" {
		req.Header.Set("X-API-KEY", key)
	}

	resp, err := p.client.Do(req)
	if err != nil {
		return nil, ptgenError(ErrPTGenRemote, fmt.Sprintf("request %s", endpoint), err)
	}
	respBody, err := httpclient.ReadBody(resp)
	httpclient.DrainBody(resp)
	if err != nil {
		return nil, ptgenError(ErrPTGenResponse, "read response", err)
	}

	if resp.StatusCode == 429 {
		return nil, ptgenError(ErrPTGenRemote, fmt.Sprintf("rate limited (429): %s", string(respBody)), nil)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, ptgenError(ErrPTGenResponse, fmt.Sprintf("HTTP %d: %s", resp.StatusCode, string(respBody)), nil)
	}

	var raw map[string]any
	if err := json.Unmarshal(respBody, &raw); err != nil {
		return nil, ptgenError(ErrPTGenResponse, "decode response", err)
	}

	if success, ok := raw["success"].(bool); ok && !success {
		return nil, ptgenError(ErrPTGenResponse, fmt.Sprintf("API error: %v", raw["error"]), nil)
	}

	result := &model.PTGenResult{Source: endpoint}

	if title, ok := raw["chinese_title"].(string); ok {
		result.ChineseTitle = title
	}
	if title, ok := raw["foreign_title"].(string); ok {
		result.ForeignTitle = title
	}
	if title, ok := raw["title"].(string); ok && result.ChineseTitle == "" {
		result.ChineseTitle = title
	}
	if year, ok := raw["year"].(string); ok {
		result.Year = year
	}
	if poster, ok := raw["poster"].(string); ok {
		result.PosterURL = poster
	}
	if cover, ok := raw["cover"].(string); ok && result.PosterURL == "" {
		result.PosterURL = cover
	}
	if site, ok := raw["site"].(string); ok {
		if sid, ok2 := raw["sid"].(string); ok2 && site == "douban" {
			result.DoubanURL = "https://movie.douban.com/subject/" + sid + "/"
		}
	}
	if douban, ok := raw["douban_url"].(string); ok {
		result.DoubanURL = douban
	}
	if imdbID, ok := raw["imdb_id"].(string); ok {
		result.IMDBID = imdbID
		result.IMDBURL = "https://www.imdb.com/title/" + imdbID + "/"
	}
	if imdb, ok := raw["imdb_url"].(string); ok {
		result.IMDBURL = imdb
	}
	if doubanRating, ok := raw["douban_rating"].(string); ok {
		result.DoubanRating = doubanRating
	}
	if imdbRating, ok := raw["imdb_rating"].(string); ok {
		result.IMDBRating = imdbRating
	}
	if summary, ok := raw["summary"].(string); ok {
		result.Introduction = summary
	}
	if intro, ok := raw["introduction"].(string); ok && result.Introduction == "" {
		result.Introduction = intro
	}
	result.RawBBCode = parseBBCodeField(raw)
	if region, ok := raw["region"].(string); ok && region != "" {
		result.Region = append(result.Region, region)
	}
	if regionArr, ok := raw["region"].([]any); ok {
		for _, r := range regionArr {
			if s, ok := r.(string); ok {
				result.Region = append(result.Region, s)
			}
		}
	}
	if genre, ok := raw["genre"].([]any); ok {
		for _, g := range genre {
			if s, ok := g.(string); ok {
				result.Genre = append(result.Genre, s)
			}
		}
	}
	if genreStr, ok := raw["genre"].(string); ok && genreStr != "" {
		result.Genre = append(result.Genre, genreStr)
	}
	if director, ok := raw["director"].([]any); ok {
		for _, d := range director {
			if s, ok := d.(string); ok {
				result.Director = append(result.Director, s)
			}
		}
	}

	return result, nil
}

// parseBBCodeField BBCode 字段解析（§59.46 统一口径）：
// bbcode 优先，format 兜底——doubaninfo 字段名是 format（实测 652 字符完整 ◎
// 文档），cspt 亦用 format；PTNexus 同款（format/content）。
func parseBBCodeField(raw map[string]any) string {
	if v, ok := raw["bbcode"].(string); ok && v != "" {
		return v
	}
	if v, ok := raw["format"].(string); ok {
		return v
	}
	return ""
}

func (p *Provider) queryCspt(ctx context.Context, endpoint, token, query string) (*model.PTGenResult, error) {
	if token == "" {
		return nil, ptgenError(ErrPTGenResponse, "cspt.top API token 未配置（端点格式：https://cspt.top|<token>）", nil)
	}
	// 容错：只保留 scheme://host，丢弃所有 path（用户填任何带路径的形式均规范化为根域名）
	if u, err := url.Parse(endpoint); err == nil && u.Scheme != "" && u.Host != "" {
		endpoint = u.Scheme + "://" + u.Host
	}
	reqURL := endpoint + "/api/ptgen/query/" + token + "?url=" + url.QueryEscape(query)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, reqURL, nil)
	if err != nil {
		return nil, err
	}

	resp, err := p.client.Do(req)
	if err != nil {
		// §59.677 附（复审泄漏②）：url.Error 字符串含完整 URL（cspt 的
		// path 携带 token）——经 AppError.Cause→zap.Error 全值落日志。
		// 脱敏：cause 换底层错误（url.Error.Err=dial/timeout——无 URL）。
		return nil, ptgenError(ErrPTGenRemote, "cspt request failed", sanitizeURLError79(err))
	}
	respBody, err := httpclient.ReadBody(resp)
	httpclient.DrainBody(resp)
	if err != nil {
		return nil, ptgenError(ErrPTGenResponse, "read response", err)
	}

	if resp.StatusCode != http.StatusOK {
		return nil, ptgenError(ErrPTGenResponse, fmt.Sprintf("HTTP %d: %s", resp.StatusCode, string(respBody)), nil)
	}

	var raw map[string]any
	if err := json.Unmarshal(respBody, &raw); err != nil {
		return nil, ptgenError(ErrPTGenResponse, "decode response", err)
	}

	if success, ok := raw["success"].(bool); ok && !success {
		return nil, ptgenError(ErrPTGenResponse, fmt.Sprintf("cspt API error: %v", raw["error"]), nil)
	}

	result := &model.PTGenResult{Source: endpoint}

	if v, ok := raw["chinese_title"].(string); ok {
		result.ChineseTitle = v
	}
	if v, ok := raw["foreign_title"].(string); ok {
		result.ForeignTitle = v
	}
	if v, ok := raw["year"].(string); ok {
		result.Year = v
	}
	if v, ok := raw["poster"].(string); ok {
		result.PosterURL = v
	}
	if site, ok := raw["site"].(string); ok && site == "douban" {
		if sid, ok2 := raw["sid"].(string); ok2 && sid != "" {
			result.DoubanURL = "https://movie.douban.com/subject/" + sid + "/"
		}
	}
	if v, ok := raw["imdb_id"].(string); ok && v != "" {
		result.IMDBID = v
	}
	if v, ok := raw["imdb_link"].(string); ok && v != "" {
		result.IMDBURL = v
	}
	if v, ok := raw["douban_rating_average"].(string); ok && v != "" {
		result.DoubanRating = v
	} else if v, ok := raw["douban_rating_average"].(float64); ok {
		result.DoubanRating = fmt.Sprintf("%.1f", v)
	}
	if v, ok := raw["imdb_rating_average"].(string); ok && v != "" {
		result.IMDBRating = v
	} else if v, ok := raw["imdb_rating_average"].(float64); ok {
		result.IMDBRating = fmt.Sprintf("%.1f", v)
	}
	if v, ok := raw["introduction"].(string); ok {
		result.Introduction = v
	}
	result.RawBBCode = parseBBCodeField(raw) // §59.46 审计: 与 queryDoubanInfo 统一口径
	if arr, ok := raw["region"].([]any); ok {
		for _, r := range arr {
			if s, ok := r.(string); ok {
				result.Region = append(result.Region, s)
			}
		}
	}
	if arr, ok := raw["genre"].([]any); ok {
		for _, g := range arr {
			if s, ok := g.(string); ok {
				result.Genre = append(result.Genre, s)
			}
		}
	}
	if arr, ok := raw["director"].([]any); ok {
		for _, d := range arr {
			if dm, ok := d.(map[string]any); ok {
				if name, ok := dm["name"].(string); ok && name != "" {
					result.Director = append(result.Director, name)
				}
			}
		}
	}

	return result, nil
}

func (p *Provider) getCache(ctx context.Context, query string) (*model.PTGenCache, error) {
	// §59.656 刀1 回归修复：0=永不清=永不过期——跳过 TTL 判定
	// 〔原实现反转了语义：0 → ErrRecordNotFound = 永远 miss——完全反了〕
	neverExpires := false
	days := p.cacheMaxDays
	if p.settingsRepo != nil {
		if v, err := p.settingsRepo.Get(ctx, "data_cleanup_ptgen_cache_days"); err == nil && v != "" {
			if d, pErr := strconv.Atoi(v); pErr == nil {
				if d == 0 {
					neverExpires = true // 0=永不清——缓存永远有效
				} else if d > 0 {
					days = d
				}
			}
		}
	}
	if days <= 0 && !neverExpires {
		days = defaultPTGenCacheDays
	}
	var cache model.PTGenCache
	if neverExpires {
		// 永不过期：只按 query_key 查·不带 TTL 条件
		err := p.db.WithContext(ctx).
			Where("query_key = ?", query).
			First(&cache).Error
		if err != nil {
			return nil, err
		}
	} else {
		err := p.db.WithContext(ctx).
			Where("query_key = ? AND updated_at > ?", query, time.Now().AddDate(0, 0, -days)).
			First(&cache).Error
		if err != nil {
			return nil, err
		}
	}
	return &cache, nil
}

func (p *Provider) saveCache(ctx context.Context, query string, result *model.PTGenResult) error {
	jsonData, _ := json.Marshal(result)

	cache := &model.PTGenCache{
		QueryKey:     query,
		ChineseTitle: result.ChineseTitle,
		PosterURL:    result.PosterURL,
		DoubanURL:    result.DoubanURL,
		IMDbURL:      result.IMDBURL,
		BBCode:       result.RawBBCode,
		JSONData:     string(jsonData),
		Source:       result.Source,
	}

	var existing model.PTGenCache
	err := p.db.WithContext(ctx).Where("query_key = ?", query).First(&existing).Error
	if err == nil {
		cache.ID = existing.ID
	}

	return p.db.WithContext(ctx).Save(cache).Error
}

func (p *Provider) CleanExpiredCache(ctx context.Context, retainDays int) (int64, error) {
	if retainDays <= 0 {
		retainDays = 30
	}
	cutoff := time.Now().AddDate(0, 0, -retainDays)
	result := p.db.WithContext(ctx).
		Where("updated_at < ?", cutoff).
		Delete(&model.PTGenCache{})
	return result.RowsAffected, result.Error
}
