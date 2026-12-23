package adapter

import (
	"bytes"
	"context"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"github.com/ranfish/pt-forward/internal/model"
	"go.uber.org/zap"
)

// hdcityUploadTwoStep §59.454: 城市（hdcity.city）两步上传——全库唯一
// "先上传种子文件再填表单"站（NexusPHP 深度定制 ProCity 主题）。
//
// 流程（用户授权第一步实测 2026-11-02 解明）：
//
//	① GET /upload → 解析第一步表单（vf+日期动态字段/uid/domainname/
//	  跨域 action=接收器 URL 含 spm 参数）
//	② POST 种子文件到跨域接收器（hctres.leniter.org/upload_receiver.php）
//	  携带 vf/uid/domainname/citeid=0/name → 302 Location 携带
//	  tfu/tn/f/s/n/ih/citeid 参数（协议相对 //hdcity.city/upload?...）
//	③ POST 第二步表单到 /upload?tfu=...（action=当前 URL 含查询参数——
//	  无 file 字段，种子信息经 hidden infohash/listtype/ressize/
//	  filecount 传递；vf 字段沿用第一步值——表单页 GET 时同 session）
//
// tfu 实效短（实测 ~10 分钟过期——过期后 GET 返回 ASCII art 彩蛋页
// 无表单），第二步紧跟第一步即可。
func (a *NexusPHPAdapter) hdcityUploadTwoStep(ctx context.Context, config *model.SiteConfig, req *model.PublishRequest) (*model.PublishResponse, error) {
	baseURL := siteBaseURL(config)

	// ① 第一步页面：解析动态 vf 字段（vf+YYYYMMDD 每日轮换）/uid/action
	page1, err := a.hdcityGet(ctx, config, baseURL+"/upload")
	if err != nil {
		return nil, networkError("城市第一步页面获取失败", err)
	}
	vfM := reHdcityVF.FindSubmatch(page1)
	if vfM == nil {
		return nil, uploadError("城市第一步表单解析失败（vf 动态字段缺失——页面可能改版或登录态失效）", nil)
	}
	vfName, vfVal := string(vfM[1]), string(vfM[2])
	uidM := reHdcityUID.FindSubmatch(page1)
	if uidM == nil {
		return nil, uploadError("城市第一步表单解析失败（uid 字段缺失）", nil)
	}
	actionM := reHdcityAction.FindSubmatch(page1)
	if actionM == nil {
		return nil, uploadError("城市第一步表单解析失败（跨域接收器 action 缺失）", nil)
	}

	// ② POST 种子文件到跨域接收器（不跟随 302——解析 Location）
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	fw, ferr := w.CreateFormFile("file", "upload.torrent")
	if ferr != nil {
		return nil, uploadError("创建表单文件字段失败", ferr)
	}
	if _, err := fw.Write(req.TorrentData); err != nil {
		return nil, networkError("写入种子数据失败", err)
	}
	w.WriteField("name", req.Title)
	w.WriteField("citeid", "0")
	w.WriteField(vfName, vfVal)
	w.WriteField("domainname", config.Domain)
	w.WriteField("uid", string(uidM[1]))
	w.Close()

	httpReq, err := http.NewRequestWithContext(ctx, "POST", string(actionM[1]), &buf)
	if err != nil {
		return nil, networkError("构造第一步请求失败", err)
	}
	httpReq.Header.Set("Content-Type", w.FormDataContentType())
	setCommonHeaders(httpReq, config.Cookie)
	httpReq.Header.Set("Origin", baseURL)
	httpReq.Header.Set("Referer", baseURL+"/upload")
	// §59.781 附: 接收器 302 必须不跟随（v0.0.1309 探针 ErrUseLastResponse
	// 实测形态——Phase 1 搬 adapter 时丢失致 doer 自动跟随→StatusFound 永不
	// 成立+login_redirect 误报）。Transport 复用 doer 保持代理/TLS 站点策略。
	noFollow := &http.Client{
		Timeout:   a.doer.Client.Timeout,
		Transport: a.doer.Client.Transport,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	resp, err := noFollow.Do(httpReq)
	if err != nil {
		return nil, uploadError("城市第一步上传请求失败", err)
	}
	drainBody(resp)
	if resp.StatusCode != http.StatusFound && resp.StatusCode != http.StatusMovedPermanently {
		return nil, classifySiteError(resp, "hdcity step1 (receiver)")
	}
	loc := resp.Header.Get("Location")
	if loc == "" {
		return nil, uploadError("城市第一步响应无 Location（302 缺失）", nil)
	}
	if strings.HasPrefix(loc, "//") {
		loc = "https:" + loc
	} else if strings.HasPrefix(loc, "/") {
		loc = baseURL + loc
	}
	if !strings.Contains(loc, "tfu=") {
		return nil, uploadError("城市第一步 Location 无 tfu 参数（种子可能被拒）", nil)
	}

	// ③ POST 第二步表单（action=当前 URL 含查询参数）
	var formBuf strings.Builder
	formBuf.WriteString("infohash=" + extractQueryParam(loc, "ih"))
	formBuf.WriteString("&listtype=1")
	formBuf.WriteString("&ressize=" + extractQueryParam(loc, "s"))
	formBuf.WriteString("&filecount=" + extractQueryParam(loc, "f"))
	formBuf.WriteString("&name=" + formEncode(req.Title))
	formBuf.WriteString("&bigname=" + formEncode(req.FormFields["bigname"]))
	formBuf.WriteString("&small_descr=" + formEncode(req.FormFields["small_descr"]))
	formBuf.WriteString("&descr=" + formEncode(req.Description))
	if req.IMDbLink != "" {
		formBuf.WriteString("&url=" + formEncode(req.IMDbLink))
	}
	if req.Anonymous {
		formBuf.WriteString("&uplver=yes")
	}
	// 槽位字段（form 里已由 executor 特化填充——直接透传 req.FormFields
	// 的 select 域键）
	for _, key := range []string{"type", "medium_sel", "codec_sel", "standard_sel", "processing_sel", "team_sel", "tag1ing", "tag2ing", "mediainfo", "posterimg", "sub_soft", "sub_hard", "sub_incl", "chnize"} {
		if v, ok := req.FormFields[key]; ok && v != "" {
			formBuf.WriteString("&" + key + "=" + formEncode(v))
		}
	}

	step2Req, err := http.NewRequestWithContext(ctx, "POST", loc, strings.NewReader(formBuf.String()))
	if err != nil {
		return nil, networkError("构造第二步请求失败", err)
	}
	step2Req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	setCommonHeaders(step2Req, config.Cookie)
	step2Req.Header.Set("Origin", baseURL)
	step2Req.Header.Set("Referer", loc)
	// §59.782: 第二步 no-follow——成功页形态从未实证（探针只测到表单
	// GET，POST 成功响应 302/200 未知）。302→Location 是站方权威跳转；
	// 200→成功标记锚定提取。
	noFollow2 := &http.Client{
		Timeout:   a.doer.Client.Timeout,
		Transport: a.doer.Client.Transport,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	resp2, err := noFollow2.Do(step2Req)
	if err != nil {
		return nil, uploadError("城市第二步提交失败", err)
	}
	body2, err := readBody(resp2)
	defer func() { drainBody(resp2) }()
	if err != nil {
		return nil, err
	}
	// §59.782 三层成功判定：
	// ① 302/301 → Location=/t-{id} 站方权威跳转（零误抓）
	if resp2.StatusCode == http.StatusFound || resp2.StatusCode == http.StatusMovedPermanently {
		loc2 := resp2.Header.Get("Location")
		if id := extractHdcityDetailID(loc2, true); id != "" {
			return &model.PublishResponse{
				Success:    true,
				TorrentID:  id,
				DetailURL:  baseURL + "/t-" + id,
				TargetSite: config.Domain,
			}, nil
		}
		if a.logger != nil {
			a.logger.Warn("hdcity step2 302 but Location has no /t-{id}",
				zap.String("location", loc2), zap.Int("status", resp2.StatusCode))
		}
		return nil, uploadError(fmt.Sprintf("城市第二步 302 无种子 id（Location=%s）", loc2), nil)
	}
	if resp2.StatusCode != http.StatusOK {
		return nil, classifySiteError(resp2, "hdcity step2 (upload)")
	}
	// ② 200 页面——extractHdcityDetailID「成功」标记锚定其后最近的
	// /t-{id}〔侧栏/导航的无关 t- 在前不误抓——10105515 案根修〕
	html := string(body2)
	if id := extractHdcityDetailID(html, false); id != "" {
		return &model.PublishResponse{
			Success:    true,
			TorrentID:  id,
			DetailURL:  baseURL + "/t-" + id,
			TargetSite: config.Domain,
		}, nil
	}
	// ③ 纯成功标记无 id（诚实降级——加种链将失败但可观测）
	if strings.Contains(html, "成功") || strings.Contains(html, "succeeded") {
		if a.logger != nil {
			a.logger.Info("hdcity step2 success marker but no /t-{id} anchor",
				zap.Int("body_len", len(html)), zap.String("body_head", clampStr(html, 2000)))
		}
		return &model.PublishResponse{Success: true, TargetSite: config.Domain}, nil
	}
	if a.logger != nil {
		a.logger.Warn("hdcity step2 unknown response",
			zap.Int("status", resp2.StatusCode), zap.String("body_head", clampStr(html, 2000)))
	}
	// 错误信息提取
	if m := reHdcityErr.FindStringSubmatch(html); len(m) > 1 {
		return &model.PublishResponse{Success: false, ErrorMessage: m[1]}, nil
	}
	return nil, &model.AppError{Code: 15001, Message: "城市上传失败: HTTP " + strconv.Itoa(resp2.StatusCode)}
}

// hdcityGet 城市站 GET（带 NP 标准 cookie 头）。
func (a *NexusPHPAdapter) hdcityGet(ctx context.Context, config *model.SiteConfig, url string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		return nil, err
	}
	setCommonHeaders(req, config.Cookie)
	resp, err := a.doer.Client.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { drainBody(resp) }()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %d（登录态失效或页面异常）", resp.StatusCode)
	}
	return readBody(resp)
}

// extractQueryParam §59.454 附: Location 参数提取（&/? 边界锚定——
// 首版裸 Index(key+"=") 在已知参数集实测正确（tfu= 不含 f= 子串）
// 但值内子串（tn 值含 "s=" 等）存在误中面，锚定后零风险）。
func extractQueryParam(rawURL, key string) string {
	for _, sep := range []string{"&" + key + "=", "?" + key + "="} {
		if i := strings.Index(rawURL, sep); i >= 0 {
			rest := rawURL[i+len(sep):]
			if j := strings.IndexAny(rest, "&"); j >= 0 {
				return rest[:j]
			}
			return rest
		}
	}
	return ""
}

// formEncode §59.454 附: form-urlencoded 值编码（url.QueryEscape——
// 首版手写替换 &/= 假编码器回归审核抓出：+ 被服务端解码为空格、
// % 字面被误解码、裸中文/空格依赖服务端字符集容忍）。
func formEncode(s string) string {
	return url.QueryEscape(s)
}

var (
	reHdcityVF     = regexp.MustCompile(`name="(vf\d+)" value="([^"]+)"`)
	reHdcityUID    = regexp.MustCompile(`name="uid" value="([^"]+)"`)
	reHdcityAction = regexp.MustCompile(`action="(https://hctres[^"]+)"`)
	// §59.782 附: 站方 t- 链接为无斜杠相对形态（Location="t-68927"/form
	// action="t-68927"——243 二次实测）——斜杠可选。
	// §59.785 V-2019-01: 边界修正〔(?:^|[^a-zA-Z0-9]) 前锚——原 /?t-(\d+)
	// 无边界致 content-123 误提取 123〔字母尾 t+连字符同源〕〕。
	reHdcityDetailID = regexp.MustCompile(`(?:^|[^a-zA-Z0-9])/?t-(\d+)`)
	// §59.782 附二: 感谢表单 action 形态（详情页样本实证——层1 特异锚）。
	reHdcityFormAction = regexp.MustCompile(`action="t-(\d+)"`)
	reHdcityErr        = regexp.MustCompile(`class="error"[^>]*>([^<]+)`)
)

// extractHdcityDetailID §59.782: 成功种子 ID 提取（宁缺勿错）。
// fromLocation=true: 单一 URL/Location——直接匹配。
// fromLocation=false: 页面 HTML——「成功」标记之后最近的 /t-{id}
// 〔侧栏/导航的无关 t- 链接在前不误抓——243 案 10105515 根修〕。
func extractHdcityDetailID(s string, fromLocation bool) string {
	if s == "" {
		return ""
	}
	if fromLocation {
		if m := reHdcityDetailID.FindStringSubmatch(s); len(m) > 1 {
			return m[1]
		}
		return ""
	}
	// §59.782 附二 层1: form action="t-{id}"——感谢表单形态〔243 详情页
	// 样本实证——`<form id="praise" method="post" action="t-68927">`——
	// form action 特异性高，全局匹配安全（侧栏 a-href 干扰不命中）〕
	if m := reHdcityFormAction.FindStringSubmatch(s); len(m) > 1 {
		return m[1]
	}
	// §59.782 层2: 成功标记之后的 t- 链接〔保守后置锚——详情页样本
	// 佐证成功提示后的「查看种子」链接形态〕
	idx := strings.Index(s, "成功")
	if idx < 0 {
		idx = strings.Index(s, "succeeded")
	}
	if idx < 0 {
		return ""
	}
	if m := reHdcityDetailID.FindStringSubmatch(s[idx:]); len(m) > 1 {
		return m[1]
	}
	return ""
}

// clampStr §59.782: 日志用片段截断。
func clampStr(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}
