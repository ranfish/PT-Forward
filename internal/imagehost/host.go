package imagehost

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"time"

	"github.com/ranfish/pt-forward/internal/httpclient"
	"github.com/ranfish/pt-forward/internal/middleware"
)

// toURL 把字符串转 *url.URL（供 Manager.SetProxy 用）
func toURL(raw string) *url.URL {
	u, err := url.Parse(raw)
	if err != nil {
		return nil
	}
	return u
}

type ImageHost interface {
	Name() string
	Upload(ctx context.Context, data []byte, filename string) (*UploadResult, error)
	Rehost(ctx context.Context, sourceURL string) (*UploadResult, error)
	HealthCheck(ctx context.Context) error
	// SetTransport 09 刀1: Manager.Register 时一次性注入 transportSwitcher
	// （此后 Transport 字段只读——零并发写 race·动态代理切换由 switcher
	// 内部锁保证）。替代 v0.0.256 的全局 DefaultTransport 临时替换。
	SetTransport(rt http.RoundTripper)
}

type UploadResult struct {
	URL       string `json:"url"`
	BBCode    string `json:"bbcode"`
	DeleteKey string `json:"delete_key,omitempty"`
	HostName  string `json:"host_name"`
}

// downloadClient §59.704 方案 A: rehost 源图下载专用直连 client——显式
// 零代理 Transport（不设 Proxy 字段=不吃环境变量代理，与 http.DefaultTransport
// 的 ProxyFromEnvironment 行为差异是关键）。§59.699 案 dbposter
// 〔doubaninfo.com〕直连域作源后，单 transportSwitcher〔image_host_
// use_proxy〕同时承担 download+upload 两向的矛盾暴露：上传 pixhost 需代理
// ×下载 doubaninfo 代理失效〔EOF〕。方案 A〔用户定案〕：下载/上传 transport
// 分离——下载恒直连〔与 PTGen 采集同模式：ptgen Provider 默认 client 直连
// 访问 doubaninfo API——采集通/下载不通的历史差异根源〕；上传保持
// switcher〔image_host_use_proxy 语义收窄为「图床上传代理」〕。
var downloadClient = &http.Client{
	Timeout: 60 * time.Second,
	Transport: &http.Transport{
		// 显式零代理：字段留空=不走任何代理（含环境变量）
		MaxIdleConns:        10,
		IdleConnTimeout:     90 * time.Second,
		TLSHandshakeTimeout: 15 * time.Second,
	},
}

// downloadURL §59.704 方案 A: 源图下载恒直连（downloadClient 包级单例——
// 连接复用；签名去除 rt 入参——下载路径与代理状态彻底解耦）。
// §59.678 审计80 V-03：scheme 校验（76 定案 A 口径——ValidateSafeURL=
// scheme+host+userinfo 拒绝。sourceURL 上游=PTGen 海报〔公网〕+手动
// 转发〔管理员〕+截图产物——单管理员信任模型·scheme 面拦截）。
func downloadURL(ctx context.Context, url string) ([]byte, string, error) {
	if err := middleware.ValidateSafeURL(url); err != nil {
		return nil, "", fmt.Errorf("url rejected: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		return nil, "", fmt.Errorf("create request: %w", err)
	}
	req.Header.Set("User-Agent", httpclient.BrowserUserAgent())

	resp, err := downloadClient.Do(req)
	if err != nil {
		return nil, "", fmt.Errorf("download: %w", err)
	}
	// 09 刀2: 排空套 LimitReader（原无界 io.Copy——远端可驱动的持续推流
	// 放大；上限与 httpclient.maxDrainSize 对齐）
	defer func() {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))
		_ = resp.Body.Close()
	}()

	if resp.StatusCode != http.StatusOK {
		return nil, "", fmt.Errorf("download status %d", resp.StatusCode)
	}

	data, err := io.ReadAll(io.LimitReader(resp.Body, 50<<20))
	if err != nil {
		return nil, "", fmt.Errorf("read body: %w", err)
	}

	filename := "image.jpg"
	if ct := resp.Header.Get("Content-Type"); ct == "image/png" {
		filename = "image.png"
	}

	return data, filename, nil
}
