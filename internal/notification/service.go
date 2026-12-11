package notification

import (
	"context"
	"sync"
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

	// 审计 50 刀3（D-1/D-3）：去重缓存（key=event:resourceID·TTL 清理）+
	// per-channel 限流（投递失败计数窗口——#422 语义）。
	dedupMu    sync.Mutex
	dedupMap   map[string]time.Time
	rateLimit  map[uint]*rateWindow

	// 审计 50 刀4（D-4·U-P1-9）：SSE 推送广播器（前端实时通知流）。
	broadcaster *NotificationBroadcaster
}

// rateWindow D-3：per-channel 投递窗口（MaxErrorsPerHour 小时内失败计数
// 限流——设计 #422「Allow 不再接收 level 参数（限流改为投递失败计数）」）。
type rateWindow struct {
	fails      int
	windowStart time.Time
}

func NewService(db *gorm.DB, logger *zap.Logger) *Service {
	s := &Service{
		db:        db,
		logger:    logger,
		client:    &http.Client{Timeout: 15 * time.Second},
		defaults:  map[string]string{}, // 全局默认模式（空=全 realtime——设置侧接线）
		dedupMap:  map[string]time.Time{},
		rateLimit: map[uint]*rateWindow{},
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
	// 回归审核修④：聚合 flush 过静默时段门（原实时路径有此门·flush 缺失
	// ——用户配 QuietHours 的预期被 digest 定时绕过。压制=丢弃+记 history
	// 〔与实时路径 suppressed 形态一致——聚合 TTL 5min 短窗·压制窗通常整夜〕）。
	if s.inQuietHours(&ch) {
		s.recordHistory(ctx, ch.ID, "digest", msg, false, "suppressed: quiet hours (aggregate flush)")
		return
	}
	success, errMsg := s.sendToChannel(ctx, &ch, msg)
	s.recordHistory(ctx, ch.ID, "digest", msg, success, errMsg)
	if success {
		s.resetFailures(ctx, &ch)
	} else {
		s.incrementFailures(ctx, &ch)
		s.recordRateFail(ch.ID) // D-3：聚合 flush 失败同样计数
	}
}

// Send 广播入口（无事件上下文——Level 作事件维度）。
// 审计 50 刀4 回归审核修①：内部委托 Dispatch——消灭平行旧链（原独立
// 通道循环绕过 D-1 dedup/D-2 priority/D-3 rate/D-4 emit/刀2 聚合分派
// 全部门控——半死代码但隐患）。并发扇出+failover 能力已完整移植
// Dispatch realtime 分支（修②③）。
func (s *Service) Send(ctx context.Context, msg model.FormattedMessage) error {
	return s.Dispatch(ctx, msg.Level, msg)
}

func (s *Service) Dispatch(ctx context.Context, event string, msg model.FormattedMessage) error {
	var channels []model.NotificationChannel
	if err := s.db.WithContext(ctx).
		Where("enabled = ?", true).
		Find(&channels).Error; err != nil {
		return err
	}

	// 审计 50 刀4（D-5·U-P1-4）：未知事件 warn（惰性——Dispatch 入口一次·
	// 零启动扫描成本。未知事件不拒绝投递·resolveMode 兜底 realtime）。
	if _, known := LookupEventDef(event); !known {
		s.logger.Warn("未知通知事件名（不在 §16.3b.2 事件表）", zap.String("event", event))
	}

	// 审计 50 刀4（D-4·U-P1-9）：Dispatch 同时 emit 到 SSE Hub——前端
	// notification.dispatch 事件（右上角 toast 展示）。emit 在 dedup 前
	// （前端实时性与通知侧去重解耦——设计原文「Dispatch 同时 emit」）。
	s.emitToStream(event, msg)

	// 审计 50 刀3（D-1）：通知去重——event:resourceID 键 TTL 窗口内跳过
	// （U-P1-7）。**入口级一次判定**（非 channel 循环内——循环内会让第二
	// 个通道把第一个通道的正常投递误判为重复〔fan-out bug〕）。resourceID
	// 取 msg.Title——FormattedMessage 无独立资源 ID 字段·Title 是现成唯一维度。
	if s.isDuplicate(event, msg.Title) {
		return nil
	}

	// 门控过滤（matchEvent/Healthy/MinPriority/rate/quiet）+ failover 组收集
	failoverGroups := make(map[string][]*model.NotificationChannel)
	realtimeTargets := make([]*model.NotificationChannel, 0, len(channels))

	for i := range channels {
		ch := &channels[i]
		if !s.matchEvent(ch, event) {
			continue
		}
		if !ch.Healthy {
			continue
		}
		// 审计 50 刀3（D-2）：优先级过滤——U-P2-1 原文
		// 「if msg.Priority > ch.MinPriority { skip }」：数值小=紧急（1=高），
		// MinPriority=该通道可接收的最低重要性（default 3=全收）。
		if s.effectivePriority(msg) > ch.MinPriority {
			continue
		}
		// 审计 50 刀3（D-3）：per-channel 限流——小时窗口失败计数超
		// MaxErrorsPerHour → 跳过（#422 投递失败计数语义·非请求计数）。
		if !s.allowByRate(ch) {
			s.logger.Warn("通知被限流", zap.String("channel", ch.Name), zap.String("event", event))
			continue
		}
		if s.inQuietHours(ch) {
			s.recordHistory(ctx, ch.ID, event, msg, false, "suppressed: quiet hours")
			continue
		}

		if ch.FailoverGroupID != "" {
			failoverGroups[ch.FailoverGroupID] = append(failoverGroups[ch.FailoverGroupID], ch)
		}

		// 审计 50 刀2（§16.3b.8）：聚合三档分派——resolveMode 决定形态。
		mode := resolveMode(ch, event, s.defaults)
		switch mode {
		case "batch", "digest":
			// 聚合缓冲（flush 由 TTL/定时器/Close 触发——非本循环直发）
			s.aggregator.Route(ctx, ch, msg, mode)
		default:
			// realtime：收集目标（下方并发扇出——修③）
			realtimeTargets = append(realtimeTargets, ch)
		}
	}

	// realtime 并发扇出+failover（修②③——完整移植原 Send 成熟逻辑：
	// 并发避免多通道串行超时累积〔3 通道最坏 90s 串行 vs 并发 30s〕；
	// failover 主失败→同组 fallback 顶上〔V-4 语义：fallback 成功=整体成功〕）。
	type mainResult struct {
		ch      *model.NotificationChannel
		success bool
		errMsg  string
	}
	resultCh := make(chan mainResult, len(realtimeTargets))
	for _, ch := range realtimeTargets {
		go func(ch *model.NotificationChannel) {
			success, errMsg := s.sendToChannel(ctx, ch, msg)
			resultCh <- mainResult{ch: ch, success: success, errMsg: errMsg}
		}(ch)
	}

	var lastErr error
	for i := 0; i < len(realtimeTargets); i++ {
		res := <-resultCh
		s.recordHistory(ctx, res.ch.ID, event, msg, res.success, res.errMsg)
		if res.success {
			s.resetFailures(ctx, res.ch)
			continue
		}
		lastErr = notifyError(ErrNotifyChannel, fmt.Sprintf("%s: %s", res.ch.Name, res.errMsg), nil)
		s.incrementFailures(ctx, res.ch)
		s.recordRateFail(res.ch.ID) // D-3：投递失败计数（#422 窗口限流联动）

		if res.ch.FailoverGroupID != "" {
			if fallbacks, ok := failoverGroups[res.ch.FailoverGroupID]; ok {
				for _, fb := range fallbacks {
					if fb.ID == res.ch.ID || !fb.Healthy {
						continue
					}
					fbOk, fbErr := s.sendToChannel(ctx, fb, msg)
					s.recordHistory(ctx, fb.ID, event, msg, fbOk, fbErr)
					if fbOk {
						s.logger.Info("failover to backup channel",
							zap.String("from", res.ch.Name),
							zap.String("to", fb.Name),
						)
						// 审计 50 刀1（V-4 修）：failover 成功语义闭环——主通道
						// 失败+fallback 成功=消息已成功交付——lastErr 清除。
						lastErr = nil
						break
					}
				}
			}
		}
	}

	return lastErr
}

// sendToChannel §16.3b.8b U-P1-3 对齐（审计 50 刀1·V-2 修）：realtime
// 失败后重试 1 次（间隔 5s）——外层统一重试单点（原三层嵌套：外 3 轮
// attempt²+内 doHTTP 2 次 200ms=最坏 6 次×15s——设计口径 1 重试·嵌套删除）。
// Test 服务链路自检（固定消息走 Send 全链——既有锚 TestService_* 依赖。
// 生产入口走 API handleTest 的独立 TestService〔单通道〕——本方法为
// 服务级全链测试接口）。
func (s *Service) Test(ctx context.Context) error {
	msg := model.FormattedMessage{
		Title:   "PT-Forward 测试通知",
		Message: "如果你看到这条消息，说明通知通道配置正确。",
		Level:   "info",
	}
	return s.Send(ctx, msg)
}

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
		// §59.681 附三：NewRequest 错误收敛（无协议 URL 的 parse 错误
		// 含完整 URL——Bark 路径为凭据面·探针实证 parse "://invalid-SECRET"
		// 形态外显）。
		if s.logger != nil {
			s.logger.Warn("notify request construct failed", zap.Error(err))
		}
		return false, "发送失败（请求构造错误），请检查服务地址配置"
	}
	req.Header.Set("Content-Type", contentType)
	req.Header.Set("User-Agent", "PT-Forward/1.0")

	resp, err := s.client.Do(req)
	if err != nil {
		// §59.681 附二：网络/传输错误收敛（url.Error 含完整 URL——
		// Telegram token/Bark URL 均为凭据面）。
		if s.logger != nil {
			s.logger.Warn("notify send network error", zap.Error(err))
		}
		return false, "发送失败（网络错误），请查看服务端日志"
	}
	respBody, _ := httpclient.ReadBody(resp)
	httpclient.DrainBody(resp)

	if resp.StatusCode >= 400 {
		// §59.681 附（82 复审 V-03 残留）：正文只入服务端日志·对外收敛
		// （原 HTTP %d: %s 拼接远端正文回传——探针实证 REMOTE_SECRET_BODY
		// 直达前端。§59.565 刀D1 同款）。
		if s.logger != nil {
			s.logger.Warn("notify send got HTTP error",
				zap.Int("status", resp.StatusCode),
				zap.Int("body_len", len(respBody)))
		}
		return false, fmt.Sprintf("发送失败（HTTP %d），请查看服务端日志", resp.StatusCode)
	}
	return true, ""
}

// doHTTPGet 审计 50 刕1（V-2 修）：单次执行（同 doHTTPPost——重试外层统一）。
func (s *Service) doHTTPGet(ctx context.Context, apiURL string) (bool, string) {
	req, err := http.NewRequestWithContext(ctx, "GET", apiURL, nil)
	if err != nil {
		// §59.681 附三：同 doHTTPPost NewRequest 收敛。
		if s.logger != nil {
			s.logger.Warn("notify request construct failed", zap.Error(err))
		}
		return false, "发送失败（请求构造错误），请检查服务地址配置"
	}
	req.Header.Set("User-Agent", "PT-Forward/1.0")

	resp, err := s.client.Do(req)
	if err != nil {
		// §59.681 附三：网络/传输错误收敛（url.Error 含完整 URL——
		// GET 通道的 Bark key 路径同为凭据面·与 POST 同款收口）。
		if s.logger != nil {
			s.logger.Warn("notify send network error", zap.Error(err))
		}
		return false, "发送失败（网络错误），请查看服务端日志"
	}
	if resp.StatusCode >= 400 {
		httpclient.DrainBody(resp)
		return false, fmt.Sprintf("HTTP %d", resp.StatusCode)
	}
	httpclient.DrainBody(resp)
	return true, ""
}

// §59.681 审计82 V-04：加 event 参数——历史表记真实业务事件名
// （原 Event=msg.Level 语义错误——与 Level 重复且丢失业务事件）。
func (s *Service) recordHistory(ctx context.Context, channelID uint, event string, msg model.FormattedMessage, success bool, errMsg string) {
	history := &model.NotificationHistory{
		ChannelID: channelID,
		Event:     event,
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
	// 回归审核修："all" 提为通配（原仅 Send 路径认 "all"——Send 委托 Dispatch
	// 后存量 Events="all" 通道若不通配将全拒——行为回退防御）。
	if ch.Events == "" || ch.Events == "*" || ch.Events == "all" {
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


// isDuplicate D-1（U-P1-7）：event:resourceID 去重（TTL 窗口 10min——短窗
// 防轰炸·非长窗防重发。成功投递后不清理〔通知场景允许周期性重复〕——
// 只有 TTL 到期自然过期）。
const dedupTTL = 10 * time.Minute

func (s *Service) isDuplicate(event, resourceID string) bool {
	if resourceID == "" {
		return false
	}
	key := event + ":" + resourceID
	s.dedupMu.Lock()
	defer s.dedupMu.Unlock()
	now := time.Now()
	// 顺路清理过期（惰性清理——零后台 goroutine）
	for k, t := range s.dedupMap {
		if now.Sub(t) > dedupTTL {
			delete(s.dedupMap, k)
		}
	}
	if t, ok := s.dedupMap[key]; ok && now.Sub(t) < dedupTTL {
		return true
	}
	s.dedupMap[key] = now
	return false
}

// allowByRate D-3（#422）：per-channel 小时窗口失败计数限流。
// 语义：过去 1h 内失败次数 >= MaxErrorsPerHour → 拒绝（保护通道不被
// 持续失败轰炸——与健康的连续 5 次不同维度〔连续=快速熔断·窗口=慢速保护〕）。
func (s *Service) allowByRate(ch *model.NotificationChannel) bool {
	if ch.MaxErrorsPerHour <= 0 {
		return true // 零=不限
	}
	s.dedupMu.Lock()
	defer s.dedupMu.Unlock()
	now := time.Now()
	rw, ok := s.rateLimit[ch.ID]
	if !ok {
		s.rateLimit[ch.ID] = &rateWindow{windowStart: now}
		return true
	}
	if now.Sub(rw.windowStart) > time.Hour {
		rw.fails = 0
		rw.windowStart = now
	}
	return rw.fails < ch.MaxErrorsPerHour
}

// recordRateFail D-3：失败计数（incrementFailures 调用侧联动——非公开 API）。
func (s *Service) recordRateFail(channelID uint) {
	s.dedupMu.Lock()
	defer s.dedupMu.Unlock()
	if rw, ok := s.rateLimit[channelID]; ok {
		rw.fails++
	}
}


// effectivePriority D-2（U-P2-1）：Priority 非零用原值；零值按 Level 推导
// （error→1 高/warn→2 中/其余→3 低）。设计原文「默认 2」是无 level 信号的
// 兜底——本实现 level 感知推导（error 通知在任何严格通道不被降级）。
func (s *Service) effectivePriority(msg model.FormattedMessage) int {
	if msg.Priority != 0 {
		return msg.Priority
	}
	switch msg.Level {
	case "error":
		return 1
	case "warn", "warning":
		return 2
	default:
		return 3
	}
}


// SetBroadcaster D-4：SSE 广播器注入（main 接线——nil=无前端通知流·安全跳过）。
func (s *Service) SetBroadcaster(b *NotificationBroadcaster) {
	if s == nil { // 附录A §2.5 边界防御（测试 nil service 构造 router）
		return
	}
	s.broadcaster = b
}

// emitToStream D-4（U-P1-9）：Dispatch 时同步 emit 到 SSE 流
// （事件类型 notification.dispatch·payload=FormattedMessage+event 字段）。
func (s *Service) emitToStream(event string, msg model.FormattedMessage) {
	if s.broadcaster == nil {
		return
	}
	s.broadcaster.Broadcast(event, msg)
}
