package pusher

import (
	"context"
	"testing"

	"github.com/ranfish/pt-forward/internal/model"
)

// §59.727 锚：feed enclosure 直链下载——hdsky per-torrent sign 形态。
// fakeURLAdapter 实现 URLDownloader 可选能力——PushRequest.DownloadURL
// 非空时优先直下〔不走模板〕；空/失败走模板旧链〔语义不变〕。

type fakeURLAdapter struct {
	model.SiteAdapter
	directHit   int
	templateHit int
	directData  []byte
}

func (a *fakeURLAdapter) DownloadTorrentByURL(_ context.Context, _ *model.SiteConfig, downloadURL string) ([]byte, error) {
	a.directHit++
	if len(a.directData) > 0 {
		return a.directData, nil
	}
	return nil, errFakeTimeout{}
}

func (a *fakeURLAdapter) DownloadTorrent(_ context.Context, _ *model.SiteConfig, _ string) ([]byte, error) {
	a.templateHit++
	return []byte("template-data"), nil
}

type errFakeTimeout struct{}

func (errFakeTimeout) Error() string { return "fake timeout" }

// TestPush_DownloadURLPreferred §59.727: DownloadURL 非空 → 直下优先——
// 模板链不触发〔hdsky 模板拼 URL 缺 sign 恒 404 的根修形态〕。
func TestPush_DownloadURLPreferred(t *testing.T) {
	fa := &fakeURLAdapter{directData: []byte("d8:announce")}
	p := newRecheckPusher(fa)
	req := &PushRequest{
		ClientUID:   1,
		SiteName:    "hdsky.me",
		TorrentID:   "646981",
		DownloadURL: "https://hdsky.me/download.php?id=646981&passkey=abc&sign=xyz",
	}
	func() {
		defer func() { _ = recover() }() // nil client AddTorrent panic——断言语义已达成〔 TorrentData 先例同款〕
		p.Push(context.Background(), req)
	}()
	if fa.directHit != 1 {
		t.Errorf("直下调用=%d·应 1", fa.directHit)
	}
	if fa.templateHit != 0 {
		t.Errorf("模板调用=%d·直下成功应为 0", fa.templateHit)
	}
}

// TestPush_DownloadURLFallback §59.727: 直下失败 → 模板旧链兜底〔语义不变〕。
func TestPush_DownloadURLFallback(t *testing.T) {
	fa := &fakeURLAdapter{directData: nil} // 直下恒失败
	p := newRecheckPusher(fa)
	req := &PushRequest{
		ClientUID:   1,
		SiteName:    "hdsky.me",
		TorrentID:   "646981",
		DownloadURL: "https://hdsky.me/download.php?id=646981&passkey=abc&sign=xyz",
	}
	func() {
		defer func() { _ = recover() }()
		p.Push(context.Background(), req)
	}()
	if fa.directHit < 1 {
		t.Errorf("直下先试=%d·应≥1", fa.directHit)
	}
	if fa.templateHit < 1 {
		t.Errorf("模板兜底=%d·应≥1", fa.templateHit)
	}
}

// TestPush_DownloadURLEmpty §59.727 对照锚：URL 空 → 纯模板旧链。
func TestPush_DownloadURLEmpty(t *testing.T) {
	fa := &fakeURLAdapter{directData: []byte("x")}
	p := newRecheckPusher(fa)
	req := &PushRequest{
		ClientUID: 1,
		SiteName:  "hdsky.me",
		TorrentID: "646981",
	}
	func() {
		defer func() { _ = recover() }()
		p.Push(context.Background(), req)
	}()
	if fa.directHit != 0 {
		t.Errorf("空 URL 直下=%d·应 0", fa.directHit)
	}
	if fa.templateHit < 1 {
		t.Errorf("模板链=%d·应≥1", fa.templateHit)
	}
}

// TestURLDownloaderAssertion §59.727: 接口断言——实现者命中/非实现者 miss。
func TestURLDownloaderAssertion(t *testing.T) {
	var a model.SiteAdapter = &fakeURLAdapter{directData: []byte("x")}
	if _, ok := a.(URLDownloader); !ok {
		t.Error("fakeURLAdapter 应实现 URLDownloader")
	}
	var b model.SiteAdapter = &dlCountAdapter{}
	if _, ok := b.(URLDownloader); ok {
		t.Error("普通 adapter 不实现——断言应 miss 走旧链")
	}
}
