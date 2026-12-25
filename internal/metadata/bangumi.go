// Package metadata — Bangumi 条目搜索（§59.806）。
//
// API 摸底（29 走代理实测 2026-12-26 + examples/Bangumi 克隆补充阅读）：
// 主端点=v0 `POST /v0/search/subjects`（**复数**——单数 404 是端点名
// 陷阱）——POST JSON body：keyword + filter{type:[2]（动画）, air_date:
// [">=YYYY-01-01","<=YYYY-12-31"]}；响应 `{"total":N,"data":[Subject]}`
// （Subject 含 id/name/name_cn/date——无 url 字段，链接由 id 构造
// `https://bgm.tv/subject/{id}`）。air_date 年份过滤实测精确（「你的
// 名字」+2016 → total 8 首条 160209 命中）——「影片名+年份」的年份走
// filter 而非关键词噪音；年份偏差（放送/发行跨年）致 0 结果时去过滤
// 宽匹配重搜（宽匹配胜于空手）。v0 标注「实验性」——失败 Warn 不阻断
// （列空幂等门下轮重试）。
//
// 备用事实：旧 API `GET /search/subject/{kw}?type=2`（docs-raw/
// Search-API.md 文档化）实测可用且首条相关性 6/6——v0 不可用时的人造
// 简单 fallback 形态（本实现不双链——单端点失败即失败，下轮重试）。
// 代理：29 直连 api.bgm.tv 不通——settings httpProxy 注入（blocklist
// 先例同款）；UA 官方规范（docs-raw/user agent.md：开发者 ID+应用名+
// 项目主页——请求库默认 UA 可能被禁）。
package metadata

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"go.uber.org/zap"
	"gorm.io/gorm"
)

// bangumiAPIBase 可测试覆盖（httptest server 替换）。
var bangumiAPIBase = "https://api.bgm.tv"

// bangumiRequestUA Bangumi API 官方 User Agent 约定（docs-raw/user agent.md）：
// 非浏览器使用者须带「开发者个人 ID+应用名称」；开源项目附项目主页
// （trim21 先例形态 `trim21/bangumi-episode-ics (https://...)`——不分发
// 无需版本号）；请求库默认 UA 可能被禁。
const bangumiRequestUA = "ranfish/pt-forward (https://github.com/ranfish/PT-Forward)"

// bangumiHTTPTimeout 单次搜索硬超时（低频调用——每颗动画种一次）。
const bangumiHTTPTimeout = 30 * time.Second

// BangumiSearchFunc 搜索函数形态（api 层测试注入点 §59.806）。
type BangumiSearchFunc func(ctx context.Context, db *gorm.DB, logger *zap.Logger, keyword, year string) (*BangumiSubject, error)

// BangumiSubject 搜索命中的条目（首条消费面）。
type BangumiSubject struct {
	URL    string // https://bgm.tv/subject/{id}（v0 无 url 字段——id 构造）
	Name   string // 原名（日文/罗马字）
	NameCN string // 中文名
	Date   string // 放送/发售日期 YYYY-MM-DD（日志可观测）
}

// bangumiSearchRequest v0 POST body。
type bangumiSearchRequest struct {
	Keyword string              `json:"keyword"`
	Filter  bangumiSearchFilter `json:"filter,omitempty"`
}

type bangumiSearchFilter struct {
	Type    []int    `json:"type,omitempty"`
	AirDate []string `json:"air_date,omitempty"`
}

// bangumiSubjectItem v0 Subject 响应子集（消费面字段）。
type bangumiSubjectItem struct {
	ID     int    `json:"id"`
	Name   string `json:"name"`
	NameCN string `json:"name_cn"`
	Date   string `json:"date"`
}

// SearchBangumiSubject 关键词搜索 Bangumi 动画条目，返回首条命中。
// year 非空时走 air_date 年份过滤（[">=YYYY-01-01","<=YYYY-12-31"]——
// 「影片名+年份」的年份语义）；0 结果回退去过滤宽匹配重搜一次。
// 无结果返回 (nil, nil)——调用方按「无条目」处理非错误。
// 代理：settings httpProxy 配置即走代理（29 实测直连不通）；db nil
// （测试形态）=直连。
// 满足 BangumiSearchFunc 形态（api 层依赖注入消费）。
func SearchBangumiSubject(ctx context.Context, db *gorm.DB, logger *zap.Logger, keyword, year string) (*BangumiSubject, error) {
	keyword = strings.TrimSpace(keyword)
	if keyword == "" {
		return nil, nil
	}

	tr := &http.Transport{}
	if db != nil {
		var proxy string
		row := db.WithContext(ctx).Raw("SELECT value FROM system_settings WHERE key = 'httpProxy' LIMIT 1").Row()
		if err := row.Scan(&proxy); err == nil && proxy != "" {
			if u, pErr := url.Parse(proxy); pErr == nil && u.Scheme != "" {
				tr.Proxy = http.ProxyURL(u)
			}
		}
	}
	client := &http.Client{Timeout: bangumiHTTPTimeout, Transport: tr}

	first, err := bangumiSearchOnce(ctx, client, keyword, year)
	if err != nil {
		return nil, err
	}
	if first != nil {
		if logger != nil {
			logger.Info("bangumi search: hit",
				zap.String("keyword", keyword),
				zap.String("year", year),
				zap.Int("subject_id", first.ID),
				zap.String("name_cn", first.NameCN))
		}
		return bangumiSubjectOf(first), nil
	}
	// 年份过滤 0 结果（放送/发行跨年偏差形态）→ 去过滤宽匹配重搜
	if year != "" {
		if logger != nil {
			logger.Info("bangumi search: year filter empty, retry without filter",
				zap.String("keyword", keyword),
				zap.String("year", year))
		}
		wide, wErr := bangumiSearchOnce(ctx, client, keyword, "")
		if wErr != nil {
			return nil, wErr
		}
		if wide != nil {
			return bangumiSubjectOf(wide), nil
		}
	}
	if logger != nil {
		logger.Debug("bangumi search: no result",
			zap.String("keyword", keyword), zap.String("year", year))
	}
	return nil, nil
}

// bangumiSearchOnce 单轮 v0 搜索：type=2 动画过滤 + year 可选 air_date
// 年份门。list 空返回 (nil, nil)。
func bangumiSearchOnce(ctx context.Context, client *http.Client, keyword, year string) (*bangumiSubjectItem, error) {
	body := bangumiSearchRequest{
		Keyword: keyword,
		Filter:  bangumiSearchFilter{Type: []int{2}},
	}
	if year != "" {
		body.Filter.AirDate = []string{">=" + year + "-01-01", "<=" + year + "-12-31"}
	}
	payload, err := json.Marshal(body)
	if err != nil {
		return nil, fmt.Errorf("bangumi search: encode body: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost,
		bangumiAPIBase+"/v0/search/subjects?limit=5", bytes.NewReader(payload))
	if err != nil {
		return nil, fmt.Errorf("bangumi search: build request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", bangumiRequestUA)

	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("bangumi search: request: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("bangumi search: HTTP %d", resp.StatusCode)
	}

	var result struct {
		Total int                  `json:"total"`
		Data  []bangumiSubjectItem `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return nil, fmt.Errorf("bangumi search: decode: %w", err)
	}
	if len(result.Data) == 0 {
		return nil, nil
	}
	return &result.Data[0], nil
}

// bangumiSubjectOf v0 Subject → 消费面（URL 由 id 构造——v0 无 url 字段）。
func bangumiSubjectOf(item *bangumiSubjectItem) *BangumiSubject {
	return &BangumiSubject{
		URL:    fmt.Sprintf("https://bgm.tv/subject/%d", item.ID),
		Name:   item.Name,
		NameCN: item.NameCN,
		Date:   item.Date,
	}
}
