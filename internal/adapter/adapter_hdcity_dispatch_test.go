package adapter

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/ranfish/pt-forward/internal/model"
)

// §59.781 锚族：城市两步上传分派——§59.454 Phase 1 实现曾零调用
// （Phase 2 失约），通用通道 fallback takeupload.php 对两步站恒 404。

// 锚A：域判定函数（hdcity.city 含子域形态；非城市域不命中）。
func TestIsHdcityUploadDomain(t *testing.T) {
	for _, d := range []string{"hdcity.city", "www.hdcity.city", "https://hdcity.city"} {
		if !isHdcityUploadDomain(d) {
			t.Errorf("domain %q 应命中两步上传分派", d)
		}
	}
	for _, d := range []string{"example.net", "hdcity.example.net", ""} {
		if isHdcityUploadDomain(d) {
			t.Errorf("domain %q 不应命中（防误伤）", d)
		}
	}
}

// 锚B：源码形态锚——UploadTorrent 必含两步分派调用（删分派必红——
// §59.776 同款静态锚形态）。
func TestHdcityDispatch_SourceAnchor(t *testing.T) {
	src, err := os.ReadFile("adapter_nexusphp_upload.go")
	if err != nil {
		t.Fatalf("read source: %v", err)
	}
	code := string(src)
	if !strings.Contains(code, "if isHdcityUploadDomain(config.Domain) {") {
		t.Error("UploadTorrent 缺两步上传分派判定——§59.781 接线被删（Phase 2 失约回归）")
	}
	if !strings.Contains(code, "return a.hdcityUploadTwoStep(ctx, config, req)") {
		t.Error("hdcityUploadTwoStep 零调用回归——城市上传将恒 404")
	}
}

// 锚C：非城市域走通用通道（不误入两步通道——错误形态不含「城市」文案）。
func TestHdcityDispatch_NotCityDomain(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	}))
	defer server.Close()

	a := NewNexusPHPAdapter(&HTTPDoer{Client: server.Client()}, nil)
	config := &model.SiteConfig{Domain: "www.example-plain.net", Cookie: "c=1"}
	req := &model.PublishRequest{TorrentData: []byte("d4:infod6:lengthi1e4:name1:a12:piece lengthi16384e6:pieces0:eee")}

	_, err := a.UploadTorrent(context.Background(), config, req)
	if err == nil {
		t.Fatal("expected generic error")
	}
	if strings.Contains(err.Error(), "城市") {
		t.Errorf("非城市域误入两步通道: %v", err)
	}
}
