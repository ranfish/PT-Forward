package imagehost

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/ranfish/pt-forward/internal/httpclient"
	"go.uber.org/zap"
)

// rePixhostDirect 从 show 页面 HTML 提取直链。
// 同时匹配 .to 和 .cc 域名，支持 jpg/jpeg/png 扩展名。
var rePixhostDirect = regexp.MustCompile(`https://img\d+\.pixhost\.(?:to|cc)/images/[^"'\s]+\.(?:jpg|jpeg|png)|https://img\d+\.pixho\.st/images/[^"'\s]+\.(?:jpg|jpeg|png)`)

// PixhostHost 支持 pixhost.cc / pixhost.to / pixho.st 三域名 fallback（§59.42）。
// pixho.st 为 pixhost 短域家族：API api.pixho.st/images 同协议（实测 200）、
// 直链形态 img3.pixho.st/images/...、show 页同结构。
// domains 按优先级排列：第一个可用域名优先使用。
type PixhostHost struct {
	client  *http.Client
	logger  *zap.Logger
	domains []string
	// §59.699: 域名偏好运行时热更（设置页写入）——Upload 并发读/
	// 设置写——mutex 保护。
	domainsMu sync.Mutex
	// transport 09 刀1: SetTransport 注入的 switcher（供 Rehost 的
	// downloadURL——下载源图与上传同代理链）。
	transport http.RoundTripper
}

func NewPixhostHost(logger *zap.Logger) *PixhostHost {
	return &PixhostHost{
		client:  &http.Client{Timeout: 180 * time.Second},
		logger:  logger,
		domains: []string{"pixhost.cc", "pixhost.to", "pixho.st"},
	}
}

func (p *PixhostHost) Name() string { return "pixhost" }

// SetTransport 09 刀1: Manager.Register 一次性注入（此后只读）。
func (p *PixhostHost) SetTransport(rt http.RoundTripper) {
	p.client.Transport = rt
	p.transport = rt
}

// SetDomainPreference §59.699: 域名偏好热更——值域 {auto, to, cc, st,
// to-only, cc-only, st-only}。auto=构造硬编码序（零变化）；X=优先 X
// （失败 fallback 其余·保持原序）；X-only=锁定 X（只试指定域——海豹
// 站规 2.2.1 白名单场景：锁 to 后不 fallback 到非白名单域）。非法值
// 静默不动（设置层已校验——防御）。
func (p *PixhostHost) SetDomainPreference(pref string) {
	p.domainsMu.Lock()
	defer p.domainsMu.Unlock()
	base := []string{"pixhost.cc", "pixhost.to", "pixho.st"}
	switch pref {
	case "auto", "":
		p.domains = base
		return
	case "to", "to-only", "cc", "cc-only", "st", "st-only":
	default:
		return
	}
	primary := strings.TrimSuffix(pref, "-only")
	// 域名映射：to→pixhost.to / cc→pixhost.cc / st→pixho.st
	var primaryDomain string
	switch primary {
	case "to":
		primaryDomain = "pixhost.to"
	case "cc":
		primaryDomain = "pixhost.cc"
	case "st":
		primaryDomain = "pixho.st"
	}
	if strings.HasSuffix(pref, "-only") {
		p.domains = []string{primaryDomain}
		return
	}
	rest := make([]string, 0, 2)
	for _, d := range base {
		if d != primaryDomain {
			rest = append(rest, d)
		}
	}
	p.domains = append([]string{primaryDomain}, rest...)
}

func (p *PixhostHost) Upload(ctx context.Context, data []byte, filename string) (*UploadResult, error) {
	var lastErr error
	p.domainsMu.Lock()
	domains := append([]string(nil), p.domains...)
	p.domainsMu.Unlock()
	for _, domain := range domains {
		result, err := p.uploadToDomain(ctx, domain, data, filename)
		if err == nil {
			return result, nil
		}
		lastErr = err
		p.logger.Debug("pixhost upload failed on domain, trying next",
			zap.String("domain", domain),
			zap.Error(err))
	}
	return nil, fmt.Errorf("pixhost upload failed on all domains: %w", lastErr)
}

func (p *PixhostHost) uploadToDomain(ctx context.Context, domain string, data []byte, filename string) (*UploadResult, error) {
	var buf bytes.Buffer
	writer := multipart.NewWriter(&buf)
	part, err := writer.CreateFormFile("img", filename)
	if err != nil {
		return nil, fmt.Errorf("create form file: %w", err)
	}
	if _, err := part.Write(data); err != nil {
		return nil, fmt.Errorf("write image data: %w", err)
	}
	if err := writer.WriteField("content_type", "1"); err != nil {
		return nil, fmt.Errorf("write content_type: %w", err)
	}
	if err := writer.WriteField("max_th_size", "320"); err != nil {
		return nil, fmt.Errorf("write max_th_size: %w", err)
	}
	if err := writer.Close(); err != nil {
		return nil, fmt.Errorf("close writer: %w", err)
	}

	apiURL := fmt.Sprintf("https://api.%s/images", domain)
	req, err := http.NewRequestWithContext(ctx, "POST", apiURL, &buf)
	if err != nil {
		return nil, fmt.Errorf("create request: %w", err)
	}
	req.Header.Set("Content-Type", writer.FormDataContentType())
	req.Header.Set("Accept", "application/json")

	resp, err := p.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("upload to %s: %w", domain, err)
	}
	defer func() { httpclient.DrainBody(resp) }()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 10<<20))
	if err != nil {
		return nil, fmt.Errorf("read response: %w", err)
	}

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("upload status %d from %s: %s", resp.StatusCode, domain, string(body))
	}

	var uploadResp struct {
		Status   string `json:"status"`
		ShowURL  string `json:"show_url"`
		ThumbURL string `json:"thumb_url"`
	}
	if err := json.Unmarshal(body, &uploadResp); err != nil {
		return nil, fmt.Errorf("parse response: %w", err)
	}
	if uploadResp.ShowURL == "" {
		return nil, fmt.Errorf("empty show_url from %s", domain)
	}

	directURL, err := p.resolveDirectURL(ctx, uploadResp.ShowURL)
	if err != nil {
		directURL = uploadResp.ShowURL
	}

	return &UploadResult{
		URL:      directURL,
		BBCode:   fmt.Sprintf("[img]%s[/img]", directURL),
		HostName: "pixhost",
	}, nil
}

func (p *PixhostHost) Rehost(ctx context.Context, sourceURL string) (*UploadResult, error) {
	// §59.704 方案 A: 下载恒直连（downloadURL 内部 downloadClient——与
	// image_host_use_proxy 状态解耦）；上传保持 p.transport〔代理〕。
	data, filename, err := downloadURL(ctx, sourceURL)
	if err != nil {
		return nil, fmt.Errorf("rehost download: %w", err)
	}
	return p.Upload(ctx, data, filename)
}

func (p *PixhostHost) HealthCheck(ctx context.Context) error {
	var lastErr error
	for _, domain := range p.domains {
		err := p.healthCheckDomain(ctx, domain)
		if err == nil {
			return nil
		}
		lastErr = err
	}
	return fmt.Errorf("pixhost all domains unhealthy: %w", lastErr)
}

func (p *PixhostHost) healthCheckDomain(ctx context.Context, domain string) error {
	req, err := http.NewRequestWithContext(ctx, "HEAD", fmt.Sprintf("https://%s/", domain), nil)
	if err != nil {
		return err
	}
	resp, err := p.client.Do(req)
	if err != nil {
		return err
	}
	defer func() { httpclient.DrainBody(resp) }()
	if resp.StatusCode >= 500 {
		return fmt.Errorf("pixhost.%s unavailable: HTTP %d", domain, resp.StatusCode)
	}
	return nil
}

func (p *PixhostHost) resolveDirectURL(ctx context.Context, showURL string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", showURL, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", httpclient.BrowserUserAgent())

	resp, err := p.client.Do(req)
	if err != nil {
		return "", err
	}
	defer func() { httpclient.DrainBody(resp) }()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 10<<20))
	if err != nil {
		return "", err
	}

	match := rePixhostDirect.FindString(string(body))
	if match == "" {
		return "", fmt.Errorf("direct URL not found")
	}
	return match, nil
}
