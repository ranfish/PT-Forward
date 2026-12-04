package notification

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/ranfish/pt-forward/internal/httpclient"
	"github.com/ranfish/pt-forward/internal/model"
	"go.uber.org/zap"
	"gorm.io/gorm"
)

type Service struct {
	db     *gorm.DB
	logger *zap.Logger
	client *http.Client

	// §59.292 附: 时钟注入（测试时区 flake 修复——CI UTC 03:2x 命中
	// 03:00-04:00 窗口而本地 CST 不中的双环境飘移；nil=time.Now）
	nowFn func() time.Time

	// 审计 50 刀2（§16.3b.8）：聚合引擎（batch/digest 三档+Flush）+全局默认模式。
	aggregator *Aggregator
	defaults   map[string]string
}

func NewService(db *gorm.DB, logger *zap.Logger) *Service {
	s := &Service{
		db:       db,
		logger:   logger,
		client:   &http.Client{Timeout: 15 * time.Second},
		defaults: map[string]string{}, // 全局默认模式（空=全 realtime——设置侧接线）
	}
	// 刀2：聚合引擎（flushFn 闭包=通道查找+健康门+failover+sendToChannel+record）
	s.aggregator = newAggregator(logger, nil, s.flushAggregated)
	return s
}

// SetDefaults 全局默认模式注入（设置侧接线——JSON {"event.*": "batch"}）。
func (s *Service) SetDefaults(defaults map[string]string) {
	if defaults != nil {
		s.defaults = defaults
	}
}

// Close 优雅关闭（#425：flush 所有未发送 batch/digest 防丢）。
func (s *Service) Close(ctx context.Context) {
	if s.aggregator != nil {
		s.aggregator.Close(ctx)
	}
}

// FlushBatch/FlushDigest 公共出口（定时器/触发方调用）。
func (s *Service) FlushBatch(ctx context.Context, channelID uint) {
	if s.aggregator != nil {
		s.aggregator.FlushBatch(ctx, channelID)
	}
}

func (s *Service) FlushDigest(ctx context.Context) {
	if s.aggregator != nil {
		s.aggregator.FlushDigest(ctx)
	}
}

// flushAggregated 聚合 flush 的通道发送闭包（查通道+健康门+sendToChannel+record）。
func (s *Service) flushAggregated(ctx context.Context, channelID uint, msg model.FormattedMessage) {
	var ch model.NotificationChannel
	if err := s.db.WithContext(ctx).First(&ch, channelID).Error; err != nil {
		s.logger.Warn("aggregate flush: channel gone", zap.Uint("id", channelID))
		return
	}
	if !ch.Enabled || !ch.Healthy {
		return // 健康门（U-P1-1）
	}
	success, errMsg := s.sendToChannel(ctx, &ch, msg)
	s.recordHistory(ctx, ch.ID, msg, success, errMsg)
	if success {
		s.resetFailures(ctx, &ch)
	} else {
		s.incrementFailures(ctx, &ch)
	}
}

func (s *Service) Send(ctx context.Context, msg model.FormattedMessage) error {
	var channels []model.NotificationChannel
	if err := s.db.WithContext(ctx).
		Where("enabled = ?", true).
		Find(&channels).Error; err != nil {
		return notifyError(ErrNotifyChannel, "查询通知通道失败", err)
	}

	if len(channels) == 0 {
		return nil
	}

	healthyChannels := make([]*model.NotificationChannel, 0, len(channels))
	failoverGroups := make(map[string][]*model.NotificationChannel)

	for i := range channels {
		ch := &channels[i]
		if !s.matchEvent(ch, "all") && !s.matchEvent(ch, msg.Level) {
			continue
		}
		if s.inQuietHours(ch) {
			s.recordHistory(ctx, ch.ID, msg, false, "suppressed: quiet hours")
			continue
		}
		if ch.Healthy {
			healthyChannels = append(healthyChannels, ch)
		}
		if ch.FailoverGroupID != "" {
			failoverGroups[ch.FailoverGroupID] = append(failoverGroups[ch.FailoverGroupID], ch)
		}
	}

	type mainResult struct {
		ch      *model.NotificationChannel
		success bool
		errMsg  string
	}
	resultCh := make(chan mainResult, len(healthyChannels))
	for _, ch := range healthyChannels {
		go func(ch *model.NotificationChannel) {
			success, errMsg := s.sendToChannel(ctx, ch, msg)
			resultCh <- mainResult{ch: ch, success: success, errMsg: errMsg}
		}(ch)
	}

	var lastErr error
	for i := 0; i < len(healthyChannels); i++ {
		res := <-resultCh
		s.recordHistory(ctx, res.ch.ID, msg, res.success, res.errMsg)
		if res.success {
			s.resetFailures(ctx, res.ch)
			continue
		}
		lastErr = notifyError(ErrNotifyChannel, fmt.Sprintf("%s: %s", res.ch.Name, res.errMsg), nil)
		s.incrementFailures(ctx, res.ch)

		if res.ch.FailoverGroupID != "" {
			if fallbacks, ok := failoverGroups[res.ch.FailoverGroupID]; ok {
				for _, fb := range fallbacks {
					if fb.ID == res.ch.ID || !fb.Healthy {
						continue
					}
					fbOk, fbErr := s.sendToChannel(ctx, fb, msg)
					s.recordHistory(ctx, fb.ID, msg, fbOk, fbErr)
					if fbOk {
						s.logger.Info("failover to backup channel",
							zap.String("from", res.ch.Name),
							zap.String("to", fb.Name),
						)
						// 审计 50 刀1（V-4 修）：failover 成功语义闭环——主通道
						// 失败+fallback 成功=消息已成功交付——lastErr 清除（原返回
						// primary 错误导致调用方误判整体失败）。
						lastErr = nil
						break
					}
				}
			}
		}
	}

	return lastErr
}

func (s *Service) Dispatch(ctx context.Context, event string, msg model.FormattedMessage) error {
	var channels []model.NotificationChannel
	if err := s.db.WithContext(ctx).
		Where("enabled = ?", true).
		Find(&channels).Error; err != nil {
		return err
	}

	var lastErr error
	for i := range channels {
		ch := &channels[i]
		if !s.matchEvent(ch, event) {
			continue
		}
		if !ch.Healthy {
			continue
		}
		if s.inQuietHours(ch) {
			s.recordHistory(ctx, ch.ID, msg, false, "suppressed: quiet hours")
			continue
		}

		// 审计 50 刀2（§16.3b.8）：聚合三档分派——resolveMode 决定形态。
		mode := resolveMode(ch, event, s.defaults)
		switch mode {
		case "batch", "digest":
			// 聚合缓冲（flush 由 TTL/定时器/Close 触发——非本循环直发）
			s.aggregator.Route(ctx, ch, msg, mode)
		default:
			// realtime：直发（原链路）
			success, errMsg := s.sendToChannel(ctx, ch, msg)
			s.recordHistory(ctx, ch.ID, msg, success, errMsg)
			if success {
				s.resetFailures(ctx, ch)
			} else {
				lastErr = notifyError(ErrNotifyChannel, fmt.Sprintf("%s: %s", ch.Name, errMsg), nil)
				s.incrementFailures(ctx, ch)
			}
		}
	}

	return lastErr
}

func (s *Service) Test(ctx context.Context) error {
	msg := model.FormattedMessage{
		Title:   "PT-Forward 测试通知",
		Message: "如果你看到这条消息，说明通知通道配置正确。",
		Level:   "info",
	}
	return s.Send(ctx, msg)
}

// sendToChannel §16.3b.8b U-P1-3 对齐（审计 50 刀1·V-2 修）：realtime
// 失败后重试 1 次（间隔 5s）——外层统一重试单点（原三层嵌套：外 3 轮
// attempt²+内 doHTTP 2 次 200ms=最坏 6 次×15s——设计口径 1 重试·嵌套删除）。
func (s *Service) sendToChannel(ctx context.Context, ch *model.NotificationChannel, msg model.FormattedMessage) (bool, string) {
	const retryDelay = 5 * time.Second // U-P1-3：重试间隔 5s

	var lastErr string
	for attempt := 0; attempt <= 1; attempt++ { // 1 次原始 + 1 次重试（U-P1-3）
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return false, "context canceled during retry"
			case <-time.After(retryDelay):
			}
		}

		timeout := s.channelTimeout(ch)
		attemptCtx, cancel := context.WithTimeout(ctx, timeout)
		success, errMsg := s.sendToChannelOnce(attemptCtx, ch, msg)
		cancel()

		if success {
			return true, ""
		}
		lastErr = errMsg
	}
	return false, lastErr
}

func (s *Service) sendToChannelOnce(ctx context.Context, ch *model.NotificationChannel, msg model.FormattedMessage) (bool, string) {
	switch ch.Type {
	case "telegram":
		return s.sendTelegram(ctx, ch, msg)
	case "bark":
		return s.sendBark(ctx, ch, msg)
	case "webhook":
		return s.sendWebhook(ctx, ch, msg)
	case "serverchan":
		return s.sendServerChan(ctx, ch, msg)
	case "dingtalk":
		return s.sendDingTalk(ctx, ch, msg)
	default:
		return false, "unsupported channel type: " + ch.Type
	}
}

func (s *Service) channelTimeout(ch *model.NotificationChannel) time.Duration {
	if ch.TimeoutMs > 0 {
		return time.Duration(ch.TimeoutMs) * time.Millisecond
	}
	return 15 * time.Second
}

func (s *Service) sendTelegram(ctx context.Context, ch *model.NotificationChannel, msg model.FormattedMessage) (bool, string) {
	cfg := parseConfig(ch.Config, s.logger)
	token := cfg["token"]
	chatID := cfg["chat_id"]
	if token == "" || chatID == "" {
		return false, "缺少 token 或 chat_id"
	}

	apiURL := fmt.Sprintf("https://api.telegram.org/bot%s/sendMessage", token)
	payload := map[string]string{
		"chat_id":    chatID,
		"text":       fmt.Sprintf("<b>%s</b>\n%s", escapeHTML(msg.Title), escapeHTML(msg.Message)),
		"parse_mode": "HTML",
	}
	bodyBytes, err := json.Marshal(payload)
	if err != nil {
		return false, fmt.Sprintf("marshal: %v", err) // 审计 50 刀1 V-5 修
	}
	return s.doHTTPPost(ctx, apiURL, "application/json", string(bodyBytes))
}

func (s *Service) sendBark(ctx context.Context, ch *model.NotificationChannel, msg model.FormattedMessage) (bool, string) {
	cfg := parseConfig(ch.Config, s.logger)
	serverURL := cfg["url"]
	deviceKey := cfg["device_key"]
	if serverURL == "" || deviceKey == "" {
		return false, "缺少 url 或 device_key"
	}

	apiURL := fmt.Sprintf("%s/%s/%s/%s", strings.TrimRight(serverURL, "/"), deviceKey, url.PathEscape(msg.Title), url.PathEscape(msg.Message))
	return s.doHTTPGet(ctx, apiURL)
}

func (s *Service) sendServerChan(ctx context.Context, ch *model.NotificationChannel, msg model.FormattedMessage) (bool, string) {
	cfg := parseConfig(ch.Config, s.logger)
	sendKey := cfg["sendkey"]
	if sendKey == "" {
		return false, "缺少 sendkey"
	}

	apiURL := fmt.Sprintf("https://sctapi.ftqq.com/%s.send", sendKey)
	payload := map[string]string{"title": msg.Title, "desp": msg.Message}
	bodyBytes, err := json.Marshal(payload)
	if err != nil {
		return false, fmt.Sprintf("marshal: %v", err) // V-5 修
	}
	return s.doHTTPPost(ctx, apiURL, "application/json", string(bodyBytes))
}

func (s *Service) sendDingTalk(ctx context.Context, ch *model.NotificationChannel, msg model.FormattedMessage) (bool, string) {
	cfg := parseConfig(ch.Config, s.logger)
	webhook := cfg["webhook"]
	secret := cfg["secret"]
	if webhook == "" {
		return false, "缺少 webhook"
	}

	apiURL := webhook
	if secret != "" {
		timestamp := time.Now().UnixMilli()
		sign := calcDingTalkSign(timestamp, secret)
		apiURL = fmt.Sprintf("%s&timestamp=%d&sign=%s", webhook, timestamp, url.QueryEscape(sign))
	}

	payload := map[string]string{"content": fmt.Sprintf("%s\n%s", msg.Title, msg.Message)}
	dingBody := map[string]interface{}{"msgtype": "text", "text": payload}
	bodyBytes, err := json.Marshal(dingBody)
	if err != nil {
		return false, fmt.Sprintf("marshal: %v", err) // V-5 修
	}
	return s.doHTTPPost(ctx, apiURL, "application/json", string(bodyBytes))
}

func (s *Service) sendWebhook(ctx context.Context, ch *model.NotificationChannel, msg model.FormattedMessage) (bool, string) {
	cfg := parseConfig(ch.Config, s.logger)
	webhookURL := cfg["url"]
	if webhookURL == "" {
		return false, "缺少 url"
	}

	payload, err := json.Marshal(map[string]string{
		"title":   msg.Title,
		"message": msg.Message,
		"level":   msg.Level,
	})
	if err != nil {
		return false, fmt.Sprintf("marshal: %v", err) // V-5 修
	}
	return s.doHTTPPost(ctx, webhookURL, "application/json", string(payload))
}

// doHTTPPost 审计 50 刀1（V-2 修）：单次执行（重试统一由 sendToChannel
// 外层管理——原内嵌 2 次 200ms 退避与外层嵌套放大·删除）。
func (s *Service) doHTTPPost(ctx context.Context, apiURL, contentType, body string) (bool, string) {
	req, err := http.NewRequestWithContext(ctx, "POST", apiURL, strings.NewReader(body))
	if err != nil {
		return false, err.Error()
	}
	req.Header.Set("Content-Type", contentType)
	req.Header.Set("User-Agent", "PT-Forward/1.0")

	resp, err := s.client.Do(req)
	if err != nil {
		return false, err.Error()
	}
	respBody, _ := httpclient.ReadBody(resp)
	httpclient.DrainBody(resp)

	if resp.StatusCode >= 400 {
		return false, fmt.Sprintf("HTTP %d: %s", resp.StatusCode, string(respBody))
	}
	return true, ""
}

// doHTTPGet 审计 50 刀1（V-2 修）：单次执行（同 doHTTPPost——重试外层统一）。
func (s *Service) doHTTPGet(ctx context.Context, apiURL string) (bool, string) {
	req, err := http.NewRequestWithContext(ctx, "GET", apiURL, nil)
	if err != nil {
		return false, err.Error()
	}
	req.Header.Set("User-Agent", "PT-Forward/1.0")

	resp, err := s.client.Do(req)
	if err != nil {
		return false, err.Error()
	}
	if resp.StatusCode >= 400 {
		httpclient.DrainBody(resp)
		return false, fmt.Sprintf("HTTP %d", resp.StatusCode)
	}
	httpclient.DrainBody(resp)
	return true, ""
}

func (s *Service) recordHistory(ctx context.Context, channelID uint, msg model.FormattedMessage, success bool, errMsg string) {
	history := &model.NotificationHistory{
		ChannelID: channelID,
		Event:     msg.Level,
		Level:     msg.Level,
		Title:     msg.Title,
		Body:      msg.Message,
		Success:   success,
		ErrorMsg:  errMsg,
	}
	if err := s.db.WithContext(ctx).Create(history).Error; err != nil {
		s.logger.Warn("record notification history failed", zap.Error(err))
	}
}

func (s *Service) resetFailures(ctx context.Context, ch *model.NotificationChannel) {
	if err := s.db.WithContext(ctx).Model(ch).Updates(map[string]interface{}{
		"consecutive_failures": 0,
		"healthy":              true,
	}).Error; err != nil {
		s.logger.Warn("reset notification failures failed", zap.Uint("channelID", ch.ID), zap.Error(err))
	}
}

func (s *Service) incrementFailures(ctx context.Context, ch *model.NotificationChannel) {
	if err := s.db.WithContext(ctx).Model(ch).
		UpdateColumn("consecutive_failures", gorm.Expr("consecutive_failures + 1")).Error; err != nil {
		s.logger.Warn("increment notification failures failed", zap.Uint("channelID", ch.ID), zap.Error(err))
	}
	var updated model.NotificationChannel
	if err := s.db.WithContext(ctx).First(&updated, ch.ID).Error; err == nil {
		if updated.ConsecutiveFailures >= ch.MaxErrorsPerHour && ch.MaxErrorsPerHour > 0 {
			if err := s.db.WithContext(ctx).Model(ch).UpdateColumn("healthy", false).Error; err != nil {
				s.logger.Warn("mark channel unhealthy failed", zap.String("name", ch.Name), zap.Error(err))
			} else {
				s.logger.Warn("notification channel marked unhealthy", zap.String("name", ch.Name), zap.Int("failures", updated.ConsecutiveFailures))
			}
		}
	}
}

func (s *Service) matchEvent(ch *model.NotificationChannel, event string) bool {
	if ch.Events == "" || ch.Events == "*" {
		return true
	}
	events := strings.Split(ch.Events, ",")
	for _, e := range events {
		if strings.TrimSpace(e) == event {
			return true
		}
	}
	return false
}

func (s *Service) inQuietHours(ch *model.NotificationChannel) bool {
	if ch.QuietHoursStart == "" || ch.QuietHoursEnd == "" {
		return false
	}
	nowFn := s.nowFn
	if nowFn == nil {
		nowFn = time.Now
	}
	now := nowFn().Format("15:04")
	if ch.QuietHoursStart <= ch.QuietHoursEnd {
		return now >= ch.QuietHoursStart && now <= ch.QuietHoursEnd
	}
	return now >= ch.QuietHoursStart || now <= ch.QuietHoursEnd
}

func parseConfig(configStr string, logger *zap.Logger) map[string]string {
	cfg := make(map[string]string)
	if configStr == "" {
		return cfg
	}
	if err := json.Unmarshal([]byte(configStr), &cfg); err != nil && logger != nil {
		logger.Warn("notification config parse failed, using empty config",
			zap.Int("raw_len", len(configStr)),
			zap.Error(err),
		)
	}
	return cfg
}

func escapeHTML(s string) string {
	s = strings.ReplaceAll(s, "&", "&amp;")
	s = strings.ReplaceAll(s, "<", "&lt;")
	s = strings.ReplaceAll(s, ">", "&gt;")
	return s
}

func calcDingTalkSign(timestamp int64, secret string) string {
	stringToSign := fmt.Sprintf("%d\n%s", timestamp, secret)
	h := hmac.New(sha256.New, []byte(secret))
	h.Write([]byte(stringToSign))
	return base64.StdEncoding.EncodeToString(h.Sum(nil))
}

func (s *Service) CleanupHistory(ctx context.Context, retainDays int) error {
	repo := NewRepository(s.db)
	return repo.CleanupOldHistory(ctx, retainDays)
}
