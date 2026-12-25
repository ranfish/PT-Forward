package rule

// §59.631 刀2：统一动作分派引擎——种子级规则指令执行的单点。
//
// 以刷流引擎三动作实现（executeRuleAction 家族）为基座语义移植+
// 七新动作扩展（全走 adapter 现有接口·零新 RPC）：
//
//	delete       旧三动作（簇连带可选+Reannounce 族+PlanDelete 数据保护+
//	             DeleteNum 每轮 N 颗节流——安全语义全保留·终稿④）
//	pause        旧三动作（种子级幂等）
//	limit_speed  旧三动作（LimitSpeedBytes 散字段）
//	upload_limit 新（ActionParams.limit_bytes_per_sec——与 limit_speed 同义
//	             规范名·参数源优先 ActionParams 后散字段兜底）
//	resume       新（ResumeTorrent）
//	super_seeding 新（ActionParams.enable bool）
//	set_category 新（ActionParams.category string）
//	set_tags     新（ActionParams.tags []string）
//	reannounce   新（独立动作化——旧形态是 delete 前的 ReannounceBefore）
//
// §59.652 变更（幂等门+手动专用收缩）：
//	· 幂等门（律一恒命中族三动作）：pause/set_category/set_tags——
//	  Execute 入口统一判「目标态已达成」（当轮 AllTorrents 实态）→
//	  跳过不执行不落记录；参数无效旁路到 dispatch fail（显性提醒）
//	· recheck/set_save_path 收缩为手动专用（IO 风暴/数据物理移动
//	  风险）——配置层拒绝+此处兜底拦截·不再自动执行
//	· 其余动作不设门（三律定性·见 §59.652）
//
// 执行记录：每执行一行 rule_executions（含失败——0d 周期自愈多行重试轨迹）。
// 两域接入：下载域（syncer）替换内联执行（缺口①修复）；刷流域（seeding）
// 行为等价迁移（域内状态机副作用留在域侧——本引擎只做指令+记录）。

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"go.uber.org/zap"
	"gorm.io/gorm"

	"github.com/ranfish/pt-forward/internal/companion"
	"github.com/ranfish/pt-forward/internal/model"
	"github.com/ranfish/pt-forward/internal/util"
)

// DownloaderClient 动作指令执行接口（model.DownloaderClient 的子集——
// 依赖注入·测试可 mock）。
type DownloaderClient interface {
	GetName() string
	DeleteTorrent(ctx context.Context, hash string, deleteFiles bool) error
	PauseTorrent(ctx context.Context, hash string) error
	ResumeTorrent(ctx context.Context, hash string) error
	Reannounce(ctx context.Context, hash string) error
	Recheck(ctx context.Context, hash string) error
	SetUploadLimit(ctx context.Context, infoHash string, limitBytesPerSec int64) error
	// ClearUploadLimit §59.670 刀2：解除方向指令（release 执行面）。
	ClearUploadLimit(ctx context.Context, infoHash string) error
	SetSuperSeeding(ctx context.Context, hash string, enable bool) error
	SetCategory(ctx context.Context, hash string, category string) error
	SetTorrentTags(ctx context.Context, hash string, tags []string) error
	SetSavePath(ctx context.Context, hash string, savePath string) error
	// §59.803: 删前复核数据源（读取下载器缓存的最近 tracker announce 结果）。
	GetTrackerMessagesAll(ctx context.Context, hash string) ([]model.TrackerMessage, error)
}

// ActionExecutor 统一动作分派引擎。
type ActionExecutor struct {
	db     *gorm.DB
	logger *zap.Logger
}

func NewActionExecutor(db *gorm.DB, logger *zap.Logger) *ActionExecutor {
	return &ActionExecutor{db: db, logger: logger}
}

// ActionInput 动作执行输入（种子级——与簇/站无关·终稿 1）。
type ActionInput struct {
	Client    DownloaderClient
	ClientUID uint // 执行记录归属（调用方传入）
	InfoHash  string
	Name      string
	SavePath  string
	Rule      *model.DeleteRule
	// AllTorrents 簇同伴判定源（delete 的 DeleteCompanions/PlanDelete 需要——
	// 调用方传入该客户端当前种子集；非 delete 动作可 nil）。
	AllTorrents []*model.TorrentInfo
	// §59.655 刀2：任务维度（rule_executions 可观测「哪个任务执行的」；
	// 刷流域/发布任务侧调用不传=零值——历史兼容）。
	TaskID   uint
	TaskName string
	// §59.803: 评估时规则上下文（删前复核用新鲜 unregistered 值重评估
	// 整条规则；信号消失清 mark 后同步清零当轮上下文）。非 delete 可 nil。
	Context *Context
}

// actionParams 解析后的新动作参数。
type actionParams struct {
	LimitBytesPerSec int64    `json:"limit_bytes_per_sec"`
	Enable           bool     `json:"enable"`
	Category         string   `json:"category"`
	Tags             []string `json:"tags"`
	SavePath         string   `json:"save_path"`
}

func parseActionParams(raw string) actionParams {
	var p actionParams
	if raw != "" {
		_ = json.Unmarshal([]byte(raw), &p)
	}
	return p
}

// resolveRuleLimitBytes §59.670 刀2: 规则限速值解析（ActionParams 优先·
// LimitSpeedBytes 散字段兜底——与 dispatch 的 limit_speed 分派同源）。
func resolveRuleLimitBytes(r *model.DeleteRule, p actionParams) int64 {
	if p.LimitBytesPerSec > 0 {
		return p.LimitBytesPerSec
	}
	return r.LimitSpeedBytes
}

// ResolveRuleLimitBytes §59.670 刀2: 限速值解析公共入口（调用方判定
// 「限速值>0 才算可解除的限速规则」用）。
func ResolveRuleLimitBytes(r *model.DeleteRule) int64 {
	return resolveRuleLimitBytes(r, parseActionParams(r.ActionParams))
}

// Execute 执行规则动作（分派+执行记录）。返回 (ok, reason)——§59.803
// 三态兼容包装：skip（复核跳过）不是失败，返回 ok=true；新调用方应使用
// ExecuteAction 区分 skip 与 ok（防把 skip 当删除成功推进域状态）。
func (e *ActionExecutor) Execute(ctx context.Context, in ActionInput) (bool, string) {
	res, reason := e.ExecuteAction(ctx, in)
	return res != ActionResultFail, reason
}

// ExecuteAction §59.803 三态执行入口：返回 ok / fail / skip。
// 执行记录每行落库（含失败与复核跳过——重试/跳过轨迹可见）。
func (e *ActionExecutor) ExecuteAction(ctx context.Context, in ActionInput) (ActionResult, string) {
	if in.Client == nil || in.Rule == nil || in.InfoHash == "" {
		return ActionResultFail, "invalid action input"
	}
	// §59.652 幂等门（律一恒命中族）：目标态已达成 → 不执行不落记录
	// （每轮重查判据=当轮 AllTorrents 实态·跳过=无事发生）。判据缺失
	// （AllTorrents nil / hash 不在列表）→ 放行执行（有判据才拦·防门
	// 自身引入假阴性）。参数无效时旁路到 dispatch fail（「未配」显性
	// 可见·不被门吞——用户定案：配置好才执行）。
	if skipped := e.targetStateReached(in); skipped {
		if e.logger != nil {
			e.logger.Debug("rule action skipped: target state already reached",
				zap.String("action", in.Rule.Action),
				zap.String("info_hash", in.InfoHash),
				zap.Uint("rule_id", in.Rule.ID))
		}
		// 旧语义：目标态已达=成功跳过（不落记录）；保留 ActionResultOK 防调用方误报
		return ActionResultOK, "skip: target state already reached"
	}
	res, reason := e.dispatch(ctx, in)
	e.recordExecution(ctx, in, res, reason)
	return res, reason
}

// ExecuteRelease §59.670 刀2：解除方向执行（同一规则 trigger 未中+解除条件命中
// 时由评估方调用——规则的 Action 不变·release 是反向评估而非新动作类型）。
//
// 实态门（§59.652 无判据放行哲学同构）：
//
//	·AllTorrents 无该种子判据 → 放行（防门自身假阴性）
//	·实态未限（UploadLimit<=0）→ skip 不落记录（无事发生——防冗余 RPC·
//	  幂等门「跳过=无事发生」同语义）
//	·实态被限（无论谁限的——终态哲学只看现状）→ ClearUploadLimit
//
// 动作边界：非限速类动作调用=配置面异常（评估方已过滤·此处防御回 false）。
// 执行记录 action 标签=clear_upload_limit（与限速行区分——审计可观测方向）。
func (e *ActionExecutor) ExecuteRelease(ctx context.Context, in ActionInput) (bool, string) {
	if in.Client == nil || in.Rule == nil || in.InfoHash == "" {
		return false, "invalid release input"
	}
	if !IsLimitAction(in.Rule.Action) {
		return false, "release: non-limit action (限速/解限速对等·只配对出现)"
	}
	ti := findTorrent(in.AllTorrents, in.InfoHash)
	if ti != nil && ti.UploadLimit <= 0 {
		if e.logger != nil {
			e.logger.Debug("rule release skipped: not limited (reality gate)",
				zap.String("info_hash", in.InfoHash),
				zap.Uint("rule_id", in.Rule.ID))
		}
		return true, "skip: not limited"
	}
	if err := in.Client.ClearUploadLimit(ctx, in.InfoHash); err != nil {
		reason := fmt.Sprintf("clear_upload_limit: %v", err)
		e.recordExecutionAction(ctx, in, "clear_upload_limit", ActionResultFail, reason)
		return false, reason
	}
	e.recordExecutionAction(ctx, in, "clear_upload_limit", ActionResultOK, "")
	return true, ""
}

// targetStateReached §59.652 幂等门判定（单点覆盖两个调用方：
// syncer 评估轮+worker 任务级评估）。仅律一族动作（pause/
// set_category/set_tags）——其余动作按三律定性不设门（resume
// 无实证/limit_speed 律二自收敛/reannounce 律三瞬态/
// super_seeding 重设同值无风险/delete 评估层天然幂等）。
// set_tags 判定用集合全等（SetTorrentTags 为 removeTags+addTags
// 替换语义——⊆ 判定会把「该移除多余标签」误判跳过）。
func (e *ActionExecutor) targetStateReached(in ActionInput) bool {
	ti := findTorrent(in.AllTorrents, in.InfoHash)
	if ti == nil {
		return false // 无判据放行
	}
	p := parseActionParams(in.Rule.ActionParams)
	switch in.Rule.Action {
	case "pause":
		return ti.IsPaused
	case "set_category":
		// 参数有效性前置：空参旁路到 dispatch fail（配置错误显性提醒）
		return p.Category != "" && ti.Category == p.Category
	case "set_tags":
		return len(p.Tags) > 0 && tagsEqual(ti.Tags, p.Tags)
	case "limit_speed", "upload_limit":
		// §59.670 刀2：限速方向实态门（§59.652 幂等门扩展——原「律二自收敛
		// 不设门」因无实态数据；刀1 UploadLimit 补上判据面）。已限同值→目标态
		// 达成。KB 粒度归一（tr 整除损失吸收+qB 亚 KB 差异无意义）。无参→
		// 放行 dispatch 显性 fail（「未配」可见·§59.652 同哲学）。
		limit := resolveRuleLimitBytes(in.Rule, p)
		if limit <= 0 {
			return false
		}
		return ti.UploadLimit > 0 && ti.UploadLimit/1024 == limit/1024
	}
	return false
}

// tagsEqual 集合全等判定（替换语义的幂等判据——顺序无关·成员一致）。
func tagsEqual(current, target []string) bool {
	if len(current) != len(target) {
		return false
	}
	set := make(map[string]struct{}, len(current))
	for _, t := range current {
		set[t] = struct{}{}
	}
	for _, t := range target {
		if _, ok := set[t]; !ok {
			return false
		}
	}
	return true
}

func (e *ActionExecutor) dispatch(ctx context.Context, in ActionInput) (ActionResult, string) {
	r := in.Rule
	hash := in.InfoHash
	c := in.Client
	p := parseActionParams(r.ActionParams)

	switch r.Action {
	case "delete":
		return e.executeDelete(ctx, in)

	case "pause":
		if err := c.PauseTorrent(ctx, hash); err != nil {
			return ActionResultFail, fmt.Sprintf("pause: %v", err)
		}
		return ActionResultOK, ""

	case "resume":
		if err := c.ResumeTorrent(ctx, hash); err != nil {
			return ActionResultFail, fmt.Sprintf("resume: %v", err)
		}
		return ActionResultOK, ""

	case "limit_speed", "upload_limit":
		// 参数源：ActionParams 优先（新形态）·LimitSpeedBytes 散字段兜底（存量）
		limit := p.LimitBytesPerSec
		if limit <= 0 {
			limit = r.LimitSpeedBytes
		}
		if limit <= 0 {
			return ActionResultFail, "limit_speed: 参数为 0（LimitSpeedBytes/ActionParams 均未配）"
		}
		if err := c.SetUploadLimit(ctx, hash, limit); err != nil {
			return ActionResultFail, fmt.Sprintf("limit_speed: %v", err)
		}
		return ActionResultOK, ""

	case "super_seeding":
		if err := c.SetSuperSeeding(ctx, hash, p.Enable); err != nil {
			return ActionResultFail, fmt.Sprintf("super_seeding: %v", err)
		}
		return ActionResultOK, ""

	case "set_category":
		if p.Category == "" {
			return ActionResultFail, "set_category: 参数 category 未配"
		}
		if err := c.SetCategory(ctx, hash, p.Category); err != nil {
			return ActionResultFail, fmt.Sprintf("set_category: %v", err)
		}
		return ActionResultOK, ""

	case "set_tags":
		if len(p.Tags) == 0 {
			return ActionResultFail, "set_tags: 参数 tags 未配"
		}
		if err := c.SetTorrentTags(ctx, hash, p.Tags); err != nil {
			return ActionResultFail, fmt.Sprintf("set_tags: %v", err)
		}
		return ActionResultOK, ""

	case "set_save_path":
		// §59.652 手动专用收缩：数据物理移动（§59.635 竞态域）不自动
		// 执行——配置层已拒绝新规则·此处为存量/API 直造兜底拦截。
		return ActionResultFail, "set_save_path: 该动作已收缩为手动专用（迁移保存路径由用户自行执行）"

	case "reannounce":
		if err := c.Reannounce(ctx, hash); err != nil {
			return ActionResultFail, fmt.Sprintf("reannounce: %v", err)
		}
		return ActionResultOK, ""

	case "recheck":
		// §59.652 手动专用收缩：全量读盘 IO（242 重载实证+串行循环
		// 无解）不自动执行——同 set_save_path 兜底拦截。
		return ActionResultFail, "recheck: 该动作已收缩为手动专用（重新校验由用户自行执行）"

	default:
		return ActionResultFail, fmt.Sprintf("unknown action: %s", r.Action)
	}
}

// executeDelete delete 家族（安全语义全保留——终稿④）：
// Reannounce 族（ReannounceBefore）+PlanDelete 数据保护（单颗删除+有同伴
// → DeleteData 强制 false）+簇连带（DeleteCompanions）+同伴逐删。
// DeleteNum 每轮 N 颗节流属匹配层（matchRuleWithCache）不在执行层——
// 本引擎执行单颗（调用方已按 N 截断后逐颗调）。
func (e *ActionExecutor) executeDelete(ctx context.Context, in ActionInput) (ActionResult, string) {
	r := in.Rule
	hash := in.InfoHash
	c := in.Client

	// ① ReannounceBefore：删前重新 announce（tracker 记录最后上传量·统计保真）
	// 简化形态：单次+固定等待（重试族属刷流域增强·引擎层保留核心语义）。
	if r.ReannounceBefore {
		if err := c.Reannounce(ctx, hash); err != nil {
			if e.logger != nil {
				e.logger.Warn("rule action: reannounce before delete failed（继续删）",
					zap.String("hash", hash[:min(10, len(hash))]), zap.Error(err))
			}
		}
	}

	// ①.5 §59.803 删前复核（仅依赖站点删种字段的 delete 规则）：
	// 读取下载器缓存的最新 tracker 消息，用新鲜 unregistered/unregistered_msg
	// 重评估整条规则；信号消失清 mark 并 skip，查询失败 fail-closed。
	if NeedsPreDeleteRecheck(r) {
		rechecker := NewPreDeleteRechecker(e.db, e.logger)
		out := rechecker.Recheck(ctx, c, in.ClientUID, hash, r, in.Context)
		switch out.Status {
		case RecheckSignalGone, RecheckConditionChanged:
			if e.logger != nil {
				e.logger.Info("rule action: delete skipped by pre-delete recheck",
					zap.String("hash", hash[:min(10, len(hash))]),
					zap.String("rule_alias", r.Alias),
					zap.String("reason", out.Reason))
			}
			return ActionResultSkip, out.Reason
		case RecheckQueryFailed:
			if e.logger != nil {
				e.logger.Warn("rule action: delete blocked by pre-delete recheck failure",
					zap.String("hash", hash[:min(10, len(hash))]),
					zap.String("rule_alias", r.Alias),
					zap.String("reason", out.Reason))
			}
			return ActionResultFail, out.Reason
		}
	}

	// ② PlanDelete（数据保护内置）：单颗删除+有同伴→DeleteData 强制 false。
	target := findTorrent(in.AllTorrents, hash)
	// 回归审核①修：AllTorrents nil/目标不在列表时 fallback 单 hash（原
	// PlanDelete(nil,...) 返回空 MainHash→DeleteTorrent("") 失败——边界防御）
	if target == nil {
		target = &model.TorrentInfo{Hash: hash, Name: in.Name, SavePath: in.SavePath}
	}
	plan := companion.PlanDelete(target, in.AllTorrents, r.DeleteCompanions, true)
	if plan.MainHash == "" {
		plan.MainHash = hash
	}
	for _, compHash := range plan.CompanionHashes {
		if err := c.DeleteTorrent(ctx, compHash, false); err != nil {
			if e.logger != nil {
				e.logger.Warn("rule action: companion delete failed",
					zap.String("hash", compHash[:min(10, len(compHash))]), zap.Error(err))
			}
		}
	}
	if err := c.DeleteTorrent(ctx, plan.MainHash, plan.DeleteData); err != nil {
		return ActionResultFail, fmt.Sprintf("delete: %v", err)
	}
	return ActionResultOK, ""
}

func findTorrent(all []*model.TorrentInfo, hash string) *model.TorrentInfo {
	for _, t := range all {
		if t != nil && t.Hash == hash {
			return t
		}
	}
	return nil
}

// recordExecution 执行记录（每执行一行含失败——0d 周期自愈重试轨迹）。
func (e *ActionExecutor) recordExecution(ctx context.Context, in ActionInput, res ActionResult, reason string) {
	e.recordExecutionAction(ctx, in, in.Rule.Action, res, reason)
}

// recordExecutionAction §59.670 刀2：带动作标签的执行记录（release 方向
// 标签=clear_upload_limit——与规则自身 Action 区分·轨迹可观测指令方向）。
// §59.803: result 三态 ok/fail/skip。
func (e *ActionExecutor) recordExecutionAction(ctx context.Context, in ActionInput, action string, res ActionResult, reason string) {
	if e.db == nil {
		return
	}
	result := string(res)
	if result != string(ActionResultOK) && result != string(ActionResultFail) && result != string(ActionResultSkip) {
		result = string(ActionResultFail)
	}
	rec := &model.RuleExecution{
		RuleID:      in.Rule.ID,
		RuleAlias:   in.Rule.Alias,
		ClientUID:   in.ClientUID,
		InfoHash:    in.InfoHash,
		TorrentName: in.Name,
		Action:      action,
		Result:      result,
		Reason:      reason,
		TaskID:      in.TaskID,
		TaskName:    in.TaskName,
		RepeatCount: 1,
	}

	// §59.656 刀3：节流——同日同键（info_hash+rule_id+action+result+
	// task_id）的重复执行不 INSERT 新行·改为 UPDATE repeat_count+1。
	// 33k/天→~3k/天（10 倍减量·拉锯实验 35 次/颗/天=1 行+count=35）。
	today := util.LocalDayStart(time.Now()) // §59.656 刀3：日界——16 篇 V-01 门禁
	tomorrow := today.Add(24 * time.Hour)

	var existing model.RuleExecution
	err := e.db.WithContext(ctx).
		Where("info_hash = ? AND rule_id = ? AND action = ? AND result = ? AND task_id = ? AND created_at >= ? AND created_at < ?",
			in.InfoHash, in.Rule.ID, action, result, in.TaskID, today, tomorrow).
		First(&existing).Error

	if err == nil {
		// 当日已有同键行 → repeat_count+1（不 INSERT）
		if err := e.db.WithContext(ctx).Model(&model.RuleExecution{}).
			Where("id = ?", existing.ID).
			Update("repeat_count", gorm.Expr("repeat_count + 1")).Error; err != nil {
			if e.logger != nil {
				e.logger.Warn("rule action: throttle update failed", zap.Error(err))
			}
		}
		return
	}

	// 无当日同键行 → INSERT 新行
	if err := e.db.WithContext(ctx).Create(rec).Error; err != nil {
		if e.logger != nil {
			e.logger.Warn("rule action: execution record failed", zap.Error(err))
		}
	}
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}
