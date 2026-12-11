package ptgen

import (
	"github.com/ranfish/pt-forward/internal/model"
)

const (
	ErrPTGenRemote   = 45000
	ErrPTGenResponse = 45001
	// §59.677 审计79 V-02：endpoint 安全校验拒绝独立错误码（运维处置=
	// 检查端点配置——与远端失败/响应异常区分）。
	ErrPTGenEndpoint = 45002
)

func ptgenError(code int, msg string, cause error) *model.AppError {
	return &model.AppError{
		Code:    code,
		Message: msg,
		Cause:   cause,
	}
}
