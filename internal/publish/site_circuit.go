// SiteCircuit §59.768: 发布域站点熔断器——站点级连败冷却，跨发布形态统一。
//
// 案源：§59.767 背压退役后 243 轰炸实证〔12-22 auto 50/batch 7 条 failed
// ·30s poll 重试〕+ 12-11 熔断对照。与 HTTP 层 GlobalCircuitBreaker
// 两层并存：本层=发布语义〔3 次/30min·计数不被采集成功稀释〕；HTTP 层
// =采集保护〔15 次/60s〕。
//
// 语义〔用户构想定案〕：
//   - 站点发布失败（站方类：HTTP 5xx/超时/连接错误）连败 N 次 → 冷却 M 分钟
//   - 冷却期内任何发布形态〔三链+repush+auto〕对该站直接拒发〔site_paused〕
//   - 冷却到期惰性恢复〔判定时比对——无 cron〕；发布成功=恢复确认〔清零〕
//   - 拒发不计数〔防死循环计数器〕；DryRun 同拦〔试跑如实展示冷却态〕
//
// 挂 Pipeline 字段〔executor 经 e.pipe.circuit 消费——零独立注入〕。
// 内存态：重启清零=温和重探测〔detectCache/旧 S3 同型先例——§59.768 定案〕。
package publish

import (
	"sync"
	"time"

	"context"
	"strconv"

	"github.com/ranfish/pt-forward/internal/model"

	"go.uber.org/zap"
)

// SiteCircuit 站点熔断器〔内存 map+mutex〕。
type SiteCircuit struct {
	mu sync.Mutex
	// failures 站点连败计数〔成功清零——半开恢复确认〕
	failures map[string]int
	// pausedUntil 熔断冷却截止时刻〔零值=未熔断〕
	pausedUntil map[string]time.Time
	// hadPause 熔断→健康转换检测〔site_resumed 通知的触发依据〕
	hadPause map[string]bool
	// pausedNotified 熔断通知已发〔进程周期一次〕
	pausedNotified map[string]bool

	notifyService notifiable
	logger        *zap.Logger
}

// notifiable §59.768: 通知抽象〔Pipeline.notifyService 注入——Service
// 具体类型不可 mock 的测试注入缝〕。
type notifiable interface {
	DispatchBackground(event string, title, message string)
}

// circuitNopNotifier 测试/未接线零动作。
type circuitNopNotifier struct{}

func (circuitNopNotifier) DispatchBackground(string, string, string) {}

// NewSiteCircuit 构造。
func NewSiteCircuit(notify notifiable, logger *zap.Logger) *SiteCircuit {
	if notify == nil {
		notify = circuitNopNotifier{}
	}
	return &SiteCircuit{
		failures:       make(map[string]int),
		pausedUntil:    make(map[string]time.Time),
		hadPause:       make(map[string]bool),
		pausedNotified: make(map[string]bool),
		notifyService:  notify,
		logger:         logger,
	}
}

// AllowPublish 判定〔锁内纯 map 比对——微秒级〕。
// 返回 (放行, 剩余冷却分钟)。冷却到期惰性视为恢复〔本次放行〕。
func (c *SiteCircuit) AllowPublish(site string) (bool, int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	until, paused := c.pausedUntil[site]
	if !paused {
		return true, 0
	}
	if time.Now().After(until) {
		// 到期惰性恢复：清熔断态保留 hadPause（下次成功时发 resumed）
		delete(c.pausedUntil, site)
		delete(c.pausedNotified, site)
		return true, 0
	}
	remaining := int(time.Until(until).Minutes()) + 1
	return false, remaining
}

// RecordFailure 站方类失败计数〔executor_upload upErr 落穿点消费〕。
// 满阈值→熔断+通知〔DispatchBackground 脱离请求 ctx〕。
func (c *SiteCircuit) RecordFailure(site string, threshold int, cooldown time.Duration) {
	if threshold <= 0 {
		return // 0=禁用（用户配置门）
	}
	var toNotify bool
	var cooldownMin int
	c.mu.Lock()
	c.failures[site]++
	if c.failures[site] >= threshold {
		until := time.Now().Add(cooldown)
		c.pausedUntil[site] = until
		c.hadPause[site] = true
		c.failures[site] = 0
		if !c.pausedNotified[site] {
			c.pausedNotified[site] = true
			toNotify = true
			cooldownMin = int(cooldown.Minutes())
		}
	}
	c.mu.Unlock()

	// 通知锁外〔§59.768: 锁内纯 map——49 站并发最小竞争〕
	if toNotify {
		c.notifyService.DispatchBackground("publish.site_paused",
			"站点发布熔断",
			"站点 "+site+" 发布连败达阈值，已进入冷却（"+strconv.Itoa(cooldownMin)+" 分钟后恢复，可手动重置）")
		if c.logger != nil {
			c.logger.Warn("site circuit opened",
				zap.String("site", site),
				zap.Int("threshold", threshold),
				zap.Duration("cooldown", cooldown))
		}
	}
}

// RecordSuccess 发布成功〔finalize 成功分支消费〕。
// 清零连败；熔断→健康转换时发 site_resumed〔状态变化通知〕。
func (c *SiteCircuit) RecordSuccess(site string) {
	var toResume bool
	c.mu.Lock()
	if c.hadPause[site] {
		toResume = true
		delete(c.hadPause, site)
	}
	delete(c.failures, site)
	delete(c.pausedNotified, site)
	c.mu.Unlock()

	if toResume {
		c.notifyService.DispatchBackground("publish.site_resumed",
			"站点发布恢复",
			"站点 "+site+" 冷却后发布成功——熔断解除")
	}
}

// Reset 手动重置〔API 消费——HTTP breaker reset 先例〕。
func (c *SiteCircuit) Reset(site string) {
	c.mu.Lock()
	delete(c.failures, site)
	delete(c.pausedUntil, site)
	delete(c.hadPause, site)
	delete(c.pausedNotified, site)
	c.mu.Unlock()
}

// SiteCircuitStatus 面板数据形态。
type SiteCircuitStatus struct {
	Site            string `json:"site"`
	Failures        int    `json:"failures"`
	Paused          bool   `json:"paused"`
	CooldownMinutes int    `json:"cooldown_minutes"` // 剩余分钟（0=未熔断）
}

// Statuses 全量状态〔API 消费〕。
func (c *SiteCircuit) Statuses() []SiteCircuitStatus {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make([]SiteCircuitStatus, 0, len(c.failures)+len(c.pausedUntil))
	seen := make(map[string]bool)
	for site, f := range c.failures {
		if f == 0 {
			continue
		}
		out = append(out, SiteCircuitStatus{Site: site, Failures: f})
		seen[site] = true
	}
	now := time.Now() // §59.769〔观察项修〕: 过期未访问态=已恢复（非 Paused/0 长显）
	for site, until := range c.pausedUntil {
		if !now.Before(until) {
			continue // 过期——已恢复，不显示熔断态
		}
		rem := 0
		rem = int(now.Sub(until).Minutes()*-1) + 1
		st := SiteCircuitStatus{Site: site, Paused: true, CooldownMinutes: rem}
		if seen[site] {
			for i := range out {
				if out[i].Site == site {
					out[i].Paused = true
					out[i].CooldownMinutes = rem
				}
			}
		} else {
			out = append(out, st)
		}
	}
	return out
}

// pipelineCircuitNotifier notification.Service 的 notifiable 适配
// 〔DispatchBackground=Background ctx+30s 短超时——脱离请求生命周期
// §59.768 N4 定案〕。
type pipelineCircuitNotifier struct {
	svc DispatchService
}

// DispatchService §59.768: 消息派发最小接口〔Pipeline 的
// notifyService 具体类型注入缝〕。
type DispatchService interface {
	Dispatch(ctx context.Context, event string, msg model.FormattedMessage) error
}

func (p *pipelineCircuitNotifier) DispatchBackground(event, title, message string) {
	if p.svc == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	_ = p.svc.Dispatch(ctx, event, model.FormattedMessage{Title: title, Message: message, Level: "warn"})
}
