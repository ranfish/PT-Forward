package model

import "time"

// §59.630: 自动发布任务（多下载器/多路径簇扫描驱动——用户侧边栏「发布管理」
// 下「一站多种」旁平级页面的配置单元）。任务=下载器(单选)×路径(单选)×目标站
// (JSON 多选)+规则绑定(§59.631 联动)。UNIQUE(client_uid, save_path) 保证簇
// 单任务命中。enabled_at=水位线 T0（置 ON 刷新——开启前存量/关闭期间落入
// 天然不触发）。
type AutoPublishTask struct {
	ID        uint      `json:"id" gorm:"primaryKey;autoIncrement"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`

	Name    string `json:"name" gorm:"size:200;not null"`
	Enabled bool   `json:"enabled" gorm:"default:false"` // 零 seed：默认关（§59.630 定案 C 同族）

	// 水位线 T0：任务置 ON 时刻（worker 查询面 created_at > T0 过滤）。
	EnabledAt *time.Time `json:"enabled_at"`

	ClientUID uint   `json:"client_uid" gorm:"not null;uniqueIndex:idx_auto_publish_task_path"`         // 下载器单选
	SavePath  string `json:"save_path" gorm:"size:500;not null;uniqueIndex:idx_auto_publish_task_path"` // 路径单选（精确等值匹配·定案 13）

	TargetSites string `json:"target_sites" gorm:"type:text;not null"` // JSON 数组·多选（SiteTiles 选站点选）
	RuleIDs     string `json:"rule_ids" gorm:"type:text"`              // JSON 数组·下载规则绑定（§59.631 联动·任务级评估入口）

	// §59.728: 推种分类/标签（任务级——该任务发布的种子推种时携带；qB Category+Tags/TR 合并 labels）。JSON 数组。
	PushCategory string `json:"push_category" gorm:"size:100;default:''"`
	PushTags     string `json:"push_tags" gorm:"type:text"` // JSON 数组
}

func (AutoPublishTask) TableName() string { return "auto_publish_tasks" }

// §59.630: 自动发布登记表（簇级流程状态机·自动链私有工作台）。簇键=
// (task_id, client_uid, save_path, name) 唯一去重。status 流转：
// discovered→fetching→classified→publishing→done（发布执行走完·零成败
// 汇总——站级成败=PublishResultRecord 每站一行）；waiting_artifacts
// （⑱a：异步产物族缺 screenshots/BDInfo 或瞬态失败·复查轮重新分流）；
// 分流终态 pending_human/skipped/failed（链路级）。
// 重启恢复（17）：非终态行 worker 启动重入队列整簇重走链（预判层幂等
// 保证只补没做完的）。
type AutoPublishRecord struct {
	ID        uint      `json:"id" gorm:"primaryKey;autoIncrement"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`

	TaskID    uint   `json:"task_id" gorm:"not null;index;uniqueIndex:idx_auto_publish_record_cluster"`
	ClientUID uint   `json:"client_uid" gorm:"not null;uniqueIndex:idx_auto_publish_record_cluster"`
	SavePath  string `json:"save_path" gorm:"size:500;not null;uniqueIndex:idx_auto_publish_record_cluster"`
	Name      string `json:"name" gorm:"size:500;not null;uniqueIndex:idx_auto_publish_record_cluster"`

	InfoHash string `json:"info_hash" gorm:"size:40;index"` // 代表 hash（selectSourceMeta best 的 hash·预判防重复查询键）

	Status string `json:"status" gorm:"size:30;default:'discovered';index"`

	// detail JSON：各站明细 [{site,status,reason}]——status: pushed|
	// existing|failed|skipped_exclusion|skipped_covered（⑯a 单次三面
	// 统一置灰·reason 记来源面：tracker 做种/覆盖缓存/我方发布史）|
	// skipped_banned_group（§59.693: 原 skipped_disabled 出列——disabled
	// 是配置态·改集合过滤零记账——关闭目标站=未配置=零动作零日志）；
	// LocalAudit advisory WARN
	// 存此（持久可溯）；瞬态失败原因记此（waiting 复查参考）。
	Detail string `json:"detail" gorm:"type:text"`

	// §59.689 失败自动重试三层计数（migration204）：
	RetryCount    int `json:"retry_count" gorm:"not null;default:0"`    // failed 后自动重试次数（3 次封顶·人工重试清零）
	WaitingRounds int `json:"waiting_rounds" gorm:"not null;default:0"` // 瞬态自愈次数（20 次封顶·唯一计数点=瞬态分支）
	Retryable     int `json:"retryable" gorm:"not null;default:0"`      // 前置判定持久化（failed 落库时分类器判定·簇级=任一站可重试）
}

func (AutoPublishRecord) TableName() string { return "auto_publish_records" }
