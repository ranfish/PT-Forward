package db

import (
	"testing"

	"github.com/ranfish/pt-forward/internal/model"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"
)

// TestMigration194MteamDetailURL §59.643 锚：馒头存量错链修正——
// api 域错链→kp 域正确链+非馒头零触碰+幂等。
func TestMigration194MteamDetailURL(t *testing.T) {
	gdb, err := gorm.Open(sqlite.Open("file:migration194_test?mode=memory&cache=shared"), &gorm.Config{
		Logger: gormlogger.Discard,
	})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := gdb.AutoMigrate(&model.PublishResultRecord{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	// 错链形态（243 实证同款·1305307 用户报的那条）
	gdb.Create(&model.PublishResultRecord{TargetSite: "馒头", TorrentID: "1305307",
		PublishURL: "https://api.m-team.cc/detail/1305307", Status: "pushed"})
	// 对照：非馒头站的 api.m-team 形态（零触碰）
	gdb.Create(&model.PublishResultRecord{TargetSite: "其它站", TorrentID: "1",
		PublishURL: "https://api.m-team.cc/detail/999", Status: "pushed"})
	// 对照：已正确的 kp 链（幂等零漂移）
	gdb.Create(&model.PublishResultRecord{TargetSite: "馒头", TorrentID: "100",
		PublishURL: "https://kp.m-team.cc/detail/100", Status: "pushed"})

	var m194 *Migration
	for i := range registeredMigrations {
		if registeredMigrations[i].Version == 194 {
			m194 = &registeredMigrations[i]
			break
		}
	}
	if m194 == nil {
		t.Fatal("migration194 未注册")
	}
	if err := m194.Up(gdb); err != nil {
		t.Fatalf("Up: %v", err)
	}

	urlOf := func(tid string) string {
		t.Helper()
		var r model.PublishResultRecord
		if err := gdb.Where("torrent_id = ?", tid).First(&r).Error; err != nil {
			t.Fatalf("query %s: %v", tid, err)
		}
		return r.PublishURL
	}
	// U1：错链修正——api 域→kp 域
	if got := urlOf("1305307"); got != "https://kp.m-team.cc/detail/1305307" {
		t.Errorf("U1: %q·want kp 域", got)
	}
	// U2：跨站隔离——非馒头零触碰
	if got := urlOf("1"); got != "https://api.m-team.cc/detail/999" {
		t.Errorf("U2: 非馒头站被触碰: %q", got)
	}
	// U3：幂等——正确链零漂移+重跑无新命中
	if err := m194.Up(gdb); err != nil {
		t.Fatalf("U3 重跑: %v", err)
	}
	if got := urlOf("100"); got != "https://kp.m-team.cc/detail/100" {
		t.Errorf("U3: 正确链漂移: %q", got)
	}
	if got := urlOf("1305307"); got != "https://kp.m-team.cc/detail/1305307" {
		t.Errorf("U3: 重跑后漂移: %q", got)
	}
}
