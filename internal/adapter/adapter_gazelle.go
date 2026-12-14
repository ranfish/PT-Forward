package adapter

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"html"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"github.com/ranfish/pt-forward/internal/model"
	"go.uber.org/zap"
)

var (
	reGazelleTorrentID  = regexp.MustCompile(`torrents\.php\?torrentid=(\d+)`)
	reGazelleGroupID    = regexp.MustCompile(`torrents\.php\?id=(\d+)`)
	reGazelleErrorClass = regexp.MustCompile(`class="error"[^>]*>([^<]+)`)
	reGazelleErrorP     = regexp.MustCompile(`<p[^>]*>([^<]*(?:error|fail|already|duplicate|exist)[^<]*)</p>`)
	reGazelleUserBonus  = regexp.MustCompile(`(?i)积分:\s*([\d,]+)`)
	reGazelleSeedingNum = regexp.MustCompile(`(?i)当前做种[^<]*<[^>]*>(\d+)`)
)

type GazelleAdapter struct {
	*GenericAdapter
	doer   *HTTPDoer
	logger *zap.Logger
}

func NewGazelleAdapter(doer *HTTPDoer, logger *zap.Logger) *GazelleAdapter {
	return &GazelleAdapter{
		GenericAdapter: NewGenericAdapter("gazelle", doer, logger),
		doer:           doer,
		logger:         logger,
	}
}

func (a *GazelleAdapter) Framework() string { return "gazelle" }

func (a *GazelleAdapter) DownloadTorrent(ctx context.Context, config *model.SiteConfig, torrentID string) ([]byte, error) {
	baseURL := resolveBaseURL(config)
	u := baseURL + "/torrents.php?action=download&id=" + url.QueryEscape(torrentID)
	if config.AuthKey != "" {
		u += "&authkey=" + url.QueryEscape(config.AuthKey)
	}
	if config.RSSKey != "" {
		u += "&torrent_pass=" + url.QueryEscape(config.RSSKey)
	} else if config.Passkey != "" {
		u += "&passkey=" + url.QueryEscape(config.Passkey)
	}

	req, err := http.NewRequestWithContext(ctx, "GET", u, nil)
	if err != nil {
		return nil, networkError("构造请求失败", err)
	}
	setCommonHeaders(req, config.Cookie)

	resp, err := a.doer.Client.Do(req)
	if err != nil {
		return nil, downloadError("下载失败", err)
	}
	defer func() { drainBody(resp) }()

	if resp.StatusCode == http.StatusNotFound {
		return nil, notFoundError("种子不存在或已被删除")
	}
	if resp.StatusCode != http.StatusOK {
		return nil, httpError(fmtES("HTTP %d", resp.StatusCode), nil)
	}

	data, err := io.ReadAll(io.LimitReader(resp.Body, 50*1024*1024))
	if err != nil {
		return nil, downloadError("读取种子数据失败", err)
	}
	if len(data) == 0 {
		return nil, &model.AppError{Code: 15001, Message: "种子数据为空"}
	}
	return data, nil
}

func (a *GazelleAdapter) GetTorrentDetail(ctx context.Context, config *model.SiteConfig, torrentID string) (*model.TorrentDetail, error) {
	// §59.466 附: ajax.php 认 cookie（Gazelle 标准）——APIKey 门槛放开
	// （海豚无 api.php 端点·设置页无 Key 入口 2026-11-05 实证；海豹行为
	// 不变——有 Key 时同样走此路，认证靠 cookie 头恒带）。
	detail, err := a.detailViaAPI(ctx, config, torrentID)
	if err != nil || detail == nil {
		return detail, err
	}
	// §59.485: 海豚标记补采（action=torrentgroup——detail API 盲区：
	// group.vanityHouse+torrent.scene 原创族标记·R7 判定锚）。失败
	// 容错不阻塞主链（Warn 日志·标记缺省=false 视作转载可转——获取
	// 侧保真·发布侧 R7 消费时缺省态由该源单独定案）。
	a.enrichGazelleGroupFlags(ctx, config, detail, torrentID)
	return detail, nil
}

// enrichGazelleGroupFlags §59.485: torrentgroup 补采——海豚原创族标记。
// action=torrent 响应 torrent 层有 scene 但无 vanityHouse；action=
// torrentgroup 响应 group.vanityHouse（组级 VH）+torrents[].scene 全。
// 一次补查双标记落 MusicMeta.IsVanityHouse/IsScene + ShareRule 语义化。
func (a *GazelleAdapter) enrichGazelleGroupFlags(ctx context.Context, config *model.SiteConfig, detail *model.TorrentDetail, torrentID string) {
	if detail == nil || detail.Music == nil || detail.GroupID == "" {
		return
	}
	baseURL := resolveBaseURL(config)
	u := baseURL + "/ajax.php?action=torrentgroup&id=" + url.QueryEscape(detail.GroupID)
	req, err := http.NewRequestWithContext(ctx, "GET", u, nil)
	if err != nil {
		return
	}
	setCommonHeaders(req, config.Cookie)
	resp, err := a.doer.Client.Do(req)
	if err != nil {
		if a.logger != nil {
			a.logger.Warn("gazelle: torrentgroup 补采失败（不阻塞主链）", zap.Error(err))
		}
		return
	}
	defer func() { drainBody(resp) }()
	body, err := readBody(resp)
	if err != nil {
		return
	}
	var result struct {
		Status   string `json:"status"`
		Response struct {
			Group struct {
				VanityHouse bool `json:"vanityHouse"`
			} `json:"group"`
			Torrents []struct {
				ID    int64 `json:"id"`
				Scene bool  `json:"scene"`
			} `json:"torrents"`
		} `json:"response"`
	}
	if err := json.NewDecoder(bytes.NewReader(body)).Decode(&result); err != nil || result.Status != "success" {
		return
	}
	mm := detail.Music
	mm.IsVanityHouse = result.Response.Group.VanityHouse
	for _, t := range result.Response.Torrents {
		if fmt.Sprintf("%d", t.ID) == torrentID {
			mm.IsScene = t.Scene
			break
		}
	}
	// ShareRule 语义化（发布层 R7/展示层直读）
	switch {
	case mm.IsVanityHouse:
		mm.ShareRule = "原创作品（Vanity House）——禁转"
	case mm.IsScene:
		mm.ShareRule = "Scene 发布——禁转"
	default:
		mm.ShareRule = "转载资源（站方规则：禁转标记仅原创可用——转载可转）"
	}
}

func (a *GazelleAdapter) detailViaAPI(ctx context.Context, config *model.SiteConfig, torrentID string) (*model.TorrentDetail, error) {
	baseURL := resolveBaseURL(config)
	u := baseURL + "/ajax.php?action=torrent&id=" + torrentID

	req, err := http.NewRequestWithContext(ctx, "GET", u, nil)
	if err != nil {
		return nil, err
	}
	setCommonHeaders(req, config.Cookie)

	resp, err := a.doer.Client.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { drainBody(resp) }()

	body, err := readBody(resp)
	if err != nil {
		return nil, err
	}
	return parseGazelleTorrentDetail(body)
}

// parseGazelleTorrentDetail §59.462: sections/ajax/torrent.php 响应解析
// （2026-11-04 实测双层结构：group=影片级 name/subName/year/releaseType/
// categoryId/categoryName/imdbId/doubanId/conver[封面]/tags + torrent=
// 版本级 codec/resolution/container/processing/source/remasterTitle/
// scene/size/seeders/freeTorrent/mediainfos[数组]/fileName/description）。
//
// §59.466 附: 海豚（DIC·音乐版 Gazelle）字段集扩展——音乐版响应多出
// group.musicInfo[7 角色数组]/wikiImage/wikiBody/catalogueNumber/
// recordLabel + torrent.media/format/encoding/remaster 族/hasLog/
// logScore/logCount/logChecksum/hasCue/scene/fileList/filePath。
// 两版字段经 json decode 天然兼容（缺字段=零值）；音乐特化填充由
// musicInfo 在场门控（电影版无此 key——海豹零影响）。
func parseGazelleTorrentDetail(body []byte) (*model.TorrentDetail, error) {
	var result struct {
		Status   string `json:"status"`
		Response struct {
			Group struct {
				ID          int64    `json:"id"`
				Name        string   `json:"name"`
				SubName     string   `json:"subName"`
				Year        int      `json:"year"`
				ReleaseType int      `json:"releaseType"`
				CategoryID  int      `json:"categoryId"`
				CategoryNm  string   `json:"categoryName"`
				ImdbID      string   `json:"imdbId"`
				DoubanID    string   `json:"doubanId"`
				Conver      string   `json:"conver"`
				WikiImage   string   `json:"wikiImage"`
				WikiBody    string   `json:"wikiBody"`
				CatalogueNo string   `json:"catalogueNumber"`
				RecordLbl   string   `json:"recordLabel"`
				Tags        []string `json:"tags"`
				Desc        string   `json:"description"`
				// musicInfo 音乐版专有（7 角色数组——在场即音乐种判定门）
				MusicInfo *struct {
					Artists   []gazelleArtist `json:"artists"`
					With      []gazelleArtist `json:"with"`
					Composers []gazelleArtist `json:"composers"`
					Conductor []gazelleArtist `json:"conductor"`
					DJ        []gazelleArtist `json:"dj"`
					RemixedBy []gazelleArtist `json:"remixedBy"`
					Producer  []gazelleArtist `json:"producer"`
				} `json:"musicInfo"`
			} `json:"group"`
			Torrent struct {
				InfoHash    string   `json:"infoHash"`
				Size        int64    `json:"size"`
				Seeders     int      `json:"seeders"`
				Leechers    int      `json:"leechers"`
				Snatched    int      `json:"snatched"`
				Codec       string   `json:"codec"`
				Resolution  string   `json:"resolution"`
				Container   string   `json:"container"`
				Processing  string   `json:"processing"`
				Source      string   `json:"source"`
				Remastered  bool     `json:"remastered"`
				RemasterYr  int      `json:"remasterYear"`
				RemasterTtl string   `json:"remasterTitle"`
				RemasterLbl string   `json:"remasterRecordLabel"`
				RemasterCat string   `json:"remasterCatalogueNumber"`
				Media       string   `json:"media"`
				Format      string   `json:"format"`
				Encoding    string   `json:"encoding"`
				HasLog      bool     `json:"hasLog"`
				LogScore    int      `json:"logScore"`
				LogCount    int      `json:"logCount"`
				LogChecksum int      `json:"logChecksum"`
				HasCue      bool     `json:"hasCue"`
				Scene       bool     `json:"scene"`
				FileList    string   `json:"fileList"`
				FilePath    string   `json:"filePath"`
				Description string   `json:"description"`
				Mediainfos  []string `json:"mediainfos"`
				FileName    string   `json:"fileName"`
				FreeTorrent bool     `json:"freeTorrent"`
			} `json:"torrent"`
		} `json:"response"`
	}
	if err := json.NewDecoder(bytes.NewReader(body)).Decode(&result); err != nil {
		return nil, parseError("failed to parse API response", err)
	}
	if result.Status != "success" {
		return nil, parseError("API 返回状态: "+result.Status, nil)
	}

	g := result.Response.Group
	t := result.Response.Torrent

	// Title：音乐种用 filePath（站方标准文件夹形态"嵐 - BRAVE (2019) [CD]
	// [FLAC]"——最贴近种子名语义）；电影版保持组名。
	// group.name/filePath 均可能 HTML 转义（中文 &#…; 形态——tid=12603 实证）。
	title := html.UnescapeString(g.Name)
	if g.MusicInfo != nil && t.FilePath != "" {
		title = html.UnescapeString(t.FilePath)
	}
	detail := &model.TorrentDetail{
		// Gazelle 双层：Title=组名（影片名）——种子名在 fileName（不重组）
		Title:        title,
		Subtitle:     g.SubName,
		Size:         t.Size,
		InfoHash:     strings.ToLower(t.InfoHash),
		Codec:        t.Codec,
		Resolution:   t.Resolution,
		Source:       t.Source,
		ReleaseGroup: t.Processing, // processing 非制作组——版本处理（Encode/Remux/碟规格），暂放此槽供发布反查
		Description:  t.Description,
		Tags:         g.Tags,
		PosterURL:    firstNonEmpty(g.WikiImage, g.Conver),
		// §59.485: 组 ID 透出（海豚 torrentgroup 补采锚）
		GroupID:  fmt.Sprintf("%d", g.ID),
		IMDbID:   g.ImdbID,
		DoubanID: g.DoubanID,
	}
	if g.Year > 0 && g.MusicInfo == nil {
		// 年份拼副标：电影版行为保持（音乐版年份在 MusicMeta.Year——副标留给 remasterTitle）
		detail.Subtitle = fmt.Sprintf("%s (%d)", detail.Subtitle, g.Year)
	}
	// mediainfos 数组（多文件逐条）→ 取首条（单文件种子常态）
	if len(t.Mediainfos) > 0 {
		detail.MediaInfo = t.Mediainfos[0]
	}
	if t.Description != "" {
		detail.Screenshots = extractScreenshotsFromBBCode(t.Description)
	}

	// §59.466 附: 音乐种结构化元数据（musicInfo 在场=音乐版响应——电影版无此 key）
	if g.MusicInfo != nil {
		mm := &model.MusicMeta{
			Album:     html.UnescapeString(g.Name),
			Media:     t.Media,
			Format:    t.Format,
			LogScore:  t.LogScore,
			HasLog:    t.HasLog,
			HasCue:    t.HasCue,
			ShareRule: "", // API 盲区："未允禁转"是 HTML 标记——发布侧另查
			Origin:    "", // API 盲区：DIC"原创"概念无 API 字段
		}
		// 艺术家：主 artists + 客座 with（Gazelle 7 角色制——主/客座为
		// 标题消费位，其余角色作曲/指挥/DJ 等留 wikiBody 查）
		var names []string
		for _, a := range g.MusicInfo.Artists {
			if a.Name != "" {
				names = append(names, html.UnescapeString(a.Name))
			}
		}
		for _, a := range g.MusicInfo.With {
			if a.Name != "" {
				names = append(names, html.UnescapeString(a.Name))
			}
		}
		mm.Artist = strings.Join(names, " / ")
		// 发行类型枚举（RED wiki 权威）
		mm.ReleaseType = gazelleReleaseTypes[g.ReleaseType]
		// 年份：版本级 remasterYear 优先（重制版场景）fallback 组级
		if t.RemasterYr > 0 {
			mm.Year = fmt.Sprintf("%d", t.RemasterYr)
		} else if g.Year > 0 {
			mm.Year = fmt.Sprintf("%d", g.Year)
		}
		// 重制标题→副标槽（"2011 Remaster" 形态——常空）
		if t.RemasterTtl != "" {
			detail.Subtitle = t.RemasterTtl
		}
		// fileList→TrackList（音频过滤）+整分轨推断（>1=分轨/==1=整轨）
		if tl, n := parseGazelleFileList(t.FileList); n > 0 {
			mm.TrackList = tl
			if n > 1 {
				mm.AudioMode = "分轨"
			} else {
				mm.AudioMode = "整轨"
			}
		}
		// 组描述（wikiBody HTML）→Description 兜底（版本级描述常空）
		if detail.Description == "" && g.WikiBody != "" {
			detail.Description = html.UnescapeString(g.WikiBody)
		}
		if mm.Artist != "" || mm.Album != "" || mm.Format != "" {
			detail.Music = mm
		}
	}
	return detail, nil
}

// gazelleArtist musicInfo 角色数组项。
type gazelleArtist struct {
	ID   int    `json:"id"`
	Name string `json:"name"`
}

// gazelleReleaseTypes Gazelle releaseType 枚举（RED wiki 权威·音乐版通用）。
var gazelleReleaseTypes = map[int]string{
	1: "Album", 3: "Soundtrack", 5: "EP", 6: "Anthology", 7: "Compilation",
	9: "Single", 11: "Live album", 13: "Remix", 14: "Bootleg", 15: "Interview",
	16: "Mixtape", 17: "Demo", 18: "Concert Recording", 19: "DJ Mix", 21: "Unknown",
}

// gazelleAudioExts 音频文件后缀（TrackList 过滤+整分轨推断依据）。
var gazelleAudioExts = map[string]bool{
	"flac": true, "mp3": true, "wav": true, "ape": true, "dff": true, "dsf": true,
	"aiff": true, "alac": true, "ogg": true, "m4a": true, "wv": true, "tak": true,
	"tta": true, "wma": true, "opus": true,
}

// parseGazelleFileList fileList 清洗："名{{{字节}}}|||名{{{字节}}}…" →
// 音频文件名列表（剥 {{{}}}·过滤音频后缀·换行 join）+音频文件计数。
func parseGazelleFileList(fileList string) (string, int) {
	if fileList == "" {
		return "", 0
	}
	var tracks []string
	for _, seg := range strings.Split(fileList, "|||") {
		// 剥 {{{size}}} 尾
		if i := strings.LastIndex(seg, "{{{"); i >= 0 {
			seg = seg[:i]
		}
		seg = html.UnescapeString(strings.TrimSpace(seg))
		if seg == "" {
			continue
		}
		ext := ""
		if i := strings.LastIndex(seg, "."); i >= 0 {
			ext = strings.ToLower(seg[i+1:])
		}
		if gazelleAudioExts[ext] {
			tracks = append(tracks, seg)
		}
	}
	return strings.Join(tracks, "\n"), len(tracks)
}

func (a *GazelleAdapter) DetectDiscount(ctx context.Context, config *model.SiteConfig, torrentID string) (*model.DiscountResult, error) {
	baseURL := resolveBaseURL(config)
	u := baseURL + "/torrents.php?torrentid=" + torrentID

	req, err := http.NewRequestWithContext(ctx, "GET", u, nil)
	if err != nil {
		return nil, networkError("构造请求失败", err)
	}
	setCommonHeaders(req, config.Cookie)

	resp, err := a.doer.Client.Do(req)
	if err != nil {
		return nil, networkError("请求优惠信息失败", err)
	}
	defer func() { drainBody(resp) }()

	body, err := readBody(resp)
	if err != nil {
		return nil, err
	}
	html := strings.ToLower(string(body))

	if strings.Contains(html, "freeleech") || strings.Contains(html, "free") {
		if strings.Contains(html, "double upload") || strings.Contains(html, "2x") {
			return &model.DiscountResult{Level: model.Discount2xFree, Multiplier: 2.0}, nil
		}
		return &model.DiscountResult{Level: model.DiscountFree}, nil
	}
	if strings.Contains(html, "double upload") || strings.Contains(html, "2x upload") {
		return &model.DiscountResult{Level: model.Discount2xUp, Multiplier: 2.0}, nil
	}
	if strings.Contains(html, "50%") || strings.Contains(html, "half download") {
		return &model.DiscountResult{Level: model.DiscountPercent50}, nil
	}

	return &model.DiscountResult{Level: model.DiscountNone}, nil
}

func (a *GazelleAdapter) DetectHR(ctx context.Context, config *model.SiteConfig, torrentID string) (*model.HRResult, error) {
	baseURL := resolveBaseURL(config)
	u := baseURL + "/torrents.php?torrentid=" + torrentID

	req, err := http.NewRequestWithContext(ctx, "GET", u, nil)
	if err != nil {
		return nil, networkError("构造请求失败", err)
	}
	setCommonHeaders(req, config.Cookie)

	resp, err := a.doer.Client.Do(req)
	if err != nil {
		return nil, networkError("请求HR信息失败", err)
	}
	defer func() { drainBody(resp) }()

	body, err := readBody(resp)
	if err != nil {
		return nil, err
	}
	html := strings.ToLower(string(body))

	hasHR := detectHRFromHTML(html) ||
		strings.Contains(html, "must seed")

	result := &model.HRResult{HasHR: hasHR}
	if hasHR {
		result.SeedTimeH = config.HR.SeedTimeH()
	}
	return result, nil
}

func (a *GazelleAdapter) DetectHRAndDiscount(ctx context.Context, config *model.SiteConfig, torrentID string) (*model.HRResult, *model.DiscountResult, error) {
	baseURL := resolveBaseURL(config)
	u := baseURL + "/torrents.php?torrentid=" + torrentID

	req, err := http.NewRequestWithContext(ctx, "GET", u, nil)
	if err != nil {
		return nil, nil, networkError("构造请求失败", err)
	}
	setCommonHeaders(req, config.Cookie)

	resp, err := a.doer.Client.Do(req)
	if err != nil {
		return nil, nil, networkError("请求种子页面失败", err)
	}
	defer func() { drainBody(resp) }()

	body, err := readBody(resp)
	if err != nil {
		return nil, nil, err
	}
	html := strings.ToLower(string(body))

	hrResult := &model.HRResult{HasHR: detectHRFromHTML(html) ||
		strings.Contains(html, "must seed")}
	if hrResult.HasHR {
		hrResult.SeedTimeH = config.HR.SeedTimeH()
	}

	var discResult *model.DiscountResult
	if strings.Contains(html, "freeleech") || strings.Contains(html, "free") {
		if strings.Contains(html, "double upload") || strings.Contains(html, "2x") {
			discResult = &model.DiscountResult{Level: model.Discount2xFree, Multiplier: 2.0}
		} else {
			discResult = &model.DiscountResult{Level: model.DiscountFree}
		}
	} else if strings.Contains(html, "double upload") || strings.Contains(html, "2x upload") {
		discResult = &model.DiscountResult{Level: model.Discount2xUp, Multiplier: 2.0}
	} else if strings.Contains(html, "50%") || strings.Contains(html, "half download") {
		discResult = &model.DiscountResult{Level: model.DiscountPercent50}
	} else {
		discResult = &model.DiscountResult{Level: model.DiscountNone}
	}

	return hrResult, discResult, nil
}

func (a *GazelleAdapter) GetBatchSLData(ctx context.Context, config *model.SiteConfig, torrentIDs []string) (map[string]*model.SLData, error) {
	result := make(map[string]*model.SLData, len(torrentIDs))
	for _, id := range torrentIDs {
		sl, err := a.GetPreciseSLData(ctx, config, id)
		if err != nil {
			a.logger.Warn("failed to get SL data", zap.String("torrentID", id), zap.Error(err))
			continue
		}
		result[id] = sl
	}
	return result, nil
}

func (a *GazelleAdapter) GetPreciseSLData(ctx context.Context, config *model.SiteConfig, torrentID string) (*model.SLData, error) {
	// §59.466 附: 对齐 detail 分流——ajax.php 认 cookie 恒走 API
	// （slViaWeb HTML 弱解析已删——海豚无 key 场景同样 API 可达）。
	return a.slViaAPI(ctx, config, torrentID)
}

func (a *GazelleAdapter) slViaAPI(ctx context.Context, config *model.SiteConfig, torrentID string) (*model.SLData, error) {
	baseURL := resolveBaseURL(config)
	req, err := http.NewRequestWithContext(ctx, "GET", baseURL+"/ajax.php?action=torrent&id="+torrentID, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", config.APIKey)
	setCommonHeaders(req, config.Cookie)

	resp, err := a.doer.Client.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { drainBody(resp) }()

	body, err := readBody(resp)
	if err != nil {
		return nil, err
	}
	var result struct {
		Response struct {
			Torrent struct {
				Seeders  int `json:"seeders"`
				Leechers int `json:"leechers"`
			} `json:"torrent"`
		} `json:"response"`
	}
	if err := json.NewDecoder(bytes.NewReader(body)).Decode(&result); err != nil {
		return nil, parseError("解析响应失败", err)
	}
	return &model.SLData{Seeders: result.Response.Torrent.Seeders, Leechers: result.Response.Torrent.Leechers}, nil
}

func (a *GazelleAdapter) UploadTorrent(ctx context.Context, config *model.SiteConfig, req *model.PublishRequest) (*model.PublishResponse, error) {
	if len(req.TorrentData) == 0 {
		return nil, &model.AppError{Code: 40001, Message: "种子文件数据为空"}
	}

	baseURL := resolveBaseURL(config)
	// §59.462: GPW 发布走 api.php?action=upload（API 通道——黄金规则
	// "须通过 API"+API Key 认证免 auth 字段）。Web upload.php 保留为
	// API Key 缺失时的 cookie 降级（旧实现字段名已重写，此路径暂弃——
	// GPW 配置要求 API Key）。
	if config.APIKey == "" {
		return nil, authError("海豹发布需要 API Key（站点设置 → API 区块获取）", nil)
	}
	uploadURL := baseURL + "/api.php?api_key=" + url.QueryEscape(config.APIKey) + "&action=upload"

	// 2a 查组：ExtraFields[gpw_groupid] 命中 → 挂组；miss → 建组
	groupID := req.ExtraFields["gpw_groupid"]

	var buf bytes.Buffer
	writer := multipart.NewWriter(&buf)
	fw := newFieldWriter(writer)

	fileWriter, err := writer.CreateFormFile("file_input", "upload.torrent")
	if err != nil {
		return nil, uploadError("创建表单文件字段失败", err)
	}
	if _, err := fileWriter.Write(req.TorrentData); err != nil {
		return nil, networkError("写入种子数据失败", err)
	}

	// ===== 2b-1 影片层（isNewGroup 时必填）=====
	if groupID == "" {
		// name=影片名（英文优先）/subname=中文/year/releasetype/tags/imdb
		fw.writeField("name", firstNonEmpty(req.ExtraFields["gpw_name"], req.Title))
		fw.writeField("subname", req.ExtraFields["gpw_subname"])
		fw.writeField("year", req.ExtraFields["gpw_year"])
		fw.writeField("releasetype", firstNonEmpty(req.ExtraFields["gpw_releasetype"], "1")) // 默认长片
		if tags := req.ExtraFields["gpw_tags"]; tags != "" {
			fw.writeField("tags", tags)
		}
		fw.writeField("imdb", firstNonEmpty(req.IMDbLink, req.ExtraFields["gpw_imdb"]))
		// image=封面（白名单域 URL——executor Rehost 转投后）
		if img := req.ExtraFields["gpw_image"]; img != "" {
			fw.writeField("image", img)
		}
		// desc=组描述（PTGen 影片简介）
		if d := req.ExtraFields["gpw_desc"]; d != "" {
			fw.writeField("desc", d)
		}

		// ===== 2c 剧组四件套（平行数组——至少 1 导演）=====
		for _, art := range req.ExtraArtists {
			fw.writeField("artists[]", art.Name)
			fw.writeField("importance[]", art.Role)
			fw.writeField("artist_ids[]", art.ID)
			fw.writeField("artists_sub[]", art.SubName)
		}
	} else {
		fw.writeField("groupid", groupID)
	}

	// ===== 2b-2 版本层（表单裸名——§59.462 源码论证）=====
	// source/codec/resolution/container/processing：经 executor 翻译层
	// 填入 FormFields（标准键→GPW 字符串值）
	if v := req.FormFields["source"]; v != "" {
		fw.writeField("source", v)
	}
	if v := req.FormFields["codec"]; v != "" {
		fw.writeField("codec", v)
	}
	if v := req.FormFields["resolution"]; v != "" {
		fw.writeField("resolution", v)
	}
	// container §59.704 刀A（方案 B·站方必填字段 '1'——三级推导兜底）：
	// ①FormFields 直读（未来 form_config 配 container 域——当前无该域）
	// ②MI General Format 硬映射（Matroska→MKV 等——单文件种常态）
	// ③processing 语义兜底（原盘→ISO·Remux/Encode→MKV——BDInfo 报告
	//   形态 MI 空/解析 miss 的兜底；ISO=原盘镜像发布主流形态）
	// ④Other（GPW $Containers 合法值——必填字段保底不猜）
	if v := gazelleContainerOf(req.FormFields["container"], req.MediaInfo, req.FormFields["processing"]); v != "" {
		fw.writeField("container", v)
	}
	if v := req.FormFields["processing"]; v != "" {
		fw.writeField("processing", v)
	}
	// processing_other（碟规格——原盘时 processing=Untouched+规格双投）
	if v := req.FormFields["processing_other"]; v != "" {
		fw.writeField("processing_other", v)
	}

	// release_desc（种子描述——必填）
	if req.Description != "" {
		fw.writeField("release_desc", req.Description)
	}

	// mediainfo[]（数组——单文件种子一条）
	if req.MediaInfo != "" {
		fw.writeField("mediainfo[]", req.MediaInfo)
	}

	// subtitle_type（1=混合/2=硬字/3=无字——必填 radio）
	fw.writeField("subtitle_type", firstNonEmpty(req.ExtraFields["gpw_subtitle_type"], "3"))

	// subtitles[]（语言码数组——chinese_simplified 等）
	for _, sub := range req.SubtitleLangs {
		if sub != "" {
			fw.writeField("subtitles[]", sub)
		}
	}

	// remaster_title（版本标签英文键——EditionInfo 映射后）
	if v := req.ExtraFields["gpw_remaster_title"]; v != "" {
		fw.writeField("remaster_title", v)
	}

	// ===== 特性 checkbox 族（§59.462——mergeAdvanceFeature 服务端合并）=====
	for _, cb := range []string{"10_bit", "hdr10", "hdr10plus", "dolby_vision", "dolby_atmos", "dts_x", "chinese_dubbed", "special_effects_subtitles"} {
		if req.ExtraFields["gpw_"+cb] == "1" {
			fw.writeField(cb, "1")
		}
	}

	// anonymous（匿名发布——checkbox on/off）
	if req.Anonymous {
		fw.writeField("anonymous", "1")
	}

	if err := fw.hasError(); err != nil {
		return nil, fmt.Errorf("write form field: %w", err)
	}
	if err := writer.Close(); err != nil {
		return nil, networkError("关闭 multipart writer 失败", err)
	}

	httpReq, err := http.NewRequestWithContext(ctx, "POST", uploadURL, &buf)
	if err != nil {
		return nil, networkError("构造请求失败", err)
	}
	httpReq.Header.Set("Content-Type", writer.FormDataContentType())
	httpReq.Header.Set("Accept", "application/json")
	setCommonHeaders(httpReq, "") // API 通道——免 cookie（api_key 认证）

	resp, err := a.doer.Client.Do(httpReq)
	if err != nil {
		return nil, uploadError("上传请求失败", err)
	}
	defer func() { drainBody(resp) }()

	body, err := readBody(resp)
	if err != nil {
		return nil, err
	}

	// 响应 JSON：{"status":200,"response":{"torrent_id":N}} 或错误
	// §59.703: GazellePW API 错误响应=HTML 页面+JSON 尾巴〔json_error() 前
	// 已有页面输出〕——JSON 解码需容错：搜 '{"status"' 精确定位 JSON 起点。
	// 〔v1 教训：搜第一个 '{' 命中 CSS/JS 的 { }——"invalid character 'b'"。
	// v2：搜 GazellePW JSON 特征串 '{"status"'——跳过全部 HTML/CSS/JS。〕
	jsonMarker := []byte(`{"status"`)
	jsonStart := bytes.Index(body, jsonMarker)
	if jsonStart < 0 {
		return nil, parseError("上传响应无 JSON〔纯 HTML "+string(body[:min(200, len(body))])+"〕", nil)
	}
	var result struct {
		Status   interface{} `json:"status"`
		Error    string      `json:"error"`
		Message  string      `json:"message"`
		Response interface{} `json:"response"` // §59.703: 错误=[] / 成功={"torrent_id":N}
	}
	if err := json.NewDecoder(bytes.NewReader(body[jsonStart:])).Decode(&result); err != nil {
		return nil, parseError("解析上传响应失败: "+string(body[jsonStart:jsonStart+min(200, len(body)-jsonStart)]), err)
	}
	// torrent_id 提取〔成功时 response 是对象〕
	var torrentID string
	if respMap, ok := result.Response.(map[string]interface{}); ok {
		if v, ok := respMap["torrent_id"]; ok {
			torrentID = toStr(v)
		}
	}
	if fmt.Sprintf("%v", result.Status) == "200" {
		tid := torrentID
		return &model.PublishResponse{
			Success:    true,
			TorrentID:  tid,
			DetailURL:  baseURL + "/torrents.php?torrentid=" + tid,
			TargetSite: config.Domain,
		}, nil
	}
	errMsg := firstNonEmpty(result.Error, result.Message, fmt.Sprintf("HTTP %d", resp.StatusCode))
	return nil, &model.AppError{Code: 15001, Message: errMsg}
}

// firstNonEmpty 首个非空串。
func firstNonEmpty(ss ...string) string {
	for _, s := range ss {
		if s != "" {
			return s
		}
	}
	return ""
}

// gazelleContainerOf §59.704 刀A: GPW container 值推导（站方必填字段——
// const.php $Containers = ['AVI','MPG','MP4','MKV','VOB IFO','ISO','m2ts',
// 'Other']）。三级：FormFields 直读 → MI General Format 硬映射 →
// processing 语义兜底。空串=不投（FormFields 空且 MI/processing 均不可
// 判——理论上 processing 必填兜底后不达；防御留空）。
func gazelleContainerOf(formValue, mediaInfo, processing string) string {
	if formValue != "" {
		return formValue
	}
	if v := gazelleContainerFromMI(mediaInfo); v != "" {
		return v
	}
	// processing 语义兜底：原盘族（Untouched/DIY）→ ISO（BDMV 镜像发布
	// 主流形态）；Remux/Encode/其它 → MKV（Remux 全量+Encode 绝对主流）。
	if processing == "Untouched" || processing == "DIY" {
		return "ISO"
	}
	if processing != "" && processing != "---" {
		return "MKV"
	}
	return "Other"
}

// gazelleContainerFromMI MI General 段 Format 行 → GPW container 值
// （MI 文本第一个 "Format" 行即 General 段容器格式——MediaInfo 输出
// 惯例段序 General 在首）。大小写不敏感词形匹配（"MPEG-4"/"MPEG4"
// 变体、BDAV/m2ts 直名）。
func gazelleContainerFromMI(mi string) string {
	if mi == "" {
		return ""
	}
	format := ""
	for _, line := range strings.Split(mi, "\n") {
		// MediaInfo 行形态 "Format : Matroska"（全角冒号兼容）
		l := strings.TrimSpace(line)
		lower := strings.ToLower(l)
		if strings.HasPrefix(lower, "format") {
			// 剥 "Format" 键与冒号
			rest := strings.TrimSpace(strings.TrimPrefix(lower, "format"))
			rest = strings.TrimPrefix(rest, ":")
			rest = strings.TrimPrefix(rest, "：")
			format = strings.TrimSpace(rest)
			break // 首个 Format 行=General 容器格式
		}
	}
	if format == "" {
		return ""
	}
	switch {
	case strings.Contains(format, "matroska"), strings.Contains(format, "mkv"):
		return "MKV"
	case strings.Contains(format, "mpeg-4"), strings.Contains(format, "mpeg4"), strings.Contains(format, "mp4"):
		return "MP4"
	case strings.Contains(format, "bdav"), strings.Contains(format, "m2ts"), strings.Contains(format, "mpeg-ts"), strings.Contains(format, "mpegts"), strings.Contains(format, "ts"):
		// TS 族归 m2ts（GPW 值集无独立 TS 项——BDAV/m2ts 最近语义）
		return "m2ts"
	case strings.Contains(format, "avi"):
		return "AVI"
	case strings.Contains(format, "mpeg-ps"), strings.Contains(format, "mpegps"), strings.Contains(format, "mpg"), strings.Contains(format, "mpeg video"):
		return "MPG"
	default:
		return ""
	}
}

// SearchTorrents §59.462: browse AJAX 搜索（sections/ajax/browse.php——
// 黄金规则"须通过 API"禁页面抓取，GenericAdapter 的 HTML 解析违规）。
// 响应按组聚合（一组一条+torrents 数组）——展平为种子级结果（组内每颗
// 一条，tid=种子 id）。searchstr 全文（组名/imdb/年份联合索引）。
func (a *GazelleAdapter) SearchTorrents(ctx context.Context, config *model.SiteConfig, keyword string, _ *model.SearchOptions) ([]*model.SeedingSearchResult, error) {
	baseURL := resolveBaseURL(config)
	u := baseURL + "/ajax.php?action=browse&searchstr=" + url.QueryEscape(keyword)

	req, err := http.NewRequestWithContext(ctx, "GET", u, nil)
	if err != nil {
		return nil, err
	}
	setCommonHeaders(req, config.Cookie)

	resp, err := a.doer.Client.Do(req)
	if err != nil {
		return nil, searchError("搜索请求失败", err)
	}
	defer func() { drainBody(resp) }()
	body, readErr := readBody(resp)
	if readErr != nil {
		return nil, readErr
	}

	var result struct {
		Status   string `json:"status"`
		Response struct {
			Results []struct {
				GroupID   int    `json:"groupId"`
				GroupName string `json:"groupName"`
				GroupYear int    `json:"groupYear"`
				Torrents  []struct {
					TorrentID interface{} `json:"torrentId"`
					Size      interface{} `json:"size"`
					Seeders   int         `json:"seeders"`
					Leechers  int         `json:"leechers"`
				} `json:"torrents"`
			} `json:"results"`
		} `json:"response"`
	}
	if err := json.NewDecoder(bytes.NewReader(body)).Decode(&result); err != nil {
		return nil, parseError("解析搜索结果失败", err)
	}
	if result.Status != "success" {
		return nil, parseError("搜索 API 状态: "+result.Status, nil)
	}

	var all []*model.SeedingSearchResult
	for _, g := range result.Response.Results {
		for _, t := range g.Torrents {
			all = append(all, &model.SeedingSearchResult{
				TorrentID: toStr(t.TorrentID),
				Title:     fmt.Sprintf("%s (%d)", g.GroupName, g.GroupYear),
				Size:      looseInt64(t.Size),
				Seeders:   t.Seeders,
				Leechers:  t.Leechers,
			})
		}
	}
	return all, nil
}

// toStr interface{} → string（browse 响应 id 形态容错——数字或字符串）。
func toStr(v interface{}) string {
	switch x := v.(type) {
	case string:
		return x
	case float64:
		return strconv.FormatInt(int64(x), 10)
	case int:
		return strconv.Itoa(x)
	case int64:
		return strconv.FormatInt(x, 10)
	}
	return ""
}

func (a *GazelleAdapter) GetTorrentInfoHash(ctx context.Context, config *model.SiteConfig, torrentID string) (string, error) {
	detail, err := a.GetTorrentDetail(ctx, config, torrentID)
	if err != nil {
		return "", err
	}
	if detail.InfoHash == "" {
		return "", notFoundError("未找到 info_hash")
	}
	return detail.InfoHash, nil
}

func (a *GazelleAdapter) VerifyExists(ctx context.Context, config *model.SiteConfig, torrentID string) (bool, error) {
	results, err := a.SearchTorrents(ctx, config, torrentID, nil)
	if err != nil {
		return false, fmt.Errorf("search for verify exists %q: %w", torrentID, err)
	}
	for _, r := range results {
		if r.TorrentID == torrentID {
			return true, nil
		}
	}
	return false, nil
}

func (a *GazelleAdapter) FetchUserStats(ctx context.Context, config *model.SiteConfig) (*model.UserStatsResult, error) {
	var stats *model.UserStatsResult
	var err error
	if config.APIKey != "" {
		stats, err = a.fetchUserStatsAPI(ctx, config)
	} else {
		stats, err = a.fetchUserStatsCookie(ctx, config)
	}
	if err != nil {
		return nil, err
	}
	if stats.BonusPoints == 0 {
		a.fetchFromUserPHP(ctx, config, stats)
	}
	a.fetchSeedingFromCommunityStats(ctx, config, stats)
	if stats.SeedingSize == 0 {
		a.fetchSeedingSizeFromBPRates(ctx, config, stats)
	}
	if config.AuthKey == "" || config.RSSKey == "" {
		a.scrapeGazelleAuthKeys(ctx, config, stats)
	}
	return stats, nil
}

func (a *GazelleAdapter) fetchUserStatsAPI(ctx context.Context, config *model.SiteConfig) (*model.UserStatsResult, error) {
	baseURL := resolveBaseURL(config)
	req, err := http.NewRequestWithContext(ctx, "GET", baseURL+"/ajax.php?action=index", nil)
	if err != nil {
		return nil, fmt.Errorf("构造请求失败: %w", err)
	}
	req.Header.Set("Authorization", config.APIKey)
	setCommonHeaders(req, config.Cookie)

	resp, err := a.doer.Client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("请求失败: %w", err)
	}
	defer func() { drainBody(resp) }()

	body, err := readBody(resp)
	if err != nil {
		return nil, err
	}
	return parseGazelleStatsAPI(body)
}

func (a *GazelleAdapter) fetchUserStatsCookie(ctx context.Context, config *model.SiteConfig) (*model.UserStatsResult, error) {
	baseURL := resolveBaseURL(config)
	req, err := http.NewRequestWithContext(ctx, "GET", baseURL+"/ajax.php?action=index", nil)
	if err != nil {
		return nil, fmt.Errorf("构造请求失败: %w", err)
	}
	setCommonHeaders(req, config.Cookie)

	resp, err := a.doer.Client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("请求失败: %w", err)
	}
	defer func() { drainBody(resp) }()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}

	body, err := readBody(resp)
	if err != nil {
		return nil, err
	}
	return parseGazelleStatsAPI(body)
}

func parseGazelleStatsAPI(body []byte) (*model.UserStatsResult, error) {
	var result struct {
		Status   string `json:"status"`
		Response struct {
			Username  string `json:"username"`
			ID        int64  `json:"id"`
			Userstats struct {
				Uploaded     interface{} `json:"uploaded"`
				Downloaded   interface{} `json:"downloaded"`
				Ratio        float64     `json:"ratio"`
				Class        string      `json:"class"`
				BonusPoints  interface{} `json:"bonusPoints"`
				SeedingCount int         `json:"seedingCount"`
				SeedingSize  interface{} `json:"seedingSize"`
			} `json:"userstats"`
		} `json:"response"`
	}
	if err := json.NewDecoder(bytes.NewReader(body)).Decode(&result); err != nil {
		return nil, fmt.Errorf("解析响应失败: %w", err)
	}
	if result.Status != "success" {
		return nil, fmt.Errorf("API 返回状态: %s", result.Status)
	}

	stats := &model.UserStatsResult{
		Username:  result.Response.Username,
		UserClass: result.Response.Userstats.Class,
		Ratio:     result.Response.Userstats.Ratio,
	}

	stats.UploadBytes = looseInt64(result.Response.Userstats.Uploaded)
	stats.DownloadBytes = looseInt64(result.Response.Userstats.Downloaded)

	if bp := looseInt64(result.Response.Userstats.BonusPoints); bp > 0 {
		stats.BonusPoints = float64(bp)
	}
	if sc := result.Response.Userstats.SeedingCount; sc > 0 {
		stats.SeedingCount = sc
	}
	if ss := looseInt64(result.Response.Userstats.SeedingSize); ss > 0 {
		stats.SeedingSize = ss
	}

	return stats, nil
}

// looseInt64 §59.552: 宽松契约整数提取（float64/int64/json.Number/string
// 去逗号后 ParseInt/ParseFloat·失败返回 0）——Gazelle JSON 数值多形态适配。
// 原名 toInt64 与 fingerprint 窄契约版同名异义——改名隔离（P1-04 定案）。
func looseInt64(v interface{}) int64 {
	switch val := v.(type) {
	case float64:
		return int64(val)
	case int64:
		return val
	case json.Number:
		if i, err := val.Int64(); err == nil {
			return i
		}
		if f, err := val.Float64(); err == nil {
			return int64(f)
		}
	case string:
		cleaned := strings.ReplaceAll(val, ",", "")
		if i, err := strconv.ParseInt(cleaned, 10, 64); err == nil {
			return i
		}
		if f, err := strconv.ParseFloat(cleaned, 64); err == nil {
			return int64(f)
		}
	}
	return 0
}

func (a *GazelleAdapter) fetchFromUserPHP(ctx context.Context, config *model.SiteConfig, stats *model.UserStatsResult) {
	baseURL := resolveBaseURL(config)
	req, err := http.NewRequestWithContext(ctx, "GET", baseURL+"/user.php", nil)
	if err != nil {
		return
	}
	setCommonHeaders(req, config.Cookie)

	resp, err := a.doer.Client.Do(req)
	if err != nil {
		return
	}
	defer func() { drainBody(resp) }()

	if resp.StatusCode != http.StatusOK {
		return
	}

	body, err := readBody(resp)
	if err != nil {
		return
	}

	html := string(body)
	if stats.BonusPoints == 0 {
		if m := reGazelleUserBonus.FindStringSubmatch(html); len(m) > 1 {
			bonusStr := strings.ReplaceAll(m[1], ",", "")
			if v, err := strconv.ParseFloat(bonusStr, 64); err == nil {
				stats.BonusPoints = v
			}
		}
	}
	if stats.SeedingCount == 0 {
		if m := reGazelleSeedingNum.FindStringSubmatch(html); len(m) > 1 {
			if n, err := strconv.Atoi(m[1]); err == nil {
				stats.SeedingCount = n
			}
		}
	}
}

func (a *GazelleAdapter) fetchSeedingFromCommunityStats(ctx context.Context, config *model.SiteConfig, stats *model.UserStatsResult) {
	userID := a.getUserID(ctx, config)
	if userID == 0 {
		return
	}
	baseURL := resolveBaseURL(config)
	u := fmt.Sprintf("%s/ajax.php?action=community_stats&userid=%d", baseURL, userID)
	req, err := http.NewRequestWithContext(ctx, "GET", u, nil)
	if err != nil {
		return
	}
	if config.APIKey != "" {
		req.Header.Set("Authorization", config.APIKey)
	}
	setCommonHeaders(req, config.Cookie)

	resp, err := a.doer.Client.Do(req)
	if err != nil {
		return
	}
	defer func() { drainBody(resp) }()

	body, err := readBody(resp)
	if err != nil {
		return
	}

	var result struct {
		Status   string `json:"status"`
		Response struct {
			Seeding interface{} `json:"seeding"`
		} `json:"response"`
	}
	if err := json.NewDecoder(bytes.NewReader(body)).Decode(&result); err != nil {
		return
	}
	if result.Status != "success" {
		return
	}
	if n := looseInt64(result.Response.Seeding); n > 0 {
		stats.SeedingCount = int(n)
	}
}

func (a *GazelleAdapter) getUserID(ctx context.Context, config *model.SiteConfig) int64 {
	baseURL := resolveBaseURL(config)
	req, err := http.NewRequestWithContext(ctx, "GET", baseURL+"/ajax.php?action=index", nil)
	if err != nil {
		return 0
	}
	if config.APIKey != "" {
		req.Header.Set("Authorization", config.APIKey)
	}
	setCommonHeaders(req, config.Cookie)

	resp, err := a.doer.Client.Do(req)
	if err != nil {
		return 0
	}
	defer func() { drainBody(resp) }()

	body, err := readBody(resp)
	if err != nil {
		return 0
	}

	var result struct {
		Response struct {
			ID int64 `json:"id"`
		} `json:"response"`
	}
	if err := json.NewDecoder(bytes.NewReader(body)).Decode(&result); err != nil {
		return 0
	}
	return result.Response.ID
}

var reGazelleBPRatesSize = regexp.MustCompile(`(?is)<thead>.*?大小.*?</thead>.*?<tbody>\s*<tr>\s*<td>\d+</td>\s*<td>([\d.,]+\s*(?:TB|GB|MB|TiB|GiB|MiB))</td>`)

func (a *GazelleAdapter) fetchSeedingSizeFromBPRates(ctx context.Context, config *model.SiteConfig, stats *model.UserStatsResult) {
	baseURL := resolveBaseURL(config)
	req, err := http.NewRequestWithContext(ctx, "GET", baseURL+"/bonus.php?action=bprates", nil)
	if err != nil {
		return
	}
	setCommonHeaders(req, config.Cookie)

	resp, err := a.doer.Client.Do(req)
	if err != nil {
		return
	}
	defer func() { drainBody(resp) }()

	body, err := readBody(resp)
	if err != nil {
		return
	}

	html := string(body)
	if m := reGazelleBPRatesSize.FindStringSubmatch(html); len(m) > 1 {
		if sz := parseSizeString(m[1]); sz > 0 {
			stats.SeedingSize = sz
		}
	}
}

func (a *GazelleAdapter) scrapeGazelleAuthKeys(ctx context.Context, config *model.SiteConfig, stats *model.UserStatsResult) {
	baseURL := resolveBaseURL(config)
	pageURL := baseURL + "/torrents.php?page=1"

	req, err := http.NewRequestWithContext(ctx, "GET", pageURL, nil)
	if err != nil {
		return
	}
	setCommonHeaders(req, config.Cookie)

	resp, err := a.doer.Client.Do(req)
	if err != nil {
		return
	}
	defer func() { drainBody(resp) }()
	if resp.StatusCode != http.StatusOK {
		return
	}

	body, err := readBody(resp)
	if err != nil {
		return
	}

	html := string(body)

	reAuthkey := regexp.MustCompile(`authkey=([a-f0-9]{32})`)
	reTorrentPass := regexp.MustCompile(`torrent_pass=([a-f0-9]{32})`)

	if m := reAuthkey.FindStringSubmatch(html); len(m) >= 2 {
		stats.AuthKey = m[1]
	}
	if m := reTorrentPass.FindStringSubmatch(html); len(m) >= 2 {
		stats.RSSKey = m[1]
	}
}
