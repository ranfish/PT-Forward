package publish

import (
	"testing"

	"github.com/ranfish/pt-forward/internal/model"
)

// §59.690 锚：formdiff 键漂移检测（keys_drift 维度）。
// 锁定判定语义——「draft 反查键 ∈ current 键集」：
// 191 形态显形/复合键覆盖零假警报/反查空不报/cv 空弱提示/
// 第二级路径/merged 继承不变（双断言）。
func TestKeysDrift(t *testing.T) {
	cases := []struct {
		name           string
		cvKeys, dvKeys []string
		want           bool
	}{
		{"191 形态（键错位显形）", []string{"tag.remux"}, []string{"tag.hdr10"}, true},
		{"复合键覆盖（HDR 双键）", []string{"tag.hdr10", "tag.hdr10_plus"}, []string{"tag.hdr10"}, false},
		{"反查空不报（无权威）", []string{"tag.anything"}, nil, false},
		{"cv 空报（未配置键弱提示）", nil, []string{"tag.hdr10"}, true},
		{"双空不报", nil, nil, false},
		{"键集命中", []string{"tag.hdr10"}, []string{"tag.hdr10"}, false},
		{"多键 dv 任一∉（防御分支）", []string{"tag.a"}, []string{"tag.a", "tag.b"}, true},
	}
	for _, c := range cases {
		if got := keysDrift(c.cvKeys, c.dvKeys); got != c.want {
			t.Errorf("%s: keysDrift(%v, %v)=%v, want %v", c.name, c.cvKeys, c.dvKeys, got, c.want)
		}
	}
}

// §59.690 锚：MergeDraftWithCurrent 集成——第一级 matched 路径的
// drift 报出 + merged 键继承不变（双断言：§59.378 防抖设计照旧 +
// 键分歧可见）。青蛙 191 场景复刻：current 7 槽挂 tag.remux〔站方
// 实为 HDR〕·draft 反查 tag.hdr10。
func TestMergeDraft_KeysDriftReported_MergedInherited(t *testing.T) {
	current := &model.PublishFormConfig{
		FormFields: map[string]string{"tags": "tags[4][]"},
		ValueMappings: map[string][]model.FormValueMapping{
			"tags": {
				{Label: "HDR", Value: "7", StandardKeys: []string{"tag.remux"}},           // 191 错键
				{Label: "中字", Value: "6", StandardKeys: []string{"tag.chinese_subtitle"}}, // 健康对照
			},
		},
	}
	draft := &model.PublishFormConfig{
		FormFields: map[string]string{"tags": "tags[4][]"},
		ValueMappings: map[string][]model.FormValueMapping{
			"tags": {
				{Label: "HDR", Value: "7", StandardKeys: []string{"tag.hdr10"}},           // Loose 反查（label 同 value 同）
				{Label: "中字", Value: "6", StandardKeys: []string{"tag.chinese_subtitle"}}, // 反查命中=健康
			},
		},
	}
	merged, diffs := MergeDraftWithCurrent(current, draft)

	// 断言①：drift 报出（191 键错显形）
	driftCount := 0
	for _, d := range diffs {
		if d.Kind == "keys_drift" {
			driftCount++
			if d.Label != "HDR" {
				t.Errorf("drift label: got %s, want HDR", d.Label)
			}
			if len(d.CurrentKeys) != 1 || d.CurrentKeys[0] != "tag.remux" {
				t.Errorf("drift current_keys: %v", d.CurrentKeys)
			}
			if len(d.DraftKeys) != 1 || d.DraftKeys[0] != "tag.hdr10" {
				t.Errorf("drift draft_keys: %v", d.DraftKeys)
			}
		}
	}
	if driftCount != 1 {
		t.Fatalf("expected exactly 1 keys_drift item, got %d（diffs=%+v）", driftCount, diffs)
	}

	// 断言②：merged 继承 current 键（§59.378 防抖设计——drift 纯提示不改 merged）
	for _, m := range merged.ValueMappings["tags"] {
		if m.Label == "HDR" {
			if len(m.StandardKeys) != 1 || m.StandardKeys[0] != "tag.remux" {
				t.Errorf("merged must inherit current keys (防抖设计): got %v", m.StandardKeys)
			}
		}
	}
}

// §59.690 锚：第二级路径（label 微调·value 命中）的 drift 报出。
func TestMergeDraft_KeysDriftSecondLevel(t *testing.T) {
	current := &model.PublishFormConfig{
		FormFields: map[string]string{"tags": "tags[4][]"},
		ValueMappings: map[string][]model.FormValueMapping{
			"tags": {{Label: "高动态范围HDR", Value: "7", StandardKeys: []string{"tag.remux"}}},
		},
	}
	draft := &model.PublishFormConfig{
		FormFields: map[string]string{"tags": "tags[4][]"},
		ValueMappings: map[string][]model.FormValueMapping{
			"tags": {{Label: "HDR", Value: "7", StandardKeys: []string{"tag.hdr10"}}}, // label 变+反查
		},
	}
	_, diffs := MergeDraftWithCurrent(current, draft)
	driftCount, renamedCount := 0, 0
	for _, d := range diffs {
		switch d.Kind {
		case "keys_drift":
			driftCount++
		case "renamed":
			renamedCount++
			if len(d.DraftKeys) != 1 || d.DraftKeys[0] != "tag.hdr10" {
				t.Errorf("renamed item must carry DraftKeys (§59.690 补全): %v", d.DraftKeys)
			}
		}
	}
	if driftCount != 1 || renamedCount != 1 {
		t.Fatalf("expected drift=1 renamed=1, got %d/%d（diffs=%+v）", driftCount, renamedCount, diffs)
	}
}

// §59.690 锚：domainToCategory 的 source→medium 映射（家园 source
// 键验证能力——§59.664 键复用定案）。
func TestDomainToCategory_SourceMapped(t *testing.T) {
	if domainToCategory[model.FieldDomainSource] != "medium" {
		t.Errorf("source domain must map to medium category (§59.664 键复用), got %q",
			domainToCategory[model.FieldDomainSource])
	}
}
