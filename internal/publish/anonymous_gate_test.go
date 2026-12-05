package publish

import (
	"context"
	"testing"

	"github.com/ranfish/pt-forward/internal/model"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

// §59.640 锚：匿名发布四件套——C 默认 false·diff added 域级·B 降级
// 识别/自动关·CSRF 对称（adapter 侧——本文件覆盖 publish 侧三件）。

// A1（件② 域级 added）：current 无·draft 有 → diff 报 added。
func TestDiffAdded_DomainLevel(t *testing.T) {
	current := &model.PublishFormConfig{
		FormFields:    map[string]string{"type": "type"},
		ValueMappings: map[string][]model.FormValueMapping{},
	}
	draft := &model.PublishFormConfig{
		FormFields:    map[string]string{"type": "type", "uplver": "uplver"},
		ValueMappings: map[string][]model.FormValueMapping{},
	}
	merged, diffs := MergeDraftWithCurrent(current, draft)

	if merged.FormFields["uplver"] != "uplver" {
		t.Error("A1: merged 应含 uplver")
	}
	found := false
	for _, d := range diffs {
		if d.Domain == "uplver" && d.Kind == "added" {
			found = true
			break
		}
	}
	if !found {
		t.Errorf("A1: uplver 新增域应报 Kind=added·diffs=%+v", diffs)
	}
}

// A2（件② 域级 added——无新增时零 added）：current 有 draft 有 → 不误报。
func TestDiffAdded_NoFalsePositive(t *testing.T) {
	current := &model.PublishFormConfig{
		FormFields:    map[string]string{"type": "type", "uplver": "uplver"},
		ValueMappings: map[string][]model.FormValueMapping{},
	}
	draft := &model.PublishFormConfig{
		FormFields:    map[string]string{"type": "type", "uplver": "uplver"},
		ValueMappings: map[string][]model.FormValueMapping{},
	}
	_, diffs := MergeDraftWithCurrent(current, draft)
	for _, d := range diffs {
		if d.Kind == "added" && d.Domain == "uplver" {
			t.Errorf("A2: 已存在域不应报 added·diffs=%+v", diffs)
		}
	}
}

// A3（件③ isAnonymousRejected）：关键词命中矩阵。
func TestIsAnonymousRejected(t *testing.T) {
	cases := []struct {
		input string
		want  bool
	}{
		{"您没有权限使用匿名发布", true},
		{"anonymous publishing not allowed", true},
		{"uplver permission denied", true},
		{"您等级不足", true},
		{"上传超时", false},
		{"请填写必填项目", false},
	}
	for _, tc := range cases {
		if got := isAnonymousRejected(tc.input); got != tc.want {
			t.Errorf("isAnonymousRejected(%q)=%v·want %v", tc.input, got, tc.want)
		}
	}
}

// A4（件③ autoDisableAnonymous）：DB 级锚——按 domain 或 name 命中站·
// anonymous 翻 false·幂等（已 false 不重复写）·站点缺失静默（日志可观测）。
func TestAutoDisableAnonymous(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	if err := db.AutoMigrate(&model.Site{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	// 站 A：domain 命中·anonymous=true；站 B：name 命中·true；站 C：已 false
	db.Create(&model.Site{Domain: "a.org", Name: "站点A", PublishFormConfig: `{"anonymous":true,"enabled":true,"form_fields":{"uplver":"uplver"}}`})
	db.Create(&model.Site{Domain: "b.org", Name: "站点B", PublishFormConfig: `{"anonymous":true,"enabled":true,"form_fields":{"uplver":"uplver"}}`})
	db.Create(&model.Site{Domain: "c.org", Name: "站点C", PublishFormConfig: `{"anonymous":false,"enabled":true,"form_fields":{"uplver":"uplver"}}`})

	e := &PublishExecutor{db: db}                                     // logger nil——函数内 nil 安全
	e.autoDisableAnonymous(context.Background(), "a.org")             // domain 形态
	e.autoDisableAnonymous(context.Background(), "站点B")               // name 形态（auto worker 传名）
	e.autoDisableAnonymous(context.Background(), "c.org")             // 幂等
	e.autoDisableAnonymous(context.Background(), "not-exist.example") // 缺失静默

	assertAnon := func(domain string, want bool) {
		var s model.Site
		if err := db.Where("domain = ?", domain).First(&s).Error; err != nil {
			t.Fatalf("query %s: %v", domain, err)
		}
		cfg := model.ParseFormConfig(s.PublishFormConfig)
		if cfg == nil {
			t.Fatalf("%s: 配置解析失败", domain)
		}
		if cfg.Anonymous != want {
			t.Errorf("A4: %s anonymous=%v·want %v", domain, cfg.Anonymous, want)
		}
	}
	assertAnon("a.org", false)
	assertAnon("b.org", false)
	assertAnon("c.org", false)
}
