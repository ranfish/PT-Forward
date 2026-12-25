package db

import (
	"encoding/json"
	"testing"

	"github.com/ranfish/pt-forward/internal/patrol"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// §59.802 锚：migration214 删种关键词 13→11 存量重写。
func TestMigration214_UnregisteredKeywordsConsolidate(t *testing.T) {
	gormDB, err := gorm.Open(sqlite.Open("file:mig214_test?mode=memory&cache=shared"), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer gormDB.Exec("DROP TABLE IF EXISTS system_settings")
	if err := gormDB.Exec(`CREATE TABLE system_settings (key TEXT PRIMARY KEY, value TEXT)`).Error; err != nil {
		t.Fatalf("create table: %v", err)
	}

	get := func() (string, bool) {
		var v string
		res := gormDB.Raw("SELECT value FROM system_settings WHERE key = 'seeding.unregistered_keywords'").Scan(&v)
		return v, res.RowsAffected > 0
	}
	set := func(v string) {
		if err := gormDB.Exec("INSERT OR REPLACE INTO system_settings (key, value) VALUES ('seeding.unregistered_keywords', ?)", v).Error; err != nil {
			t.Fatalf("seed: %v", err)
		}
	}
	old13 := `["unregistered torrent","unregistered","torrent not found","torrent not exist","not registered","unknown torrent","invalid torrent","torrent has been deleted","已经被删除","木有了","种子不存在","deleted due to dupe","torrent banned"]`

	// ① 旧 13 条（标准顺序）→ 精确新 11 条
	set(old13)
	if err := runMigration(gormDB, 214); err != nil {
		t.Fatalf("mig214 std: %v", err)
	}
	v, ok := get()
	if !ok {
		t.Fatal("key 应存在")
	}
	var got []string
	if err := json.Unmarshal([]byte(v), &got); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if len(got) != 11 {
		t.Fatalf("应重写为 11 条·实 %d: %v", len(got), got)
	}
	for i, kw := range patrol.DefaultKeywords {
		if got[i] != kw {
			t.Errorf("第 %d 条应 %q·实 %q", i, kw, got[i])
		}
	}

	// ② 旧 13 条（乱序+大小写混合）+ 自定义 → 新 11 条 + 自定义保留
	set(`["Torrent Not Exist","custom-site","unregistered","自定义词","torrent banned","custom-SITE"]`)
	if err := runMigration(gormDB, 214); err != nil {
		t.Fatalf("mig214 custom: %v", err)
	}
	v, _ = get()
	got = nil
	if err := json.Unmarshal([]byte(v), &got); err != nil {
		t.Fatalf("unmarshal custom: %v", err)
	}
	if len(got) != 13 {
		t.Fatalf("应 11 内置 + 2 自定义（去重）·实 %d: %v", len(got), got)
	}
	if got[len(got)-2] != "custom-site" || got[len(got)-1] != "自定义词" {
		t.Errorf("自定义词保留错: %v", got)
	}

	// ③ 幂等：再跑一次结果不变
	before := v
	if err := runMigration(gormDB, 214); err != nil {
		t.Fatalf("mig214 rerun: %v", err)
	}
	v, _ = get()
	if v != before {
		t.Errorf("幂等失败: %q -> %q", before, v)
	}

	// ④ 非法 JSON → 重写为新 11 条（修复脏配置）
	set(`{bad json`)
	if err := runMigration(gormDB, 214); err != nil {
		t.Fatalf("mig214 badjson: %v", err)
	}
	v, _ = get()
	got = nil
	if err := json.Unmarshal([]byte(v), &got); err != nil {
		t.Fatalf("badjson 重写后应合法: %v (%q)", err, v)
	}
	if len(got) != 11 {
		t.Errorf("非法 JSON 应重写为 11 条·实 %d", len(got))
	}

	// ⑤ 空串 → 重写为新 11 条
	set(``)
	if err := runMigration(gormDB, 214); err != nil {
		t.Fatalf("mig214 empty: %v", err)
	}
	v, _ = get()
	if len(v) == 0 {
		t.Error("空串应被重写为新默认集")
	}

	// ⑥ key 不存在 → skip（不建行）
	if err := gormDB.Exec("DELETE FROM system_settings WHERE key = 'seeding.unregistered_keywords'").Error; err != nil {
		t.Fatal(err)
	}
	if err := runMigration(gormDB, 214); err != nil {
		t.Fatalf("mig214 absent: %v", err)
	}
	if _, ok := get(); ok {
		t.Error("key 不存在时不应建行（运行时应回退 DefaultKeywords）")
	}
}
