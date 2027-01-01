// Package publish §59.859 刀二（B''）: 发布投递截图终检——收口单点。
//
// 治 §59.858 刀一未覆盖的兜底路径（attempts≥3 放行的源图列/legacy 混合
// 缓存/远程 rehost 403 保留/manual 链源图）与一切未来未知通道：任何到达
// 发布投递的截图 URL 必须是可信图源域（pixhost 家族/doubaninfo）。
//
// 挂载：executeUploadAndDedup 审核门后、pubReq 构造前——**改写
// uc.meta.Screenshots**（四通道单点：pubReq 构造/表单截图域/desc 内嵌/
// cola 注入四者各自重 parseScreenshotsCol(meta.Screenshots)）。
//
// 核心流程：全可信快路径 no-op → per-hash singleflight（67 站并发——首站
// 做功·余站锁内重读采纳·全站共享一次转存）→ ①黑名单剔除（任何策略）→
// ②非可信域凭证转存（source_direct 豁免〔用户定案·显式策略尊重〕）→
// ③清洗后 < MinScreenshots 且发生过剔除 → 拦发（failed+错误信息·cola 门
// §59.841 附三同型先例）→ ④写回三件（行/簇/缓存 update-only 防撤销）。
//
// 凭证链（§59.859 探针实证）：HDSky 防盗链=Referer 制（站点域/自引用
// 三形态全 200）·天空=hdsky.me（来源站即图片域本站）——URL host → sites
// 表 Domain/BaseURL host 反查 → cookie+Referer=BaseURL（无 site 行→自引用
// origin）+§59.156 单点代理 → 下载 → Manager 按字节上传 → 新 URL 替换。
package publish

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"strings"
	"sync"
	"time"

	"github.com/ranfish/pt-forward/internal/httpclient"
	"github.com/ranfish/pt-forward/internal/middleware"
	"github.com/ranfish/pt-forward/internal/model"
	"github.com/ranfish/pt-forward/internal/setting"
	"github.com/ranfish/pt-forward/internal/site"
	"go.uber.org/zap"
)

const (
	// shotImageMaxBytes 单图下载上限（对齐 imagehost downloadURL 50MB 口径）。
	shotImageMaxBytes = 50 << 20
	// shotDownloadTimeout 凭证下载单图超时（§59.403 命名常量纪律）。
	shotDownloadTimeout = 30 * time.Second
)

// finalCheckScreenshots §59.859 B'': 截图终检。blocked=true 时 failMsg 为
// 站级失败文案（拦发）；否则 uc.meta.Screenshots 已是净列（或无需处理）。
// never-worse 三边界：空列 no-op（音乐等）；全可信 no-op（健康本地链常态·
// 零开销快路径）；零剔除不拦（空输入/全保留不受拦发影响）。
func (e *PublishExecutor) finalCheckScreenshots(ctx context.Context, uc *executeUploadContext) (failMsg string, blocked bool) {
	if uc == nil || uc.meta == nil || uc.in.InfoHash == "" {
		return "", false
	}
	urls := parseScreenshotsCol(uc.meta.Screenshots)
	if len(urls) == 0 {
		return "", false // 空列——无输入无动作
	}
	if AllScreenshotsTrusted(urls) {
		return "", false // 全可信——零开销快路径
	}

	// source_direct 豁免（用户定案）：显式「来源站截图直用」→ 跳过凭证转
	// 存（黑名单剔除不豁免——模板图非种子截图·数据污染与策略无关）。
	sourceDirect := e.imageHostStrategyNow(ctx) == "source_direct"

	// per-hash singleflight（67 站并发——首站做功·余站锁内重读采纳）。
	muAny, _ := e.shotCleanMu.LoadOrStore(uc.in.InfoHash, &sync.Mutex{})
	mu := muAny.(*sync.Mutex)
	mu.Lock()
	defer mu.Unlock()

	// 锁内重读列（首站可能已写回净列——WriteBrief 全站共享一次转存）。
	fresh, freshRaw, ok := e.reloadScreenshots(ctx, uc.meta)
	if !ok {
		fresh, freshRaw = urls, uc.meta.Screenshots // 行不可读（极端）——以内存态为基（保守=现状）
	}
	if AllScreenshotsTrusted(fresh) {
		uc.meta.Screenshots = freshRaw // 采纳净列（四通道全吃）
		return "", false
	}

	// ① 黑名单剔除（任何策略）
	kept, templates := FilterTemplateScreenshots(fresh)

	// ② 非可信域 → 凭证转存（source_direct 豁免）
	var rehosted, failed int
	final := make([]string, 0, len(kept))
	var allSites []model.Site
	if !sourceDirect {
		if err := e.db.WithContext(ctx).Find(&allSites).Error; err != nil {
			e.logger.Warn("screenshot final check: sites load failed",
				zap.String("hash", hash10(uc.in.InfoHash)), zap.Error(err))
		}
	}
	for _, u := range kept {
		if sourceDirect || IsTrustedImageSource(u) {
			final = append(final, u)
			continue
		}
		newURL, err := e.credentialRehost(ctx, u, matchSiteByImageURL(allSites, u))
		if err != nil {
			failed++
			e.logger.Warn("screenshot credential rehost failed, dropping",
				zap.String("hash", hash10(uc.in.InfoHash)),
				zap.String("url", u[:min(80, len(u))]),
				zap.Error(err))
			continue
		}
		rehosted++
		final = append(final, newURL)
	}

	// ③ 拦发：清洗后 < Min 且发生过剔除（never-worse：零剔除不拦）
	dropped := len(fresh) - len(final)
	if dropped > 0 && len(final) < MinScreenshots {
		return fmt.Sprintf("截图不足：终检清洗后仅 %d 张（剔除模板 %d·转存失败 %d）——请检查截图链/图床凭证后重试",
			len(final), templates, failed), true
	}

	// ④ 写回三件（列变化才写——行/簇/缓存 update-only 防撤销）
	if !shotsEqual(final, fresh) {
		raw := marshalShots(final)
		e.persistCleanedShots(ctx, uc, raw)
		uc.meta.Screenshots = raw // 四通道全吃净列
	}
	e.logger.Info("screenshot final check",
		zap.String("hash", hash10(uc.in.InfoHash)),
		zap.Int("in", len(fresh)),
		zap.Int("final", len(final)),
		zap.Int("rehosted", rehosted),
		zap.Int("dropped", dropped),
		zap.Bool("source_direct", sourceDirect))
	return "", false
}

// reloadScreenshots 锁内重读截图列（info_hash+site_name 同键行）。
// ok=false=行不可读（极端——以内存态为基）。
func (e *PublishExecutor) reloadScreenshots(ctx context.Context, meta *model.TorrentMetadata) (urls []string, raw string, ok bool) {
	var row model.TorrentMetadata
	if err := e.db.WithContext(ctx).
		Where("info_hash = ? AND site_name = ?", meta.InfoHash, meta.SiteName).
		First(&row).Error; err != nil {
		return nil, "", false
	}
	return parseScreenshotsCol(row.Screenshots), row.Screenshots, true
}

// credentialRehost 单 URL 凭证转存：下载（凭证+Referer+代理）→ 按字节上传。
func (e *PublishExecutor) credentialRehost(ctx context.Context, rawURL string, s *model.Site) (string, error) {
	if e.shotDownload == nil || e.shotUpload == nil {
		return "", errors.New("download/upload hooks 未装配")
	}
	data, filename, err := e.shotDownload(ctx, rawURL, s)
	if err != nil {
		return "", fmt.Errorf("download: %w", err)
	}
	newURL, err := e.shotUpload(ctx, data, filename)
	if err != nil {
		return "", fmt.Errorf("upload: %w", err)
	}
	if newURL == "" {
		return "", errors.New("upload returned empty url")
	}
	return newURL, nil
}

// shotDownloadImage 生产实现（§59.859）: 凭证下载。§59.156 单点
// （ResolveSiteProxy+NewSiteHTTPClient）+ §59.704 口径（ValidateSafeURL）。
// 无 site 行 → 自引用 Referer（探针实证形态 C·200）+ 无 cookie 直连。
func (e *PublishExecutor) shotDownloadImage(ctx context.Context, rawURL string, s *model.Site) ([]byte, string, error) {
	if err := middleware.ValidateSafeURL(rawURL); err != nil {
		return nil, "", fmt.Errorf("url rejected: %w", err)
	}
	u, err := url.Parse(rawURL)
	if err != nil || u.Host == "" {
		return nil, "", fmt.Errorf("bad url: %w", err)
	}
	cfg := httpclient.SiteHTTPConfig{
		Domain:  hostOf(u.Host),
		Timeout: shotDownloadTimeout,
	}
	referer := u.Scheme + "://" + u.Host + "/" // 自引用 origin（探针 C·200）
	if s != nil {
		cfg.Domain = s.Domain
		cfg.ProxyURL = site.ResolveSiteProxy(e.db, ctx, s)
		cfg.SkipSSLVerify = s.SkipSSLVerify
		if s.BaseURL != "" {
			referer = s.BaseURL // 站点域 Referer（探针 B·200）
		}
	}
	client := httpclient.NewSiteHTTPClient(cfg)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil) //nolint:gosec // §59.859: 来源=screenshots 列（fetch 链刮取·已过 ValidateSafeURL）
	if err != nil {
		return nil, "", err
	}
	req.Header.Set("User-Agent", httpclient.BrowserUserAgent())
	req.Header.Set("Referer", referer)
	if s != nil && s.Cookie != "" {
		req.Header.Set("Cookie", s.Cookie)
	}
	resp, err := client.Do(req) //nolint:gosec // 同上
	if err != nil {
		return nil, "", err
	}
	// 排空套 LimitReader（imagehost downloadURL 同款——连接复用）
	defer func() {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))
		_ = resp.Body.Close()
	}()
	if resp.StatusCode != http.StatusOK {
		return nil, "", fmt.Errorf("download status %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, shotImageMaxBytes))
	if err != nil {
		return nil, "", fmt.Errorf("read body: %w", err)
	}
	if len(data) == 0 {
		return nil, "", errors.New("empty body")
	}
	return data, filenameOf(u.Path), nil
}

// shotUploadImage 生产实现（§59.859）: Manager 按字节上传
// （imagehost 现成入口——本地截图上传同通道）。
func (e *PublishExecutor) shotUploadImage(ctx context.Context, data []byte, filename string) (string, error) {
	if e.pipe == nil || e.pipe.imageHostMgr == nil {
		return "", errors.New("image host manager 未配置（策略空时未注入·§59.859 边界）")
	}
	result, err := e.pipe.imageHostMgr.Upload(ctx, data, filename)
	if err != nil {
		return "", err
	}
	if result == nil {
		return "", errors.New("upload result nil")
	}
	return result.URL, nil
}

// persistCleanedShots 写回三件（§59.859 ④）：行（同键）/簇
// （info_hash IN hashes·后写者胜 §59.63 先例）/簇缓存 update-only
// （演进一：只刷已存在锚·不建新锚——防撤销语义精确化，无锚集群无撤销面）。
func (e *PublishExecutor) persistCleanedShots(ctx context.Context, uc *executeUploadContext, raw string) {
	meta := uc.meta
	if err := e.db.WithContext(ctx).Model(&model.TorrentMetadata{}).
		Where("info_hash = ? AND site_name = ?", meta.InfoHash, meta.SiteName).
		Update("screenshots", raw).Error; err != nil {
		e.logger.Warn("screenshot final persist failed", zap.Error(err))
	}
	if uc.rv != nil && len(uc.rv.Hashes) > 0 {
		if err := e.db.WithContext(ctx).Model(&model.TorrentMetadata{}).
			Where("info_hash IN ?", uc.rv.Hashes).
			Update("screenshots", raw).Error; err != nil {
			e.logger.Warn("screenshot final cluster persist failed", zap.Error(err))
		}
	}
	if uc.rv != nil && uc.rv.ClientUID != 0 && uc.rv.SavePath != "" && uc.rv.Name != "" {
		if err := e.db.WithContext(ctx).Model(&model.ClusterScreenshotCache{}).
			Where("client_uid = ? AND save_path = ? AND name = ?", uc.rv.ClientUID, uc.rv.SavePath, uc.rv.Name).
			Update("screenshots", raw).Error; err != nil {
			e.logger.Warn("screenshot cache refresh failed", zap.Error(err))
		}
	}
}

// imageHostStrategyNow 策略读取（§59.254 动态优先→启动快照回落——刀一 A
// 接线后 settingsRepo 已注入；nil 安全）。
func (e *PublishExecutor) imageHostStrategyNow(ctx context.Context) string {
	if e.pipe == nil {
		return ""
	}
	if e.pipe.settingsRepo != nil {
		if v, err := e.pipe.settingsRepo.Get(ctx, setting.KeyImageHostStrategy); err == nil && v != "" {
			return v
		}
	}
	return e.pipe.imageHostStrategy
}

// matchSiteByImageURL URL host → sites 表反查（纯函数·可测）：
// Domain 精确/后缀 + BaseURL host 精确/后缀 四形态，最长匹配优先
// （img.hdsky.me 命中 hdsky.me 而非更短公共后缀）。miss 返回 nil
// （无凭证——下载走自引用 Referer 直连）。
func matchSiteByImageURL(sites []model.Site, rawURL string) *model.Site {
	u, err := url.Parse(rawURL)
	if err != nil || u.Host == "" {
		return nil
	}
	host := hostOf(u.Host)
	best := ""
	var found *model.Site
	for i := range sites {
		cands := []string{sites[i].Domain}
		if b, berr := url.Parse(sites[i].BaseURL); berr == nil && b.Host != "" {
			cands = append(cands, b.Host)
		}
		for _, cand := range cands {
			c := hostOf(cand)
			if c == "" {
				continue
			}
			if (host == c || strings.HasSuffix(host, "."+c)) && len(c) > len(best) {
				best = c
				found = &sites[i]
			}
		}
	}
	return found
}

// ---- 小工具（本文件私有） ----

func hostOf(h string) string {
	host := strings.ToLower(strings.TrimSpace(h))
	if i := strings.LastIndex(host, ":"); i > 0 {
		host = host[:i] // 去端口（IPv6 字面量场景不在截图域·简单切）
	}
	return host
}

func filenameOf(p string) string {
	base := path.Base(p)
	if base == "" || base == "/" || path.Ext(base) == "" {
		return "image.jpg" // imagehost downloadURL 同款默认
	}
	return base
}

func hash10(h string) string {
	return h[:min(10, len(h))]
}

func marshalShots(urls []string) string {
	if urls == nil {
		return "[]"
	}
	data, err := json.Marshal(urls)
	if err != nil {
		return "[]"
	}
	return string(data)
}

func shotsEqual(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
