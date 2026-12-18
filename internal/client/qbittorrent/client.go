package qbittorrent

import (
	"bytes"
	"context"
	"crypto/sha1" //nolint:gosec // SHA1 required by BitTorrent protocol for info_hash
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/ranfish/pt-forward/internal/httpclient"
	"github.com/ranfish/pt-forward/internal/model"
	"go.uber.org/zap"
)

type QBClient struct {
	cfg     *model.ClientConfig
	client  *http.Client
	baseURL string
	logger  *zap.Logger

	sid         string
	version     string
	apiVersion  string
	isV5        bool
	sharedPaths []model.SharedPathMapping

	// §59.750: API Key 模式（password qbt_ 前缀→Bearer 无状态认证·跳过 login）。
	apiKeyMode bool
	// §59.750 ⑧: 版本探测退避（ensureVersionKnown 失败风暴防线）。
	lastVersionTry time.Time

	ipBanned bool
	banUntil time.Time

	mu sync.RWMutex
}

func NewQBClient(cfg *model.ClientConfig, sharedPaths []model.SharedPathMapping, logger *zap.Logger) (*QBClient, error) {
	jar, err := cookiejar.New(nil)
	if err != nil {
		return nil, qbError(ErrQBNetwork, "create cookie jar", err)
	}

	baseURL := strings.TrimRight(cfg.URL, "/")
	return &QBClient{
		cfg:         cfg,
		client:      &http.Client{Jar: jar, Timeout: 30 * time.Second},
		baseURL:     baseURL,
		logger:      logger,
		sharedPaths: sharedPaths,
		apiKeyMode:  strings.HasPrefix(strings.TrimSpace(cfg.Password), "qbt_"),
	}, nil
}

func (c *QBClient) Connect(ctx context.Context) error {
	// §59.750: API Key 模式跳过 login（Bearer 无状态·auth 端点不可用）。
	c.mu.RLock()
	apiKey := c.apiKeyMode
	c.mu.RUnlock()
	if apiKey {
		c.detectVersion(ctx)
		return nil
	}
	if err := c.login(ctx); err != nil {
		return err
	}
	c.detectVersion(ctx)
	return nil
}

func (c *QBClient) GetName() string                           { return c.cfg.Name }
func (c *QBClient) GetRole() string                           { return c.cfg.Role }
func (c *QBClient) GetTransferTargetUID() uint                { return c.cfg.TransferTargetUID }
func (c *QBClient) GetID() uint                               { return c.cfg.ID }
func (c *QBClient) GetSharedPaths() []model.SharedPathMapping { return c.sharedPaths }
func (c *QBClient) GetTorrentDir() string {
	if c.cfg.Config == "" {
		return ""
	}
	var v struct {
		TorrentDir string `json:"torrent_dir"`
	}
	if err := json.Unmarshal([]byte(c.cfg.Config), &v); err != nil {
		return ""
	}
	return v.TorrentDir
}

func (c *QBClient) IsIPBanned() bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if !c.ipBanned {
		return false
	}
	return time.Now().Before(c.banUntil)
}

func (c *QBClient) Version() string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.version
}

func (c *QBClient) login(ctx context.Context) error {
	form := url.Values{}
	form.Set("username", c.cfg.Username)
	form.Set("password", c.cfg.Password)

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/api/v2/auth/login", strings.NewReader(form.Encode()))
	if err != nil {
		return c.wrapErr(11003, "build login request", err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Referer", c.baseURL)

	resp, err := c.client.Do(req)
	if err != nil {
		return c.wrapErr(11002, "login request", err)
	}

	body, _ := httpclient.ReadBody(resp)
	httpclient.DrainBody(resp)

	if resp.StatusCode == http.StatusForbidden && strings.Contains(string(body), "封禁") {
		c.mu.Lock()
		c.ipBanned = true
		c.banUntil = time.Now().Add(5 * time.Minute)
		c.mu.Unlock()
		c.logger.Error("qBittorrent IP banned, skipping re-login for 5 minutes",
			zap.String("client", c.cfg.Name),
			zap.String("body", strings.TrimSpace(string(body))),
		)
		return c.newErr(11003, "IP banned by qBittorrent: "+strings.TrimSpace(string(body)))
	}

	// §59.750: login 5.2 兼容——qb 5.2+ 成功返回 204（无 body）·失败 401；
	// 旧版 200+「Ok.」body。204 判成功·200 仍按 body 判。
	if resp.StatusCode == http.StatusNoContent {
		// fallthrough 到 cookie 提取
	} else if resp.StatusCode != http.StatusOK {
		return c.newErr(11003, fmt.Sprintf("login returned %d: %s", resp.StatusCode, strings.TrimSpace(string(body))))
	} else if strings.TrimSpace(string(body)) != "Ok." {
		return c.newErr(11003, "login failed: "+strings.TrimSpace(string(body)))
	}

	for _, cookie := range resp.Cookies() {
		// §59.750: cookie 名双形态——qb 5.0 默认 SID；port-qualified
		// 形态 QBT_SID_<port>（wiki login 节）——前缀兜底匹配。
		if cookie.Name == "SID" || strings.HasPrefix(cookie.Name, "QBT_SID_") {
			c.mu.Lock()
			c.sid = cookie.Value
			c.ipBanned = false
			c.mu.Unlock()
			break
		}
	}

	c.logger.Debug("qBittorrent login success", zap.String("client", c.cfg.Name))
	return nil
}

func (c *QBClient) detectVersion(ctx context.Context) {
	if ver, err := c.getString(ctx, "/api/v2/app/version"); err == nil {
		c.mu.Lock()
		c.version = strings.TrimPrefix(ver, "v")
		major := 0
		if parts := strings.SplitN(c.version, ".", 2); len(parts) > 0 {
			major, _ = strconv.Atoi(parts[0])
		}
		c.isV5 = major >= 5
		c.mu.Unlock()
	}
	if apiVer, err := c.getString(ctx, "/api/v2/app/webapiVersion"); err == nil {
		c.mu.Lock()
		c.apiVersion = apiVer
		c.mu.Unlock()
	}
	c.logger.Debug("qBittorrent version detected",
		zap.String("client", c.cfg.Name),
		zap.String("version", c.version),
		zap.String("apiVersion", c.apiVersion),
		zap.Bool("isV5", c.isV5),
	)
}

func (c *QBClient) doRequest(ctx context.Context, method, path string, body io.Reader) (*http.Response, error) {
	var bodyBytes []byte
	if body != nil {
		var err error
		bodyBytes, err = io.ReadAll(io.LimitReader(body, 100<<20))
		if err != nil {
			return nil, err
		}
	}

	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, bytes.NewReader(bodyBytes))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Referer", c.baseURL)
	// §59.750: API Key 模式——Bearer 无状态认证（替代 SID cookie）。
	c.mu.RLock()
	apiKeyMode := c.apiKeyMode
	c.mu.RUnlock()
	if apiKeyMode {
		req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(c.cfg.Password))
	}

	resp, err := c.client.Do(req)
	if err != nil {
		return nil, err
	}

	if resp.StatusCode == http.StatusForbidden && !apiKeyMode {
		httpclient.DrainBody(resp)

		c.mu.RLock()
		banned := c.ipBanned && time.Now().Before(c.banUntil)
		c.mu.RUnlock()

		if banned {
			c.logger.Debug("skipping re-login, IP still banned", zap.String("client", c.cfg.Name))
			return nil, c.newErr(11003, "qBittorrent IP banned, re-login skipped")
		}

		c.logger.Debug("session expired, re-login", zap.String("client", c.cfg.Name))
		if loginErr := c.login(ctx); loginErr != nil {
			return nil, loginErr
		}
		req2, _ := http.NewRequestWithContext(ctx, method, c.baseURL+path, bytes.NewReader(bodyBytes))
		req2.Header.Set("Referer", c.baseURL)
		return c.client.Do(req2)
	}

	return resp, nil
}

func (c *QBClient) get(ctx context.Context, path string) (*http.Response, error) {
	return c.doRequest(ctx, http.MethodGet, path, nil)
}

func (c *QBClient) postForm(ctx context.Context, path string, data url.Values) (*http.Response, error) {
	encoded := data.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+path, strings.NewReader(encoded))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Referer", c.baseURL)
	// §59.750: API Key 模式 Bearer 注入（与 doRequest 同源）。
	c.mu.RLock()
	apiKeyMode := c.apiKeyMode
	c.mu.RUnlock()
	if apiKeyMode {
		req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(c.cfg.Password))
	}

	resp, err := c.client.Do(req)
	if err != nil {
		return nil, err
	}

	// §59.750 ⑩: 401→session 失效 relogin（qb 5.2 新语义；API Key 模式
	// 401=key 失效——不 relogin 透传错误）。
	if resp.StatusCode == http.StatusUnauthorized && !apiKeyMode {
		httpclient.DrainBody(resp)
		c.logger.Debug("postForm 401 session expired, re-login", zap.String("client", c.cfg.Name))
		if loginErr := c.login(ctx); loginErr != nil {
			return nil, loginErr
		}
		req2, _ := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+path, strings.NewReader(encoded))
		req2.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req2.Header.Set("Referer", c.baseURL)
		return c.client.Do(req2)
	}

	if resp.StatusCode == http.StatusForbidden && !apiKeyMode {
		httpclient.DrainBody(resp)

		c.mu.RLock()
		banned := c.ipBanned && time.Now().Before(c.banUntil)
		c.mu.RUnlock()

		if banned {
			c.logger.Debug("skipping re-login, IP still banned", zap.String("client", c.cfg.Name))
			return nil, c.newErr(11003, "qBittorrent IP banned, re-login skipped")
		}

		c.logger.Debug("postForm session expired, re-login", zap.String("client", c.cfg.Name))
		if loginErr := c.login(ctx); loginErr != nil {
			return nil, loginErr
		}
		req2, _ := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+path, strings.NewReader(encoded))
		req2.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req2.Header.Set("Referer", c.baseURL)
		return c.client.Do(req2)
	}

	return resp, nil
}

func (c *QBClient) getString(ctx context.Context, path string) (string, error) {
	resp, err := c.get(ctx, path)
	if err != nil {
		return "", err
	}
	b, _ := httpclient.ReadBody(resp)
	httpclient.DrainBody(resp)
	return strings.TrimSpace(string(b)), nil
}

func (c *QBClient) pauseEndpoint() string {
	c.ensureVersionKnown()
	c.mu.RLock()
	v5 := c.isV5
	c.mu.RUnlock()
	if v5 {
		return "/api/v2/torrents/stop"
	}
	return "/api/v2/torrents/pause"
}

func (c *QBClient) resumeEndpoint() string {
	c.ensureVersionKnown()
	c.mu.RLock()
	v5 := c.isV5
	c.mu.RUnlock()
	if v5 {
		return "/api/v2/torrents/start"
	}
	return "/api/v2/torrents/resume"
}

// webapiAtLeast §59.750 地基：webapiVersion（"2.11.4" 形态）≥ major.minor 判定。
// apiVersion 解析失败（空/异常）恒 false——调用方按旧面处理并由
// ensureVersionKnown 守卫兜底。
func (c *QBClient) webapiAtLeast(major, minor int) bool {
	c.mu.RLock()
	ver := c.apiVersion
	c.mu.RUnlock()
	parts := strings.SplitN(strings.TrimSpace(ver), ".", 3)
	if len(parts) < 2 {
		return false
	}
	m, _ := strconv.Atoi(parts[0])
	n, _ := strconv.Atoi(parts[1])
	return m > major || (m == major && n >= minor)
}

// ensureVersionKnown §59.750 ⑧: isV5 未知守卫——version 探测失败
// （version 空的半初始化态：242 8066 案）时操作前重测一次（30s 退避
// 防失败风暴——每次 pause 都打网络会双倍请求）。
// ping 恒成功的 healthCheck 永不重连的架构缺陷由本守卫补齐。
// 线程安全：多 goroutine 并发触发时幂等（检测失败保持空值）。
func (c *QBClient) ensureVersionKnown() {
	c.mu.RLock()
	known := c.version != ""
	lastTry := c.lastVersionTry
	c.mu.RUnlock()
	if known || time.Since(lastTry) < 30*time.Second {
		return
	}
	c.mu.Lock()
	c.lastVersionTry = time.Now()
	c.mu.Unlock()
	c.detectVersion(context.Background())
}

// flipV5AndRetry §59.750 ④: 404 学习式自适应——调 pause/resume 端点
// 得 404（qb 版本判定错误：调 v4 pause 打 qb5 / 调 v5 stop 打 qb4）→
// 翻转 isV5 用对侧端点重试一次。一次失败永久修正。
func (c *QBClient) flipV5AndRetry(ctx context.Context, data url.Values, wasV5Endpoint bool) (*http.Response, error) {
	c.mu.Lock()
	c.isV5 = !wasV5Endpoint
	flipped := c.isV5
	c.mu.Unlock()
	c.logger.Info("qb endpoint 404, version flipped and retry",
		zap.String("client", c.cfg.Name),
		zap.Bool("isV5_now", flipped))
	alt := "/api/v2/torrents/pause"
	if flipped {
		alt = "/api/v2/torrents/stop"
	}
	return c.postForm(ctx, alt, data)
}

func (c *QBClient) wrapErr(code int, msg string, err error) *model.AppError {
	return &model.AppError{Code: code, Message: fmt.Sprintf("qB %s: %s: %v", c.cfg.Name, msg, err)}
}

func (c *QBClient) newErr(code int, msg string) *model.AppError {
	return &model.AppError{Code: code, Message: fmt.Sprintf("qB %s: %s", c.cfg.Name, msg)}
}

func computeInfoHash(torrentData []byte) (string, error) {
	idx := bytes.Index(torrentData, []byte("4:info"))
	if idx == -1 {
		return "", qbError(ErrQBParse, "info dict not found in torrent data", nil)
	}
	infoStart := idx + 6
	end, err := findBencodeEnd(torrentData, infoStart)
	if err != nil {
		return "", qbError(ErrQBParse, "parse info dict", err)
	}
	// 11 刀1（v0.0.1652）: 纵深防御——findBencodeEnd 修复后正常不应
	// 返回 end < infoStart·但作为独立断言防止未来退化（V-01 场景下
	// 此断言先于 slice 越界 panic 拦截）。
	if end < infoStart || end > len(torrentData) {
		return "", qbError(ErrQBParse, "info dict bounds invalid", nil)
	}
	h := sha1.Sum(torrentData[infoStart:end]) //nolint:gosec // SHA1 required by BitTorrent protocol
	return hex.EncodeToString(h[:]), nil
}

func findBencodeEnd(data []byte, pos int) (int, error) {
	if pos >= len(data) {
		return 0, qbError(ErrQBParse, "position out of bounds", nil)
	}
	switch data[pos] {
	case 'i':
		end := bytes.IndexByte(data[pos:], 'e')
		if end == -1 {
			return 0, qbError(ErrQBParse, "unterminated integer", nil)
		}
		return pos + end + 1, nil
	case 'l', 'd':
		cur := pos + 1
		for cur < len(data) && data[cur] != 'e' {
			end, err := findBencodeEnd(data, cur)
			if err != nil {
				return 0, err
			}
			cur = end
		}
		if cur >= len(data) {
			return 0, qbError(ErrQBParse, "unterminated container", nil)
		}
		return cur + 1, nil
	default:
		if pos >= len(data) {
			return 0, qbError(ErrQBParse, "unexpected end of data", nil)
		}
		if data[pos] >= '0' && data[pos] <= '9' { //nolint:gosec // 上方 pos>=len 守卫已 return
			colon := bytes.IndexByte(data[pos:], ':')
			if colon == -1 {
				return 0, qbError(ErrQBParse, "invalid string", nil)
			}
			length, err := strconv.Atoi(string(data[pos : pos+colon]))
			if err != nil {
				return 0, err
			}
			// 11 刀1（v0.0.1652）: 先判长度上界再加法——减法形式各量非负
			// 无回绕（pos+colon < len(data) 已由 IndexByte 保证）。原实现
			// "先加法后判上界"对 MaxInt 长度串回绕为负完全失效（V-01）。
			// 前置检查 length 合法性：≥0（Atoi 对纯数字恒非负·防御性）
			// 且不超过剩余数据长度。
			if length < 0 || length > len(data)-pos-colon-1 {
				return 0, qbError(ErrQBParse, "string exceeds data", nil)
			}
			strEnd := pos + colon + 1 + length
			return strEnd, nil
		}
		return 0, qbError(ErrQBParse, fmt.Sprintf("unexpected char %c at pos %d", data[pos], pos), nil) //nolint:gosec // 上方守卫已界
	}
}

func (c *QBClient) buildMultipartBody(torrentData []byte, opts model.AddTorrentOptions) (*bytes.Buffer, string, error) {
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)

	part, err := w.CreateFormFile("torrents", "torrent.torrent")
	if err != nil {
		return nil, "", err
	}
	if _, err := part.Write(torrentData); err != nil {
		return nil, "", err
	}

	writeField := func(key, value string) {
		if value != "" {
			_ = w.WriteField(key, value)
		}
	}
	writeBool := func(key string, v bool) {
		if v {
			_ = w.WriteField(key, "true")
		}
	}
	// writeBoolExplicit 总是写入 true/false，用于必须显式传递的字段。
	// autoTMM 必须显式发：qB 的 autoTMM 字段省略时会用全局 DefaultTMMEnabled（qB 默认 true），
	// 导致 savepath 被忽略（§55.18 autoTMM bug 根因）。
	writeBoolExplicit := func(key string, v bool) {
		if v {
			_ = w.WriteField(key, "true")
		} else {
			_ = w.WriteField(key, "false")
		}
	}

	writeField("savepath", opts.SavePath)
	writeField("category", opts.Category)
	if len(opts.Tags) > 0 {
		writeField("tags", strings.Join(opts.Tags, ","))
	}
	// §59.750 ⑥: add paused→stopped 参数改名（qb 5.x 不认识 paused·
	// 静默忽略→加种不暂停；v4 不认识 stopped）——按 isV5 分叉双投。
	if opts.Paused {
		c.mu.RLock()
		v5 := c.isV5
		c.mu.RUnlock()
		if v5 {
			writeBool("stopped", true)
		} else {
			writeBool("paused", true)
		}
	}
	if opts.UploadLimit > 0 {
		writeField("upLimit", strconv.FormatInt(opts.UploadLimit, 10))
	}
	if opts.DownloadLimit > 0 {
		writeField("dlLimit", strconv.FormatInt(opts.DownloadLimit, 10))
	}
	// §59.750 ⑤: skip_checking→seedMode 参数改名（WebAPI 2.16 删旧名·
	// 静默失效→全量校验）——按 webapiVersion 分叉。
	if opts.SkipChecking {
		if c.webapiAtLeast(2, 16) {
			writeBool("seedMode", true)
		} else {
			writeBool("skip_checking", true)
		}
	}
	writeBoolExplicit("autoTMM", opts.AutoTMM)
	if opts.RatioLimit > 0 {
		writeField("ratioLimit", strconv.FormatFloat(opts.RatioLimit, 'f', -1, 64))
	}
	if opts.SeedingTimeLimit > 0 {
		writeField("seedingTimeLimit", strconv.Itoa(opts.SeedingTimeLimit))
	}

	if err := w.Close(); err != nil {
		return nil, "", err
	}
	return &buf, w.FormDataContentType(), nil
}

func (c *QBClient) Close() {
	if c.client != nil && c.client.Transport != nil {
		if tr, ok := c.client.Transport.(*http.Transport); ok {
			tr.CloseIdleConnections()
		}
	}
}
