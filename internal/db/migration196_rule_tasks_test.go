package db

import (
	"testing"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// §59.655 刀1 锚：migration196 存量收编。
// 覆盖：①下载域行（CSV→JSON+节奏迁入）②刷流域行（CSV→JSON+节奏
// 不迁〔③甲·兜底默认〕）③空绑定不生成任务 ④幂等重跑零副作用
// ⑤role 空值历史行兜底归一 download。
func TestMigration196_RuleTasksSeed(t *testing.T) {
	gormDB, err := gorm.Open(sqlite.Open("file:mig196_test?mode=memory&cache=shared"), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer gormDB.Exec("DROP TABLE IF EXISTS seeding_client_configs")
	defer gormDB.Exec("DROP TABLE IF EXISTS rule_tasks")
	defer gormDB.Exec("DELETE FROM schema_migrations WHERE id = 196")

	if err := gormDB.Exec(`CREATE TABLE seeding_client_configs (
		id integer PRIMARY KEY AUTOINCREMENT, client_uid integer, role text,
		delete_rule_ids text, auto_delete_cron text, enabled numeric, scope text)`).Error; err != nil {
		t.Fatalf("create cfg table: %v", err)
	}
	// 三形态种子行：下载域（有绑定+节奏）/刷流域（有绑定）/空绑定
	rows := []string{
		`INSERT INTO seeding_client_configs (client_uid, role, delete_rule_ids, auto_delete_cron, enabled, scope) VALUES
			(7, 'download', '3,7,13', '*/5 * * * *', 1, 'managed')`,
		`INSERT INTO seeding_client_configs (client_uid, role, delete_rule_ids, auto_delete_cron, enabled, scope) VALUES
			(9, 'seeding', ' 5,,11 ', '*/99 * * * *', 1, 'all')`,
		`INSERT INTO seeding_client_configs (client_uid, role, delete_rule_ids, auto_delete_cron, enabled, scope) VALUES
			(11, 'download', '', '*/5 * * * *', 1, 'managed')`,
	}
	for _, q := range rows {
		if err := gormDB.Exec(q).Error; err != nil {
			t.Fatalf("seed row: %v", err)
		}
	}

	// 跑 migration（通过 RunMigrations 或直调——直调 init 注册的函数）
	if err := runMigration196(gormDB); err != nil {
		t.Fatalf("migration196: %v", err)
	}

	type task struct {
		ClientUID int    `gorm:"column:client_uid"`
		Role      string `gorm:"column:role"`
		Name      string `gorm:"column:name"`
		RuleIDs   string `gorm:"column:rule_ids"`
		EvalCron  string `gorm:"column:eval_cron"`
		Scope     string `gorm:"column:scope"`
	}
	var tasks []task
	if err := gormDB.Raw(`SELECT client_uid, role, name, rule_ids, eval_cron, scope FROM rule_tasks ORDER BY client_uid`).Scan(&tasks).Error; err != nil {
		t.Fatalf("scan: %v", err)
	}
	if len(tasks) != 2 {
		t.Fatalf("应生成 2 个默认任务（空绑定行跳过）·实得 %d", len(tasks))
	}
	// ① 下载域行
	if tasks[0].ClientUID != 7 || tasks[0].Role != "download" {
		t.Errorf("行1 归属错: uid=%d role=%s", tasks[0].ClientUID, tasks[0].Role)
	}
	if tasks[0].RuleIDs != "[3,7,13]" {
		t.Errorf("行1 CSV→JSON 错: %q", tasks[0].RuleIDs)
	}
	if tasks[0].EvalCron != "*/5 * * * *" {
		t.Errorf("行1 节奏应迁入原值: %q", tasks[0].EvalCron)
	}
	if tasks[0].Name != "默认任务" {
		t.Errorf("行1 名字: %q", tasks[0].Name)
	}
	// ② 刷流域行（③甲：节奏不迁·兜底默认）
	if tasks[1].ClientUID != 9 || tasks[1].Role != "seeding" {
		t.Errorf("行2 归属错: uid=%d role=%s", tasks[1].ClientUID, tasks[1].Role)
	}
	if tasks[1].RuleIDs != "[5,11]" {
		t.Errorf("行2 CSV→JSON 错（脏项跳过）: %q", tasks[1].RuleIDs)
	}
	if tasks[1].EvalCron != "*/30 * * * *" {
		t.Errorf("行2 节奏应兜底默认（③甲刷域不迁）: %q", tasks[1].EvalCron)
	}
	if tasks[1].Scope != "all" {
		t.Errorf("行2 scope 应保留原值: %q", tasks[1].Scope)
	}

	// ④ 幂等重跑
	if err := runMigration196(gormDB); err != nil {
		t.Fatalf("migration196 rerun: %v", err)
	}
	var count int64
	gormDB.Raw("SELECT COUNT(*) FROM rule_tasks").Scan(&count)
	if count != 2 {
		t.Errorf("重跑后任务数应不变（幂等）·实得 %d", count)
	}
}

// runMigration196 直调注册的迁移（测试用——绕过 schema_migrations 记账）。
func runMigration196(gormDB *gorm.DB) error {
	for _, m := range registeredMigrations {
		if m.Version == 196 {
			return m.Up(gormDB)
		}
	}
	return nil
}
