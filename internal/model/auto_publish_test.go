package model

import (
	"testing"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// §59.630 刀1 锚测试：自动发布两表模型——结构完整性+UNIQUE 约束+建表冒烟。
// 空态三问（§59.403）：纯新表零存量——空库建表即「空态=预期」（无迁移数据路径）。

func setupAutoPublishDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(t.TempDir()+"/auto_publish.db"), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.AutoMigrate(&AutoPublishTask{}, &AutoPublishRecord{}); err != nil {
		t.Fatalf("automigrate: %v", err)
	}
	return db
}

// B1：建表冒烟+字段完整性（关键列全在）
func TestAutoPublishTask_TablesAndColumns(t *testing.T) {
	db := setupAutoPublishDB(t)

	for _, table := range []string{"auto_publish_tasks", "auto_publish_records"} {
		var count int64
		db.Raw("SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name=?", table).Scan(&count)
		if count != 1 {
			t.Fatalf("B1: 表 %s 未建", table)
		}
	}

	// 任务表关键列（水位线/簇单任务 UNIQUE 载体/规则联动列）
	for _, col := range []string{"enabled_at", "client_uid", "save_path", "target_sites", "rule_ids"} {
		var n int64
		db.Raw("SELECT COUNT(*) FROM pragma_table_info('auto_publish_tasks') WHERE name=?", col).Scan(&n)
		if n != 1 {
			t.Errorf("B1: auto_publish_tasks 缺列 %s", col)
		}
	}
	// 登记表关键列（簇键四元组/状态/明细）
	for _, col := range []string{"task_id", "client_uid", "save_path", "name", "info_hash", "status", "detail"} {
		var n int64
		db.Raw("SELECT COUNT(*) FROM pragma_table_info('auto_publish_records') WHERE name=?", col).Scan(&n)
		if n != 1 {
			t.Errorf("B1: auto_publish_records 缺列 %s", col)
		}
	}
}

// B2：簇单任务命中（UNIQUE(client_uid, save_path)——同下载器同路径第二任务被拒）
func TestAutoPublishTask_UniqueClientPath(t *testing.T) {
	db := setupAutoPublishDB(t)
	task := AutoPublishTask{Name: "t1", ClientUID: 1, SavePath: "/PT10/SSD", TargetSites: `["a"]`}
	if err := db.Create(&task).Error; err != nil {
		t.Fatalf("B2: 首任务创建应成功: %v", err)
	}
	dup := AutoPublishTask{Name: "t2", ClientUID: 1, SavePath: "/PT10/SSD", TargetSites: `["b"]`}
	if err := db.Create(&dup).Error; err == nil {
		t.Error("B2: UNIQUE(client_uid, save_path) 未生效——同下载器同路径第二任务被放行（簇双命中）")
	}
	// 不同路径可建（多任务多路径并存）
	ok := AutoPublishTask{Name: "t3", ClientUID: 1, SavePath: "/PT11", TargetSites: `["a"]`}
	if err := db.Create(&ok).Error; err != nil {
		t.Errorf("B2: 不同路径任务应可建: %v", err)
	}
}

// B3：登记表簇键去重（UNIQUE(task_id, client_uid, save_path, name)）
func TestAutoPublishRecord_UniqueClusterKey(t *testing.T) {
	db := setupAutoPublishDB(t)
	rec := AutoPublishRecord{TaskID: 1, ClientUID: 1, SavePath: "/PT10", Name: "簇A", InfoHash: "h1", Status: "discovered"}
	if err := db.Create(&rec).Error; err != nil {
		t.Fatalf("B3: 首登记应成功: %v", err)
	}
	dup := AutoPublishRecord{TaskID: 1, ClientUID: 1, SavePath: "/PT10", Name: "簇A", InfoHash: "h1", Status: "done"}
	if err := db.Create(&dup).Error; err == nil {
		t.Error("B3: 簇键 UNIQUE 未生效——同簇第二行被放行（worker 重复消费）")
	}
	// 同簇不同任务=不同行（任务删除重建场景）
	other := AutoPublishRecord{TaskID: 2, ClientUID: 1, SavePath: "/PT10", Name: "簇A", InfoHash: "h1", Status: "discovered"}
	if err := db.Create(&other).Error; err != nil {
		t.Errorf("B3: 不同任务的同簇应可登记: %v", err)
	}
}

// B4：状态机值域锚（discovered 起始+waiting_artifacts+终态集——§59.630 定案全态）
func TestAutoPublishRecord_StatusMachine(t *testing.T) {
	db := setupAutoPublishDB(t)
	// 全流转值域冒烟：discovered→fetching→waiting_artifacts→classified→publishing→done
	// + 分流终态 pending_human/skipped/failed
	flow := []string{"discovered", "fetching", "waiting_artifacts", "classified", "publishing", "done",
		"pending_human", "skipped", "failed"}
	for i, st := range flow {
		r := AutoPublishRecord{TaskID: 100, ClientUID: 1, SavePath: "/x", Name: string(rune('a' + i)), Status: st}
		if err := db.Create(&r).Error; err != nil {
			t.Errorf("B4: 状态 %s 落库失败: %v", st, err)
		}
	}
	var n int64
	db.Model(&AutoPublishRecord{}).Where("status IN ?", []string{"waiting_artifacts", "pending_human"}).Count(&n)
	if n != 2 {
		t.Errorf("B4: waiting/人工态计数应 2·got %d", n)
	}
}

// B5：零 seed 锚（§59.630 定案——空库无预置任务）
func TestAutoPublishTask_ZeroSeed(t *testing.T) {
	db := setupAutoPublishDB(t)
	var n int64
	db.Model(&AutoPublishTask{}).Count(&n)
	if n != 0 {
		t.Errorf("B5: 零 seed 违反——空库存在 %d 个预置任务", n)
	}
}
