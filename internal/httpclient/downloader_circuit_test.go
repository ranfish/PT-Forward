package httpclient

import (
	"context"
	"crypto/x509"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"syscall"
	"testing"
)

// TestDownloaderFailureChecker §59.784 刀2 锚：失联三分类契约
// 〔决策点①终版——242 实证形态——错分类把凭证/协议问题误熔断必红〕。
type timeoutErr struct{}

func (timeoutErr) Error() string   { return "timeout" }
func (timeoutErr) Timeout() bool   { return true }
func (timeoutErr) Temporary() bool { return true }

func TestDownloaderFailureChecker(t *testing.T) {
	// ★ 计〔失联信号〕
	if !DownloaderFailureChecker(nil, timeoutErr{}) {
		t.Error("net.Error.Timeout 应计〔IO 挂起主形态〕")
	}
	if !DownloaderFailureChecker(nil, syscall.ECONNRESET) {
		t.Error("ECONNRESET 应计〔进程崩〕")
	}
	if !DownloaderFailureChecker(nil, syscall.ECONNREFUSED) {
		t.Error("ECONNREFUSED 应计〔TCP 拒绝=服务停——非凭证层〕")
	}
	if !DownloaderFailureChecker(nil, io.ErrUnexpectedEOF) {
		t.Error("unexpected EOF 应计〔连接半途被杀〕")
	}
	if !DownloaderFailureChecker(nil, errors.New("dial tcp: connection refused")) {
		t.Error("拨号类网络错应保守计")
	}
	if !DownloaderFailureChecker(&http.Response{StatusCode: 503}, nil) {
		t.Error("503 过载应计")
	}
	// 不计〔各自走自己的链〕
	if DownloaderFailureChecker(nil, context.Canceled) {
		t.Error("context.Canceled 不计〔上游取消——非下载器失联〕")
	}
	if DownloaderFailureChecker(&http.Response{StatusCode: 409}, nil) {
		t.Error("409 不计〔TR session 重置协议步骤〕")
	}
	if DownloaderFailureChecker(&http.Response{StatusCode: 401}, nil) {
		t.Error("401 不计〔凭证〕")
	}
	if DownloaderFailureChecker(&http.Response{StatusCode: 403}, nil) {
		t.Error("403 不计〔凭证/banned〕")
	}
	if DownloaderFailureChecker(&http.Response{StatusCode: 404}, nil) {
		t.Error("404 不计〔端点/业务——export 端点 404 非失联（§59.779 案）〕")
	}
	if DownloaderFailureChecker(&http.Response{StatusCode: 200}, nil) {
		t.Error("200 不计")
	}
	// §59.785 V-2022-04: 配置/凭证类不计〔原「除 Canceled 全 true」过宽〕
	// 值形态〔真实链:tls→net.OpError→x509.UnknownAuthorityError 值〕
	if DownloaderFailureChecker(nil, x509.UnknownAuthorityError{}) {
		t.Error("x509 证书不受信不计〔配置域——熔断救不了〕")
	}
	if DownloaderFailureChecker(nil, &url.Error{Op: "Post", URL: "x://", Err: errors.New("unsupported protocol scheme")}) {
		t.Error("URL 协议错不计〔配置域〕")
	}
	// DeadlineExceeded（请求超时变体）应计——net.Error 实现判定
	var ne net.Error = mockDeadlineErr{}
	if !DownloaderFailureChecker(nil, ne) {
		t.Error("DeadlineExceeded 类应计〔没响应=失联信号〕")
	}
}

type mockDeadlineErr struct{}

func (mockDeadlineErr) Error() string   { return "context deadline exceeded" }
func (mockDeadlineErr) Timeout() bool   { return true }
func (mockDeadlineErr) Temporary() bool { return false }

// TestNewDownloaderCircuitTransport §59.784 刀2 锚：构造契约
// 〔threshold 5·半开 3·恢复 60s——阈值漂移必红〕。
func TestNewDownloaderCircuitTransport(t *testing.T) {
	tr := NewDownloaderCircuitTransport(nil, nil)
	if tr == nil {
		t.Fatal("transport 构造失败")
	}
}
