package notification

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
)

// §59.681 附三（82 篇四轮复审 V-03 残留回归锚）：网络错误/NewRequest
// 错误的对外消息不得包含配置 URL/token——Go *url.Error 携带完整 URL
// （Telegram bot token/Bark key 路径均为凭据面），原 err.Error() 原样
// 回传前端即明文泄露（探针实证 SECRET 直达）。
func TestService_NetworkErrorNoCredentialLeak(t *testing.T) {
	svc, _ := newTestService(t)
	// 注入失败 RoundTripper——模拟传输层错误（Do 返回的 url.Error 含完整请求 URL）
	svc.client = &http.Client{Transport: failingTransport{}}

	const secretURL = "http://nonexistent-82.invalid/SECRET_PATH_82"

	// ① POST 网络错误（Do 失败）
	ok, msg := svc.doHTTPPost(context.Background(), secretURL, "application/json", "{}")
	if ok {
		t.Fatal("POST should fail with failing transport")
	}
	if strings.Contains(msg, "SECRET_PATH_82") || strings.Contains(msg, "nonexistent-82") {
		t.Errorf("POST network error message leaks URL: %q", msg)
	}

	// ② GET 网络错误（Do 失败——四轮复审实证残留点）
	ok, msg = svc.doHTTPGet(context.Background(), secretURL)
	if ok {
		t.Fatal("GET should fail with failing transport")
	}
	if strings.Contains(msg, "SECRET_PATH_82") || strings.Contains(msg, "nonexistent-82") {
		t.Errorf("GET network error message leaks URL: %q", msg)
	}

	// ③ POST NewRequest 错误（无协议 URL——parse 错误含完整 URL 字符串）
	_, msg = svc.doHTTPPost(context.Background(), "://invalid-SECRET_NEWREQUEST_82", "application/json", "{}")
	if strings.Contains(msg, "SECRET_NEWREQUEST_82") {
		t.Errorf("POST NewRequest error message leaks URL: %q", msg)
	}

	// ④ GET NewRequest 错误（同上——四轮复审实证残留点）
	_, msg = svc.doHTTPGet(context.Background(), "://invalid-SECRET_NEWREQUEST_82")
	if strings.Contains(msg, "SECRET_NEWREQUEST_82") {
		t.Errorf("GET NewRequest error message leaks URL: %q", msg)
	}
}

// failingTransport §59.681 附三：恒失败传输层（url.Error 包装完整 URL——
// 复现生产网络错误的凭据外显形态）。
type failingTransport struct{}

func (failingTransport) RoundTrip(*http.Request) (*http.Response, error) {
	return nil, errors.New("simulated dial failure")
}
