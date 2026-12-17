package pusher

import (
	"context"
	"testing"

	"github.com/ranfish/pt-forward/internal/model"
	"github.com/stretchr/testify/require"
)

// §59.732 锚：复检 404 → Error 路径〔触发 §59.731 expired 终态〕——
// 网络错保持 SkipReason+Retryable〔blocked 重推语义不变〕。

// TestPush_Recheck404_ErrorPath §59.732: 复检 404 → result.Error〔非
// SkipReason/Retryable〕——consumer §59.731 判 Error 404 → expired。
func TestPush_Recheck404_ErrorPath(t *testing.T) {
	p := newRecheckPusher(&recheckAdapter{discErr: &model.AppError{Code: 31006, Message: "种子不存在或已被删除"}})
	req := &PushRequest{
		ClientUID: 1,
		SiteName:  "s",
		InfoHash:  "h1",
		IsFree:    true, // FreeEndAt=nil 触发复检
	}
	result := p.Push(context.Background(), req)
	require.False(t, result.Success)
	require.Error(t, result.Error, "404 复检应走 Error 路径")
	require.Empty(t, result.SkipReason, "非 SkipReason")
	require.False(t, result.Retryable, "404 不可重试")
	require.Contains(t, result.Error.Error(), "种子不存在")
}

// TestPush_RecheckNetwork_StillRetryable §59.732 对照：网络错保持
// SkipReason+Retryable〔§59.321 blocked 重推语义〕。
func TestPush_RecheckNetwork_StillRetryable(t *testing.T) {
	p := newRecheckPusher(&recheckAdapter{discErr: &model.AppError{Code: 31001, Message: "context deadline exceeded"}})
	req := &PushRequest{
		ClientUID: 1,
		SiteName:  "s",
		InfoHash:  "h2",
		IsFree:    true,
	}
	result := p.Push(context.Background(), req)
	require.False(t, result.Success)
	require.NoError(t, result.Error)
	require.Equal(t, "discount recheck failed", result.SkipReason)
	require.True(t, result.Retryable, "网络错保持可重试")
}
