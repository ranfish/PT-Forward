package model

import "time"

// §59.631 刀1：下载规则执行记录（跨域统一历史=审计——用户定案 A）。
// per 执行一行（含失败）：谁（rule_id）·对哪颗（hash/客户端）·执行什么（action/
// params）·结果（result）·何时（created_at）。刷流域 SeedingTorrentRecord 状态机
// 保留不动（域内状态）；本表=跨域历史层（不替代）。
// 保留策略：默认 90 天清理（实施细节标注①——历史表膨胀防线）。
type RuleExecution struct {
	ID        uint      `json:"id" gorm:"primaryKey;autoIncrement"`
	CreatedAt time.Time `json:"created_at"`

	RuleID      uint   `json:"rule_id" gorm:"not null;index"`    // 规则（悬空容忍：规则删除后历史仍可读——§59.251）
	RuleAlias   string `json:"rule_alias" gorm:"size:100"`       // 规则名快照（删除后可读）
	ClientUID   uint   `json:"client_uid" gorm:"not null;index"` // 下载器
	InfoHash    string `json:"info_hash" gorm:"size:40;index"`   // 种子（种子级——与簇/站无关）
	TorrentName string `json:"torrent_name" gorm:"size:500"`     // 展示名快照

	Action       string `json:"action" gorm:"size:30;not null"` // 执行动作
	ActionParams string `json:"action_params" gorm:"type:text"` // 执行时参数快照

	// §59.655 刀2：任务维度（可观测「哪个任务执行的」——下载域任务化
	// 评估写入；刷流域/发布任务侧零值——任务删除后悬空容忍〔§59.251
	// 同族·RuleID 先例〕）。
	TaskID   uint   `json:"task_id" gorm:"index"`
	TaskName string `json:"task_name" gorm:"size:100"`
	// §59.656 刀3：同日同键重复执行计数（节流——10 倍减量）
	RepeatCount int `json:"repeat_count" gorm:"default:1"`

	// Result：ok=成功 / fail=失败（error 内容在 Reason）/ skip=删前复核跳过
	// （§59.803：信号消失或复合条件不再匹配·不下发删除；fail 含复核查询失败）
	// ——每轮执行一行（自动重试=周期自愈·多行可见重试轨迹·0d 定案）。
	Result string `json:"result" gorm:"size:10;not null;index"`
	Reason string `json:"reason" gorm:"size:500"` // 失败原因/详情（not found 等）
}

func (RuleExecution) TableName() string { return "rule_executions" }
