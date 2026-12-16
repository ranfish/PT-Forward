package publish

// §59.711 锚：青蛙 HDR10+ 双勾案——站规「含 HDR10+ 须同时勾选 HDR(7) 和
// HDR10+(13)」（docs/32/qingwapt.md 值集表）。
// 根因：组装层 tagCfg.Tags 为 map[键]→单值——tag.hdr10_plus 被 HDR(7)
// 条目后遍历覆盖（13 丢失）——一键多值语义丢失（249 tids 211109/211100/
// 211076 三颗审拒实证）。
// 修复：投递层站点规则 implied_values（推导统一·投递特化）——13 条目
// 配 implied_values:["7"]；7 条目摘共享键 tag.hdr10_plus（键集各自单投
// +显式联动——migration206 定点修正）。
import (
	"testing"

	"github.com/ranfish/pt-forward/internal/model"
	"go.uber.org/zap"
)

// qingwaptTagsMapping 修正后值集〔migration206 目标形态·数组序=249 实测〕。
func qingwaptTagsMapping() []model.FormValueMapping {
	return []model.FormValueMapping{
		{Label: "VCB-Studio", Value: "2"},
		{Label: "儿童片", Value: "17"},
		{Label: "LGBTQ+", Value: "19"},
		{Label: "禁转", Value: "1", StandardKeys: []string{"tag.restricted"}},
		{Label: "中字", Value: "6", StandardKeys: []string{"tag.chinese_subtitle"}},
		{Label: "特效字幕", Value: "20", StandardKeys: []string{"tag.special_effects_subs"}},
		{Label: "国语", Value: "5", StandardKeys: []string{"tag.chinese_audio"}},
		{Label: "粤语", Value: "8", StandardKeys: []string{"tag.cantonese_audio"}},
		{Label: "完结", Value: "14", StandardKeys: []string{"tag.complete"}},
		{Label: "系列合集", Value: "10", StandardKeys: []string{"tag.collection"}},
		{Label: "原生原盘", Value: "11", StandardKeys: []string{"tag.original_disc"}},
		{Label: "DIY", Value: "4", StandardKeys: []string{"tag.diy"}},
		{Label: "Remux", Value: "15", StandardKeys: []string{"tag.remux"}},
		{Label: "杜比视界", Value: "12", StandardKeys: []string{"tag.dolby_vision"}},
		// §59.711: 13 主键直投+联动 7（站规「含 HDR10+ 须同时选 HDR」）
		{Label: "HDR10+", Value: "13", StandardKeys: []string{"tag.hdr10_plus"}, ImpliedValues: []string{"7"}},
		// §59.711: 摘共享键 tag.hdr10_plus（map 覆盖病根——联动语义由 13 的 implied 承载）
		{Label: "HDR", Value: "7", StandardKeys: []string{"tag.hdr10"}},
	}
}

// TestQingwaptHDR10PlusDualTag §59.711: MI 推断产出 hdr10_plus 单
// canonical（互斥设计）→ 组装后 applied 同时含 7 与 13（双勾）。
func TestQingwaptHDR10PlusDualTag(t *testing.T) {
	e := &PublishExecutor{logger: zap.NewNop()}
	cfg := &model.PublishFormConfig{
		Framework:    "np",
		FormFields:   map[string]string{"tags": "tags[4][]"},
		ValueMappings: map[string][]model.FormValueMapping{
			"tags": qingwaptTagsMapping(),
		},
	}
	meta := &model.TorrentMetadata{
		Title: "X 2026 2160p UHD BluRay HDR10+ HEVC",
		Tags:  `["hdr10_plus","chinese_subtitle"]`,
	}
	_, tagArr, applied := e.AssembleTagArrayForSite(meta, cfg, "青蛙", "HDR10+", nil)
	has7, has13 := false, false
	for _, v := range applied {
		if v == "7" {
			has7 = true
		}
		if v == "13" {
			has13 = true
		}
	}
	if !has7 || !has13 {
		t.Errorf("applied 双勾缺失: %v（站规: 含 HDR10+ 须同时勾 HDR(7)+HDR10+(13)）", applied)
	}
	// 上传真相源（tagArrayFields——tags[4][] checkbox_span）同构双勾
	kv7, kv13 := false, false
	for _, kv := range tagArr {
		if kv.Key == "tags[4][]" && kv.Value == "7" {
			kv7 = true
		}
		if kv.Key == "tags[4][]" && kv.Value == "13" {
			kv13 = true
		}
	}
	if !kv7 || !kv13 {
		t.Errorf("tagArrayFields 双勾缺失: %v", tagArr)
	}
}

// TestQingwaptHDR10SingleTag §59.711: 纯 HDR10（无 plus）信号——单勾 7
// 不联动 13（联动单向：implied 挂在 13 上）。
func TestQingwaptHDR10SingleTag(t *testing.T) {
	e := &PublishExecutor{logger: zap.NewNop()}
	cfg := &model.PublishFormConfig{
		Framework:    "np",
		FormFields:   map[string]string{"tags": "tags[4][]"},
		ValueMappings: map[string][]model.FormValueMapping{
			"tags": qingwaptTagsMapping(),
		},
	}
	meta := &model.TorrentMetadata{
		Title: "X 2026 2160p UHD BluRay HDR10 HEVC",
		Tags:  `["hdr10"]`,
	}
	_, _, applied := e.AssembleTagArrayForSite(meta, cfg, "青蛙", "HDR", nil)
	if len(applied) != 1 || applied[0] != "7" {
		t.Errorf("纯 HDR10 应单勾 7: applied=%v", applied)
	}
}

// TestImpliedValuesGenericNoOp §59.711: 无 implied 配置的站——零变化
// 〔多选一形态（52pt 类）不受通用修复影响的回归锚〕。
func TestImpliedValuesGenericNoOp(t *testing.T) {
	e := &PublishExecutor{logger: zap.NewNop()}
	cfg := &model.PublishFormConfig{
		FormFields: map[string]string{"tags": "tags[]"},
		ValueMappings: map[string][]model.FormValueMapping{
			"tags": {
				{Label: "简中", Value: "1", StandardKeys: []string{"tag.chinese_subtitle"}},
				{Label: "繁中", Value: "2", StandardKeys: []string{"tag.chinese_subtitle"}},
			},
		},
	}
	meta := &model.TorrentMetadata{
		Title: "X",
		Tags:  `["chinese_subtitle"]`,
	}
	_, _, applied := e.AssembleTagArrayForSite(meta, cfg, "某站", "", nil)
	// 无 implied——维持现状单投（覆盖后值=2）
	if len(applied) != 1 {
		t.Errorf("无 implied 配置应零变化（单投）: applied=%v", applied)
	}
}
