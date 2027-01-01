// Package api §59.858 B: 截图链在途登记 + 失败尝试计数（hash 键·进程内存）。
//
// 双职责（缺一即事故）：
//   ① 发布守门信号——publishCluster 查「链在途」决定零计数回置
//     （waiting_artifacts·30s 复查轮接手·在途不烧轮）；
//   ② 重触发去重——复查轮每 30s 重跑 runFetchPostArtifacts 会重 spawn 截图
//     链（获取幂等跳过≠后处理跳过），在途 set-if-absent 跳过（否则
//     12-15min 长链 × 30s 轮 = 同簇堆重复 goroutine 挤爆 5 路信号量、
//     mpv 同文件多路并发）。
//
// 尝试计数语义（§59.858 用户定案 cap=3·「在途不烧轮」）：链退出时产物非
// 全可信（AllScreenshotsTrusted）才 +1；全可信归零（含缓存命中·防爬升误
// 放）。attempts≥cap 后 spawn 跳过+发布放行（兜底投列现状·B''（§59.859
// 刀二）收口投递面）。force（单种重获）= 新预算无条件启动。重启=内存清零
// （与 goroutine 同死一致·新预算）。
package api

import "sync"

// screenshotMaxAttempts §59.858 B: 失败尝试上限（用户定案 3——瞬态第 2 次
// 恢复、确定性 3 次定论；最坏墙钟 3×15min≈46min 仅毒簇自身·不阻塞其它簇）。
const screenshotMaxAttempts = 3

type screenshotFlight struct {
	mu       sync.Mutex
	inFlight map[string]bool
	attempts map[string]int
}

func newScreenshotFlight() *screenshotFlight {
	return &screenshotFlight{inFlight: map[string]bool{}, attempts: map[string]int{}}
}

// begin 尝试启动（spawn 点同步调用·先于 go——关闭 spawn 竞态）：
// 在途→false（重触发去重）；attempts≥cap→false（不再重试）；否则登记
// 在途→true。force=true（单种重获）重置预算后无条件启动（§59.63 force
// 语义对齐——人工明确重获·并发由 5 路信号量界）。
func (r *screenshotFlight) begin(hash string, force bool) bool {
	if r == nil {
		return true // nil 安全（零值 handler/测试——保持现状直 spawn 行为）
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if force {
		r.attempts[hash] = 0
	}
	if r.inFlight[hash] && !force {
		return false
	}
	if r.attempts[hash] >= screenshotMaxAttempts {
		return false
	}
	r.inFlight[hash] = true
	return true
}

// end 链退出：清在途；trusted=产物全可信→attempts 归零，否则 +1。
func (r *screenshotFlight) end(hash string, trusted bool) {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.inFlight, hash)
	if trusted {
		r.attempts[hash] = 0
	} else {
		r.attempts[hash]++
	}
}

// snapshot 发布守门三查（单锁原子——在途/尝试数一致性读）。
func (r *screenshotFlight) snapshot(hash string) (inFlight bool, attempts int) {
	if r == nil {
		return false, 0
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.inFlight[hash], r.attempts[hash]
}
