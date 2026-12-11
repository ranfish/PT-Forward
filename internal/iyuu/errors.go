package iyuu

import (
	"github.com/ranfish/pt-forward/internal/model"
)

const (
	ErrIYUUConfig = 41000
	ErrIYUUAPI    = 41001
	ErrIYUUHTTP   = 41002
	// §59.675 审计77 V-03：限速独立错误码（原 429/400 限速与一般 API 错误
	// 同用 41001——上层无法区分「稍后重试可自愈」与「配置/服务故障」。
	// 429/400 = 幂等可重试；41001 = 服务端错误；41000 = 本地配置问题）。
	ErrIYUURateLimited = 41003
	// §59.675 附（复审收紧）：鉴权失败独立（HTTP 401/403——运维处置=查
	// token·与网络故障〔41002 连接层〕/上游故障〔41005〕完全不同）。
	ErrIYUUAuth = 41004
	// §59.675 附（复审收紧）：上游服务器故障独立（HTTP 5xx——运维处置=
	// 等 IYUU 恢复·与本地网络不通〔41002〕区分）。
	ErrIYUUServer = 41005
)

// §59.675 审计77 V-03：QueryReseed 内部错误分类标记（中止返回时映射到
// 上面的错误码族——限速〔429/400〕与一般 API 错误分流）。
const (
	errKindAPI = iota + 1
	errKindRateLimited
)

func iyuuError(code int, msg string, cause error) *model.AppError {
	return &model.AppError{
		Code:    code,
		Message: msg,
		Cause:   cause,
	}
}
