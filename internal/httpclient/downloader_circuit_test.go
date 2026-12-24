package httpclient

import (
	"context"
	"crypto/x509"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"syscall"
	"testing"
	"time"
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
	// §59.791 V-2022-04 四负例仓内锚〔v0.0.2026 仅临时探针——正典化〕
	if DownloaderFailureChecker(nil, x509.HostnameError{}) {
		t.Error("HostnameError 值形态不计〔证书主机名不匹配——配置域〕")
	}
	if DownloaderFailureChecker(nil, &url.Error{Op: "Post", URL: "x://", Err: errors.New("missing protocol scheme")}) {
		t.Error("missing protocol scheme 不计〔配置域〕")
	}
	if DownloaderFailureChecker(nil, &url.Error{Op: "Get", URL: "x://", Err: errors.New("invalid URL escape")}) {
		t.Error("invalid URL escape 不计〔配置域〕")
	}
	// Err=nil 不 panic 且走保守计〔true——v0.0.2026 nil 防御的仓内锚
	// 〔防御前此形态 .Error() panic〕——调用到此处即未 panic〕
	if !DownloaderFailureChecker(nil, &url.Error{Op: "Post", URL: "x://"}) {
		t.Error("Err=nil 应保守计 true〔nil 防御下不 panic〕")
	}
	// §59.790 V-2022-04 负例: 指针形态仍计失败〔保守语义显式契约
	// ——真实链为值形态·指针罕见；errors.As 指针 target 不匹配值〕
	if !DownloaderFailureChecker(nil, &x509.HostnameError{}) {
		t.Error("HostnameError 指针形态仍计失败〔保守——观察项契约〕")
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

// TestNewDownloaderCircuitTransport §59.784 刀2/§59.790 锚：构造契约
// 〔配置私有不可直读——源码形态锚：默认五常量漂移必红〕。
func TestNewDownloaderCircuitTransport(t *testing.T) {
	tr := NewDownloaderCircuitTransport(nil, nil)
	if tr == nil {
		t.Fatal("transport 构造失败")
	}
	src, err := os.ReadFile("downloader_circuit.go")
	if err != nil {
		t.Fatalf("read source: %v", err)
	}
	code := string(src)
	for _, seg := range []string{
		"FailureThreshold: 5",
		"RecoveryTimeout:  60 * time.Second",
		"HalfOpenMaxReqs:  3",
		"SuccessThreshold: 2",
		"FailureChecker:   DownloaderFailureChecker",
	} {
		if !strings.Contains(code, seg) {
			t.Errorf("构造默认配置漂移: 缺 %q〔§59.784 刀2 阈值契约〕", seg)
		}
	}
}

// TestDownloaderCircuit_Behavior §59.787 锚2: 熔断行为契约——
// 连续 5 次失联类失败〔threshold〕→ 电路 open 拦截〔第 6 次不发请求〕
// → RecoveryTimeout 后 half-open 放行探测。真实 RoundTrip 驱动
// 〔V-2022-05 原「仅 nil 断言」升级〕。
func TestDownloaderCircuit_Behavior(t *testing.T) {
	calls := 0
	base := roundTripperFunc(func(r *http.Request) (*http.Response, error) {
		calls++
		return nil, timeoutErr{} // 失联类失败
	})
	tr := NewCircuitBreakerTransport(base, CircuitBreakerConfig{
		FailureThreshold: 5,
		RecoveryTimeout:  50 * time.Millisecond,
		HalfOpenMaxReqs:  3,
		SuccessThreshold: 1,
		FailureChecker:   DownloaderFailureChecker,
	}, nil)
	req, _ := http.NewRequest("GET", "http://downloader.local/api", nil)
	// 5 次失败→open
	for i := 0; i < 5; i++ {
		_, _ = tr.RoundTrip(req)
	}
	if calls != 5 {
		t.Fatalf("前 5 次应直通 base，calls=%d", calls)
	}
	// 第 6 次:被拦〔open〕——base 不被调
	_, err := tr.RoundTrip(req)
	if err == nil || !strings.Contains(err.Error(), "circuit open") {
		t.Fatalf("第 6 次应被 open 拦截，err=%v", err)
	}
	if calls != 5 {
		t.Errorf("open 期不应调 base，calls=%d", calls)
	}
	// RecoveryTimeout 后 half-open 放行探测〔放行=错误来自 base
	// 〔timeoutErr〕而非 "circuit open" 拦截〕
	time.Sleep(60 * time.Millisecond)
	_, err = tr.RoundTrip(req)
	if err != nil && strings.Contains(err.Error(), "circuit open") {
		t.Errorf("恢复期应放行探测〔非拦截〕，err=%v", err)
	}
	if calls != 6 {
		t.Errorf("半开应调 base 探测，calls=%d", calls)
	}
}

type roundTripperFunc func(*http.Request) (*http.Response, error)

func (f roundTripperFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
