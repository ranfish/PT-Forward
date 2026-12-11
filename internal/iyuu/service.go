package iyuu

import (
	"bytes"
	"context"
	"crypto/sha1" //nolint:gosec // SHA1 used for IYUU token hashing
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/ranfish/pt-forward/internal/httpclient"
	"github.com/ranfish/pt-forward/internal/model"
	"go.uber.org/zap"
	"gorm.io/gorm"
)

type Service struct {
	db          *gorm.DB
	logger      *zap.Logger
	client      *http.Client
	sidSha1     string
	sidSha1Mux  sync.RWMutex
	sidSha1Exp  time.Time
	syncRunning atomic.Bool
}

func NewService(db *gorm.DB, logger *zap.Logger) *Service {
	return &Service{
		db:     db,
		logger: logger,
		client: &http.Client{
			Timeout: 60 * time.Second,
			Transport: &http.Transport{
				Proxy: nil,
			},
		},
	}
}

func effectiveBaseURL(cfg *model.IYUUConfig) string {
	if cfg.IsVIP && cfg.BaseURL != "" {
		// VIP 已开启：如果用户手动填了 BaseURL 就用手填的，否则用 VIP 域名
		if cfg.BaseURL == "https://2025.iyuu.cn" {
			return "https://vip.iyuu.cn"
		}
		return cfg.BaseURL
	}
	if cfg.BaseURL == "" {
		return "https://2025.iyuu.cn"
	}
	return cfg.BaseURL
}

func (s *Service) getConfig(ctx context.Context) (*model.IYUUConfig, error) {
	var cfg model.IYUUConfig
	if err := s.db.WithContext(ctx).First(&cfg).Error; err != nil {
		return nil, iyuuError(ErrIYUUConfig, "iyuu config not found", err)
	}
	if cfg.Token == "" {
		return nil, iyuuError(ErrIYUUConfig, "iyuu token is empty", nil)
	}
	return &cfg, nil
}

func (s *Service) Ping(ctx context.Context) error {
	cfg, err := s.getConfig(ctx)
	if err != nil {
		return err
	}

	u := effectiveBaseURL(cfg) + "/reseed/sites/index"
	resp, err := s.doGetWithToken(ctx, u, cfg.Token)
	if err != nil {
		return iyuuError(ErrIYUUHTTP, "ping failed", err)
	}
	body, err := httpclient.ReadBody(resp)
	httpclient.DrainBody(resp)

	if err != nil {
		return iyuuError(ErrIYUUAPI, "read response body", err)
	}

	if resp.StatusCode != http.StatusOK {
		// §59.675 附（复审收紧）：状态码分类分流（原全归 41002）。
		return classifyHTTPError(resp.StatusCode, fmt.Sprintf("IYUU returned HTTP %d: %s", resp.StatusCode, string(body)))
	}

	var result iyuuRestResponse
	if err := json.Unmarshal(body, &result); err != nil {
		return iyuuError(ErrIYUUAPI, "decode response", err)
	}

	if result.Code != 0 {
		return iyuuError(ErrIYUUAPI, fmt.Sprintf("IYUU error: %s", result.Msg), nil)
	}

	return nil
}

func (s *Service) QueryReseed(ctx context.Context, infoHashes []string) ([]*model.IYUUReseedResult, error) {
	var cleaned []string
	for _, h := range infoHashes {
		if h != "" {
			cleaned = append(cleaned, h)
		}
	}
	if len(cleaned) == 0 {
		return nil, nil
	}

	cfg, err := s.getConfig(ctx)
	if err != nil {
		return nil, err
	}

	if sidSha1 := s.getSidSha1(); sidSha1 == "" {
		if err := s.ensureSidSha1(ctx); err != nil {
			s.logger.Warn("failed to ensure sid_sha1, querying without it", zap.Error(err))
		}
	}
	sidSha1 := s.getSidSha1()

	infoHashes = cleaned

	const batchSize = 200
	const batchDelay = 5 * time.Second
	const maxConsecutiveErrors = 5
	var allResults []*model.IYUUReseedResult
	consecutiveErrors := 0
	lastDetail := "" // IYUU 返回的具体错误信息（含限速详情）
	// §59.675 审计77 V-03：错误分类标记（中止返回时选码——限速 41003
	// 可重试自愈·与一般 API 错误 41001 区分）。
	lastKind := errKindAPI

	for i := 0; i < len(infoHashes); i += batchSize {
		end := i + batchSize
		if end > len(infoHashes) {
			end = len(infoHashes)
		}
		batch := make([]string, end-i)
		copy(batch, infoHashes[i:end])
		sort.Strings(batch)

		hashJSON, err := json.Marshal(batch)
		if err != nil {
			return nil, iyuuError(ErrIYUUAPI, "marshal info_hashes batch", err)
		}

		sha1Hash := fmt.Sprintf("%x", sha1.Sum(hashJSON)) //nolint:gosec // SHA1 required by IYUU API protocol
		ts := strconv.FormatInt(time.Now().Unix(), 10)

		form := url.Values{}
		form.Set("hash", string(hashJSON))
		form.Set("sha1", sha1Hash)
		form.Set("timestamp", ts)
		form.Set("version", cfg.Version)
		if sidSha1 != "" {
			form.Set("sid_sha1", sidSha1)
		}

		u := effectiveBaseURL(cfg) + "/reseed/index/index"
		var resp iyuuRestReseedResponse
		shouldBreak := false
		shouldDelay := true

		if err := s.doPostFormWithToken(ctx, u, cfg.Token, form, &resp); err != nil {
			s.logger.Warn("IYUU batch query network error",
				zap.Int("batch", i/batchSize+1),
				zap.Int("totalBatches", (len(infoHashes)+batchSize-1)/batchSize),
				zap.Error(err),
			)
			consecutiveErrors++
			if consecutiveErrors >= maxConsecutiveErrors {
				s.logger.Warn("IYUU consecutive network errors, aborting",
					zap.Int("consecutiveErrors", consecutiveErrors),
				)
				shouldBreak = true
			}
		} else if resp.Code == 429 {
			lastDetail = fmt.Sprintf("IYUU 限速(429): %s [%s]", resp.Msg, string(resp.Data))
			// §59.675 审计77 V-03：限速独立分类（41003——可重试自愈·与
			// 一般 API 错误区分）。
			lastKind = errKindRateLimited
			s.logger.Warn("IYUU rate limited (429), aborting",
				zap.Int("batch", i/batchSize+1),
				zap.String("msg", resp.Msg),
				zap.String("data", string(resp.Data)),
			)
			shouldBreak = true
			shouldDelay = false
		} else if resp.Code == 404 {
			consecutiveErrors = 0
			s.logger.Info("IYUU batch returned 404 (no matches)",
				zap.Int("batch", i/batchSize+1),
				zap.Int("batchSize", len(batch)),
			)
		} else if resp.Code == 400 {
			// 限速（访问频率过快）：跳过该批，不累计错误，继续下一批
			// §59.675 审计77 V-03：400 限速同归 41003 分类。
			s.logger.Warn("IYUU rate limited, skipping batch",
				zap.Int("batch", i/batchSize+1),
				zap.String("msg", resp.Msg),
			)
			lastKind = errKindRateLimited
			shouldDelay = true
		} else if resp.Code != 0 {
			lastDetail = fmt.Sprintf("IYUU 错误(code=%d): %s", resp.Code, resp.Msg)
			consecutiveErrors++
			s.logger.Warn("IYUU server error",
				zap.Int("batch", i/batchSize+1),
				zap.String("msg", resp.Msg),
				zap.Int("code", resp.Code),
				zap.Int("consecutiveErrors", consecutiveErrors),
			)
			if consecutiveErrors >= maxConsecutiveErrors {
				s.logger.Warn("IYUU consecutive server errors, aborting",
					zap.Int("consecutiveErrors", consecutiveErrors),
				)
				shouldBreak = true
			}
		} else {
			consecutiveErrors = 0

			batchResults, parseErr := s.parseReseedData(resp.Data)
			if parseErr != nil {
				s.logger.Warn("IYUU batch decode failed",
					zap.Int("batch", i/batchSize+1),
					zap.Error(parseErr),
				)
			} else {
				s.logger.Info("IYUU batch result",
					zap.Int("batch", i/batchSize+1),
					zap.Int("batchSize", len(batch)),
					zap.Int("results", len(batchResults)),
				)
				allResults = append(allResults, batchResults...)
			}
		}

		if shouldBreak {
			if len(allResults) == 0 {
				msg := "IYUU 查询中止（连续错误或限速），无有效结果"
				if lastDetail != "" {
					msg = lastDetail
				}
				// §59.675 审计77 V-03：限速中止→41003（可重试自愈·
				// 上层可区分）；其余中止维持 41001。
				if lastKind == errKindRateLimited {
					return nil, iyuuError(ErrIYUURateLimited, msg, nil)
				}
				return nil, iyuuError(ErrIYUUAPI, msg, nil)
			}
			break
		}

		if shouldDelay && i+batchSize < len(infoHashes) {
			select {
			case <-time.After(batchDelay):
			case <-ctx.Done():
				return allResults, ctx.Err()
			}
		}
	}

	return allResults, nil
}

func (s *Service) parseReseedData(data json.RawMessage) ([]*model.IYUUReseedResult, error) {
	if len(data) == 0 || data[0] != '{' {
		return nil, nil
	}

	var dataMap map[string]json.RawMessage
	if err := json.Unmarshal(data, &dataMap); err != nil {
		return nil, iyuuError(ErrIYUUAPI, "decode reseed data outer", err)
	}

	results := make([]*model.IYUUReseedResult, 0, len(dataMap))
	for hash, raw := range dataMap {
		result := &model.IYUUReseedResult{
			SourceInfoHash: hash,
		}

		var targets []iyuuReseedTarget
		if err := json.Unmarshal(raw, &targets); err == nil && len(targets) > 0 {
			for _, t := range targets {
				tid, _ := t.TorrentID.Int64()
				result.Targets = append(result.Targets, model.IYUUTarget{
					Sid:       t.Sid,
					TorrentID: int(tid),
					InfoHash:  t.InfoHash,
					Group:     t.Group,
				})
			}
		} else {
			var wrapper iyuuReseedDataWrapper
			if err := json.Unmarshal(raw, &wrapper); err != nil {
				// §59.675 审计77 V-05：hash 截断（stamp.go 先例形态——排障
				// 可辨认可·全值不落日志）。
				s.logger.Info("skip unparseable reseed entry",
					zap.String("hash", hash[:min(10, len(hash))]),
					zap.Error(err),
				)
				continue
			}
			for _, t := range wrapper.Torrent {
				tid, _ := t.TorrentID.Int64()
				result.Targets = append(result.Targets, model.IYUUTarget{
					Sid:       t.Sid,
					TorrentID: int(tid),
					InfoHash:  t.InfoHash,
					Group:     t.Group,
				})
			}
		}

		if len(result.Targets) > 0 {
			results = append(results, result)
		}
	}

	return results, nil
}

func (s *Service) GetSeededSites(ctx context.Context, infoHash string) ([]string, error) {
	results, err := s.QueryReseed(ctx, []string{infoHash})
	if err != nil {
		return nil, err
	}

	if len(results) == 0 {
		return nil, nil
	}

	mappings := s.getSiteMappings(ctx)
	var sites []string
	for _, target := range results[0].Targets {
		if domain, ok := mappings[target.Sid]; ok {
			sites = append(sites, domain)
		}
	}

	return sites, nil
}

func (s *Service) BatchGetSeededSites(ctx context.Context, infoHashes []string) (map[string][]string, error) {
	if len(infoHashes) == 0 {
		return map[string][]string{}, nil
	}
	results, err := s.QueryReseed(ctx, infoHashes)
	if err != nil {
		return nil, err
	}
	mappings := s.getSiteMappings(ctx)
	out := make(map[string][]string)
	for _, result := range results {
		for _, target := range result.Targets {
			if domain, ok := mappings[target.Sid]; ok {
				out[result.SourceInfoHash] = append(out[result.SourceInfoHash], domain)
			}
		}
	}
	return out, nil
}

// BatchGetCoverageHits §59.535: 批量 IYUU 覆盖查询——返回完整三元组（站/tid/
// 目标站 hash）。区别于 BatchGetSeededSites 只回站名（丢 tid/target_hash——辅
// 种注入 Candidate.TargetInfoHash 依赖）。共享查询层（coverage.QuerySharedCoverage）专用。
// CoverageTaskConfig §59.535 刀3: 覆盖定时任务配置读取（开关+调度计划）。
// 未配置 schedule 默认每 12h（旧 coverage-refresh 行为对齐）。
func (s *Service) CoverageTaskConfig(ctx context.Context) (enabled bool, schedule string, err error) {
	cfg, err := s.getConfig(ctx)
	if err != nil {
		return false, "", err
	}
	if cfg.CoverageSchedule == "" {
		schedule = "0 */12 * * *"
	} else {
		schedule = cfg.CoverageSchedule
	}
	return cfg.CoverageEnabled, schedule, nil
}

func (s *Service) BatchGetCoverageHits(ctx context.Context, infoHashes []string) (map[string][]model.CoverageHit, error) {
	if len(infoHashes) == 0 {
		return map[string][]model.CoverageHit{}, nil
	}
	results, err := s.QueryReseed(ctx, infoHashes)
	if err != nil {
		return nil, err
	}
	mappings := s.getSiteMappings(ctx)
	out := make(map[string][]model.CoverageHit)
	for _, result := range results {
		if result == nil {
			continue
		}
		for _, t := range result.Targets {
			siteName, ok := mappings[t.Sid]
			if !ok || siteName == "" {
				continue
			}
			out[result.SourceInfoHash] = append(out[result.SourceInfoHash], model.CoverageHit{
				SiteName:       siteName,
				TorrentID:      strconv.Itoa(t.TorrentID),
				TargetInfoHash: strings.ToLower(t.InfoHash),
			})
		}
	}
	return out, nil
}

func (s *Service) GetSiteList(ctx context.Context) ([]model.IYUUSite, error) {
	if !s.syncRunning.CompareAndSwap(false, true) {
		s.logger.Info("IYUU site sync already in progress, skipping")
		return nil, iyuuError(ErrIYUUAPI, "sync already in progress", nil)
	}
	defer s.syncRunning.Store(false)

	cfg, err := s.getConfig(ctx)
	if err != nil {
		return nil, err
	}

	u := effectiveBaseURL(cfg) + "/reseed/sites/index"
	resp, err := s.doGetWithToken(ctx, u, cfg.Token)
	if err != nil {
		return nil, iyuuError(ErrIYUUHTTP, "get site list", err)
	}
	body, err := httpclient.ReadBody(resp)
	httpclient.DrainBody(resp)
	if err != nil {
		return nil, iyuuError(ErrIYUUAPI, "read sites response body", err)
	}
	// §59.675 附（复审残留②）：GET 路径状态码分流（原未检查 resp.StatusCode
	// ——401/403/5xx 直接落 body 解码失败/41001·鉴权与上游故障在该路径
	// 不可分。对齐 Ping/doPost 三路径的分类口径）。
	if resp.StatusCode != http.StatusOK {
		return nil, classifyHTTPError(resp.StatusCode, fmt.Sprintf("IYUU returned HTTP %d: %s", resp.StatusCode, string(body)))
	}

	var result iyuuRestSitesResponse
	if err := json.Unmarshal(body, &result); err != nil {
		return nil, iyuuError(ErrIYUUAPI, "decode sites response", err)
	}

	if result.Code != 0 {
		return nil, iyuuError(ErrIYUUAPI, fmt.Sprintf("IYUU sites error: %s", result.Msg), nil)
	}

	var sitesData iyuuSitesData
	if len(result.Data) > 0 && result.Data[0] == '{' {
		if err := json.Unmarshal(result.Data, &sitesData); err != nil {
			return nil, iyuuError(ErrIYUUAPI, "decode sites data", err)
		}
	}

	sites := make([]model.IYUUSite, 0, len(sitesData.Sites))
	for _, site := range sitesData.Sites {
		sites = append(sites, model.IYUUSite{
			Sid:      site.ID,
			Nickname: site.Nickname,
			BaseURL:  site.BaseURL,
			Site:     site.Site,
		})
	}

	if err := s.syncSiteMappings(ctx, sitesData.Sites); err != nil {
		s.logger.Warn("failed to sync site mappings", zap.Error(err))
	}

	return sites, nil
}

func (s *Service) ReportExisting(ctx context.Context, sidList []int) error {
	if len(sidList) == 0 {
		return nil
	}

	cfg, err := s.getConfig(ctx)
	if err != nil {
		return err
	}

	payload := map[string]any{
		"sid_list": sidList,
	}

	u := effectiveBaseURL(cfg) + "/reseed/sites/reportExisting"
	var resp iyuuReportResponse
	if err := s.doPostJSONWithToken(ctx, u, cfg.Token, payload, &resp); err != nil {
		return iyuuError(ErrIYUUHTTP, "report existing", err)
	}

	if resp.Code != 0 {
		return iyuuError(ErrIYUUAPI, fmt.Sprintf("IYUU report error: %s", resp.Msg), nil)
	}

	var data iyuuReportData
	if err := json.Unmarshal(resp.Data, &data); err != nil {
		return iyuuError(ErrIYUUAPI, fmt.Sprintf("parse report data: %v", err), nil)
	}

	if data.SidSha1 != "" {
		s.sidSha1Mux.Lock()
		s.sidSha1 = data.SidSha1
		s.sidSha1Exp = time.Now().Add(7 * 24 * time.Hour)
		s.sidSha1Mux.Unlock()
	}

	return nil
}

func (s *Service) getSidSha1() string {
	s.sidSha1Mux.RLock()
	defer s.sidSha1Mux.RUnlock()
	if s.sidSha1 != "" && time.Now().Before(s.sidSha1Exp) {
		return s.sidSha1
	}
	return ""
}

func (s *Service) ensureSidSha1(ctx context.Context) error {
	var mappings []model.IYUUSiteMapping
	if err := s.db.WithContext(ctx).Where("enabled = ?", true).Find(&mappings).Error; err != nil {
		return err
	}
	if len(mappings) == 0 {
		return nil
	}
	sidList := make([]int, 0, len(mappings))
	for _, m := range mappings {
		sidList = append(sidList, m.IYUUSid)
	}
	return s.ReportExisting(ctx, sidList)
}

func (s *Service) SendNotification(ctx context.Context, text, desp string) error {
	cfg, err := s.getConfig(ctx)
	if err != nil {
		return err
	}

	form := url.Values{}
	form.Set("text", text)
	form.Set("desp", desp)

	u := effectiveBaseURL(cfg) + "/+api/send"
	var resp iyuuRestResponse
	if err := s.doPostFormWithToken(ctx, u, cfg.Token, form, &resp); err != nil {
		return iyuuError(ErrIYUUHTTP, "send notification", err)
	}

	if resp.Code != 0 {
		return iyuuError(ErrIYUUAPI, fmt.Sprintf("IYUU notification error: %s", resp.Msg), nil)
	}

	return nil
}

// classifyHTTPError §59.675 附（复审收紧）：HTTP 状态码→错误码分流（按
// 运维处置分类：429 限速→41003 可重试；401/403 鉴权→41004 查 token；
// 5xx 上游故障→41005 等恢复；其它 4xx→41002。网络/连接层错误仍归
// 41002〔调用方 client.Do err 包装路径——本地到不了对端的语义家〕）。
func classifyHTTPError(statusCode int, detail string) *model.AppError {
	switch {
	case statusCode == 429:
		return iyuuError(ErrIYUURateLimited, detail, nil)
	case statusCode == 401 || statusCode == 403:
		return iyuuError(ErrIYUUAuth, detail, nil)
	case statusCode >= 500:
		return iyuuError(ErrIYUUServer, detail, nil)
	default:
		return iyuuError(ErrIYUUHTTP, detail, nil)
	}
}

func (s *Service) doGetWithToken(ctx context.Context, rawURL, token string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Token", token)
	return s.client.Do(req)
}

func (s *Service) doPostFormWithToken(ctx context.Context, rawURL, token string, form url.Values, result any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, rawURL, strings.NewReader(form.Encode()))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Token", token)

	resp, err := s.client.Do(req)
	if err != nil {
		return err
	}
	respBody, err := httpclient.ReadBody(resp)
	httpclient.DrainBody(resp)
	if err != nil {
		return err
	}

	if resp.StatusCode != http.StatusOK {
		// §59.675 附（复审收紧）：同上分类分流。
		return classifyHTTPError(resp.StatusCode, fmt.Sprintf("HTTP %d: %s", resp.StatusCode, string(respBody)))
	}

	return json.Unmarshal(respBody, result)
}

func (s *Service) doPostJSONWithToken(ctx context.Context, rawURL, token string, payload any, result any) error {
	body, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, rawURL, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Token", token)

	resp, err := s.client.Do(req)
	if err != nil {
		return err
	}
	respBody, err := httpclient.ReadBody(resp)
	httpclient.DrainBody(resp)
	if err != nil {
		return err
	}

	if resp.StatusCode != http.StatusOK {
		// §59.675 附（复审收紧）：同上分类分流。
		return classifyHTTPError(resp.StatusCode, fmt.Sprintf("HTTP %d: %s", resp.StatusCode, string(respBody)))
	}

	return json.Unmarshal(respBody, result)
}

func (s *Service) getSiteMappings(ctx context.Context) map[int]string {
	var mappings []model.IYUUSiteMapping
	if err := s.db.WithContext(ctx).Find(&mappings).Error; err != nil {
		s.logger.Warn("getSiteMappings failed", zap.Error(err))
		return make(map[int]string)
	}

	result := make(map[int]string, len(mappings))
	for _, m := range mappings {
		if m.SiteName != "" {
			result[m.IYUUSid] = m.SiteName
		} else {
			result[m.IYUUSid] = m.SiteDomain
		}
	}
	return result
}

func (s *Service) syncSiteMappings(ctx context.Context, sites []iyuuSiteRaw) error {
	if len(sites) == 0 {
		return nil
	}

	sids := make([]int, 0, len(sites))
	for _, site := range sites {
		sids = append(sids, site.ID)
	}

	var existing []model.IYUUSiteMapping
	s.db.WithContext(ctx).Where("iyuu_sid IN ?", sids).Find(&existing)
	existingSet := make(map[int]bool, len(existing))
	for _, m := range existing {
		existingSet[m.IYUUSid] = true
	}

	for _, site := range sites {
		if existingSet[site.ID] {
			continue
		}
		mapping := model.IYUUSiteMapping{
			IYUUSid:    site.ID,
			SiteDomain: site.BaseURL,
			SiteName:   site.Nickname,
		}
		if err := s.db.WithContext(ctx).Create(&mapping).Error; err != nil {
			s.logger.Warn("create site mapping failed",
				zap.Int("sid", site.ID),
				zap.Error(err),
			)
		}
	}
	return nil
}

type iyuuRestResponse struct {
	Code int    `json:"code"`
	Msg  string `json:"msg"`
	Data any    `json:"data"`
}

type iyuuReportResponse struct {
	Code int             `json:"code"`
	Msg  string          `json:"msg"`
	Data json.RawMessage `json:"data"`
}

type iyuuReportData struct {
	SidSha1 string `json:"sid_sha1"`
}

type iyuuRestReseedResponse struct {
	Code int             `json:"code"`
	Msg  string          `json:"msg"`
	Data json.RawMessage `json:"data"`
}

type iyuuRestSitesResponse struct {
	Code int             `json:"code"`
	Msg  string          `json:"msg"`
	Data json.RawMessage `json:"data"`
}

type iyuuSitesData struct {
	Count int           `json:"count"`
	Sites []iyuuSiteRaw `json:"sites"`
}

type iyuuReseedTarget struct {
	Sid       int         `json:"sid"`
	TorrentID json.Number `json:"torrent_id"`
	InfoHash  string      `json:"info_hash"`
	Group     int         `json:"group"`
}

type iyuuReseedDataWrapper struct {
	Torrent []iyuuReseedTarget `json:"torrent"`
}

type iyuuSiteRaw struct {
	ID       int    `json:"id"`
	Nickname string `json:"nickname"`
	BaseURL  string `json:"base_url"`
	Site     string `json:"site"`
}

func (s *Service) StartSyncLoop(ctx context.Context, defaultInterval time.Duration) {
	if defaultInterval <= 0 {
		defaultInterval = 24 * time.Hour
	}

	s.doSync(ctx)

	for {
		interval := defaultInterval
		if cfg, err := s.getConfig(ctx); err == nil && cfg.SyncIntervalHours > 0 {
			interval = time.Duration(cfg.SyncIntervalHours) * time.Hour
		}
		select {
		case <-time.After(interval):
			s.doSync(ctx)
		case <-ctx.Done():
			return
		}
	}
}

func (s *Service) doSync(ctx context.Context) {
	cfg, err := s.getConfig(ctx)
	if err != nil {
		return
	}
	if !cfg.Enabled {
		return
	}
	_, err = s.GetSiteList(ctx)
	if err != nil {
		s.logger.Warn("IYUU scheduled sync failed", zap.Error(err))
	} else {
		s.logger.Info("IYUU scheduled sync completed")
	}
}
