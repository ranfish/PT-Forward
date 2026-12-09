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
	"time"
	"context"
	"encoding/json"
	"fmt"

	"go.uber.org/zap"
	"gorm.io/gorm"

	"github.com/ranfish/pt-forward/internal/companion"
	"github.com/ranfish/pt-forward/internal/util"
	"github.com/ranfish/pt-forward/internal/model"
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
	SetSuperSeeding(ctx context.Context, hash string, enable bool) error
	SetCategory(ctx context.Context, hash string, category string) error
	SetTorrentTags(ctx context.Context, hash string, tags []string) error
	SetSavePath(ctx context.Context, hash string, savePath string) error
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

// Execute 执行规则动作（分派+执行记录）。返回 (ok, reason)。
// 执行记录每行落库（含失败——重试轨迹可见）。
func (e *ActionExecutor) Execute(ctx context.Context, in ActionInput) (bool, string) {
	if in.Client == nil || in.Rule == nil || in.InfoHash == "" {
		return false, "invalid action input"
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
		return true, "skip: target state already reached"
	}
	ok, reason := e.dispatch(ctx, in)
	e.recordExecution(ctx, in, ok, reason)
	return ok, reason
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

func (e *ActionExecutor) dispatch(ctx context.Context, in ActionInput) (bool, string) {
	r := in.Rule
	hash := in.InfoHash
	c := in.Client
	p := parseActionParams(r.ActionParams)

	switch r.Action {
	case "delete":
		return e.executeDelete(ctx, in)

	case "pause":
		if err := c.PauseTorrent(ctx, hash); err != nil {
			return false, fmt.Sprintf("pause: %v", err)
		}
		return true, ""

	case "resume":
		if err := c.ResumeTorrent(ctx, hash); err != nil {
			return false, fmt.Sprintf("resume: %v", err)
		}
		return true, ""

	case "limit_speed", "upload_limit":
		// 参数源：ActionParams 优先（新形态）·LimitSpeedBytes 散字段兜底（存量）
		limit := p.LimitBytesPerSec
		if limit <= 0 {
			limit = r.LimitSpeedBytes
		}
		if limit <= 0 {
			return false, "limit_speed: 参数为 0（LimitSpeedBytes/ActionParams 均未配）"
		}
		if err := c.SetUploadLimit(ctx, hash, limit); err != nil {
			return false, fmt.Sprintf("limit_speed: %v", err)
		}
		return true, ""

	case "super_seeding":
		if err := c.SetSuperSeeding(ctx, hash, p.Enable); err != nil {
			return false, fmt.Sprintf("super_seeding: %v", err)
		}
		return true, ""

	case "set_category":
		if p.Category == "" {
			return false, "set_category: 参数 category 未配"
		}
		if err := c.SetCategory(ctx, hash, p.Category); err != nil {
			return false, fmt.Sprintf("set_category: %v", err)
		}
		return true, ""

	case "set_tags":
		if len(p.Tags) == 0 {
			return false, "set_tags: 参数 tags 未配"
		}
		if err := c.SetTorrentTags(ctx, hash, p.Tags); err != nil {
			return false, fmt.Sprintf("set_tags: %v", err)
		}
		return true, ""

	case "set_save_path":
		// §59.652 手动专用收缩：数据物理移动（§59.635 竞态域）不自动
		// 执行——配置层已拒绝新规则·此处为存量/API 直造兜底拦截。
		return false, "set_save_path: 该动作已收缩为手动专用（迁移保存路径由用户自行执行）"

	case "reannounce":
		if err := c.Reannounce(ctx, hash); err != nil {
			return false, fmt.Sprintf("reannounce: %v", err)
		}
		return true, ""

	case "recheck":
		// §59.652 手动专用收缩：全量读盘 IO（242 重载实证+串行循环
		// 无解）不自动执行——同 set_save_path 兜底拦截。
		return false, "recheck: 该动作已收缩为手动专用（重新校验由用户自行执行）"

	default:
		return false, fmt.Sprintf("unknown action: %s", r.Action)
	}
}

// executeDelete delete 家族（安全语义全保留——终稿④）：
// Reannounce 族（ReannounceBefore）+PlanDelete 数据保护（单颗删除+有同伴
// → DeleteData 强制 false）+簇连带（DeleteCompanions）+同伴逐删。
// DeleteNum 每轮 N 颗节流属匹配层（matchRuleWithCache）不在执行层——
// 本引擎执行单颗（调用方已按 N 截断后逐颗调）。
func (e *ActionExecutor) executeDelete(ctx context.Context, in ActionInput) (bool, string) {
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
		return false, fmt.Sprintf("delete: %v", err)
	}
	return true, ""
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
func (e *ActionExecutor) recordExecution(ctx context.Context, in ActionInput, ok bool, reason string) {
	if e.db == nil {
		return
	}
	result := "ok"
	if !ok {
		result = "fail"
	}
	rec := &model.RuleExecution{
		RuleID:      in.Rule.ID,
		RuleAlias:   in.Rule.Alias,
		ClientUID:   in.ClientUID,
		InfoHash:    in.InfoHash,
		TorrentName: in.Name,
		Action:      in.Rule.Action,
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
			in.InfoHash, in.Rule.ID, in.Rule.Action, result, in.TaskID, today, tomorrow).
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
