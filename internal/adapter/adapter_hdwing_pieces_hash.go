package adapter

// adapter_hdwing_pieces_hash.go §59.620: 瓷器（hdwing）pieces-hash 辅种
// API 站特化（docs/32/hdwing.md §5.8·2026-12-01 站方开放跟随支持）。
//
// 与 NP 通用通道（§33.32/§33.34·52 站标准）差异：
//   - URL：独立 API 域 api.hdwing.org/v1/comp/pieces-hash（非站域 /api/pieces-hash）
//   - 认证：Authorization: Bearer $PASSKEY header（非 body passkey）
//   - 响应：{"ret":0,"data":{"DATA":{"torrent_id":N,"download_url":"..."}}}
//     ——data.DATA 单对象 torrent_id（非 data.{hash:tid} map）
//
// 逐 hash 单查：引擎 QuerySingleCoverage 消费形态=单元素（[]string{ph}）
// 完全对齐；批量响应形态站方未给（规范仅单查示例）——留观察，引擎当前
// 无批量场景。return_download_url 按规范恒 true（未来辅种下载通道可
// 消费·当前主消费 tid 与引擎一致）。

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

// hdwingPiecesHash 瓷器特征辅种主通道——逐 hash 单查，返回
// map[piecesHash]tid（引擎 piecesHashSearcher 接口契约）。
func (a *NexusPHPAdapter) hdwingPiecesHash(ctx context.Context, config *model.SiteConfig, piecesHashes []string) (map[string]int, error) {
	out := make(map[string]int)
	if len(piecesHashes) == 0 {
		return out, nil
	}
	if config.Passkey == "" {
		return out, configError("瓷器 pieces_hash API 需要 passkey（Bearer 认证）")
	}
	for _, ph := range piecesHashes {
		tid, err := a.hdwingPiecesHashOne(ctx, config, ph)
		if err != nil {
			return out, err
		}
		if tid > 0 {
			out[ph] = tid
		}
	}
	return out, nil
}

// hdwingPiecesHashOne 单 hash 查询——POST /v1/comp/pieces-hash ·
// Bearer PASSKEY · ret=0 信封 + data.DATA.torrent_id 解析。
func (a *NexusPHPAdapter) hdwingPiecesHashOne(ctx context.Context, config *model.SiteConfig, piecesHash string) (int, error) {
	body, err := json.Marshal(map[string]any{
		"pieces_hash":         []string{piecesHash},
		"return_download_url": true,
	})
	if err != nil {
		return 0, parseError("构造瓷器 pieces_hash 请求失败", err)
	}
	apiURL := hdwingPiecesHashAPIBase(config) + "/v1/comp/pieces-hash"
	req, reqErr := http.NewRequestWithContext(ctx, http.MethodPost, apiURL, bytes.NewReader(body))
	if reqErr != nil {
		return 0, networkError("构造瓷器 pieces_hash 请求失败", reqErr)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	// §59.543 追记四 UA 判罚教训：站方 API 对非浏览器 UA 判罚（下载 403
	// 根因）——统一浏览器 UA。
	req.Header.Set("User-Agent", httpclient.BrowserUserAgent())
	req.Header.Set("Authorization", "Bearer "+config.Passkey)

	resp, doErr := a.doer.Client.Do(req)
	if doErr != nil {
		return 0, networkError("瓷器 pieces_hash API 请求失败", doErr)
	}
	defer func() { drainBody(resp) }()
	if resp.StatusCode != http.StatusOK {
		return 0, httpError(fmt.Sprintf("瓷器 pieces_hash API HTTP %d", resp.StatusCode), nil)
	}
	respBody, readErr := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if readErr != nil {
		return 0, parseError("读取瓷器 pieces_hash 响应失败", readErr)
	}
	// §59.620 热修：实测响应形态为 data.<pieces_hash> 映射（键=查询 hash 本
	// 身·2026-12-01 843248 端到端实测）——用户规范示例的 data.DATA 单对象
	// 形态未出现·双形态兼容解析（DATA 键次查·防站方形态演进）。
	var apiResp struct {
		Ret  int    `json:"ret"`
		Msg  string `json:"msg"`
		Data map[string]struct {
			TorrentID   int64  `json:"torrent_id"`
			DownloadURL string `json:"download_url"`
		} `json:"data"`
	}
	if jErr := json.Unmarshal(respBody, &apiResp); jErr != nil {
		return 0, parseError("解析瓷器 pieces_hash 响应失败", jErr)
	}
	if apiResp.Ret != 0 {
		return 0, authError(fmt.Sprintf("瓷器 pieces_hash API 返回错误: %s", apiResp.Msg), nil)
	}
	if it, ok := apiResp.Data[piecesHash]; ok { // 实测主形态：键=查询 hash
		return int(it.TorrentID), nil
	}
	if it, ok := apiResp.Data["DATA"]; ok { // 规范示例形态兼容（未实测出现）
		return int(it.TorrentID), nil
	}
	return 0, nil
}
