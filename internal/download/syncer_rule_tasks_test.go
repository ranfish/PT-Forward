package download

import (
	"context"
	"go.uber.org/zap"
	"testing"
	"time"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/ranfish/pt-forward/internal/model"
	"github.com/ranfish/pt-forward/internal/rule"
)

// §59.655 刀2 锚：JSON rule_ids 解析。
func TestParseJSONRuleIDs(t *testing.T) {
	cases := []struct {
		raw  string
		want []uint
	}{
		{"[3,7,13]", []uint{3, 7, 13}},
		{"[]", nil},
		{"", nil},
		{"not-json", nil},
		{"[0,5]", []uint{5}},    // 零值过滤
		{"[5,-1]", nil},          // 负数=整包解析失败→nil 保守（脏数据跳过任务）
	}
	for _, tc := range cases {
		got := parseJSONRuleIDs(tc.raw)
		if len(got) != len(tc.want) {
			t.Errorf("parseJSONRuleIDs(%q) = %v·want %v", tc.raw, got, tc.want)
			continue
		}
		for i := range got {
			if got[i] != tc.want[i] {
				t.Errorf("parseJSONRuleIDs(%q)[%d] = %d·want %d", tc.raw, i, got[i], tc.want[i])
			}
		}
	}
}

// §59.655 刀2 锚：save_path 精确等值过滤（尾斜杠归一·前缀不误配）。
func TestFilterContextsByPath(t *testing.T) {
	mk := func(path string) *rule.Context { return &rule.Context{InfoHash: path, SavePath: path} }
	ctxs := []*rule.Context{
		mk("/downloads/frds"),
		mk("/downloads/frds/"), // 尾斜杠同路径
		mk("/downloads/frds-extra"), // 前缀相似——不应误配
		mk("/downloads/temp"),
	}
	got := filterContextsByPath(ctxs, "/downloads/frds")
	if len(got) != 2 {
		t.Fatalf("精确等值+尾斜杠归一应命中 2·实得 %d", len(got))
	}
	for _, rc := range got {
		if rc.SavePath != "/downloads/frds" && rc.SavePath != "/downloads/frds/" {
			t.Errorf("误配: %q", rc.SavePath)
		}
	}
	// 任务侧尾斜杠也归一
	got2 := filterContextsByPath(ctxs, "/downloads/frds/")
	if len(got2) != 2 {
		t.Errorf("任务侧尾斜杠归一应命中 2·实得 %d", len(got2))
	}
}

// §59.655 刀2 锚：调度与聚合（evaluateDueTasks 核心行为）。
// 覆盖：①同轮多任务到期只拉种一次（聚合）②未到期任务不评估不拉
// ③水位写入（到期判定）④孤儿水位键顺清。
func TestEvaluateDueTasksAggregation(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(t.TempDir()+"/agg.db"), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := db.AutoMigrate(&model.RuleTask{}, &model.DownloadTask{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	s := &Syncer{
		db:         db,
		logger:     zap.NewNop(),
		fitTimer:   rule.NewFitTimer(),
		taskScheds: make(map[uint]taskEvalMark),
	}

	now := time.Now()
	// 两任务：A 秒级 cron（必到期）·B 百年级 cron（永不到期）
	db.Create(&model.RuleTask{ClientUID: 7, Role: "download", Name: "A", RuleIDs: "[]", EvalCron: "* * * * * *"})
	var taskA model.RuleTask
	db.Where("name = ?", "A").First(&taskA)
	db.Create(&model.RuleTask{ClientUID: 7, Role: "download", Name: "B", RuleIDs: "[]", EvalCron: "0 0 1 1 * 9999"})
	var taskB model.RuleTask
	db.Where("name = ?", "B").First(&taskB)
	// role=seeding 行——不属于下载域（不应被发现）
	db.Create(&model.RuleTask{ClientUID: 7, Role: "seeding", Name: "S", RuleIDs: "[]"})
	var taskS model.RuleTask
	db.Where("name = ?", "S").First(&taskS)

	mc := &mockEvalClient{id: 7}
	s.evaluateDueTasks(context.Background(), mc, now)

	// ① 聚合：A due → 恰好一次拉种（B 未到期不触发）
	if mc.pulls != 1 {
		t.Errorf("拉种次数应=1（聚合）·实得 %d", mc.pulls)
	}
	// ② 水位：首轮两任务都写入（首次无水位=立即首评语义——任务新建即首评）
	if _, ok := s.taskScheds[taskA.ID]; !ok {
		t.Error("到期任务 A 水位应写入")
	}
	if _, ok := s.taskScheds[taskB.ID]; !ok {
		t.Error("首轮 B 也应写水位（首次立即首评）")
	}
	if _, ok := s.taskScheds[taskS.ID]; ok {
		t.Error("seeding 任务不应进入下载域评估")
	}

	// ③b 未到期判定（需先有水位——首次无水位=立即首评的语义前提下）：
	// 第一轮已写水位（now）。回拨 A 水位到远古（到期）·B 保持 now（未到）。
	s.taskScheds[taskA.ID] = taskEvalMark{clientUID: 7, lastEval: now.Add(-time.Hour)}
	s.taskScheds[taskB.ID] = taskEvalMark{clientUID: 7, lastEval: now}
	pullsBefore := mc.pulls
	s.evaluateDueTasks(context.Background(), mc, now)
	if mc.pulls != pullsBefore+1 {
		t.Errorf("第二轮仅 A 到期应拉种一次·实得增量 %d", mc.pulls-pullsBefore)
	}
	if m, ok := s.taskScheds[taskB.ID]; !ok || m.lastEval.Equal(now) == false {
		// B 保持首轮写入的 now（第二轮未到期不刷新——mark.lastEval 仍是首轮值）
		t.Errorf("未到期任务 B 水位不应刷新: %v", s.taskScheds[taskB.ID])
	}

	// ④ 孤儿清理：删掉 A 行后重跑——A 的水位键应被清
	db.Delete(&model.RuleTask{}, taskA.ID)
	s.evaluateDueTasks(context.Background(), mc, now)
	if _, ok := s.taskScheds[taskA.ID]; ok {
		t.Error("孤儿水位键未清理（任务已删）")
	}
}

// TestEvaluateDueTasksTwoDueOnePull §59.655 刀2 锚：同轮【两任务都到期】
// → 仍然只拉种一次（聚合的红线验证）。
func TestEvaluateDueTasksTwoDueOnePull(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(t.TempDir()+"/two.db"), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := db.AutoMigrate(&model.RuleTask{}, &model.DownloadTask{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	s := &Syncer{db: db, logger: zap.NewNop(), fitTimer: rule.NewFitTimer(), taskScheds: make(map[uint]taskEvalMark)}
	now := time.Now()

	db.Create(&model.RuleTask{ClientUID: 7, Role: "download", Name: "A", RuleIDs: "[]", EvalCron: "* * * * * *"})
	db.Create(&model.RuleTask{ClientUID: 7, Role: "download", Name: "B", RuleIDs: "[]", EvalCron: "* * * * * *"})
	mc := &mockEvalClient{id: 7}
	s.evaluateDueTasks(context.Background(), mc, now)

	if mc.pulls != 1 {
		t.Errorf("两任务同轮到期应只拉种一次（聚合红线）·实得 %d", mc.pulls)
	}
	if len(s.taskScheds) != 2 {
		t.Errorf("两任务水位都应写入·实得 %d 键", len(s.taskScheds))
	}
}

// TestEvaluateDueTasksMultiClientIsolation §59.655 刀2 回归锚：
// 多 client 水位隔离——client A 的孤儿清理【不得误清】client B 的
// 任务水位（live 集只含本 client 任务——242 双下载器场景：B 的
// cron 节奏被 A 每轮清掉=每轮全到期）。
func TestEvaluateDueTasksMultiClientIsolation(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(t.TempDir()+"/multi.db"), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := db.AutoMigrate(&model.RuleTask{}, &model.DownloadTask{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	s := &Syncer{db: db, logger: zap.NewNop(), fitTimer: rule.NewFitTimer(), taskScheds: make(map[uint]taskEvalMark)}
	now := time.Now()

	// 两 client 各一个任务（B 的 cron 永不到期）
	db.Create(&model.RuleTask{ClientUID: 7, Role: "download", Name: "A", RuleIDs: "[]", EvalCron: "* * * * * *"})
	var taskA model.RuleTask
	db.Where("name = ? AND client_uid = ?", "A", 7).First(&taskA)
	db.Create(&model.RuleTask{ClientUID: 9, Role: "download", Name: "B", RuleIDs: "[]", EvalCron: "0 0 1 1 * 9999"})
	var taskB model.RuleTask
	db.Where("name = ? AND client_uid = ?", "B", 9).First(&taskB)

	// 第一轮：两 client 都评估（首评写水位）
	mc7 := &mockEvalClient{id: 7}
	mc9 := &mockEvalClient{id: 9}
	s.evaluateDueTasks(context.Background(), mc7, now)
	s.evaluateDueTasks(context.Background(), mc9, now)
	if _, ok := s.taskScheds[taskB.ID]; !ok {
		t.Fatalf("首轮 B 水位应写入")
	}

	// 第二轮：只有 client 7 评估（B 没轮到——模拟时序差）
	s.evaluateDueTasks(context.Background(), mc7, now.Add(time.Second))
	if _, ok := s.taskScheds[taskB.ID]; !ok {
		t.Fatal("★ 缺陷实锤：client 7 的评估误清了 client 9 的任务水位（多 client 隔离缺失）")
	}
}

// mockEvalClient 评估调度层 mock：embed 接口（未实现方法零调用）·
// 只覆写调度层触达面（GetID/GetName/GetAllTorrents 拉种计数）。
type mockEvalClient struct {
	model.DownloaderClient
	id    uint
	pulls int
}

func (m *mockEvalClient) GetID() uint    { return m.id }
func (m *mockEvalClient) GetName() string { return "mock" }
func (m *mockEvalClient) GetAllTorrents(ctx context.Context) ([]*model.TorrentInfo, error) {
	m.pulls++
	return nil, nil
}
