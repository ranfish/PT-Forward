package model

import "time"

// RuleTask §59.655 下载规则任务（1:N 任务级绑定——「任务绑下载器绑下载规则」
// 范式对齐·与 RSS 订阅任务/自动发布任务同构）。
//
// 共表 role 区分（SeedingClientConfig 先例）：download=下载域任务·
// seeding=刷流域任务——任务的 role 必须匹配下载器 role（API 层防呆：
// 下载器 role=seeding → 任务 role=seeding·否则 → 任务 role=download）。
//
// EvalCron 仅下载域消费（syncer per-任务评估节奏）——刷流域节奏跟全局
// 30min（§59.655 ③甲：配置行 AutoDeleteCron 在刷流域零消费实证·任务
// 不带节奏消费）·刷流域任务表单不渲染该字段（防「设了不生效」假绿）。
//
// SavePath 可选过滤（空=全下载器——混合形态：主题切分为主+可选路径
// 过滤）——与 AutoPublishTask 的 path=必要字段+UNIQUE 身份语义不同：
// 本表 path 是过滤器不是身份（管理域 vs 发布域的域语义差异）。
//
// RuleIDs 为 JSON 数组（对齐 AutoPublishTask 任务级绑定惯例·CSV 随
// SeedingClientConfig 旧列在刀4 退役）。
type RuleTask struct {
	ID        uint      `json:"id" gorm:"primaryKey;autoIncrement"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`

	ClientUID uint   `json:"client_uid" gorm:"not null;index;uniqueIndex:idx_rule_task_client_name"`
	Role      string `json:"role" gorm:"size:20;not null;default:'download'"` // download|seeding
	Name      string `json:"name" gorm:"size:100;not null;uniqueIndex:idx_rule_task_client_name"`

	RuleIDs string `json:"rule_ids" gorm:"type:text"` // JSON 数组（如 [3,7,13]）

	Enabled  bool   `json:"enabled" gorm:"default:true"`
	EvalCron string `json:"eval_cron" gorm:"size:100;default:'*/30 * * * *'"` // 仅下载域消费（③甲）
	Scope    string `json:"scope" gorm:"size:16;not null;default:'managed'"`  // managed|all——任务级（默认保守）
	SavePath string `json:"save_path" gorm:"size:500"`                        // 可选过滤·空=全下载器
}

func (RuleTask) TableName() string { return "rule_tasks" }

// RuleTaskRoles 任务角色枚举（共表 role 区分·SeedingClientConfig 先例）。
const (
	RuleTaskRoleDownload = "download"
	RuleTaskRoleSeeding  = "seeding"
)

// MatchClientRoleTask 任务 role 与下载器 role 的匹配判定（API 层防呆用）。
// 下载器 role=seeding（刷流专用）→ 任务必须 seeding；其余
// （download/master_reseed/reseed）→ 任务必须 download。
func MatchClientRoleTask(taskRole, clientRole string) bool {
	if clientRole == "seeding" {
		return taskRole == RuleTaskRoleSeeding
	}
	return taskRole == RuleTaskRoleDownload
}
