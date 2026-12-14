package imagehost

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)


// TestDownloadURL_ZeroProxy §59.704 方案 A 锚：源图下载恒直连——
// 环境变量代理在场时仍直连〔方案 A 的语义核心：下载与代理状态解耦——
// §59.704 案根因=dbposter〔doubaninfo 直连域〕下载被迫走 image_host_
// use_proxy 的代理〔该域代理失效 EOF〕×上传 pixhost 需代理——单
// transport 矛盾。分离后下载 downloadClient 显式零代理 Transport〕。
func TestDownloadURL_ZeroProxy(t *testing.T) {
	// 目标 server（直连可达的本地源）
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("image-bytes"))
	}))
	defer srv.Close()
	// 环境代理指向必炸地址——若 downloadURL 吃环境代理〔ProxyFromEnvironment〕
	// 必失败；直连 client〔Transport 显式零 Proxy 字段〕不受影响
	t.Setenv("HTTP_PROXY", "http://127.0.0.1:1")
	t.Setenv("HTTPS_PROXY", "http://127.0.0.1:1")
	t.Setenv("http_proxy", "http://127.0.0.1:1")
	t.Setenv("https_proxy", "http://127.0.0.1:1")

	data, _, err := downloadURL(context.Background(), srv.URL)
	if err != nil {
		t.Fatalf("环境代理在场应直连成功: %v", err)
	}
	if string(data) != "image-bytes" {
		t.Errorf("数据不符: %q", data)
	}
	// scheme 校验回归锚〔§59.678 V-03 保留行为〕
	if _, _, err := downloadURL(context.Background(), "file:///etc/passwd"); err == nil {
		t.Errorf("file scheme 应被拒绝")
	}
}
