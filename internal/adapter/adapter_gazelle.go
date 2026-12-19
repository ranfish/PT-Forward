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
	// §59.70X: GPW 发布走 Web 通道 upload.php（cookie 认证+CSRF auth）。
	// 〔通道决策·2026-12-15：API 通道 api.php?action=upload 实证建组 INSERT
	// 群恒 internal error 且 checkParam 文案不可达（API 入口链 bug·全字段
	// 对照穷尽），Web 通道同字段实测文案可达+站方 Web 建组正常——切换。
	// 查组/查格式 GET 继续走 API key 通道（实测健康）——双通道混用。〕
	// auth token 为会话级长值（与登录 cookie 同生命周期）——每次发布
	// GET 一次（发布低频·成本可接受·正确性优先）。
	if config.Cookie == "" {
		return nil, authError("海豹发布需要 Cookie（站点设置 → Cookie 配置/CookieCloud 同步）", nil)
	}
	authToken, err := a.gpwFetchUploadAuth(ctx, config, baseURL)
	if err != nil {
		return nil, err
	}
	uploadURL := baseURL + "/upload.php"

	// 2a 查组 §59.704 刀B（gpw_groupid 全仓零生产端的空转消除）：
	// IMDb 提取 → movie_info 查组〔GET 只读〕：
	//   ·Dupe=true → 挂组〔groupID 接管——建组八字段全部跳过〕
	//   ·组不存在〔response 键〕→ 建组
	//   ·查询失败/形态异常 → 放行建组〔F5 站方兜底：Upload.php :428-434
	//     建组时服务端自动按 IMDBID 转挂组——查组失败不阻断发布〕
	// 查询用 60s 超时（独立于上传请求 ctx——复用 ctx 取消语义）。
	groupID := req.ExtraFields["gpw_groupid"]
	var groupFill gpwGroupFill
	if groupID == "" {
		if imdb := gpwIMDbIDOf(req); imdb != "" {
			gid, fill, gErr := a.gpwLookupGroup(ctx, config, baseURL, imdb)
			if gErr == nil && gid != "" {
				groupID = gid
			} else if gErr != nil {
				// 查组失败放行建组〔F5 兜底〕——Warn 不阻断（错误无
				// 上抛路径：UploadTorrent 返回 error=发布失败，语义错）
				_ = gErr
			}
			groupFill = fill
		}
	}
	// §59.706: fill 数据注入 ExtraFields〔建组八字段+artists 数据源——
	// fill 优先·PTGen 兜底〕——组已存在〔groupID 在场〕时跳过〔挂组无
	// 建组投递〕。
	// §59.752/V-1906-02: 注入条件与数据源能力对齐——fill 有效性是
	// Title|Poster（上游 :1083〕，原条件只看 Title——「Poster 有值
	// Title 空」的合法 fill 被整体跳过（海报回落 PTGen）。逐字段注入
	// 本就带非空判断——条件放宽三段。
	if groupID == "" && (groupFill.Title != "" || groupFill.Poster != "" || groupFill.ArtistsFill != "") {
		if req.ExtraFields == nil {
			req.ExtraFields = map[string]string{}
		}
		if v := firstNonEmpty(groupFill.Title, req.ExtraFields["gpw_name"]); v != "" {
			req.ExtraFields["gpw_name"] = v
		}
		if v := firstNonEmpty(groupFill.SubTitle, req.ExtraFields["gpw_subname"]); v != "" {
			req.ExtraFields["gpw_subname"] = v
		}
		if v := firstNonEmpty(groupFill.Plot, req.ExtraFields["gpw_desc"]); v != "" {
			req.ExtraFields["gpw_desc"] = v
		}
		if v := firstNonEmpty(groupFill.MainPlot, req.ExtraFields["gpw_maindesc"]); v != "" {
			req.ExtraFields["gpw_maindesc"] = v
		}
		if v := firstNonEmpty(groupFill.Year, req.ExtraFields["gpw_year"]); v != "" {
			req.ExtraFields["gpw_year"] = v
		}
		if groupFill.Poster != "" {
			req.ExtraFields["gpw_image"] = groupFill.Poster
		}
		if groupFill.ArtistsFill != "" {
			req.ExtraFields["gpw_fill_artists"] = groupFill.ArtistsFill
		}
	}

	// 2a-② 查格式去重 §59.704 刀B（P4=a 口径：同格式+同版本标签才拦）：
	// 挂组成功 → torrent API 拉组内全部种子〔GET 只读〕→ 6 字段集合比对
	// 〔Source/Processing/Resolution/Codec/Container/RemasterTitle——
	// 与站方 torrents 表列同源〕→ 命中=AppError 15002 → executor 映射
	// duplicate 终态〔F2：与本地记忆/pieces-hash/check 三处既有去重同族
	// ·List+Skip 双含出清口径〕。API 失败/形态异常 → 放行（漏拦一次
	// 可接受——下颗发布还会查）。
	if groupID != "" {
		if imdb := gpwIMDbIDOf(req); imdb != "" {
			if dup, dErr := a.gpwFormatDuplicate(ctx, config, baseURL, imdb, req); dErr == nil && dup {
				return nil, &model.AppError{Code: 15002, Message: "海豹组内已有同格式同版本种子（source/processing/resolution/codec/container/版本标签组合全同——查格式 API 响应无种子级 ID·无法定位站内 tid）"}
			}
		}
	}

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
		// §59.706: 建组 image 前置门——fill Poster〔查组注入〕或 PTGen
		// 海报〔gpw_image〕双空时本地精准文案〔fill 失败+PTGen 双空
		// 罕见场景〕。〔rehost 已跳过——gpw_image_failed 标记不再产生·
		// 保留兼容一轮。〕
		if pubReq, ok := req.ExtraFields["gpw_image_failed"]; ok && pubReq == "1" {
			return nil, &model.AppError{Code: 15001, Message: "海豹建组海报转存失败（原链接不在站方图床白名单·建组 image 必填）——请检查图床服务可用性后重试"}
		}
		if req.ExtraFields["gpw_image"] == "" {
			return nil, &model.AppError{Code: 15001, Message: "海豹建组海报缺失（fill Poster 与 PT-Gen 海报均空）——请先完善种子海报信息（重新获取数据）后再发布"}
		}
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
		// desc=组描述〔fill Plot 中文优先·PTGen 兜底〕
		if d := req.ExtraFields["gpw_desc"]; d != "" {
			fw.writeField("desc", d)
		}
		// §59.707: maindesc=英文简介〔fill MainPlot——Web 表单双简介
		// 形态对齐〕。站方校验「maindesc 或 desc 至少一个」——desc 在场
		// 时 maindesc 可选〔Web 完整形态两者都投〕。
		if mp := req.ExtraFields["gpw_maindesc"]; mp != "" {
			fw.writeField("maindesc", mp)
		}

		// ===== 2c 剧组四件套（平行数组——至少 1 导演）=====
		// §59.706 追记：artist_ids 非空门（「Invalid artist imdb id」）——
		// §59.706 终版：artists 改用 fill 数据〔FullCredits 真实 nm 号〕
		// 〔占位号方案实测无效——123138 案 artists 栏位空〕——fill 失败
		// 兜底走 req.ExtraArtists〔PTGen〕。
		if fillArtists := req.ExtraFields["gpw_fill_artists"]; fillArtists != "" {
			// fill 形态："nm0947319|1|Teddy Yip Wing-Cho;nm0583963|6|Nora Miao;..."
			for _, row := range strings.Split(fillArtists, ";") {
				parts := strings.SplitN(row, "|", 3)
				if len(parts) == 3 && parts[0] != "" && parts[2] != "" {
					fw.writeField("artists[]", parts[2])
					fw.writeField("importance[]", parts[1])
					fw.writeField("artist_ids[]", parts[0])
					fw.writeField("artists_sub[]", "")
				}
			}
		} else {
			for _, art := range req.ExtraArtists {
				fw.writeField("artists[]", art.Name)
				fw.writeField("importance[]", art.Role)
				fw.writeField("artist_ids[]", art.ID)
				fw.writeField("artists_sub[]", art.SubName)
			}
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

	// 〔Web 通道〕§59.70X：anonymous 字段 Web 表单不存在（API 通道遗留）——
	// 静默忽略（GPW Web 无匿名发布入口）。

	// 〔Web 通道〕CSRF auth+submit+type（Movies=0）——upload_handle_v2 消费
	fw.writeField("auth", authToken)
	fw.writeField("submit", "true")
	fw.writeField("type", "0")
	// §59.706/§59.708 追记（部署版字段契约）：数据来源组件三件——
	// data_source+identifier。**仅建组投递**〔挂组〔groupID 在场〕跳过——
	// 10642 实证：挂组+data_source=imdb→站方数据源处理与组已存在冲突
	// →internal error；123155 实证：挂组+无 data_source→成功〕。
	if groupID == "" {
		fw.writeField("data_source", "imdb")
		if imdb := gpwIMDbIDOf(req); imdb != "" {
			fw.writeField("identifier", imdb)
		}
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
	// 〔Web 通道〕cookie 认证；禁 302 自动跟随（Location 头=成功信号）
	setCommonHeaders(httpReq, config.Cookie)
	a.gpwNoRedirect()

	resp, err := a.doer.Client.Do(httpReq)
	if err != nil {
		return nil, uploadError("上传请求失败", err)
	}
	defer func() { drainBody(resp) }()

	// 〔Web 通道〕成功双形态（§59.708——upload_handle_v2 源码）：
	//   ① 私有种子：HTTP 302 + Location: torrents.php?id={GroupID}（:40-41）
	//   ② 公开种子：HTTP 200「注意页」（:30-36——「种子已经上传成功；
	//     但你需要重新下载种子」警告页+页内下载链接含 torrentid）
	// 302 无 torrentid——反查组页取最新种 tid；注意页从链接直取 tid。
	if resp.StatusCode == http.StatusFound {
		loc := resp.Header.Get("Location")
		gid := gpwGroupIDFromLocation(loc)
		if gid == "" {
			return nil, parseError("Web 发布成功但 Location 形态异常〔"+loc+"〕——请到站点确认发布结果", nil)
		}
		tid, tErr := a.gpwLookupLatestTorrentID(ctx, config, baseURL, gid)
		if tErr != nil || tid == "" {
			// 反查失败降级：发布已成功（站方 302 权威信号）——tid 空的
			// DetailURL 用组页；推种链对空 tid 的既有降级行为兜底。
			_ = tErr
			return &model.PublishResponse{
				Success:    true,
				TorrentID:  "",
				DetailURL:  baseURL + "/torrents.php?id=" + gid,
				TargetSite: config.Domain,
			}, nil
		}
		return &model.PublishResponse{
			Success:    true,
			TorrentID:  tid,
			DetailURL:  baseURL + "/torrents.php?torrentid=" + tid,
			TargetSite: config.Domain,
		}, nil
	}
	// ② 注意页形态〔公开种——页内「重新下载种子」链接直取 tid〕
	// §59.752/V-1905/06/09: 单次读取——body2 先读+body 二次读恒空
	//（readBody 无缓存——io.ReadAll 消费后第二读 0 字节）——失败页
	// 站方文案必然丢失（三版本同缺陷链根修：读一次全分支复用）。
	body, err := readBody(resp)
	if err != nil {
		return nil, err
	}
	page := string(body)
	if strings.Contains(page, "种子已经上传成功") {
		// 注意页链接形态 torrents.php?id=X&torrentid=Y〔&amp; 转义〕——宽匹配
		if m := regexp.MustCompile(`torrentid=(\d+)`).FindStringSubmatch(page); m != nil {
			tid := m[1]
			return &model.PublishResponse{
				Success:    true,
				TorrentID:  tid,
				DetailURL:  baseURL + "/torrents.php?torrentid=" + tid,
				TargetSite: config.Domain,
			}, nil
		}
		return nil, parseError("Web 发布成功〔注意页〕但 tid 提取失败——请到站点确认", nil)
	}

	// 〔Web 通道〕失败两形态（§59.70X 探路实测）：
	//   ① error() 页（title「错误」）：BodyHeader-nav h2 后 <p>Description
	//   ② 表单页重渲染（title「发布」）：页内错误文本节点（Invalid param: …）
	errMsg := gpwParseWebUploadError(string(body))
	if errMsg == "" {
		errMsg = fmt.Sprintf("Web 发布失败（HTTP %d·非 302 且无错误文案——形态待校准）", resp.StatusCode)
	}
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

// reGPWIMDbID IMDb 编号提取（tt\d+——URL/纯编号两形态）。
var reGPWIMDbID = regexp.MustCompile(`tt\d+`)

// gpwIMDbIDOf §59.704 刀B: 发布请求的 IMDb 编号提取（P3 定案链数据源——
// IMDbLink〔meta 列→PTGen 缓存兜底后〕优先·ExtraFields gpw_imdb 次之）。
func gpwIMDbIDOf(req *model.PublishRequest) string {
	for _, s := range []string{req.IMDbLink, req.ExtraFields["gpw_imdb"]} {
		if s == "" {
			continue
		}
		if m := reGPWIMDbID.FindString(s); m != "" {
			return m
		}
	}
	return ""
}

// gpwGroupFill §59.706: movie_info 的 fill 数据〔组不存在时响应——建组
// 数据源：与 Web 发布 JS 自动填充同源〕。字段：Title/SubTitle/Plot/
// MainPlot/Year/Genre/Poster/FullCredits〔36 条 crew·role/name/imdbId〕。
type gpwGroupFill struct {
	Title       string
	SubTitle    string
	Plot        string
	MainPlot    string
	Year        string
	Genre       string
	Poster      string
	ArtistsFill string // "nm|importance|name;..." 序列化——adapter 投递用
}

// gpwLookupGroup §59.704 刀B: movie_info 查组〔GET 只读·api_key 认证〕。
// 响应形态（public/api.php+sections/api/index.php 权威——双层包裹）：
//
//	外层 {"status":200,"response":<run()>}
//	run() 组存在 {"status":"success","message":{"Dupe":true,"GroupID":N}}
//	run() 组不存在 {"status":"success","response":<fill_info>}〔fill 数据〕
//	run() 站方抓取失败 {"status":"error","message":"Internal Error"}
//
// 返回：组 ID（Dupe=true）/空串（组不存在——fill 数据经第三返回值带出
// 供建组使用）/error（网络失败——调用方同样放行建组）。
func (a *GazelleAdapter) gpwLookupGroup(ctx context.Context, config *model.SiteConfig, baseURL, imdbID string) (string, gpwGroupFill, error) {
	u := baseURL + "/api.php?api_key=" + url.QueryEscape(config.APIKey) + "&action=movie_info&imdbid=" + url.QueryEscape(imdbID)
	httpReq, err := http.NewRequestWithContext(ctx, "GET", u, nil)
	if err != nil {
		return "", gpwGroupFill{}, networkError("构造查组请求失败", err)
	}
	httpReq.Header.Set("Accept", "application/json")
	setCommonHeaders(httpReq, "")
	resp, err := a.doer.Client.Do(httpReq)
	if err != nil {
		return "", gpwGroupFill{}, networkError("查组请求失败", err)
	}
	defer func() { drainBody(resp) }()
	body, err := readBody(resp)
	if err != nil {
		return "", gpwGroupFill{}, err
	}
	// §59.703 同款容错：JSON 尾巴定位（HTML 前缀跳过）
	jsonStart := bytes.Index(body, []byte(`{"status"`))
	if jsonStart < 0 {
		return "", gpwGroupFill{}, nil // 非 JSON 形态——放行建组（F5 兜底）
	}
	var outer struct {
		Response struct {
			Message struct {
				Dupe    bool        `json:"Dupe"`
				GroupID interface{} `json:"GroupID"`
			} `json:"message"`
			// §59.706: fill 响应形态 B（组不存在）——建组数据源
			Fill struct {
				Title       string      `json:"Title"`
				SubTitle    string      `json:"SubTitle"`
				Plot        string      `json:"Plot"`
				MainPlot    string      `json:"MainPlot"`
				Year        interface{} `json:"Year"`
				Genre       []string    `json:"Genre"`
				Poster      string      `json:"Poster"`
				FullCredits []struct {
					Role   string `json:"role"`
					Name   string `json:"name"`
					ImdbID string `json:"imdbId"`
				} `json:"FullCredits"`
			} `json:"response"`
		} `json:"response"`
	}
	if err := json.NewDecoder(bytes.NewReader(body[jsonStart:])).Decode(&outer); err != nil {
		return "", gpwGroupFill{}, nil // 形态异常——放行建组
	}
	if outer.Response.Message.Dupe {
		return toStr(outer.Response.Message.GroupID), gpwGroupFill{}, nil
	}
	// §59.706: 组不存在——fill 数据提取（建组数据源）
	f := outer.Response.Fill
	if f.Title == "" && f.Poster == "" {
		return "", gpwGroupFill{}, nil // fill 形态异常——空 fill（F5 兜底走 PTGen）
	}
	fill := gpwGroupFill{
		Title:    f.Title,
		SubTitle: f.SubTitle,
		Plot:     f.Plot,
		MainPlot: f.MainPlot,
		Year:     toStr(f.Year),
		Genre:    gpwGenreToTags(f.Genre),
		Poster:   f.Poster,
	}
	// FullCredits → "nm|importance|name;..." 〔Director→1/Cast→6 取前 12 位〕
	roleMap := map[string]string{
		"Director": "1", "Writer": "2", "Story": "2", "Producer": "3",
		"Original Music Composer": "4", "Composer": "4",
		"Director of Photography": "5", "Cinematographer": "5",
	}
	var rows []string
	for _, c := range f.FullCredits {
		imp := "6" // Cast 默认
		if v, ok := roleMap[c.Role]; ok {
			imp = v
		}
		if c.ImdbID != "" && c.Name != "" {
			rows = append(rows, c.ImdbID+"|"+imp+"|"+c.Name)
		}
		if len(rows) >= 12 {
			break
		}
	}
	fill.ArtistsFill = strings.Join(rows, ";")
	return "", fill, nil
}

// gpwGenreToTags §59.707: fill Genre → tags 形态〔Web 同款——bundle 源码
// .Genre.join(",").toLowerCase().replace(/[\-\s]/gm, ".")——小写+标签内
// 空格/连字符→点号·逗号分隔〕。站方 tags 表 UNIQUE Name——大小写形态
// 与 Web 不一致会创建异形 tag〔大小写敏感〕。
func gpwGenreToTags(genres []string) string {
	joined := strings.Join(genres, ",")
	joined = strings.ToLower(joined)
	joined = strings.NewReplacer(" ", ".", "-", ".").Replace(joined)
	return joined
}

// gpwSiteTorrent 站内种子行（查格式 API 响应——torrents 表列名原样键）。
// 注意：响应 ID 列是 tg.ID（组 ID——SQL select 首列·torrent 级 ID 不在
// 响应内——不采集该列）。
type gpwSiteTorrent struct {
	Source        string `json:"Source"`
	Processing    string `json:"Processing"`
	Resolution    string `json:"Resolution"`
	Codec         string `json:"Codec"`
	Container     string `json:"Container"`
	RemasterTitle string `json:"RemasterTitle"`
}

// gpwFormatSig §59.704 刀B: 6 维格式签名（P4=a 口径——同格式+同版本标签
// 才拦）。RemasterTitle 集合语义（P5b：站内存 merge 后斜杠拼接串
// "remaster / 10_bit"——split 后键集合比较·非字符串精确比）。
type gpwFormatSig struct {
	Source     string
	Processing string // 归一化："---"↔"" 同义（WEB/HDTV 无处理）
	Resolution string
	Codec      string
	Container  string
	Remaster   map[string]bool
}

// gpwNormalizeProcessing Processing 归一化（"---" 与空同义——F6/归一化定案）。
func gpwNormalizeProcessing(p string) string {
	if strings.TrimSpace(p) == "---" {
		return ""
	}
	return strings.TrimSpace(p)
}

// gpwRemasterSet RemasterTitle 串 → 键集合（斜杠 split·空串=空集）。
func gpwRemasterSet(s string) map[string]bool {
	set := map[string]bool{}
	for _, part := range strings.Split(s, "/") {
		if k := strings.TrimSpace(part); k != "" {
			set[k] = true
		}
	}
	return set
}

// gpwRemasterEqual 键集合相等（空集=空集相等）。
func gpwRemasterEqual(a, b map[string]bool) bool {
	if len(a) != len(b) {
		return false
	}
	for k := range a {
		if !b[k] {
			return false
		}
	}
	return true
}

// gpwOursFormatSig 我方 6 维签名组装（与实际投递完全同源：FormFields
// 翻译值+container 推导+remaster 键集〔gpw_remaster_title+6 特性 checkbox
// 键——站方 mergeAdvanceFeature 只合并这 6 个进 RemasterTitle·
// chinese_dubbed/special_effects_subtitles 是独立列不进集合〕）。
func gpwOursFormatSig(req *model.PublishRequest) gpwFormatSig {
	remaster := gpwRemasterSet(req.ExtraFields["gpw_remaster_title"])
	for _, cb := range []string{"10_bit", "hdr10", "hdr10plus", "dolby_vision", "dolby_atmos", "dts_x"} {
		if req.ExtraFields["gpw_"+cb] == "1" {
			remaster[cb] = true
		}
	}
	return gpwFormatSig{
		Source:     req.FormFields["source"],
		Processing: gpwNormalizeProcessing(req.FormFields["processing"]),
		Resolution: req.FormFields["resolution"],
		Codec:      req.FormFields["codec"],
		Container:  gazelleContainerOf(req.FormFields["container"], req.MediaInfo, req.FormFields["processing"]),
		Remaster:   remaster,
	}
}

// gpwSiteFormatSig 站内种子行 → 6 维签名。
func gpwSiteFormatSig(t gpwSiteTorrent) gpwFormatSig {
	return gpwFormatSig{
		Source:     strings.TrimSpace(t.Source),
		Processing: gpwNormalizeProcessing(t.Processing),
		Resolution: strings.TrimSpace(t.Resolution),
		Codec:      strings.TrimSpace(t.Codec),
		Container:  strings.TrimSpace(t.Container),
		Remaster:   gpwRemasterSet(t.RemasterTitle),
	}
}

// gpwFormatDuplicate §59.704 刀B: 查格式+6 维集合比对。
// 返回：命中=true（站内已有同格式同版本——拦）；false=无重复可发布。
// error=API 失败〔调用方放行——漏拦一次可接受〕。
// 注意（实测实证 2026-12-14）：API 响应的 ID 列是 tg.ID（组 ID——
// Torrent.php SQL select 首列·torrent 级 ID 不在响应内）——无法定位
// 命中种 tid·duplicate 记录不带站内 ID（与「未定位站内 ID」既有语义
// 同族）。我方必填维空时（翻译 miss——fail-fast 上游已拦的防御路径）
// 不参与拦——防误拦保守跳过。
func (a *GazelleAdapter) gpwFormatDuplicate(ctx context.Context, config *model.SiteConfig, baseURL, imdbID string, req *model.PublishRequest) (bool, error) {
	u := baseURL + "/api.php?api_key=" + url.QueryEscape(config.APIKey) + "&action=torrent&req=torrent&imdbID=" + url.QueryEscape(imdbID)
	httpReq, err := http.NewRequestWithContext(ctx, "GET", u, nil)
	if err != nil {
		return false, networkError("构造查格式请求失败", err)
	}
	httpReq.Header.Set("Accept", "application/json")
	setCommonHeaders(httpReq, "")
	resp, err := a.doer.Client.Do(httpReq)
	if err != nil {
		return false, networkError("查格式请求失败", err)
	}
	defer func() { drainBody(resp) }()
	body, err := readBody(resp)
	if err != nil {
		return false, err
	}
	jsonStart := bytes.Index(body, []byte(`{"status"`))
	if jsonStart < 0 {
		return false, nil // 非 JSON——放行
	}
	var outer struct {
		Response []gpwSiteTorrent `json:"response"`
	}
	if err := json.NewDecoder(bytes.NewReader(body[jsonStart:])).Decode(&outer); err != nil {
		return false, nil // 形态异常——放行
	}
	ours := gpwOursFormatSig(req)
	if ours.Source == "" || ours.Codec == "" || ours.Resolution == "" || ours.Container == "" {
		return false, nil // 我方必填维空——比对语义弱·防误拦跳过
	}
	for _, t := range outer.Response {
		theirs := gpwSiteFormatSig(t)
		if ours.Source == theirs.Source &&
			ours.Processing == theirs.Processing &&
			ours.Resolution == theirs.Resolution &&
			ours.Codec == theirs.Codec &&
			ours.Container == theirs.Container &&
			gpwRemasterEqual(ours.Remaster, theirs.Remaster) {
			return true, nil
		}
	}
	return false, nil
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

// ===== §59.70X Web 通道函数族 =====

// reGPWAuthToken 发布页 CSRF auth token 提取（hidden input——会话级长值）。
var reGPWAuthToken = regexp.MustCompile(`name="auth"\s+value="([a-f0-9]{20,60})"`)

// gpwNoRedirect 禁 302 自动跟随（Location 头=Web 发布成功信号——需要
// 读首个 302 响应而非跟随后的最终页）。Client 层全局策略——Gazelle 的
// 其它 GET〔查组/详情〕站方无 302 业务，禁跟随零影响。
func (a *GazelleAdapter) gpwNoRedirect() {
	a.doer.Client.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		return http.ErrUseLastResponse
	}
}

// gpwFetchUploadAuth GET 发布页 → CSRF auth token + 登录态校验。
// 登录失效形态：跳 login 页（title/URL 特征）——精准报错优于静默投递被拒。
func (a *GazelleAdapter) gpwFetchUploadAuth(ctx context.Context, config *model.SiteConfig, baseURL string) (string, error) {
	httpReq, err := http.NewRequestWithContext(ctx, "GET", baseURL+"/upload.php", nil)
	if err != nil {
		return "", networkError("构造发布页请求失败", err)
	}
	setCommonHeaders(httpReq, config.Cookie)
	resp, err := a.doer.Client.Do(httpReq)
	if err != nil {
		return "", networkError("发布页请求失败", err)
	}
	defer func() { drainBody(resp) }()
	body, err := readBody(resp)
	if err != nil {
		return "", err
	}
	page := string(body)
	// 登录态校验：发布页 title=「发布」；跳转 login=cookie 失效
	if !strings.Contains(page, "upload_table") && !strings.Contains(page, "发布") {
		return "", authError("海豹 Cookie 登录态失效（发布页不可达——请更新 Cookie/CookieCloud 重新同步）", nil)
	}
	m := reGPWAuthToken.FindStringSubmatch(page)
	if m == nil {
		return "", parseError("发布页 auth token 提取失败（页面形态变化？）", nil)
	}
	return m[1], nil
}

// gpwGroupIDFromLocation 302 Location: torrents.php?id=N → 组 ID
// 〔复用既有 reGazelleGroupID——同款形态零新发明〕。
func gpwGroupIDFromLocation(loc string) string {
	if m := reGazelleGroupID.FindStringSubmatch(loc); m != nil {
		return m[1]
	}
	return ""
}

// reGPWWebError error() 页 Description 提取（BodyHeader-nav h2 后的 <p>）。
var reGPWWebError = regexp.MustCompile(`BodyHeader-nav">\s*([^<]{2,40})\s*</h2>[\s\S]{0,300}?<p>([^<]{2,300})</p>`)

// gpwParseWebUploadError Web 发布失败响应的错误文案解析〔两形态·探路实测〕：
//
//	① error() 页（title「错误」）：Description 区
//	② 表单页重渲染（title「发布」）：页内「Invalid param: …」文本节点
func gpwParseWebUploadError(page string) string {
	// 形态① error() 页（BodyHeader-nav h2 + p Description——GazellePW
	// 特有错误页模板）
	if m := reGPWWebError.FindStringSubmatch(page); m != nil {
		title := strings.TrimSpace(m[1])
		if title == "错误" || strings.Contains(title, "Error") {
			return strings.TrimSpace(m[2])
		}
	}
	// 形态② 表单页重渲染错误——复用既有 reGazelleErrorP（关键词
	// error/fail/already/duplicate/exist 的 p 提取——§59.462 先例）
	if m := reGazelleErrorP.FindStringSubmatch(page); m != nil {
		return strings.TrimSpace(m[1])
	}
	// 形态③ Invalid param 前缀兜底（InvalidParamException 构造固定
	// 格式——探路实测形态②的文本节点不在 p 标签内）
	if m := reGPWInvalidParam.FindStringSubmatch(page); m != nil {
		return "Invalid param: " + strings.TrimSpace(m[1])
	}
	return ""
}

// reGPWInvalidParam InvalidParamException 构造前缀文本（Web 通道表单页
// 重渲染的错误文本节点形态——探路实测）。
var reGPWInvalidParam = regexp.MustCompile(`Invalid param:\s*([^<\n]{5,180})`)

// reGPWTorrentAnchor 组页种子行锚（id="torrentN"）。
var reGPWTorrentAnchor = regexp.MustCompile(`id="torrent(\d+)"`)

// gpwLookupLatestTorrentID 组页反查最新种 tid〔Web 302 成功后——无
// torrentid 信号〕。取页内最大 tid（自增 id=最新发布=我们的种——发布后
// 立即反查，组内最新即本颗）。
func (a *GazelleAdapter) gpwLookupLatestTorrentID(ctx context.Context, config *model.SiteConfig, baseURL, groupID string) (string, error) {
	httpReq, err := http.NewRequestWithContext(ctx, "GET", baseURL+"/torrents.php?id="+url.QueryEscape(groupID), nil)
	if err != nil {
		return "", networkError("构造组页请求失败", err)
	}
	setCommonHeaders(httpReq, config.Cookie)
	resp, err := a.doer.Client.Do(httpReq)
	if err != nil {
		return "", networkError("组页请求失败", err)
	}
	defer func() { drainBody(resp) }()
	body, err := readBody(resp)
	if err != nil {
		return "", err
	}
	maxID := 0
	for _, m := range reGPWTorrentAnchor.FindAllStringSubmatch(string(body), -1) {
		if n, pErr := strconv.Atoi(m[1]); pErr == nil && n > maxID {
			maxID = n
		}
	}
	if maxID == 0 {
		return "", parseError("组页种子锚解析为空（组无种子或页面形态变化）", nil)
	}
	return strconv.Itoa(maxID), nil
}
