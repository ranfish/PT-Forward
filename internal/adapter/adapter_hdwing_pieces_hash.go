package adapter

// adapter_hdwing_pieces_hash.go §59.620/§59.835: 瓷器（hdwing）pieces-hash
// 辅种 API 站特化（docs/32/hdwing.md §5.8·2026-12-01 站方开放；2026-12-29
// 批量修正）。
//
// 与 NP 通用通道（§33.32/§33.34·52 站标准）差异：
//   - URL：独立 API 域 api.hdwing.org/v1/comp/pieces-hash（非站域 /api/pieces-hash）
//   - 认证：Authorization: Bearer $PASSKEY header（非 body passkey）
//   - 响应：实测主形态 data.<pieces_hash> 映射（§59.620 追记）；规范示例
//     data.DATA 单对象兼容（仅单 hash 查询可映射）
//   - 批量：pieces_hash 数组 ≤100（2026-12-29 实测；>100 站方返回
//     ret=-1 "The pieces hash field must not have more than 100 items."）。
//     引擎预查每批 100，本函数仍按 100 切块以兼容任意调用方。
//
// return_download_url 按规范恒 true（未来辅种下载通道可消费·当前主消费
// tid 与引擎一致）。

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"

	"github.com/ranfish/pt-forward/internal/httpclient"
	"github.com/ranfish/pt-forward/internal/model"
)

const hdwingPiecesHashMaxBatch = 100

// isHdwingSite 瓷器站判定（config.Domain 含 hdwing.org——NP adapter 内
// 站特判先例：§59.510 t_size/优惠状态）。
func isHdwingSite(config *model.SiteConfig) bool {
	return config != nil && bytes.Contains([]byte(config.Domain), []byte("hdwing.org"))
}

// hdwingPiecesHashAPIBase 瓷器独立 API 域（config.APIDomain 可覆写——
// 站点级回退阀）。
func hdwingPiecesHashAPIBase(config *model.SiteConfig) string {
	if config != nil && config.APIDomain != "" {
		return config.APIDomain
	}
	return "https://api.hdwing.org"
}

// hdwingPiecesHash 瓷器特征辅种主通道——按 ≤100 数组批量查询，返回
// map[piecesHash]tid（引擎 piecesHashSearcher 接口契约）。
func (a *NexusPHPAdapter) hdwingPiecesHash(ctx context.Context, config *model.SiteConfig, piecesHashes []string) (map[string]int, error) {
	out := make(map[string]int)
	if len(piecesHashes) == 0 {
		return out, nil
	}
	if config.Passkey == "" {
		return out, configError("瓷器 pieces_hash API 需要 passkey（Bearer 认证）")
	}
	for start := 0; start < len(piecesHashes); start += hdwingPiecesHashMaxBatch {
		end := start + hdwingPiecesHashMaxBatch
		if end > len(piecesHashes) {
			end = len(piecesHashes)
		}
		hits, err := a.hdwingPiecesHashBatch(ctx, config, piecesHashes[start:end])
		if err != nil {
			return out, err
		}
		for ph, tid := range hits {
			if tid > 0 {
				out[ph] = tid
			}
		}
	}
	return out, nil
}

// hdwingPiecesHashBatch 单次批量查询——POST /v1/comp/pieces-hash ·
// Bearer PASSKEY · ret=0 信封 + data.<pieces_hash> 映射解析（DATA 单对象
// 仅在单 hash 查询时兼容映射）。
func (a *NexusPHPAdapter) hdwingPiecesHashBatch(ctx context.Context, config *model.SiteConfig, batch []string) (map[string]int, error) {
	body, err := json.Marshal(map[string]any{
		"pieces_hash":         batch,
		"return_download_url": true,
	})
	if err != nil {
		return nil, parseError("构造瓷器 pieces_hash 请求失败", err)
	}
	apiURL := hdwingPiecesHashAPIBase(config) + "/v1/comp/pieces-hash"
	req, reqErr := http.NewRequestWithContext(ctx, http.MethodPost, apiURL, bytes.NewReader(body))
	if reqErr != nil {
		return nil, networkError("构造瓷器 pieces_hash 请求失败", reqErr)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	// §59.543 追记四 UA 判罚教训：站方 API 对非浏览器 UA 判罚（下载 403
	// 根因）——统一浏览器 UA。
	req.Header.Set("User-Agent", httpclient.BrowserUserAgent())
	req.Header.Set("Authorization", "Bearer "+config.Passkey)

	resp, doErr := a.doer.Client.Do(req)
	if doErr != nil {
		return nil, networkError("瓷器 pieces_hash API 请求失败", doErr)
	}
	defer func() { drainBody(resp) }()
	if resp.StatusCode != http.StatusOK {
		return nil, httpError(fmt.Sprintf("瓷器 pieces_hash API HTTP %d", resp.StatusCode), nil)
	}
	respBody, readErr := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if readErr != nil {
		return nil, parseError("读取瓷器 pieces_hash 响应失败", readErr)
	}
	// 先解信封再解 data：站方 ret≠0 的校验错误 data 形态可能是数组
	// （如 pieces_hash 字段错误），直接按 map 解析会掩盖 ret/msg——丢失
	// 限流/参数错误语义。
	var envelope struct {
		Ret  int             `json:"ret"`
		Msg  string          `json:"msg"`
		Data json.RawMessage `json:"data"`
	}
	if jErr := json.Unmarshal(respBody, &envelope); jErr != nil {
		return nil, parseError("解析瓷器 pieces_hash 响应失败", jErr)
	}
	if envelope.Ret != 0 {
		return nil, authError(fmt.Sprintf("瓷器 pieces_hash API 返回错误: %s", envelope.Msg), nil)
	}
	out := make(map[string]int)
	if len(envelope.Data) == 0 || string(envelope.Data) == "null" {
		return out, nil
	}
	// §59.620 热修：实测响应形态为 data.<pieces_hash> 映射（键=查询 hash 本
	// 身·2026-12-01 843248 端到端实测；2026-12-29 批量实测同形态）——用户
	// 规范示例的 data.DATA 单对象形态未出现·双形态兼容解析（DATA 键次查·
	// 防站方形态演进·仅单 hash 查询可映射）。
	var apiData map[string]struct {
		TorrentID   int64  `json:"torrent_id"`
		DownloadURL string `json:"download_url"`
	}
	if jErr := json.Unmarshal(envelope.Data, &apiData); jErr != nil {
		return nil, parseError("解析瓷器 pieces_hash 响应失败", jErr)
	}
	for ph, it := range apiData {
		if ph == "DATA" { // 规范示例键，稍后仅单 hash 查询兼容映射
			continue
		}
		if it.TorrentID > 0 {
			out[ph] = int(it.TorrentID)
		}
	}
	if len(batch) == 1 {
		if it, ok := apiData["DATA"]; ok && it.TorrentID > 0 {
			out[batch[0]] = int(it.TorrentID)
		}
	}
	return out, nil
}
