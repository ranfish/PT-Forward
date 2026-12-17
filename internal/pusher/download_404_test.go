package pusher

import (
	"context"
	"errors"
	"testing"

	"github.com/ranfish/pt-forward/internal/model"
	"github.com/stretchr/testify/require"
)

// §59.730 锚：推送下载 404 熔断——notFound 直接终止 B1 重试。

func nfErr() error { return &model.AppError{Code: 31006, Message: "种子不存在或已被删除"} }

// TestIsNotFoundDownloadErr §59.730: 404 判定〔AppError 31006/文本/负例〕。
func TestIsNotFoundDownloadErr(t *testing.T) {
	require.True(t, IsNotFoundDownloadErr(nfErr()))
	require.True(t, IsNotFoundDownloadErr(errors.New("download torrent: 种子不存在或已被删除")))
	require.True(t, IsNotFoundDownloadErr(errors.New("404 Not Found")))
	// 负例：网络瞬态/超时不熔断〔B1 4 轮重试语义保留〕
	require.False(t, IsNotFoundDownloadErr(nil))
	require.False(t, IsNotFoundDownloadErr(errors.New("context deadline exceeded")))
	require.False(t, IsNotFoundDownloadErr(&model.AppError{Code: 31001, Message: "请求详情页失败"}))
}

// TestPush_Download404FastFail §59.730: 404 首次失败即终止——B1 零重试。
// 复用 dlCountAdapter 形态：fail 返回 notFound——调用计数应=1〔原 B1 为 4〕。
type nfAdapter struct {
	model.SiteAdapter
	calls int
}

func (a *nfAdapter) DownloadTorrent(_ context.Context, _ *model.SiteConfig, _ string) ([]byte, error) {
	a.calls++
	return nil, nfErr()
}

func TestPush_Download404FastFail(t *testing.T) {
	adapter := &nfAdapter{}
	p := newRecheckPusher(adapter)
	req := &PushRequest{
		ClientUID: 1,
		SiteName:  "好大",
		TorrentID: "492473",
	}
	result := p.Push(context.Background(), req)
	require.False(t, result.Success)
	require.Error(t, result.Error)
	require.Contains(t, result.Error.Error(), "种子不存在")
	// §59.730 核心：404 首次即熔断——不再进入 2/5/10s 退避三轮
	require.Equal(t, 1, adapter.calls, "404 应首次即终止〔原 B1 语义=4 轮〕")
}
