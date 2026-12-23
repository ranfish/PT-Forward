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
	"regexp"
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
	// §59.751 V-1957-04: 404 翻转原子标志（每客户端最多一次——并发抖动防线）。
	v5Flipped bool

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
	// §59.784 刀2: 下载器熔断 transport（每实例独立·key=origin·
	// 失联三分类 FailureChecker·半开限流=恢复期缓冲——踢池前 5min
	// 窗口的请求级根治〕。Timeout 保持 30s〔大文件导出容忍〕——
	// 熔断由 transport 层承担〔触发快于池踢〕。
	circuitTransport := httpclient.NewDownloaderCircuitTransport(
		http.DefaultTransport, logger)
	return &QBClient{
		cfg: cfg,
		client: &http.Client{Jar: jar, Timeout: 30 * time.Second,
			Transport: circuitTransport},
		baseURL:     baseURL,
		logger:      logger,
		sharedPaths: sharedPaths,
		apiKeyMode:  strings.HasPrefix(strings.TrimSpace(cfg.Password), "qbt_"),
	}, nil
}

func (c *QBClient) Connect(ctx context.Context) error {
	// §59.750: API Key 模式跳过 login（Bearer 无状态·auth 端点不可用）。
	// §59.751 V-1957-02/05: 探测失败不得吞——先回退 cookie login（真实
	// 密码 qbt_ 开头的误判场景），仍失败才报错。
	c.mu.RLock()
	apiKey := c.apiKeyMode
	c.mu.RUnlock()
	if apiKey {
		if c.detectVersion(ctx) {
			return nil
		}
		// 回退：可能是真实密码 qbt_ 开头（前缀启发式误判）——试 login。
		c.logger.Info("API Key probe failed, fallback to login",
			zap.String("client", c.cfg.Name))
		c.mu.Lock()
		c.apiKeyMode = false
		c.mu.Unlock()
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

	foundSID := false
	for _, cookie := range resp.Cookies() {
		// §59.750: cookie 名双形态——qb 5.0 默认 SID；port-qualified
		// 形态 QBT_SID_<port>（wiki login 节）——前缀兜底匹配。
		if cookie.Name == "SID" || strings.HasPrefix(cookie.Name, "QBT_SID_") {
			c.mu.Lock()
			c.sid = cookie.Value
			c.ipBanned = false
			c.mu.Unlock()
			foundSID = true
			break
		}
	}

	// §59.751 观察项: 204/200 但无 SID cookie——报错（后续操作才发现
	// 未认证的静默失败提前暴露）。
	if !foundSID {
		return c.newErr(11003, "login succeeded but no SID cookie in response")
	}

	c.logger.Debug("qBittorrent login success", zap.String("client", c.cfg.Name))
	return nil
}

// detectVersion §59.750/§59.751 V-1957-02: 版本号格式校验——仅合法形态
// （^v?\d+\.\d+）才写入；失败保持空值（守卫的「未知」语义依赖空值）。
// 版本探测返回 bool（成功与否——Connect apiKey 模式消费）。
func (c *QBClient) detectVersion(ctx context.Context) bool {
	ok := false
	if ver, err := c.getString(ctx, "/api/v2/app/version"); err == nil {
		trimmed := strings.TrimPrefix(ver, "v")
		if versionShapeRe.MatchString(trimmed) {
			c.mu.Lock()
			c.version = trimmed
			major := 0
			if parts := strings.SplitN(trimmed, ".", 2); len(parts) > 0 {
				major, _ = strconv.Atoi(parts[0])
			}
			c.isV5 = major >= 5
			c.mu.Unlock()
			ok = true
		}
	}
	if apiVer, err := c.getString(ctx, "/api/v2/app/webapiVersion"); err == nil {
		if versionShapeRe.MatchString(apiVer) {
			c.mu.Lock()
			c.apiVersion = apiVer
			c.mu.Unlock()
			ok = true
		}
	}
	c.logger.Debug("qBittorrent version detected",
		zap.String("client", c.cfg.Name),
		zap.String("version", c.version),
		zap.String("apiVersion", c.apiVersion),
		zap.Bool("isV5", c.isV5),
	)
	return ok
}

// versionShapeRe 版本号形态（"5.1.4"/"2.11.4"——首两段数字）。
var versionShapeRe = regexp.MustCompile(`^\d+\.\d+`)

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

	// §59.751 V-1957-03: GET 链 401 处理（qb 5.2 session 失效新语义——
	// 与 postForm 对齐；API Key 模式 401=key 失效透传）。
	if resp.StatusCode == http.StatusUnauthorized && !apiKeyMode {
		httpclient.DrainBody(resp)
		c.logger.Debug("doRequest 401 session expired, re-login", zap.String("client", c.cfg.Name))
		if loginErr := c.login(ctx); loginErr != nil {
			return nil, loginErr
		}
		req2, _ := http.NewRequestWithContext(ctx, method, c.baseURL+path, bytes.NewReader(bodyBytes))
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
	// §59.751/V-1957-02: 非 200 返回错误（原不看状态码——401/错误页
	// 文本被写入 version 使守卫永久失效：version="Fails." 非空→已知）。
	if resp.StatusCode != http.StatusOK {
		httpclient.DrainBody(resp)
		return "", fmt.Errorf("getString %s: HTTP %d", path, resp.StatusCode)
	}
	b, _ := httpclient.ReadBody(resp)
	httpclient.DrainBody(resp)
	return strings.TrimSpace(string(b)), nil
}

func (c *QBClient) pauseEndpoint(ctx context.Context) string {
	c.ensureVersionKnown(ctx)
	c.mu.RLock()
	v5 := c.isV5
	c.mu.RUnlock()
	if v5 {
		return "/api/v2/torrents/stop"
	}
	return "/api/v2/torrents/pause"
}

func (c *QBClient) resumeEndpoint(ctx context.Context) string {
	c.ensureVersionKnown(ctx)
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

// ensureVersionKnown §59.750 ⑧/§59.751 V-1957-01: isV5 未知守卫——version
// 探测失败（version 空的半初始化态：242 8066 案）时操作前重测一次（30s
// 退避防失败风暴——每次 pause 都打网络会双倍请求）。
// §59.751: 挂点扩到 buildMultipartBody（add 参数分叉依赖 isV5——
// V-1957-01：原只挂 pause/resume 端点，AddFromFile 在版本未知时按 v4
// 投 paused/skip_checking 静默失效）。ctx 由调用方传入（观察项：
// Background 脱离取消控制）。
func (c *QBClient) ensureVersionKnown(ctx context.Context) bool {
	c.mu.RLock()
	known := c.version != ""
	lastTry := c.lastVersionTry
	c.mu.RUnlock()
	if known {
		return true
	}
	if time.Since(lastTry) < 30*time.Second {
		// 退避窗口内且仍未知——上次探测失败（V-1959-03: 返回已知
		// 标志——调用方可区分「已知」与「探测失败」）。
		return false
	}
	c.mu.Lock()
	c.lastVersionTry = time.Now()
	c.mu.Unlock()
	return c.detectVersion(ctx)
}

// flipV5AndRetry §59.750 ④: 404 学习式自适应——调 pause/resume 端点
// 得 404（qb 版本判定错误：调 v4 pause 打 qb5 / 调 v5 stop 打 qb4）→
// 翻转 isV5 用对侧端点重试一次。一次失败永久修正。
func (c *QBClient) flipV5AndRetry(ctx context.Context, data url.Values, action string, wasV5Endpoint bool) (*http.Response, error) {
	// §59.751 V-1957-04: 翻转原子门——每客户端最多翻转一次（并发 404 交错
	// 翻转抖动防线）；翻转后重试仍 404 则回滚并报错（原任意 404 永久
	// 翻转+重试失败被吞）。
	// §59.752/V-1959-02: 端点按 action 族映射（原写死 pause/stop——
	// ResumeTorrent 404 被重试成暂停/停止=误操作做种状态）。
	c.mu.Lock()
	if c.v5Flipped {
		c.mu.Unlock()
		return nil, c.newErr(11002, "qb endpoint 404 and version already flipped (endpoint or URL mismatch?)")
	}
	c.isV5 = !wasV5Endpoint
	flipped := c.isV5
	c.v5Flipped = true
	c.mu.Unlock()
	c.logger.Info("qb endpoint 404, version flipped and retry",
		zap.String("client", c.cfg.Name),
		zap.String("action", action),
		zap.Bool("isV5_now", flipped))
	// pause 族：v4=pause/v5=stop；resume 族：v4=resume/v5=start。
	var alt string
	if action == "resume" {
		if flipped {
			alt = "/api/v2/torrents/start"
		} else {
			alt = "/api/v2/torrents/resume"
		}
	} else {
		if flipped {
			alt = "/api/v2/torrents/stop"
		} else {
			alt = "/api/v2/torrents/pause"
		}
	}
	resp, err := c.postForm(ctx, alt, data)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode == http.StatusNotFound {
		// 重试仍 404：回滚翻转（版本判定错误不是根因——端点/URL 问题）。
		httpclient.DrainBody(resp)
		c.mu.Lock()
		c.isV5 = wasV5Endpoint
		c.mu.Unlock()
		return nil, c.newErr(11002, "qb endpoint 404 on both v4/v5 paths (URL or endpoint mismatch)")
	}
	return resp, nil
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

func (c *QBClient) buildMultipartBody(ctx context.Context, torrentData []byte, opts model.AddTorrentOptions) (*bytes.Buffer, string, error) {
	// §59.751 V-1957-01/§59.752 V-1959-03: add 参数分叉依赖 isV5/
	// webapiAtLeast——版本未知时先重测；探测仍失败则报错（诚实失败
	// 优于静默按 v4 投参——add_paused 失效/全量校验的隐性行为破坏）。
	if !c.ensureVersionKnown(ctx) {
		return nil, "", c.newErr(11002, "qb 版本未知（探测失败·30s 退避内）——拒绝按默认版本投参（AddFromFile）")
	}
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
