package httpclient

import (
	"context"
	"crypto/x509"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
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
		// §59.785 V-2022-04: 配置/凭证类排除（与注释「凭证/配置类
		// 不计」对齐——原「除 Canceled 全 true」过宽致 TLS 证书/
		// URL 解析类误计熔断）：x509 证书族 + URL 解析错 = 客户端
		// 配置问题——熔断探测救不了。其余网络类保守计。
		var x509Err x509.UnknownAuthorityError
		if errors.As(err, &x509Err) {
			return false // TLS 证书不受信——配置域
		}
		var certErr x509.CertificateInvalidError
		if errors.As(err, &certErr) {
			return false
		}
		var urlErr *url.Error
		if errors.As(err, &urlErr) && strings.Contains(urlErr.Err.Error(), "unsupported protocol scheme") {
			return false // URL 解析/协议错——配置域
		}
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
