package db

import (
	"encoding/json"
	"testing"

	"github.com/ranfish/pt-forward/internal/model"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"
)

// TestMigration208RSSFreeUnification §59.718 锚：
// ①free=true 条件→ScrapeFree=true+条件移除 ②free=false 无人用直接弃
// ③无 free 条件零变化 ④二跑幂等。
func TestMigration208RSSFreeUnification(t *testing.T) {
	gdb, err := gorm.Open(sqlite.Open("file:migration208_test?mode=memory&cache=shared"), &gorm.Config{
		Logger: gormlogger.Discard,
	})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := gdb.AutoMigrate(&model.RSSSubscription{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	// ① free=true+size 条件——迁移后 ScrapeFree=true+仅剩 size
	sub1 := &model.RSSSubscription{
		Name: "free-true", SiteName: "s", URLs: []string{"https://x.com/rss"},
		ScrapeFree: false, Conditions: []model.RuleCondition{
			{Key: "free", CompareType: "equals", Value: "true"},
			{Key: "size", CompareType: "bigger", Value: "2147483648"},
		},
	}
	if err := gdb.Create(sub1).Error; err != nil {
		t.Fatalf("seed: %v", err)
	}
	// ② free=false〔无人用形态——直接弃·不置 ScrapeFree〕
	sub2 := &model.RSSSubscription{
		Name: "free-false", SiteName: "s", URLs: []string{"https://x.com/rss"},
		ScrapeFree: false, Conditions: []model.RuleCondition{
			{Key: "free", CompareType: "equals", Value: "false"},
		},
	}
	if err := gdb.Create(sub2).Error; err != nil {
		t.Fatalf("seed: %v", err)
	}
	// ③ 无 free 条件——零变化
	sub3 := &model.RSSSubscription{
		Name: "no-free", SiteName: "s", URLs: []string{"https://x.com/rss"},
		ScrapeFree: true, Conditions: []model.RuleCondition{
			{Key: "size", CompareType: "bigger", Value: "1024"},
		},
	}
	if err := gdb.Create(sub3).Error; err != nil {
		t.Fatalf("seed: %v", err)
	}

	var m208 *Migration
	for i := range registeredMigrations {
		if registeredMigrations[i].Version == 208 {
			m208 = &registeredMigrations[i]
			break
		}
	}
	if m208 == nil {
		t.Fatal("migration208 未注册")
	}
	if err := m208.Up(gdb); err != nil {
		t.Fatalf("Up: %v", err)
	}

	load := func(id uint) *model.RSSSubscription {
		var s model.RSSSubscription
		if err := gdb.First(&s, id).Error; err != nil {
			t.Fatalf("load %d: %v", id, err)
		}
		return &s
	}

	got1 := load(sub1.ID)
	if !got1.ScrapeFree {
		t.Errorf("① ScrapeFree 应 true")
	}
	if len(got1.Conditions) != 1 || got1.Conditions[0].Key != "size" {
		t.Errorf("① 条件应仅剩 size: %+v", got1.Conditions)
	}

	got2 := load(sub2.ID)
	if got2.ScrapeFree {
		t.Errorf("② free=false 弃——ScrapeFree 保持 false")
	}
	// §59.755/V-1965-04: free=false 条件保留（legacy 仅收费语义——
	// 原断言「条件应清空」对应旧的静默丢弃·现为显式保留）。
	if len(got2.Conditions) != 1 || got2.Conditions[0].Key != "free" || got2.Conditions[0].Value != "false" {
		t.Errorf("② free=false 条件应保留: %+v", got2.Conditions)
	}

	got3 := load(sub3.ID)
	if !got3.ScrapeFree {
		t.Errorf("③ ScrapeFree 保持 true")
	}
	if len(got3.Conditions) != 1 {
		t.Errorf("③ 条件不动: %+v", got3.Conditions)
	}

	// ④ 二跑幂等
	before, _ := json.Marshal(load(sub1.ID))
	if err := m208.Up(gdb); err != nil {
		t.Fatalf("rerun: %v", err)
	}
	after, _ := json.Marshal(load(sub1.ID))
	if string(before) != string(after) {
		t.Errorf("④ 二跑非幂等")
	}
}
