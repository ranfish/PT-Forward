package client

import (
	"github.com/ranfish/pt-forward/internal/model"
)

const (
	ErrClientGeneric     = 32000
	ErrClientConnection  = 32001
	ErrClientConfigParse = 32002
	// §59.784 刀4: Get 三分离错误语义。
	ErrClientNotFound    = 32003 // 不存在（uid 无行——数据问题）
	ErrClientDisabled    = 32004 // 禁用（enabled=false——配置事实）
	ErrClientUnreachable = 32005 // 失联（enabled∧池空——熔断自愈链工作）
)

func clientError(code int, msg string, cause error) *model.AppError {
	return &model.AppError{
		Code:      code,
		Message:   msg,
		Cause:     cause,
		Retryable: code == ErrClientConnection || code == ErrClientUnreachable,
	}
}
