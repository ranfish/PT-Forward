package cloudfp

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sync"
	"time"

	"github.com/ranfish/pt-forward/internal/httpclient"
	"github.com/ranfish/pt-forward/internal/middleware"
	"github.com/ranfish/pt-forward/internal/model"
	"go.uber.org/zap"
	"gorm.io/gorm"
)

type Service struct {
	db     *gorm.DB
	logger *zap.Logger
	client *http.Client

	mu      sync.RWMutex
	config  *model.CloudFPConfig
	breaker *circuitBreaker
	stopCh  chan struct{}
	stopped bool
}

func NewService(db *gorm.DB, logger *zap.Logger) *Service {
	s := &Service{
		db:     db,
		logger: logger.With(zap.String("component", "cloudfp")),
		client: &http.Client{Timeout: 10 * time.Second},
		breaker: &circuitBreaker{
			maxFailures:  5,
			recoveryTime: 30 * time.Second,
		},
		stopCh: make(chan struct{}),
	}
	s.reloadConfig()
	return s
}

func (s *Service) reloadConfig() {
	var cfg model.CloudFPConfig
	if err := s.db.First(&cfg, 1).Error; err != nil {
		s.mu.Lock()
		s.config = nil
		s.mu.Unlock()
		return
	}
	s.mu.Lock()
	s.config = &cfg
	if cfg.RequestTimeoutSec > 0 {
		s.client.Timeout = time.Duration(cfg.RequestTimeoutSec) * time.Second
	}
	s.mu.Unlock()
}

func (s *Service) IsEnabled() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.config != nil && s.config.Enabled
}

func (s *Service) getBaseURL() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.config == nil {
		return ""
	}
	return s.config.BaseURL
}

func (s *Service) getToken() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.config == nil {
		return ""
	}
	return s.config.APIToken
}

const cloudFPLookupBatchSize = 400

func (s *Service) BatchLookup(ctx context.Context, piecesHashes []string, targetSites []string) (map[string][]model.CloudFPMatch, error) {
	if !s.isEnabled() {
		return nil, nil
	}
	if !s.breaker.allow() {
		return nil, fmt.Errorf("circuit breaker open")
	}

	// 分批查询（PT-IDX API 限制每次最多 500 个）
	if len(piecesHashes) <= cloudFPLookupBatchSize {
		matches, err := s.singleLookup(ctx, piecesHashes, targetSites)
		if err != nil {
			s.breaker.recordFailure()
			return nil, err
		}
		s.breaker.recordSuccess()
		return matches, nil
	}

	allMatches := make(map[string][]model.CloudFPMatch)
	for i := 0; i < len(piecesHashes); i += cloudFPLookupBatchSize {
		end := i + cloudFPLookupBatchSize
		if end > len(piecesHashes) {
			end = len(piecesHashes)
		}
		batch := piecesHashes[i:end]
		matches, err := s.singleLookup(ctx, batch, targetSites)
		if err != nil {
			s.breaker.recordFailure()
			return nil, err
		}
		for k, v := range matches {
			allMatches[k] = append(allMatches[k], v...)
		}
	}
	s.breaker.recordSuccess()
	return allMatches, nil
}

func (s *Service) singleLookup(ctx context.Context, piecesHashes []string, targetSites []string) (map[string][]model.CloudFPMatch, error) {
	body, _ := json.Marshal(map[string]interface{}{
		"pieces_hashes": piecesHashes,
		"target_sites":  targetSites,
	})

	respBody, err := s.doRequest(ctx, "POST", "/api/v1/fingerprints/lookup", body)
	if err != nil {
		return nil, err
	}

	var resp struct {
		Matches map[string][]model.CloudFPMatch `json:"matches"`
	}
	if err := json.Unmarshal(respBody, &resp); err != nil {
		return nil, fmt.Errorf("parse lookup response: %w", err)
	}
	return resp.Matches, nil
}

func (s *Service) ReportDeleted(ctx context.Context, reports []model.CloudFPDeleteReport) error {
	if !s.isEnabled() {
		return nil
	}
	body, _ := json.Marshal(map[string]interface{}{"reports": reports})
	_, err := s.doRequest(ctx, "POST", "/api/v1/fingerprints/report-deleted", body)
	return err
}

func (s *Service) UploadRecords(ctx context.Context, records []model.CloudFPContribute) error {
	if !s.isEnabled() {
		return nil
	}
	body, _ := json.Marshal(map[string]interface{}{"records": records})
	_, err := s.doRequest(ctx, "POST", "/api/v1/fingerprints/contribute", body)
	return err
}

func (s *Service) TestConnection(ctx context.Context) error {
	baseURL := s.getBaseURL()
	if baseURL == "" {
		return fmt.Errorf("cloud FP service not configured")
	}
	_, err := s.doRequest(ctx, "GET", "/api/v1/health", nil)
	return err
}

func (s *Service) isEnabled() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.config != nil && s.config.Enabled
}

// maxRespBodySize 云端指纹服务响应读上限（1 MiB·原内联 1<<20 提常量——
// 附录A 命名常量精神）。
const maxRespBodySize = 1 << 20

func (s *Service) doRequest(ctx context.Context, method, path string, body []byte) ([]byte, error) {
	baseURL := s.getBaseURL()
	if baseURL == "" {
		return nil, fmt.Errorf("cloud FP service not configured")
	}
	// §59.676 审计78 V-03：消费点 scheme 校验（76 教训第三接线点——
	// update/test 只拦新增与显式变更·存量未校验配置的定时查询链在此兜底；
	// 私网放行=PT-IDX 自托管形态·协议滥用面（file/gopher）拦截）。
	if err := middleware.ValidateSafeURL(baseURL); err != nil {
		return nil, fmt.Errorf("cloud fp baseURL invalid: %w", err)
	}

	url := baseURL + path
	var bodyReader io.Reader
	if body != nil {
		bodyReader = bytes.NewReader(body)
	}

	req, err := http.NewRequestWithContext(ctx, method, url, bodyReader)
	if err != nil {
		return nil, fmt.Errorf("create request: %w", err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	token := s.getToken()
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}

	var lastErr error
	for attempt := 0; attempt < 2; attempt++ {
		resp, err := s.client.Do(req)
		if err != nil {
			lastErr = fmt.Errorf("request failed: %w", err)
			if attempt == 0 {
				req.Body = io.NopCloser(bytes.NewReader(body))
				continue
			}
			return nil, lastErr
		}

		respBody, err := io.ReadAll(io.LimitReader(resp.Body, maxRespBodySize))
		// 审计 51 精读核验（51 篇清单外新发现）：读满上限时残余 body 未排空
		// →连接不可复用（09 铁律「ReadBody+DrainBody 成对」漏网点——09 收编
		// 17 处裸 ReadAll 时此处因带 LimitReader 漏网）。排空保连接复用。
		if len(respBody) >= maxRespBodySize {
			httpclient.DrainBody(resp)
		}
		_ = resp.Body.Close()

		if err != nil {
			return nil, fmt.Errorf("read response: %w", err)
		}

		if resp.StatusCode >= 500 {
			lastErr = fmt.Errorf("server error: HTTP %d", resp.StatusCode)
			if attempt == 0 {
				req.Body = io.NopCloser(bytes.NewReader(body))
				continue
			}
			return nil, lastErr
		}
		if resp.StatusCode >= 400 {
			return nil, fmt.Errorf("client error: HTTP %d: %s", resp.StatusCode, string(respBody))
		}
		return respBody, nil
	}
	return nil, lastErr
}

func (s *Service) IsBreakerOpen() bool {
	s.breaker.mu.Lock()
	defer s.breaker.mu.Unlock()
	return s.breaker.failureCount >= s.breaker.maxFailures &&
		time.Since(s.breaker.lastFailureTime) <= s.breaker.recoveryTime
}

func (s *Service) Close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.stopped {
		close(s.stopCh)
		s.stopped = true
	}
}

type circuitBreaker struct {
	mu              sync.Mutex
	failureCount    int
	lastFailureTime time.Time
	maxFailures     int
	recoveryTime    time.Duration
}

func (cb *circuitBreaker) allow() bool {
	cb.mu.Lock()
	defer cb.mu.Unlock()
	if cb.failureCount >= cb.maxFailures {
		if time.Since(cb.lastFailureTime) > cb.recoveryTime {
			cb.failureCount = 0
			return true
		}
		return false
	}
	return true
}

func (cb *circuitBreaker) recordSuccess() {
	cb.mu.Lock()
	defer cb.mu.Unlock()
	cb.failureCount = 0
}

func (cb *circuitBreaker) recordFailure() {
	cb.mu.Lock()
	defer cb.mu.Unlock()
	cb.failureCount++
	cb.lastFailureTime = time.Now()
}
