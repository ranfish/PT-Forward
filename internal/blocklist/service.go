// Package blocklist §59.792: TR 屏蔽PCDN黑名单服务。
// 链：定时从 GitHub 拉黑名单 → hash 对比 → 变更则推送全部启用 TR。
package blocklist

import (
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"time"

	"github.com/ranfish/pt-forward/internal/client"
	"github.com/ranfish/pt-forward/internal/client/transmission"
	"github.com/ranfish/pt-forward/internal/setting"
	"go.uber.org/zap"
	"gorm.io/gorm"
)

const (
	// sourceURL §59.792: 黑名单源〔硬编码——改项目=发版·用户定案〕。
	sourceURL = "https://raw.githubusercontent.com/jqtmviyu/Transmission-block-xunlei-pcdn/main/transmission_blacklist.gz"
	// 本地存储〔data/cache/blocklist/——artifacts 先例同域〕。
	FileName     = "transmission_blacklist.gz"
	fetchTimeout = 30 * time.Second
)

// Service 黑名单拉取+推送服务。
type Service struct {
	settings *setting.Repository
	db       *gorm.DB
	mgr      *client.Manager
	logger   *zap.Logger
}

func NewService(settings *setting.Repository, db *gorm.DB, mgr *client.Manager, logger *zap.Logger) *Service {
	return &Service{settings: settings, db: db, mgr: mgr, logger: logger}
}

// localPath 本地黑名单文件路径。
func (s *Service) localPath() string {
	return filepath.Join("data", "cache", "blocklist", FileName)
}

// proxyEnabled §59.792: tr_blocklist_use_proxy 开关〔§59.280 复刻〕。
func (s *Service) proxyEnabled(ctx context.Context) (bool, string) {
	if v, err := s.settings.Get(ctx, "tr_blocklist_use_proxy"); err == nil && v == "true" {
		if p, pErr := s.settings.Get(ctx, "httpProxy"); pErr == nil && p != "" {
			return true, p
		}
	}
	return false, ""
}

// newHTTPClient 代理感知的拉取 client〔挂起防御 30s 硬超时〕。
func (s *Service) newHTTPClient(ctx context.Context) *http.Client {
	tr := &http.Transport{}
	if use, proxy := s.proxyEnabled(ctx); use {
		if u, err := url.Parse(proxy); err == nil {
			tr.Proxy = http.ProxyURL(u)
			s.logger.Info("blocklist: using proxy", zap.String("proxy", proxy))
		}
	}
	return &http.Client{Timeout: fetchTimeout, Transport: tr}
}

// fileHash 本地文件 hash〔空文件/不存在返回空〕。
func (s *Service) fileHash() string {
	b, err := os.ReadFile(s.localPath())
	if err != nil || len(b) == 0 {
		return ""
	}
	return fmt.Sprintf("%x", sha256.Sum256(b))
}

// Fetch 拉取黑名单到本地。返回 (changed bool, err error)。
// hash 对比：内容未变返回 changed=false〔省无谓推送〕。
func (s *Service) Fetch(ctx context.Context) (bool, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", sourceURL, nil)
	if err != nil {
		return false, fmt.Errorf("build request: %w", err)
	}
	resp, err := s.newHTTPClient(ctx).Do(req)
	if err != nil {
		return false, fmt.Errorf("fetch: %w", err)
	}
	defer func() { _, _ = io.Copy(io.Discard, resp.Body) }()
	if resp.StatusCode != http.StatusOK {
		return false, fmt.Errorf("fetch: HTTP %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 100<<20))
	if err != nil {
		return false, fmt.Errorf("read body: %w", err)
	}
	if len(body) == 0 {
		return false, fmt.Errorf("empty body")
	}
	// 非 gzip 形态防御（源方变更内容格式）——0x1f8b gzip magic
	if body[0] != 0x1f || body[1] != 0x8b {
		s.logger.Warn("blocklist: source is not gzip format", zap.Int("len", len(body)))
	}
	newHash := fmt.Sprintf("%x", sha256.Sum256(body))
	if newHash == s.fileHash() {
		return false, nil // 未变更——省推送
	}
	// gosec G301: 0750 目录权限。
	if err := os.MkdirAll(filepath.Dir(s.localPath()), 0o750); err != nil {
		return false, fmt.Errorf("mkdir: %w", err)
	}
	// gosec G306: 0600 文件权限。
	if err := os.WriteFile(s.localPath(), body, 0o600); err != nil {
		return false, fmt.Errorf("write: %w", err)
	}
	s.logger.Info("blocklist: fetched", zap.Int("bytes", len(body)), zap.String("hash", newHash[:16]))
	return true, nil
}

// ServeFile 静态文件服务（本地端点 handler 用）。
func (s *Service) ServeFile(w http.ResponseWriter, r *http.Request) {
	p := s.localPath()
	if _, err := os.Stat(p); err != nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "application/gzip")
	http.ServeFile(w, r, p)
}

// EnabledTRs 全部启用黑名单的 TR 实例。
func (s *Service) EnabledTRs(ctx context.Context) []*transmission.TRClient {
	var cfgs []struct {
		ID uint
	}
	if err := s.db.WithContext(ctx).Table("clients").
		Where("type = ? AND tr_blocklist_enabled = ? AND enabled = ?", "transmission", true, true).
		Find(&cfgs).Error; err != nil {
		s.logger.Warn("blocklist: query enabled TRs failed", zap.Error(err))
		return nil
	}
	var out []*transmission.TRClient
	for _, c := range cfgs {
		if cl, err := s.mgr.Get(c.ID); err == nil {
			if tr, ok := cl.(*transmission.TRClient); ok {
				out = append(out, tr)
			}
		}
	}
	return out
}

// PushAll 推送全部启用 TR（blocklistURL 为本地端点地址）。
// 逐实例〔§59.792 ⑥〕：session-set + blocklist-update + size 日志。
func (s *Service) PushAll(ctx context.Context, blocklistURL string) []PushResult {
	var results []PushResult
	for _, tr := range s.EnabledTRs(ctx) {
		res := PushResult{ClientID: tr.GetID()}
		if err := tr.SetBlocklist(ctx, blocklistURL, true); err != nil {
			res.Error = err.Error()
			results = append(results, res)
			continue
		}
		size, err := tr.BlocklistUpdate(ctx)
		if err != nil {
			res.Error = err.Error()
		} else {
			res.Rules = size
		}
		results = append(results, res)
		s.logger.Info("blocklist: pushed", zap.Uint("client", tr.GetID()), zap.Int64("rules", size), zap.String("err", res.Error))
	}
	return results
}

// DisableAll §59.792 b 语义: 全部禁用（关闭功能时 TR 立即停用）。
func (s *Service) DisableAll(ctx context.Context) {
	for _, tr := range s.EnabledTRs(ctx) {
		if err := tr.SetBlocklist(ctx, "", false); err != nil {
			s.logger.Warn("blocklist: disable failed", zap.Uint("client", tr.GetID()), zap.Error(err))
		}
	}
}

// DownloadURL §59.793: 黑名单下载地址单点〔三路径统一〕——
// settings blocklist_download_url 非空优先〔用户显式 TR 视角地址
// ——bridge 网络形态〕；空=调用方自动推导〔host 网络形态正确〕。
func (s *Service) DownloadURL(ctx context.Context, fallback string) string {
	if v, err := s.settings.Get(ctx, "blocklist_download_url"); err == nil && v != "" {
		return v
	}
	return fallback
}

// PushResult 推送结果（手动触发/cron 日志观测）。
type PushResult struct {
	ClientID uint
	Rules    int64
	Error    string
}
