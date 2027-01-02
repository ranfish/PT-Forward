package adapter

import (
	"net/http"

	"github.com/ranfish/pt-forward/internal/browser"
	"github.com/ranfish/pt-forward/internal/httpclient"
	"github.com/ranfish/pt-forward/internal/metadata/extract"
	"github.com/ranfish/pt-forward/internal/model"
	"go.uber.org/zap"
)

type HTTPDoer struct {
	Client *http.Client
}

func NewHTTPDoer() *HTTPDoer {
	return &HTTPDoer{
		Client: httpclient.NewSiteHTTPClient(httpclient.SiteHTTPConfig{}),
	}
}

func NewHTTPDoerWithSite(proxyURL string, skipSSLVerify bool, tlsPretend ...string) *HTTPDoer {
	cfg := httpclient.SiteHTTPConfig{
		ProxyURL:      proxyURL,
		SkipSSLVerify: skipSSLVerify,
	}
	if len(tlsPretend) > 0 {
		cfg.TLSPretend = tlsPretend[0]
	}
	return &HTTPDoer{
		Client: httpclient.NewSiteHTTPClient(cfg),
	}
}

// Factory 按框架名创建 adapter 实例。
// §56.13 方案 B: engine 可选注入到 NexusPHP/Unit3D 等 HTML 框架的 adapter。
// §59.336: browser 可选注入到 NexusPHP adapter（详情页 fallback）。
type Factory struct {
	logger  *zap.Logger
	engine  *extract.Engine
	browser *browser.Fetcher
}

// NewFactory 创建 adapter 工厂。engine/browser 可为 nil
// （engine nil 退化为 legacy regexp；browser nil 不启用 fallback）。
func NewFactory(logger *zap.Logger, engine *extract.Engine) *Factory {
	return &Factory{logger: logger, engine: engine}
}

// SetBrowserFetcher 注入浏览器获取器（§59.336）。
// 容器无 Chromium 时保持 nil——fallback 优雅降级为纯 HTTP。
func (f *Factory) SetBrowserFetcher(b *browser.Fetcher) { f.browser = b }

func (f *Factory) Create(framework string, doer *HTTPDoer) model.SiteAdapter {
	switch framework {
	case "nexusphp":
		a := NewNexusPHPAdapter(doer, f.logger)
		if f.engine != nil {
			a.SetEngine(f.engine)
		}
		if f.browser != nil {
			a.SetBrowserFetcher(f.browser)
		}
		return a
	case "tnode":
		return NewTNodeAdapter(doer, f.logger)
	case "yemapt":
		return NewYemaptAdapter(doer, f.logger)
	case "mteam":
		return NewMTeamAdapter(doer, f.logger)
	case "cola":
		// §59.460 附五（刀2）: 可乐独立架构 adapter——与 MTeamAdapter 平级，
		// 共享 mtorrentCore 协议层（M-Team 兼容面契约）；可乐特化（Web 面
		// 详情/promotion/myPeerStatus 简名/搜索单轮）全部在 ColaAdapter。
		return NewColaAdapter(doer, f.logger)
	case "cangbao":
		// §59.868: 藏宝阁专用 adapter——自定义 SPA+JSON API 站（非 NP）。
		// 根因：takeupload.php 收 NP multipart 静默 fallback SPA 壳 →
		// nexusphp adapter HTML 解析「未知响应」。新契约=POST /api/torrents
		// （file+meta JSON·Bearer token）。
		return NewCangbaoAdapter(doer, f.logger)
	case "piggo":
		// §59.538/§59.540: 猪猪令牌 API adapter（Vite SPA 改版后 API 通道）
		// ——Bearer+/v1/api+信封；CF 指纹墙走 sites.tls_pretend='chrome'
		// （provider 透传 azuretls 通道·零 adapter 侧处理）。
		return NewPiggoAdapter(doer, f.logger)
	case "sunnypt":
		// §59.749: 阳光 API adapter（2026-12 改版 Next.js+独立 REST API——
		// api.sunnypt.top/api/v1/mp + X-API-Key；RSS 兼容端点 token 通道）。
		return NewSunnyPTAdapter(doer, f.logger)
	case "hdarea":
		// 好大统一 API 网关 adapter（2026-11-12 刀1·hdarea-api.md）：
		// 独立方言层（不 import mtorrentCore）+ apihelper 机制层。
		// API-only 零 web 双路——回退阀=sites.framework 字段应急回 nexusphp。
		return NewHDAreaAdapter(doer, f.logger)
	case "hxpt":
		// 好学 API adapter（§59.533 刀2·2026-11-15）：站方改版离开 NP
		// （Next.js + /api/v1 REST·cookie 同域直用）。API-only——
		// 回退阀=sites.framework 字段应急回 nexusphp。
		return NewHxptAdapter(doer, f.logger)
	case "unit3d":
		a := NewUnit3DAdapter(doer, f.logger)
		if f.engine != nil {
			a.SetEngine(f.engine)
		}
		return a
	case "gazelle":
		return NewGazelleAdapter(doer, f.logger)
	case "rousi":
		return NewRousiAdapter(doer, f.logger)
	case "luminance":
		return NewGenericAdapter("luminance", doer, f.logger)
	default:
		return NewGenericAdapter(framework, doer, f.logger)
	}
}

type FrameworkDefault struct {
	HashStrategy        string
	SizeStrategy        string
	IDStrategy          string
	IDPattern           string
	DownloadURLTemplate string
	RequiresSideLoading bool
}

var FrameworkDefaults = map[string]FrameworkDefault{
	"nexusphp": {
		HashStrategy:        "guid",
		SizeStrategy:        "enclosure",
		IDStrategy:          "query_param",
		IDPattern:           "id",
		DownloadURLTemplate: "download.php?id={id}&passkey={passkey}",
	},
	"unit3d": {
		HashStrategy:        "fake_from_id",
		SizeStrategy:        "desc_regex",
		IDStrategy:          "link_regex",
		IDPattern:           `/torrent/(\d+)`,
		RequiresSideLoading: true,
	},
	"gazelle": {
		HashStrategy:        "bencode",
		SizeStrategy:        "bencode",
		IDStrategy:          "link_regex",
		IDPattern:           `torrents\.php\?torrentid=(\d+)`,
		RequiresSideLoading: true,
	},
	"mteam": {
		HashStrategy: "guid",
		SizeStrategy: "enclosure",
		IDStrategy:   "query_param",
		IDPattern:    "id",
	},
	// §59.460 附三: 可乐 RSS（torrentrss.php?passkey= 站方自述 NexusPHP
	// 兼容格式）——guid=详情页 URL（/torrents/{id} 非 40hex → IsFakeHash
	// 自动 true 走侧载链算真 hash，肉丝同款）；id 提取用 guid_regex
	// （link 是 /feeds/downloads/{passkey}/{id} 路径形态，query_param
	// 恒 miss；guid 路径不含 passkey 更稳定）。
	"cola": {
		HashStrategy:        "guid",
		SizeStrategy:        "enclosure",
		IDStrategy:          "guid_regex",
		IDPattern:           `/torrents/(\d+)`,
		RequiresSideLoading: true,
	},
	// §59.868 附: cangbao——藏宝阁 JSON API 站（SPA）。RSS link 若为
	// API 下载路径 /api/torrents/{id}/download → path 形态 ID 提取用
	// guid_regex（guid 非 40hex→IsFakeHash→侧载真 hash·可乐同款）。
	"cangbao": {
		HashStrategy:        "guid",
		SizeStrategy:        "enclosure",
		IDStrategy:          "guid_regex",
		IDPattern:           `/torrents/(\d+)`,
		RequiresSideLoading: true,
		DownloadURLTemplate: "api/torrents/{id}/download",
	},
	"luminance": {
		HashStrategy:        "xml_tag",
		SizeStrategy:        "xml_tag",
		IDStrategy:          "query_param",
		IDPattern:           "id",
		RequiresSideLoading: true,
	},
	"tnode": {
		HashStrategy:        "guid",
		SizeStrategy:        "enclosure",
		IDStrategy:          "query_param",
		IDPattern:           "id",
		DownloadURLTemplate: "download.php?id={id}&passkey={passkey}",
	},
	"yemapt": {
		HashStrategy:        "guid",
		SizeStrategy:        "enclosure",
		IDStrategy:          "query_param",
		IDPattern:           "id",
		DownloadURLTemplate: "download.php?id={id}&passkey={passkey}",
	},
	"rousi": {
		HashStrategy: "guid",
		SizeStrategy: "enclosure",
		IDStrategy:   "path_segment",
		IDPattern:    "uuid",
	},
	// §59.752/V-1955-01: sunnypt 新装链——RSS link 是 /torrent/{id} 路径
	// 形态（path_segment）+ guid/enclosure。原缺注册：SeedSites 落
	// generic 的 query_param——新装 RSS 解析不出种子 ID（migration 211
	// 条件 framework!='sunnypt' 跳过——仅升级环境修复）。
	"sunnypt": {
		HashStrategy: "guid",
		SizeStrategy: "enclosure",
		IDStrategy:   "path_segment",
		IDPattern:    "id",
	},
	"generic": {
		HashStrategy: "guid",
		SizeStrategy: "enclosure",
		IDStrategy:   "query_param",
		IDPattern:    "id",
	},
}

// RegisterSiteRateLimit §59.340 C: 站点级获取 RPS 注册到全局 limiter
// （provider.GetAdapter 一处接线；Domain 原样传入——12 刀1：内部经
// OriginKey 规范化·调用方禁手搓 key/禁 TrimPrefix 去 scheme〔V-01〕）。
func RegisterSiteRateLimit(domain string, rps float64) {
	// 12 刀1（v0.0.1654）: 删 TrimPrefix 手搓裸 domain——原实现把
	// site.Domain 剥成裸域写入，而请求侧 Acquire 用 https://host 桶
	// ——key 永不相等·配置失效（V-01·keepfrds 4/min 跑成 30/min）。
	// Domain 原样传入，DomainRateLimiter 内部 OriginKey 统一收敛。
	windowSecs := 60
	httpclient.GlobalLimiter.SetDomainConfig(domain, httpclient.DomainLimitConfig{
		MaxReqs:       int(rps * float64(windowSecs)),
		WindowSecs:    windowSecs,
		MaxConcurrent: 2,
	})
}
