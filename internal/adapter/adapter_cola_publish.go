package adapter

// §59.841: 可乐（ColaPT）automation 发布三步 REST——ColaAdapter.UploadTorrent。
//
// 契约（/api-docs contract 40.38.0·www 主机·X-API-Key·torrent.upload scope）：
//
//	① POST /api/v1/automation/torrents            原始 .torrent 二进制
//	   （Content-Type: application/x-bittorrent）→ 201 Torrent{id, revision, info_hash}
//	② PUT  /api/v1/automation/torrents/{id}/metadata  JSON+expected_revision 乐观锁
//	   → 200 TorrentDetail（重读最新 revision）
//	③ POST /api/v1/automation/torrents/{id}/submit    Idempotency-Key 必填
//	   body 二选一 {expected_revision, media_id} 或 {expected_revision, new_media}
//	   → 200 TorrentSubmission（pending+publication_stage=submitted 审核中 /
//	   approved+published 已发布——均算发布成功）
//
// 数据流：executor `colaBuildPublish` 组装桥接 JSON（ExtraFields["cola_publish"]，
// metadata=executor 算得出的站方言值）→ 本层补充 pubReq 直取字段
// （release_name/subtitle/description/media_info/screenshots/anonymous——描述
// 在 executor ⑥ 段才终态，注入时点拿不到）→ 三步执行。
//
// 错误纪律：错误信封按 code 分支（契约枚举+实测码兼容：duplicate/torrent_conflict
// 409 查重族→AppError 15002→executor 现有 duplicate 终态分支〔海豹/mtorrent_core
// 同码先例〕）；submit 503 outcome_unknown 读回核对（wiki「请求结果未知时读该
// 记录核对再继续，不要重复上传」）；submit 2xx 解析失败不改判成功；凭据纪律
// 沿用获取链：仅 X-API-Key，禁同带 Cookie/Authorization/Origin，恒走
// colaOpenAPIBase（Domain=www 主机，禁 resolveBaseURL——BaseURL 是 api 兼容面）。

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/ranfish/pt-forward/internal/httpclient"
	"github.com/ranfish/pt-forward/internal/model"
	"go.uber.org/zap"
)

// colaPublishBridge executor 桥接结构（JSON 契约与 publish.colaPublishPayload
// 对齐——两边各自定义，JSON 是唯一契约面〔肉丝/野马同模式〕）。
type colaPublishBridge struct {
	// Metadata executor 算出的站方言字段（source/resolution/video_codec/hdr/
	// audio/subtitles/release_group/release_scope/effect_subtitles——含
	// movie/other 的显式 release_scope:null）。本层只合并 expected_revision，
	// 不逐字段理解（契约合法性由 executor 组装保证）。
	Metadata map[string]interface{} `json:"metadata"`
	// MediaID / NewMedia submit 二选一分支（§59.841：有豆瓣/IMDb/TMDb 标识→
	// media_id；无标识→new_media+category=other）。
	MediaID  string                 `json:"media_id,omitempty"`
	NewMedia map[string]interface{} `json:"new_media,omitempty"`
}

// colaParsePublishBridge 解析桥接 JSON；空串返回 (nil, nil)（调用方显式报错）。
func colaParsePublishBridge(raw string) (*colaPublishBridge, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, nil
	}
	var b colaPublishBridge
	if err := json.Unmarshal([]byte(raw), &b); err != nil {
		return nil, err
	}
	return &b, nil
}

// colaAutomationRequest automation 面统一请求骨架。与获取链 colaOpenAPIJSON
// 的差异：二进制/JSON 双 body 形态（contentType 参数）、单一期望成功码
// （201/200）、Idempotency-Key 头、错误分支含 409 查重族。
// 返回 (body, statusCode, err)：err 时 status 仍非零（调用方判 503 读回）。
func (a *ColaAdapter) colaAutomationRequest(ctx context.Context, config *model.SiteConfig,
	method, path string, payload []byte, contentType string, okStatus int,
	idempotencyKey, op string) ([]byte, int, error) {

	base, err := colaOpenAPIBase(config)
	if err != nil {
		return nil, 0, err
	}
	var body io.Reader
	if payload != nil {
		body = bytes.NewReader(payload)
	}
	req, err := http.NewRequestWithContext(ctx, method, base+path, body)
	if err != nil {
		return nil, 0, networkError("构造可乐 automation 请求失败（"+op+"）", err)
	}
	req.Header.Set("User-Agent", httpclient.BrowserUserAgent())
	req.Header.Set("Accept", "application/json")
	setXAPIKey(req, config.APIKey)
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	if idempotencyKey != "" {
		req.Header.Set("Idempotency-Key", idempotencyKey)
	}

	resp, err := a.doer.Client.Do(req)
	if err != nil {
		return nil, 0, networkError("可乐 automation 请求失败（"+op+"）", err)
	}
	respBody, readErr := readBody(resp)
	drainBody(resp)
	status := resp.StatusCode
	if readErr != nil {
		return nil, status, readErr
	}
	if status != okStatus {
		return nil, status, colaAutomationError(resp, respBody, op)
	}
	return respBody, status, nil
}

// colaAutomationError automation 面错误信封分支（code 优先，HTTP 兜底）。
// 与获取链 colaOpenAPIError 的差异：409 查重族（契约 duplicate+实测
// torrent_conflict）→ AppError 15002（executor 现有 duplicate 终态分支零改动）；
// 403 无信封 auth 码时归 httpError（automation 403 可能是发布额度/资格
// 〔daily_publication_limit_reached 系〕——不是凭据失效，authError 会被
// 上层误判凭据过期）。
func colaAutomationError(resp *http.Response, body []byte, op string) *model.AppError {
	code, message := colaAPIErrorDetails(body)
	detail := colaAPIErrorDetail(code, message)
	suffix := ""
	if detail != "" {
		suffix = "（" + detail + "）"
	}
	retryAfter := resp.Header.Get("Retry-After")

	switch code {
	case "rate_limited":
		return adapterError(ErrAdapterRateLimit,
			fmtES("可乐 %s rate limit 429（Retry-After: %ss）%s", op, retryAfter, detail), nil)
	case "authentication_required", "invalid_credentials", "api_key_scope_denied",
		"origin_denied", "password_change_required", "permission_denied":
		return authError(fmtES("可乐 %s HTTP %d%s", op, resp.StatusCode, suffix), nil)
	case "not_found":
		return notFoundError(fmtES("可乐 %s HTTP %d%s", op, resp.StatusCode, suffix))
	case "duplicate", "torrent_conflict":
		// 409 查重族→15002：与本地记忆/pieces-hash/check 三路去重同族
		// （§59.841——海豹查格式/mtorrent API 同码先例，executor 映射
		// duplicate 终态）。站方语义：info_hash 唯一 / 同作品同范围已有种子。
		return &model.AppError{Code: 15002,
			Message: fmtES("可乐站方查重拒绝（HTTP %d code=%s）——info_hash 已存在或同作品同发布范围已有种子，可走辅种", resp.StatusCode, detail)}
	case "revision_conflict", "state_conflict", "idempotency_conflict":
		return httpError(fmtES("可乐 %s 乐观锁/状态冲突 HTTP %d%s", op, resp.StatusCode, suffix), nil)
	}

	switch resp.StatusCode {
	case http.StatusTooManyRequests:
		return adapterError(ErrAdapterRateLimit,
			fmtES("可乐 %s rate limit 429（Retry-After: %ss）%s", op, retryAfter, detail), nil)
	case http.StatusUnauthorized:
		return authError(fmtES("可乐 %s HTTP %d%s", op, resp.StatusCode, suffix), nil)
	case http.StatusNotFound:
		return notFoundError(fmtES("可乐 %s HTTP %d%s", op, resp.StatusCode, suffix))
	default:
		// 403/503/400 等：httpError（Retryable=true——自动链有界重试语义正确）
		return httpError(fmtES("可乐 %s HTTP %d%s", op, resp.StatusCode, suffix), nil)
	}
}

// colaIdempotencyKey submit 幂等键（契约 16..128 可见 ASCII）。
// 随机 16 字节 hex（32 字符）；随机源不可用退时间戳（仍满足长度与字符集）。
func colaIdempotencyKey() string {
	buf := make([]byte, 16)
	if _, err := rand.Read(buf); err == nil {
		return hex.EncodeToString(buf)
	}
	return strconv.FormatInt(time.Now().UnixNano(), 36) + "-ptf"
}

// UploadTorrent §59.841 三步发布：上传 → metadata（乐观锁）→ submit（幂等键）。
func (a *ColaAdapter) UploadTorrent(ctx context.Context, config *model.SiteConfig, req *model.PublishRequest) (*model.PublishResponse, error) {
	if config == nil {
		return nil, configError("可乐站点配置为空")
	}
	if len(req.TorrentData) == 0 {
		return nil, uploadError("种子文件数据为空", nil)
	}
	if config.APIKey == "" {
		return nil, configError("可乐发布需要 API Key（X-API-Key·torrent.upload scope）——站点 API Key 凭据为空，请在站点配置页填写")
	}
	bridge, err := colaParsePublishBridge(req.ExtraFields["cola_publish"])
	if err != nil {
		return nil, parseError("解析 cola_publish 桥接数据失败: "+err.Error(), err)
	}
	if bridge == nil {
		return nil, configError("可乐发布缺少 cola_publish 桥接数据（executor colaBuildInject 产物缺失——检查站点 form_config framework=cola 配置）")
	}

	// ① 上传原始 .torrent（二进制·x-bittorrent·201）
	uploadBody, _, err := a.colaAutomationRequest(ctx, config, http.MethodPost,
		"/api/v1/automation/torrents", req.TorrentData, "application/x-bittorrent",
		http.StatusCreated, "", "automation/upload")
	if err != nil {
		return nil, err
	}
	var draft struct {
		ID       int64  `json:"id"`
		InfoHash string `json:"info_hash"`
		Revision int64  `json:"revision"`
	}
	if uerr := json.Unmarshal(uploadBody, &draft); uerr != nil || draft.ID <= 0 || draft.Revision <= 0 {
		return nil, parseError("解析可乐上传响应失败（期望 201 Torrent 含 id/revision）", uerr)
	}
	tid := strconv.FormatInt(draft.ID, 10)

	// ② metadata PUT（expected_revision=上传回传 revision；响应重读最新值）
	metaBody := make(map[string]interface{}, len(bridge.Metadata)+8)
	for k, v := range bridge.Metadata {
		metaBody[k] = v
	}
	colaFillRequestFields(metaBody, req)
	metaBody["expected_revision"] = draft.Revision
	metaBytes, merr := json.Marshal(metaBody)
	if merr != nil {
		return nil, parseError("序列化可乐 metadata 请求失败", merr)
	}
	detailBody, _, derr := a.colaAutomationRequest(ctx, config, http.MethodPut,
		"/api/v1/automation/torrents/"+tid+"/metadata", metaBytes, "application/json",
		http.StatusOK, "", "automation/metadata")
	if derr != nil {
		return nil, colaWrapDraftHint(derr, tid, "保存 metadata")
	}
	revision := draft.Revision
	var detail struct {
		Revision int64 `json:"revision"`
	}
	if uerr := json.Unmarshal(detailBody, &detail); uerr == nil && detail.Revision > 0 {
		revision = detail.Revision // 重读最新 revision（PUT 200 响应）
	}

	// ③ submit（Idempotency-Key 必填；media 引用优先+new_media 备用+终跳
	// 引用——§59.841 附三回退链·62932 实证）
	//   #1 media_id=引用（站方解析到作品库复用〔含未发布层〕）
	//   #2 new_media（引用被拒〔作品库真无〕→ 完整建档兜底）
	//   #3 media_id=引用终跳（new_media 被 douban_id_taken 拒〔库被并发建〕
	//      → 此时引用可命中刚建的作品）
	//   可跳过条件：无 NewMedia 备用（无标识/剧组缺）→ 仅 #1；无 MediaID
	//   → 仅 #2。截图/凭据类错误不回退（环境问题重试无意义——原样报错）。
	submitResp, submitErr := a.colaSubmitWithFallback(ctx, config, tid, revision, bridge)
	if submitErr != nil {
		// §59.841：submit 503（outcome_unknown/service_unavailable）读回核对
		// ——wiki「请求结果未知时读该记录核对再继续，不要重复上传」。
		if submitErr.status == http.StatusServiceUnavailable {
			if recovered, ok := a.colaRecheckSubmitted(ctx, config, tid); ok {
				submitResp, submitErr = recovered, nil
			}
		}
		if submitErr != nil {
			return nil, colaWrapDraftHint(submitErr, tid, "提交")
		}
	}

	// submit 2xx：解析失败不改判成功（提交已完成——站方契约/PTNexus 同款铁律）。
	// publication_stage=submitted（审核中）/published（已发布）均=发布成功
	// （rousi 审核流先例）；附注仅日志（PublishResponse 无 Message 字段）。
	var sub struct {
		Status           string `json:"status"`
		PublicationStage string `json:"publication_stage"`
	}
	if uerr := json.Unmarshal(submitResp, &sub); uerr != nil && a.logger != nil {
		a.logger.Warn("cola submit 200 响应解析失败（不改判成功）",
			zap.Int64("tid", draft.ID), zap.Error(uerr))
	} else if a.logger != nil {
		a.logger.Info("cola submit 完成",
			zap.Int64("tid", draft.ID),
			zap.String("status", sub.Status),
			zap.String("publication_stage", sub.PublicationStage))
	}

	base, _ := colaOpenAPIBase(config)
	return &model.PublishResponse{
		Success:    true,
		TorrentID:  tid,
		DetailURL:  base + "/torrents/" + tid,
		IDSource:   "api", // 40.38 响应体 id——契约权威（非 302 页面/HTML 提取）
		TargetSite: config.Domain,
		InfoHash:   strings.ToLower(draft.InfoHash),
	}, nil
}

// colaSubmitError submit 回退链错误载体（status 供 503 读回核对判定）。
type colaSubmitError struct {
	err    error
	status int
}

func (e *colaSubmitError) Error() string { return e.err.Error() }
func (e *colaSubmitError) Unwrap() error { return e.err }

// colaSubmitWithFallback §59.841 附三: submit 回退链（引用→new_media→
// 引用终跳）。每次尝试新 Idempotency-Key；错误码驱动：
//   - #1 失败且 NewMedia 在场 → #2（任何非截图族错误——截图 min:3 族
//     重试无意义，凭据/限流类同理）
//   - #2 失败且错误信封含 douban_id_taken/external_id_bound（fields 或
//     reason）→ #3 引用终跳（库被并发建——62932 实证形态）
//   - 终态报最后一次错误
func (a *ColaAdapter) colaSubmitWithFallback(ctx context.Context, config *model.SiteConfig,
	tid string, revision int64, bridge *colaPublishBridge) ([]byte, *colaSubmitError) {

	trySubmit := func(body map[string]interface{}) ([]byte, int, error) {
		payload, merr := json.Marshal(body)
		if merr != nil {
			return nil, 0, parseError("序列化可乐 submit 请求失败", merr)
		}
		resp, status, err := a.colaAutomationRequest(ctx, config, http.MethodPost,
			"/api/v1/automation/torrents/"+tid+"/submit", payload, "application/json",
			http.StatusOK, colaIdempotencyKey(), "automation/submit")
		return resp, status, err
	}

	// #1 引用（MediaID 在场时）
	if bridge.MediaID != "" {
		resp, status, err := trySubmit(map[string]interface{}{
			"expected_revision": revision, "media_id": bridge.MediaID})
		if err == nil {
			return resp, nil
		}
		if bridge.NewMedia == nil || !colaRetryableSubmitErr(err) {
			return nil, &colaSubmitError{err: err, status: status}
		}
		if a.logger != nil {
			a.logger.Info("cola submit #1 引用被拒→回退 new_media",
				zap.String("tid", tid), zap.Error(err))
		}
		// #2 new_media
		resp2, status2, err2 := trySubmit(map[string]interface{}{
			"expected_revision": revision, "new_media": bridge.NewMedia})
		if err2 == nil {
			return resp2, nil
		}
		if !colaMediaTakenErr(err2) {
			return nil, &colaSubmitError{err: err2, status: status2}
		}
		if a.logger != nil {
			a.logger.Info("cola submit #2 new_media 被拒(douban taken)→终跳引用",
				zap.String("tid", tid), zap.Error(err2))
		}
		// #3 引用终跳（库已被建）
		resp3, status3, err3 := trySubmit(map[string]interface{}{
			"expected_revision": revision, "media_id": bridge.MediaID})
		if err3 == nil {
			return resp3, nil
		}
		return nil, &colaSubmitError{err: fmt.Errorf("回退链穷尽（引用→new_media→引用）: %w", err3), status: status3}
	}

	// 无引用（无标识）→ 仅 new_media
	if bridge.NewMedia != nil {
		resp, status, err := trySubmit(map[string]interface{}{
			"expected_revision": revision, "new_media": bridge.NewMedia})
		if err == nil {
			return resp, nil
		}
		return nil, &colaSubmitError{err: err, status: status}
	}
	return nil, &colaSubmitError{err: configError("可乐发布 media_id 与 new_media 均缺失（executor media 分支产物异常）")}
}

// colaRetryableSubmitErr 回退判定：截图族/凭据/限流族/**503 outcome_unknown
// 族**不回退（截图/凭据重试同错无意义；503=结果未知——#1 可能已被站方
// 受理，再发 #2〔新幂等键〕=重复提交，且应上抛主函数走读回核对而非
// 回退链）；其余（作品不存在/参数类）回退。
func colaRetryableSubmitErr(err error) bool {
	s := err.Error()
	for _, kw := range []string{"screenshots", "screenshot", "invalid_credentials",
		"api_key_scope_denied", "rate limit", "authentication",
		"HTTP 503", "outcome_unknown", "service_unavailable"} {
		if strings.Contains(s, kw) {
			return false
		}
	}
	return true
}

// colaMediaTakenErr douban_id_taken/external_id_bound 判定（§59.841 附三
// 62932 实测：reason=media.external_id_bound·fields.douban_id reason=
// publication.douban_id_taken）。
func colaMediaTakenErr(err error) bool {
	s := err.Error()
	return strings.Contains(s, "douban_id_taken") ||
		strings.Contains(s, "external_id_bound") ||
		strings.Contains(s, "already used by title") ||
		strings.Contains(s, "already linked to another title")
}

// colaFillRequestFields pubReq 直取字段补充进 metadata（executor 注入时点
// 拿不到的终态值——description 在 ⑥ 段 assembleDescription 后才定形）。
// 上限契约：release_name/subtitle 按字符（maxLength 语义）、description
// 65535 / media_info 1MiB 按 **UTF-8 字节**（x-max-utf8-bytes——PTNexus
// 65000-rune 截断不照搬）；空值省略（optional 字段省略=不更新）。
func colaFillRequestFields(md map[string]interface{}, req *model.PublishRequest) {
	if v := colaTruncateRunes(strings.TrimSpace(req.Title), 1024); v != "" {
		md["release_name"] = v
	}
	if v := colaTruncateRunes(strings.TrimSpace(req.Subtitle), 255); v != "" {
		md["subtitle"] = v
	}
	if v := colaTruncateBytes(strings.TrimSpace(req.Description), 65535); v != "" {
		md["description"] = v
	}
	// media_info：TechTextOf 三源（BDInfo>MI>源站 BDI——technical_info 域值）
	// 优先，回落 pubReq.MediaInfo 列
	mi := resolveField(req.FormFields, "media_info")
	if mi == "" {
		mi = req.MediaInfo
	}
	if v := colaTruncateBytes(strings.TrimSpace(mi), 1048576); v != "" {
		md["media_info"] = v
	}
	// §59.841 附三（首颗实证 243·Bad Blood 1986·草稿 id=62926）：submit
	// 阶段站方校验截图列表（400 invalid_request "The screenshot list isn't
	// valid"——wiki「API 提交 ≥3 张不同有效直链」的 submit 门槛真身；
	// Web 04 步「内容含图免 3 张」系前端自动提取 description [img] 的
	// 行为，API 侧须显式投递）。screenshots 字段恢复投递（与 05 步
	// description 内嵌 [img] 双通道并行——复刻 Web 前端双形态）。
	if shots := colaSubmitScreenshots(req.Screenshots); len(shots) > 0 {
		md["screenshots"] = shots
	}
	md["anonymous"] = req.Anonymous
}

// colaSubmitScreenshots 截图 URL 直投过滤（http(s) 直链 ≤2048 去重 ≤20
// ——executor ≥3 门已保证数量；Cola 截图零下载〔URL 直投——站方自动
// 镜像豆瓣图·资产白名单内〕）。
func colaSubmitScreenshots(raw []string) []string {
	var out []string
	seen := map[string]bool{}
	for _, u := range raw {
		u = strings.TrimSpace(u)
		if !strings.HasPrefix(u, "http://") && !strings.HasPrefix(u, "https://") {
			continue
		}
		if len(u) > 2048 || seen[u] {
			continue
		}
		seen[u] = true
		out = append(out, u)
		if len(out) >= 20 {
			break
		}
	}
	return out
}

// colaRecheckSubmitted submit 503 读回核对：GET automation/{id} 读
// publication_stage——submitted/published 且 submitted_at 非空=提交实际
// 已生效（幂等键被站方受理）；draft/未提交=读回失败路径由调用方报原错。
func (a *ColaAdapter) colaRecheckSubmitted(ctx context.Context, config *model.SiteConfig, tid string) ([]byte, bool) {
	body, _, err := a.colaAutomationRequest(ctx, config, http.MethodGet,
		"/api/v1/automation/torrents/"+tid, nil, "", http.StatusOK, "", "automation/recheck")
	if err != nil {
		return nil, false
	}
	var rt struct {
		ID               int64   `json:"id"`
		PublicationStage string  `json:"publication_stage"`
		SubmittedAt      *string `json:"submitted_at"`
	}
	if uerr := json.Unmarshal(body, &rt); uerr != nil || rt.ID == 0 {
		return nil, false
	}
	if rt.SubmittedAt != nil &&
		(rt.PublicationStage == "submitted" || rt.PublicationStage == "published") {
		if a.logger != nil {
			a.logger.Info("cola submit 503 读回核对：提交实际已生效",
				zap.Int64("tid", rt.ID), zap.String("stage", rt.PublicationStage))
		}
		return body, true
	}
	return nil, false
}

// colaWrapDraftHint 失败附草稿 id（wiki：驳回≠作废可改后 resubmit——草稿
// 已创建，错误文案带 id 便于人工核对；%w 包装保持 errors.As 链路〔15002
// 判定不受影响〕）。
func colaWrapDraftHint(err error, tid, stage string) error {
	if err == nil {
		return err
	}
	return fmt.Errorf("%w（%s失败——草稿 id=%s 已创建，站方驳回≠作废，可在站内人工继续处理）", err, stage, tid)
}

// colaTruncateRunes 按字符数截断（JSON Schema maxLength 语义）。
func colaTruncateRunes(s string, limit int) string {
	if limit <= 0 {
		return ""
	}
	r := []rune(s)
	if len(r) <= limit {
		return s
	}
	return string(r[:limit])
}

// colaTruncateBytes 按 UTF-8 字节上限截断且不切断多字节字符
// （x-max-utf8-bytes 语义——description 65535/media_info 1MiB）。
func colaTruncateBytes(s string, limit int) string {
	if limit <= 0 || len(s) <= limit {
		return s
	}
	truncated := s[:limit]
	for len(truncated) > 0 && !utf8ValidTail(truncated) {
		truncated = truncated[:len(truncated)-1]
	}
	return truncated
}

func utf8ValidTail(s string) bool {
	return strings.ToValidUTF8(s, "") == s
}

// colaMediaItem listMedia items[].media（category 对齐预查消费）。
type colaMediaItem struct {
	MediaID  string `json:"media_id"`
	Category string `json:"category"`
}

// LookupSiteCategory §59.841 附十一修订: ensure 双步——返回 media_id +
// category（**分步不绑定**：ensure 200 拿到 media_id 后 getMedia 失败时
// 仍返回 media_id·category 空串——调用方据 media_id 判定 Found·category
// 空走本地兜底〔不再误判 Found=false 走 new_media→douban_id_taken〕）。
func (a *ColaAdapter) LookupSiteCategory(ctx context.Context, config *model.SiteConfig, doubanID string) (string, string, error) {
	if config == nil || config.APIKey == "" {
		return "", "", nil
	}
	if doubanID == "" {
		return "", "", nil
	}
	// ① ensure（只读——不带 new_media 对未建组返回 404 不创建）
	var ensure struct {
		MediaID string `json:"media_id"`
		Created bool   `json:"created"`
	}
	ensureBody := map[string]interface{}{"douban_id": doubanID}
	payload, _ := json.Marshal(ensureBody)
	ensureResp, _, err := a.colaAutomationRequest(ctx, config, http.MethodPost,
		"/api/v1/automation/media/ensure", payload, "application/json",
		http.StatusOK, "", "media/ensure")
	if err != nil {
		return "", "", nil // 404/失败 → 未建组
	}
	if uerr := json.Unmarshal(ensureResp, &ensure); uerr != nil || ensure.MediaID == "" {
		return "", "", nil
	}
	if ensure.MediaID == "" {
		return "", "", nil
	}
	// ② GET media 取 category（失败不绑定——media_id 在手即 Found）
	var media struct {
		Category string `json:"category"`
	}
	if err := a.colaOpenAPIJSON(ctx, config, http.MethodGet,
		"/api/v1/automation/media/"+ensure.MediaID, nil, &media, "media/category"); err != nil {
		// getMedia 失败但 ensure 200——返回 media_id·category 空（调用方
		// 据 media_id 判定 Found·category 空走本地兜底）
		return ensure.MediaID, "", nil
	}
	return ensure.MediaID, media.Category, nil
}
