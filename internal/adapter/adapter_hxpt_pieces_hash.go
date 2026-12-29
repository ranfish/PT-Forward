package adapter

// adapter_hxpt_pieces_hash.go §59.836: 好学（hxpt / FluxTorrent）pieces-hash
// 辅种查询（docs/32-站点适配器设计/hxpt.md §六）。
//
// 站方契约（GET /api/v1/openapi.json·2026-11-25 与 2026-12-29 核对一致）：
//   - POST /api/v1/crossseed/lookup
//   - Authorization: Token fxo_...（API Token·需 crossseed scope）
//   - Body: {"pieces_sha1":["<hex40>",...],"info_hash_v1":[...]} 两类合计 ≤500
//   - Response: {code,message,data:{results:[{match,query,torrent_id,name,size,download_url}]}}
//     仅命中项（未命中不出现）；match=pieces_sha1/info_hash_v1；query=命中的入参指纹。
//   - 限流：10 次/分钟、5 万指纹/日（429 / code 1015 + Retry-After）；
//     缺 crossseed scope 返回 403 / code 2003。
//
// Wiki「辅种与 IYUU 对接」写 GET /api/v1/crossseed/lookup，但 openapi 与实测
// 均为 POST JSON（Wiki 更新 2026-11-17 早于 openapi 1.5.0）——以 openapi 为准。
//
// 引擎 L0 预查以 100/批调用本方法；本方法仍按站方上限 500 切块，兼容任意
// 调用方并守住单请求上限。429 错误文案带 "rate limit"（引擎 preload 据此
// 中止该站剩余批次〔本任务不再查询剩余批〕，不标记该站完整查询）。

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/ranfish/pt-forward/internal/httpclient"
	"github.com/ranfish/pt-forward/internal/model"
)

const hxptPiecesHashMaxBatch = 500

type hxptCrossseedMatch struct {
	Match     string `json:"match"`
	Query     string `json:"query"`
	TorrentID int64  `json:"torrent_id"`
}

type hxptCrossseedLookupResp struct {
	Results []hxptCrossseedMatch `json:"results"`
}

// SearchByPiecesHash 通过好学开放 API 的站对点辅种端点按 pieces 指纹查种子 ID
// （§59.836）。返回 map[piecesHash]torrentID，与引擎 piecesHashSearcher 契约一致。
func (a *HxptAdapter) SearchByPiecesHash(ctx context.Context, config *model.SiteConfig, piecesHashes []string) (map[string]int, error) {
	out := make(map[string]int)
	if len(piecesHashes) == 0 {
		return out, nil
	}
	if config == nil || strings.TrimSpace(config.APIKey) == "" {
		return nil, configError("好学 pieces_hash 查询需要 API Token（crossseed scope·fxo_ 开头）")
	}
	for start := 0; start < len(piecesHashes); start += hxptPiecesHashMaxBatch {
		end := start + hxptPiecesHashMaxBatch
		if end > len(piecesHashes) {
			end = len(piecesHashes)
		}
		hits, err := a.hxptCrossseedLookup(ctx, config, piecesHashes[start:end])
		if err != nil {
			return nil, err
		}
		for ph, tid := range hits {
			if tid > 0 {
				out[ph] = tid
			}
		}
	}
	return out, nil
}

// hxptCrossseedLookup 单次 crossseed/lookup 请求。先按 HTTP 状态处理限流/
// 鉴权（保留 Retry-After 与站方 message），再解统一信封并按 query 回标。
func (a *HxptAdapter) hxptCrossseedLookup(ctx context.Context, config *model.SiteConfig, batch []string) (map[string]int, error) {
	token := strings.TrimSpace(config.APIKey)
	if token == "" {
		return nil, configError("好学 pieces_hash 查询需要 API Token（crossseed scope·fxo_ 开头）")
	}
	body, err := json.Marshal(map[string]any{
		"pieces_sha1": batch,
	})
	if err != nil {
		return nil, parseError("构造好学 pieces_hash 请求失败", err)
	}
	u := a.base(config) + "/api/v1/crossseed/lookup"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u, bytes.NewReader(body))
	if err != nil {
		return nil, networkError("构造好学 pieces_hash 请求失败", err)
	}
	req.Header.Set("Authorization", "Token "+token)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", httpclient.BrowserUserAgent())

	resp, doErr := a.doer.Client.Do(req)
	if doErr != nil {
		return nil, networkError("好学 pieces_hash API 请求失败", doErr)
	}
	defer func() { drainBody(resp) }()
	respBody, readErr := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if readErr != nil {
		return nil, parseError("读取好学 pieces_hash 响应失败", readErr)
	}

	// 信封对所有状态码都尽量解析：403/401/429 的站方 message 是排障关键。
	var env struct {
		Code    int             `json:"code"`
		Message string          `json:"message"`
		Data    json.RawMessage `json:"data"`
	}
	envErr := json.Unmarshal(respBody, &env)
	envDetail := ""
	if envErr == nil && (env.Code != 0 || env.Message != "") {
		envDetail = fmt.Sprintf("（code=%d: %s）", env.Code, env.Message)
	}

	switch resp.StatusCode {
	case http.StatusOK:
		// 继续解析信封
	case http.StatusTooManyRequests:
		retryAfter := resp.Header.Get("Retry-After")
		return nil, adapterError(ErrAdapterRateLimit,
			fmt.Sprintf("好学 crossseed/lookup rate limit 429（Retry-After: %ss·10 次/分钟、5 万指纹/日）%s", retryAfter, envDetail), nil)
	case http.StatusForbidden:
		return nil, authError("好学 crossseed/lookup 403：API Token 缺 crossseed scope"+envDetail, nil)
	case http.StatusUnauthorized:
		return nil, authError("好学 crossseed/lookup 401：API Token 无效或未传"+envDetail, nil)
	default:
		return nil, httpError(fmt.Sprintf("好学 crossseed/lookup HTTP %d%s", resp.StatusCode, envDetail), nil)
	}
	if envErr != nil {
		return nil, parseError("解析好学 pieces_hash 响应失败", envErr)
	}
	if env.Code != 0 {
		switch env.Code {
		case 1015:
			return nil, adapterError(ErrAdapterRateLimit,
				fmt.Sprintf("好学 crossseed/lookup rate limit（code=%d）: %s", env.Code, env.Message), nil)
		case 2003:
			return nil, authError("好学 crossseed/lookup 403：API Token 缺 crossseed scope"+envDetail, nil)
		}
		return nil, &model.AppError{Code: 40001, Message: fmt.Sprintf("好学 API code=%d: %s", env.Code, env.Message)}
	}

	var payload hxptCrossseedLookupResp
	if len(env.Data) > 0 && string(env.Data) != "null" {
		if err := json.Unmarshal(env.Data, &payload); err != nil {
			return nil, parseError("解析好学 pieces_hash data 失败", err)
		}
	}

	// results.query 是站方回标的小写 hex40 入参指纹；按调用方原始入参形态回填，
	// 避免大小写差异导致引擎 map[piecesHash] 查不到。
	inputByLower := make(map[string]string, len(batch))
	for _, h := range batch {
		inputByLower[strings.ToLower(strings.TrimSpace(h))] = h
	}
	out := make(map[string]int)
	for _, r := range payload.Results {
		if r.TorrentID <= 0 {
			continue
		}
		if r.Match != "" && r.Match != "pieces_sha1" {
			continue
		}
		q := strings.ToLower(strings.TrimSpace(r.Query))
		if q == "" {
			continue
		}
		key := q
		if orig, ok := inputByLower[q]; ok {
			key = orig
		}
		out[key] = int(r.TorrentID)
	}
	return out, nil
}
