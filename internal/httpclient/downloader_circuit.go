package httpclient

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"syscall"
	"time"

	"go.uber.org/zap"
)

// DownloaderFailureChecker §59.784 刀2: 下载器域失联失败分类
// 〔决策点①终版——242 实证形态〕。
//
// 计〔失联信号〕：
//
//	net.Error.Timeout（IO 挂起主形态——Client.Timeout/请求超时）
//	ECONNRESET / unexpected EOF（进程崩/连接被杀）
//	ECONNREFUSED（TCP 层拒绝=服务停——非凭证层）
//	502/503/504（过载）
//
// 不计〔各自走自己的链〕：
//
//	context.Canceled（上游调用方取消——调用方预算问题非下载器失联）
//	409（TR X-Transmission-Session-Id 协议重置步骤——正常协议）
//	凭证类 401/403、业务 404（配置/端点问题——熔断探测救不了）
func DownloaderFailureChecker(resp *http.Response, err error) bool {
	if err != nil {
		if errors.Is(err, context.Canceled) {
			return false // 上游取消——调用方预算非下载器失联
		}
		var ne net.Error
		if errors.As(err, &ne) && ne.Timeout() {
			return true // IO 挂起主形态
		}
		if errors.Is(err, syscall.ECONNRESET) || errors.Is(err, syscall.ECONNREFUSED) {
			return true // 进程崩 / 服务停
		}
		if errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, io.EOF) {
			return true // 连接半途被杀
		}
		// 其余网络类错误（拨号失败变体等）保守计——快速熔断优于慢烧。
		return true
	}
	if resp == nil {
		return false
	}
	if resp.StatusCode == 409 {
		return false // TR 协议 session 重置
	}
	return resp.StatusCode >= 502 && resp.StatusCode <= 504
}

func containsCanceledPrefix(s string) bool {
	return len(s) >= 16 && s[:16] == "context canceled" || s == "context canceled" ||
		(len(s) > 15 && s[0:15] == "request canceled")
}

// NewDownloaderCircuitTransport §59.784 刀2: 下载器 client 专用熔断
// transport 构造。每实例独立〔qB/TR 各自电路——多下载器隔离〕；
// key 自动=请求 origin〔下载器地址单 key〕；半开限流=恢复期缓冲内建。
// 失败分类=DownloaderFailureChecker〔失联三分类+TR 409 豁免〕。
func NewDownloaderCircuitTransport(base http.RoundTripper, logger *zap.Logger) http.RoundTripper {
	return NewCircuitBreakerTransport(base, CircuitBreakerConfig{
		FailureThreshold: 5,
		RecoveryTimeout:  60 * time.Second,
		HalfOpenMaxReqs:  3,
		SuccessThreshold: 2,
		FailureChecker:   DownloaderFailureChecker,
	}, logger)
}
