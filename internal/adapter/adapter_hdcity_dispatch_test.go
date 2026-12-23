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
	for _, d := range []string{"example.net", "hdcity.example.net", "hdcity.city.evil.example", "not-hdcity.city", ""} {
		if isHdcityUploadDomain(d) {
			t.Errorf("domain %q 不应命中（防误伤/V-2016-01 边界）", d)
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

// 锚D §59.781 附:第一步 no-follow 源码形态锚——接收器 302 必须不跟随
// （v0.0.1309 探针 ErrUseLastResponse 形态——Phase 1 搬 adapter 丢失致
// doer 自动跟随→StatusFound 永不成立+login_redirect 误报——243 实测案）。
// 全链 mock 不可行〔reHdcityAction 钉死 hctres 外域〕——按 §59.776 锚B
// 形态锁源码契约。
func TestHdcityTwoStep_NoFollowAnchor(t *testing.T) {
	src, err := os.ReadFile("adapter_hdcity.go")
	if err != nil {
		t.Fatalf("read source: %v", err)
	}
	code := string(src)
	if !strings.Contains(code, "http.ErrUseLastResponse") {
		t.Error("第一步缺 no-follow 构造（CheckRedirect ErrUseLastResponse）——接收器 302 将被 doer 自动跟随〔243 login_redirect 误报回归〕")
	}
	if !strings.Contains(code, "resp, err := noFollow.Do(httpReq)") {
		t.Error("第一步 POST 未走 noFollow client——回退 doer.Client.Do 必现 243 auth failed 误报")
	}
}

// 锚E §59.782: TorrentID 提取契约——243 Above the Law 案根修锚。
// 形态①（旧缺陷回放）：成功页侧栏/导航的无关 /t- 在「成功」标记之前
// ——旧实现裸取全局第一个匹配误抓 10105515；新实现成功锚定取本种。
func TestHdcityExtractDetailID(t *testing.T) {
	// 页面形态①：侧栏在前（旧实现误抓位）+ 成功提示 + 本种链接在后
	page := `<div class="sidebar"><a href="/t-10105515">最新种子A</a>
		<a href="/t-99999">推荐位B</a></div>
		<div class="main">发布成功！<a href="/t-68925">查看种子</a></div>`
	if id := extractHdcityDetailID(page, false); id != "68925" {
		t.Errorf("页面提取=%q，期望 68925（侧栏干扰不误抓）", id)
	}
	// §59.782 附二 层1: form action 感谢表单〔243 详情页样本实证形态〕
	// ——全局特异性锚（前置/任意位置命中；侧栏 a-href 不干扰）
	page2 := `<div class="sidebar"><a href="/t-10105515">侧栏</a></div>
		<div class="blockcontent"><form id="praise" method="post" action="t-68931">
		<input name="plusone" type="hidden" value="x"/></form></div>`
	if id := extractHdcityDetailID(page2, false); id != "68931" {
		t.Errorf("form action 形态提取=%q，期望 68931", id)
	}
	// 侧栏干扰+成功标记但无本种链接——宁缺勿错〔两层均不命中返回空〕
	page3 := `<a href="/t-99999">侧栏</a>` + strings.Repeat("x", 50) + `发布成功（无链接）`
	if id := extractHdcityDetailID(page3, false); id != "" {
		t.Errorf("无本种形态应返回空（宁缺勿错），实际=%q", id)
	}
	// Location 形态：权威跳转直接提取
	if id := extractHdcityDetailID("/t-68925", true); id != "68925" {
		t.Errorf("Location 提取=%q", id)
	}
	if id := extractHdcityDetailID("https://hdcity.city/t-68925?x=1", true); id != "68925" {
		t.Errorf("绝对 Location 提取=%q", id)
	}
	// §59.782 附: 站方无斜杠相对形态（243 二次实测 Location="t-68927"）
	if id := extractHdcityDetailID("t-68927", true); id != "68927" {
		t.Errorf("无斜杠 Location 提取=%q（v0.0.2018 正则不匹配根因）", id)
	}
	// form action 无斜杠形态〔成功页样本实证〕
	if id := extractHdcityDetailID(`<form id="praise" method="post" action="t-68927">`, true); id != "68927" {
		t.Errorf("form action 形态提取=%q", id)
	}
	// §59.785 V-2019-01: 边界——非 t- 前缀的数字尾不误提取
	if id := extractHdcityDetailID("content-123", true); id != "" {
		t.Errorf("content-123 不应提取（无边界回归），实际=%q", id)
	}
	if id := extractHdcityDetailID("reHdcityDetailID = regexp.MustCompile(`/?t-(\\d+)`)", true); id != "" {
		t.Errorf("正则文本自身不应提取，实际=%q", id)
	}
	// 宁缺勿错：无成功标记的页面（纯侧栏）不提取
	if id := extractHdcityDetailID(`<a href="/t-10105515">侧栏</a>`, false); id != "" {
		t.Errorf("无成功标记应返回空（宁缺勿错），实际=%q", id)
	}
	// 空入参
	if id := extractHdcityDetailID("", true); id != "" {
		t.Errorf("空串应返回空，实际=%q", id)
	}
	// details.php 残留形态不再匹配〔§59.782 清理〕
	if id := extractHdcityDetailID("发布成功 <a href='details.php?id=123'>x</a>", false); id != "" {
		t.Errorf("details.php 残留匹配应清理，实际=%q", id)
	}
}

// 锚F：源码形态——第二步 no-follow + 三层判定存在性。
func TestHdcityStep2_NoFollowAnchor(t *testing.T) {
	src, err := os.ReadFile("adapter_hdcity.go")
	if err != nil {
		t.Fatalf("read source: %v", err)
	}
	code := string(src)
	if strings.Count(code, "noFollow2 := &http.Client{") != 1 {
		t.Error("第二步缺 no-follow 构造——302 Location 权威链丢失")
	}
	if !strings.Contains(code, "extractHdcityDetailID(loc2, true)") {
		t.Error("302 Location 权威提取调用缺失")
	}
}
