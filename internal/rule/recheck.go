package rule

import (
	"context"
	"fmt"
	"time"

	"github.com/expr-lang/expr/ast"
	"github.com/expr-lang/expr/parser"
	"github.com/ranfish/pt-forward/internal/model"
	"github.com/ranfish/pt-forward/internal/patrol"
	"go.uber.org/zap"
	"gorm.io/gorm"
)

// §59.803 三态执行结果（rule_executions.result 三值）。
type ActionResult string

const (
	ActionResultOK   ActionResult = "ok"
	ActionResultFail ActionResult = "fail"
	ActionResultSkip ActionResult = "skip"
)

// PreDeleteRecheckTimeout §59.803: 删前复核有界超时（命名常量）。
const PreDeleteRecheckTimeout = 10 * time.Second

// TrackerMsgGetter 删前复核所需的窄下载器接口（ActionExecutor 的
// DownloaderClient 与 model.DownloaderClient 均满足）。
type TrackerMsgGetter interface {
	GetTrackerMessagesAll(ctx context.Context, hash string) ([]model.TrackerMessage, error)
}

// PreDeleteRecheckStatus §59.803: 删前复核结果状态。
type PreDeleteRecheckStatus int

const (
	// RecheckNotApplicable 规则不依赖站点删种字段或非 delete 动作。
	RecheckNotApplicable PreDeleteRecheckStatus = iota
	// RecheckProceed 复核仍有删种信号且复合条件仍匹配 → 允许删除。
	RecheckProceed
	// RecheckSignalGone 查询成功但无删种信号 → 不删 + 已安全清 mark。
	RecheckSignalGone
	// RecheckConditionChanged 仍有删种信号但复合条件不再匹配 → 不删 + 保留 mark。
	RecheckConditionChanged
	// RecheckQueryFailed 查询失败/超时/清 mark 失败 → fail-closed 不删 + 保留 mark。
	RecheckQueryFailed
)

// PreDeleteRecheckOutcome 删前复核结果。
type PreDeleteRecheckOutcome struct {
	Status            PreDeleteRecheckStatus
	Reason            string
	FreshUnregistered bool
	FreshMsg          string
	MarkCleared       bool
}

// PreDeleteRechecker §59.803: 删前复核公共单点（下载域 ActionExecutor
// 与刷流域 executeRuleDelete 共用）。
type PreDeleteRechecker struct {
	patrol *patrol.Service
	logger *zap.Logger
}

func NewPreDeleteRechecker(db *gorm.DB, logger *zap.Logger) *PreDeleteRechecker {
	return &PreDeleteRechecker{patrol: patrol.NewService(db, logger), logger: logger}
}

// NeedsPreDeleteRecheck 仅 delete 动作且规则依赖站点删种字段
// （unregistered / unregistered_msg）时触发删前复核。
func NeedsPreDeleteRecheck(r *model.DeleteRule) bool {
	if r == nil || r.Action != "delete" {
		return false
	}
	return RuleDependsOnSiteDeletion(r)
}

// RuleDependsOnSiteDeletion 精确解析规则是否依赖站点删种字段。
// JSON Conditions 检查 field；expr 用 parser AST 的 IdentifierNode 判定
// （字符串常量/成员属性名含 unregistered 不算；非活跃 Expr 路径忽略）。
func RuleDependsOnSiteDeletion(r *model.DeleteRule) bool {
	if r == nil {
		return false
	}
	if r.Type == "expr" && r.Expr != "" {
		tree, err := parser.Parse(r.Expr)
		if err != nil {
			return false
		}
		v := &exprIdentifierVisitor{names: make(map[string]bool)}
		ast.Walk(&tree.Node, v)
		return v.names["unregistered"] || v.names["unregistered_msg"]
	}
	for _, cond := range ParseConditions(r.Conditions) {
		if cond.Field == "unregistered" || cond.Field == "unregistered_msg" {
			return true
		}
	}
	return false
}

type exprIdentifierVisitor struct {
	names map[string]bool
}

func (v *exprIdentifierVisitor) Visit(node *ast.Node) {
	if id, ok := (*node).(*ast.IdentifierNode); ok {
		v.names[id.Value] = true
	}
}

// Recheck 删前复核三态：
//   - 仍有 tracker 消息命中关键词且替换新鲜值后整条规则仍匹配 → Proceed；
//   - 查询成功但无删种信号 → 安全清 mark（条件删除）+ 上下文清零 → SignalGone；
//   - 查询成功仍有信号但复合条件不再匹配 → 保留 mark → ConditionChanged；
//   - 查询失败/超时/清 mark 失败 → fail-closed 不删、保留 mark → QueryFailed。
func (r *PreDeleteRechecker) Recheck(ctx context.Context, client TrackerMsgGetter, clientUID uint, hash string, rule *model.DeleteRule, base *Context) PreDeleteRecheckOutcome {
	if !NeedsPreDeleteRecheck(rule) {
		return PreDeleteRecheckOutcome{Status: RecheckNotApplicable}
	}
	if client == nil {
		return PreDeleteRecheckOutcome{Status: RecheckQueryFailed, Reason: "pre-delete recheck: client unavailable"}
	}
	if base == nil {
		return PreDeleteRecheckOutcome{Status: RecheckQueryFailed, Reason: "pre-delete recheck: missing evaluation context"}
	}
	if r == nil || r.patrol == nil {
		return PreDeleteRecheckOutcome{Status: RecheckQueryFailed, Reason: "pre-delete recheck: patrol service unavailable"}
	}

	recheckCtx, cancel := context.WithTimeout(ctx, PreDeleteRecheckTimeout)
	defer cancel()

	before := time.Now()
	keywords := r.patrol.LoadKeywords(recheckCtx)
	msgs, err := client.GetTrackerMessagesAll(recheckCtx, hash)
	if err != nil {
		return PreDeleteRecheckOutcome{
			Status: RecheckQueryFailed,
			Reason: fmt.Sprintf("pre-delete recheck query failed: %v", err),
		}
	}

	hit, msg, _ := patrol.HitTrackerMessages(msgs, keywords)
	fresh := *base
	fresh.Unregistered = hit
	if hit {
		fresh.UnregisteredMsg = msg
	} else {
		fresh.UnregisteredMsg = ""
	}

	if !hit {
		cleared, cerr := r.patrol.ClearMarkIfUnchanged(recheckCtx, clientUID, hash, base.UnregisteredMsg, before)
		if cerr != nil {
			if r.logger != nil {
				r.logger.Warn("pre-delete recheck: clear mark failed",
					zap.Uint("client_uid", clientUID),
					zap.String("info_hash", hash),
					zap.Error(cerr))
			}
			return PreDeleteRecheckOutcome{
				Status: RecheckQueryFailed,
				Reason: fmt.Sprintf("pre-delete recheck clear mark failed: %v", cerr),
			}
		}
		base.Unregistered = false
		base.UnregisteredMsg = ""
		return PreDeleteRecheckOutcome{
			Status:      RecheckSignalGone,
			Reason:      fmt.Sprintf("pre-delete recheck: tracker deletion signal gone (mark_cleared=%t)", cleared),
			MarkCleared: cleared,
		}
	}

	if !MatchRule(&fresh, rule) {
		return PreDeleteRecheckOutcome{
			Status:            RecheckConditionChanged,
			Reason:            "pre-delete recheck: tracker deletion signal present but rule condition no longer matches",
			FreshUnregistered: true,
			FreshMsg:          msg,
		}
	}

	return PreDeleteRecheckOutcome{
		Status:            RecheckProceed,
		FreshUnregistered: true,
		FreshMsg:          msg,
	}
}
