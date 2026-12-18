package adapter

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/ranfish/pt-forward/internal/httpclient"
	"github.com/ranfish/pt-forward/internal/model"
	"go.uber.org/zap"
)

// §59.749: 阳光（sunnypt）API 站 adapter——2026-12 改版后 Next.js + 独立 REST API。
// 镜像 hxpt（§59.570）模板；协议实测记录见 docs/32-站点适配器设计/sunnypt.md。
//
// 认证双轨：APIKey（X-API-Key header·API 通道）/ RSSKey（token= query·feed+下载通道）。
// API 基址 sites.base_url = https://api.sunnypt.top（piggo migration173 先例）。
// 无 per-id 端点（/torrents/{id} 404 实测）——per-id 数据全走列表过滤
// （325 种 4 页·KISS 无缓存；detect 低频场景可接受）。

// SunnyPTAdapter struct 含列表缓存（TTL 5min——一轮 detect 的 100 种共享
// 一次列表拉取：无缓存时逐种 4 页=400 请求·每种 8-15s 巨慢实测）。
type SunnyPTAdapter struct {
	*GenericAdapter
	doer   *HTTPDoer
	logger *zap.Logger

	listMu     sync.Mutex
	listItems  []sunnyptItem
	listExpiry time.Time
}

func NewSunnyPTAdapter(doer *HTTPDoer, logger *zap.Logger) *SunnyPTAdapter {
	return &SunnyPTAdapter{GenericAdapter: NewGenericAdapter("sunnypt", doer, logger), doer: doer, logger: logger}
}

func (a *SunnyPTAdapter) Framework() string { return "sunnypt" }

// ── 响应形态（实测） ──

type sunnyptEnvelope struct {
	Code int             `json:"code"`
	Msg  string          `json:"msg"`
	Data json.RawMessage `json:"data"`
}

// sunnyptItem /torrents 列表条目（实测 id=453 全字段）。
type sunnyptItem struct {
	ID          int64             `json:"id"`
	Title       string            `json:"title"`
	Subtitle    string            `json:"subtitle"`
	MediaType   string            `json:"media_type"`
	Category    sunnyptCategoryRf `json:"category"`
	Size        int64             `json:"size"`
	CreatedAt   string            `json:"created_at"`
	Seeders     int               `json:"seeders"`
	Leechers    int               `json:"leechers"`
	Completed   int               `json:"completed"`
	IMDbID      string            `json:"imdb_id"`
	TMDbID      int64             `json:"tmdb_id"`
	Tags        []string          `json:"tags"`
	HitAndRun   bool              `json:"hit_and_run"`
	Promotion   sunnyptPromotion  `json:"promotion"`
	DetailsURL  string            `json:"details_url"`
}

type sunnyptCategoryRf struct {
	ID   int    `json:"id"`
	Name string `json:"name"`
}

type sunnyptPromotion struct {
	IsActive       bool    `json:"is_active"`
	UpMultiplier   float64 `json:"up_multiplier"`
	DownMultiplier float64 `json:"down_multiplier"`
}

type sunnyptTorrentsResp struct {
	Items []sunnyptItem `json:"items"`
	Total int           `json:"total"`
}

// sunnyptProfile /profile 响应（实测）。
type sunnyptProfile struct {
	ID          int64   `json:"id"`
	Username    string  `json:"username"`
	Level       string  `json:"level"`
	Uploaded    int64   `json:"uploaded"`
	Downloaded  int64   `json:"downloaded"`
	Ratio       float64 `json:"ratio"`
	Bonus       float64 `json:"bonus"`
	SeedingCount int    `json:"seeding_count"`
	LeechingCount int   `json:"leeching_count"`
	DownloadAllowed bool `json:"download_allowed"`
}

// sunnyptCategoryNames 分类 id→系统类目（/categories 实测 9 项）。
var sunnyptCategoryNames = map[int]string{
	401: "电影", 402: "电视剧", 403: "综艺", 405: "动漫",
	404: "纪录片", 407: "体育", 406: "音乐MV", 410: "高清音乐", 409: "其它",
}

// sunnyptTagCanonical tags 中文值域→dict canonical 键（§59.749 映射定案）。
// 官方/特效无 canonical 对应——保留中文原值（下游零消费·展示面友好）。
var sunnyptTagCanonical = map[string]string{
	"中字":           "chinese_subtitle",
	"国语":           "chinese_audio",
	"Dolby Vision": "dolby_vision",
	"HDR":           "hdr10",
	"完结":           "complete",
	"动画":           "animation",
}

// ── 内部请求骨架 ──

func (a *SunnyPTAdapter) apiBase(config *model.SiteConfig) string {
	// base_url 存 api.sunnypt.top（无 scheme 时补）；空时回落 API 域常量。
	u := strings.TrimSpace(config.BaseURL)
	if u == "" {
		u = strings.TrimSpace(config.Domain)
	}
	if u == "" {
		u = "api.sunnypt.top"
	}
	if !strings.HasPrefix(u, "http") {
		u = "https://" + u
	}
	return strings.TrimSuffix(u, "/") + "/api/v1/mp"
}

// apiCall X-API-Key 鉴权请求（§59.748 协议实测）。统一信封 {code,data,msg}。
func (a *SunnyPTAdapter) apiCall(ctx context.Context, config *model.SiteConfig, method, url string, out any) error {
	token := strings.TrimSpace(config.APIKey)
	if token == "" {
		return &model.AppError{Code: 40001, Message: "阳光 API 需要 API Key（站点配置认证凭证）"}
	}
	req, err := http.NewRequestWithContext(ctx, method, url, nil)
	if err != nil {
		return networkError("构造请求失败: "+err.Error(), err)
	}
	req.Header.Set("X-API-Key", token)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", httpclient.BrowserUserAgent())
	resp, err := a.doer.Client.Do(req)
	if err != nil {
		return networkError("API 请求失败: "+err.Error(), err)
	}
	defer func() { drainBody(resp) }()
	rb, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return parseError("读取响应失败", err)
	}
	if resp.StatusCode != http.StatusOK {
		return httpError(fmt.Sprintf("阳光 API HTTP %d: %s", resp.StatusCode, truncate(string(rb), 200)), nil)
	}
	if out == nil {
		return nil
	}
	var env sunnyptEnvelope
	if err := json.Unmarshal(rb, &env); err != nil {
		return parseError("响应 JSON 解析失败: "+err.Error(), err)
	}
	if env.Code != 0 {
		return &model.AppError{Code: 40001, Message: fmt.Sprintf("阳光 API code=%d: %s", env.Code, env.Msg)}
	}
	if len(env.Data) == 0 || string(env.Data) == "null" {
		return nil
	}
	if err := json.Unmarshal(env.Data, out); err != nil {
		return parseError("data 解析失败: "+err.Error(), err)
	}
	return nil
}

// fetchItemList /torrents 全量翻页（page_size=100）——5min TTL 缓存。
// 无 per-id 端点的列表过滤基座（GetTorrentDetail/DetectHR/DetectDiscount
// 复用）；一轮 detect 的 100 种共享缓存（无缓存实测 400 请求·每种 8-15s）。
func (a *SunnyPTAdapter) fetchItemList(ctx context.Context, config *model.SiteConfig) ([]sunnyptItem, error) {
	a.listMu.Lock()
	defer a.listMu.Unlock()
	if time.Since(a.listExpiry) < 5*time.Minute && a.listItems != nil {
		return a.listItems, nil
	}
	var all []sunnyptItem
	for page := 1; page <= 20; page++ {
		u := fmt.Sprintf("%s/torrents?page=%d&page_size=100", a.apiBase(config), page)
		var resp sunnyptTorrentsResp
		if err := a.apiCall(ctx, config, http.MethodGet, u, &resp); err != nil {
			return nil, err
		}
		all = append(all, resp.Items...)
		if len(all) >= resp.Total || len(resp.Items) == 0 {
			break
		}
	}
	a.listItems = all
	a.listExpiry = time.Now()
	return all, nil
}

// findByID 列表过滤 id。
func (a *SunnyPTAdapter) findByID(ctx context.Context, config *model.SiteConfig, torrentID string) (*sunnyptItem, error) {
	id := strings.TrimSpace(torrentID)
	if id == "" {
		return nil, &model.AppError{Code: 40001, Message: "阳光: torrentID 为空"}
	}
	items, err := a.fetchItemList(ctx, config)
	if err != nil {
		return nil, err
	}
	for i := range items {
		if fmt.Sprintf("%d", items[i].ID) == id {
			return &items[i], nil
		}
	}
	return nil, &model.AppError{Code: 40401, Message: fmt.Sprintf("阳光: 种子 %s 不存在", torrentID)}
}

// ── 搜索 ──

func (a *SunnyPTAdapter) SearchTorrents(ctx context.Context, config *model.SiteConfig, keyword string, opts *model.SearchOptions) ([]*model.SeedingSearchResult, error) {
	u := a.apiBase(config) + "/torrents?page=1&page_size=100"
	if kw := strings.TrimSpace(keyword); kw != "" {
		u += "&keyword=" + urlQueryEscape(kw)
	}
	var resp sunnyptTorrentsResp
	if err := a.apiCall(ctx, config, http.MethodGet, u, &resp); err != nil {
		return nil, err
	}
	out := make([]*model.SeedingSearchResult, 0, len(resp.Items))
	for i := range resp.Items {
		it := resp.Items[i]
		r := &model.SeedingSearchResult{
			TorrentID: fmt.Sprintf("%d", it.ID),
			Title:     it.Title,
			Size:      it.Size,
			Seeders:   it.Seeders,
			Leechers:  it.Leechers,
			DetailURL: it.DetailsURL,
			Discount:  sunnyptDiscountOf(&it),
		}
		if t, err := time.Parse(time.RFC3339, it.CreatedAt); err == nil {
			r.PublishAt = t
		}
		out = append(out, r)
	}
	return out, nil
}

// sunnyptDiscountOf promotion 字段→DiscountLevel（down_multiplier=0→Free·
// up>1→2xUp）。
func sunnyptDiscountOf(it *sunnyptItem) model.DiscountLevel {
	if !it.Promotion.IsActive {
		return model.DiscountNone
	}
	switch {
	case it.Promotion.DownMultiplier == 0:
		return model.DiscountFree
	case it.Promotion.UpMultiplier > 1:
		return model.Discount2xUp
	default:
		return model.DiscountNone
	}
}

// ── 详情（列表级映射——API 无详情端点·无 MI/无描述） ──

func (a *SunnyPTAdapter) GetTorrentDetail(ctx context.Context, config *model.SiteConfig, torrentID string) (*model.TorrentDetail, error) {
	it, err := a.findByID(ctx, config, torrentID)
	if err != nil {
		return nil, err
	}
	d := &model.TorrentDetail{
		Title:        it.Title,
		Subtitle:     it.Subtitle,
		Category:     sunnyptCategoryNames[it.Category.ID],
		Size:         it.Size,
		IMDbID:       it.IMDbID,
		ReleaseGroup: sunnyptGroupOfName(it.Title),
	}
	for _, t := range it.Tags {
		if k, ok := sunnyptTagCanonical[t]; ok {
			d.Tags = append(d.Tags, k)
		} else {
			d.Tags = append(d.Tags, t) // 官方/特效等保留中文原值
		}
	}
	if it.IMDbID != "" {
		d.IMDbURL = "https://www.imdb.com/title/" + it.IMDbID + "/"
	}
	if ts, err := time.Parse(time.RFC3339, it.CreatedAt); err == nil {
		t := ts
		d.PublishedAt = &t
	}
	// InfoHash：API 无此数据（RSS description 也无）——空值返回。
	// 仅源站定位下辅种按名搜索（SearchTorrents），hash 通道不依赖。
	if err := CheckDetailVacuum(d); err != nil {
		return nil, err
	}
	return d, nil
}

// sunnyptGroupOfName 标题尾组名提取：@ 段优先（-Nimbus@Sunny→Nimbus），
// 无 @ 回落 - 尾段（hxptGroupOfName 同款）。
// @ 前为发布组、@ 后为站名署名（titleparser §59.226 附八 @ 锚体系同语义）。
func sunnyptGroupOfName(name string) string {
	at := strings.LastIndex(name, "@")
	if at > 0 && at < len(name)-1 {
		group := name[:at]
		// 组名段取最后一个 - 之后（"-Nimbus" 尾段；"title-" 截断后空=无效）。
		if dash := strings.LastIndex(group, "-"); dash >= 0 {
			group = group[dash+1:]
		}
		if group != "" && !strings.ContainsAny(group, " []") {
			return group
		}
		return ""
	}
	// 无 @：- 尾段回落。
	i := strings.LastIndex(name, "-")
	if i <= 0 || i == len(name)-1 {
		return ""
	}
	tail := name[i+1:]
	if tail == "" || strings.ContainsAny(tail, " []") {
		return ""
	}
	return tail
}

// ── 下载（RSS token 通道——config.RSSKey） ──

func (a *SunnyPTAdapter) DownloadTorrent(ctx context.Context, config *model.SiteConfig, torrentID string) ([]byte, error) {
	token := strings.TrimSpace(config.RSSKey)
	if token == "" {
		return nil, &model.AppError{Code: 40001, Message: "阳光下载需要 RSS 令牌（站点配置 RSS Key）"}
	}
	domain := config.BaseURL
	if domain == "" {
		domain = config.Domain
	}
	if err := httpclient.GlobalDownloadLimiter.AcquireWithLimit(domain, config.DownloadHourlyLimit); err != nil {
		return nil, downloadError("下载限流: "+err.Error(), nil)
	}
	u := fmt.Sprintf("%s/rss/download?token=%s&id=%s", a.apiHostOf(config), token, urlQueryEscape(torrentID))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, downloadError("构造下载请求失败: "+err.Error(), err)
	}
	req.Header.Set("User-Agent", httpclient.BrowserUserAgent())
	resp, err := a.doer.Client.Do(req)
	if err != nil {
		return nil, downloadError("下载请求失败: "+err.Error(), err)
	}
	defer func() { drainBody(resp) }()
	if resp.StatusCode != http.StatusOK {
		rb, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return nil, downloadError(fmt.Sprintf("阳光下载 HTTP %d: %s", resp.StatusCode, truncate(string(rb), 120)), nil)
	}
	return io.ReadAll(io.LimitReader(resp.Body, 64<<20))
}

// apiHostOf API 域根（无 /api/v1/mp 后缀）——RSS download 直链基座。
func (a *SunnyPTAdapter) apiHostOf(config *model.SiteConfig) string {
	u := strings.TrimSpace(config.BaseURL)
	if u == "" {
		u = "api.sunnypt.top"
	}
	if !strings.HasPrefix(u, "http") {
		u = "https://" + u
	}
	return strings.TrimSuffix(u, "/")
}

// ── HR/折扣检测（列表字段） ──

func (a *SunnyPTAdapter) DetectHR(ctx context.Context, config *model.SiteConfig, torrentID string) (*model.HRResult, error) {
	it, err := a.findByID(ctx, config, torrentID)
	if err != nil {
		return nil, err
	}
	return &model.HRResult{HasHR: it.HitAndRun}, nil
}

func (a *SunnyPTAdapter) DetectDiscount(ctx context.Context, config *model.SiteConfig, torrentID string) (*model.DiscountResult, error) {
	it, err := a.findByID(ctx, config, torrentID)
	if err != nil {
		return nil, err
	}
	r := &model.DiscountResult{Level: sunnyptDiscountOf(it)}
	switch {
	case it.Promotion.DownMultiplier == 0 && it.Promotion.IsActive:
		r.Multiplier = 0
	case it.Promotion.UpMultiplier > 1 && it.Promotion.IsActive:
		r.Multiplier = it.Promotion.UpMultiplier
	}
	return r, nil
}

// ── 用户统计 ──

func (a *SunnyPTAdapter) FetchUserStats(ctx context.Context, config *model.SiteConfig) (*model.UserStatsResult, error) {
	var p sunnyptProfile
	if err := a.apiCall(ctx, config, http.MethodGet, a.apiBase(config)+"/profile", &p); err != nil {
		return nil, err
	}
	r := &model.UserStatsResult{
		Username:      p.Username,
		UploadBytes:   p.Uploaded,
		DownloadBytes: p.Downloaded,
		SeedingCount:  p.SeedingCount,
		BonusPoints:   p.Bonus,
		UserClass:     p.Level,
	}
	if p.Downloaded > 0 {
		r.Ratio = float64(p.Uploaded) / float64(p.Downloaded)
	}
	return r, nil
}

// ── InfoHash（API 无源——空值） ──

func (a *SunnyPTAdapter) GetTorrentInfoHash(ctx context.Context, config *model.SiteConfig, torrentID string) (string, error) {
	// §59.749: API 无 info_hash 字段（列表级数据）。返回空串——调用方
	// 容忍（仅源站定位·辅种按名搜索不依赖 hash 通道）。
	return "", nil
}

func (a *SunnyPTAdapter) SupportsSearchByPiecesHash() bool { return false }
