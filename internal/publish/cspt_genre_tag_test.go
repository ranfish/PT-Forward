package publish

import (
	"reflect"
	"testing"

	"github.com/ranfish/pt-forward/internal/model"
)

// §59.400/§59.805: 财神题材标签注入锚（喜剧+儿童——◎类别行同源消费·多值双投）。
// 用户实证形态：242 id=263903「◎类　　别　恐怖 / 儿童 / 奇幻」→ 儿童(24)；
// id=263904「◎类　　别　喜剧」→ 喜剧(8)（§59.400 缩小人生案同款保留）。
func TestCsptGenreTagValues(t *testing.T) {
	cfg := &model.PublishFormConfig{
		ValueMappings: map[string][]model.FormValueMapping{
			model.FieldDomainTags: {
				{Label: "HDR", Value: "7"},
				{Label: "喜剧", Value: "8"},
				{Label: "儿童", Value: "24"},
			},
		},
	}

	// ① 儿童命中（用户案 1 形态：恐怖/儿童/奇幻——恐怖/奇幻无词条不投）
	metaKids := &model.TorrentMetadata{Description: "◎片　　名　R L Stine's Mostly Ghostly\n◎类　　别　恐怖 / 儿童 / 奇幻\n◎语　　言　英语"}
	if got := csptGenreTagValues(cfg, "财神", metaKids); !reflect.DeepEqual(got, []string{"24"}) {
		t.Errorf("儿童命中 = %v, want [24]", got)
	}

	// ② 喜剧命中（用户案 2 形态——§59.400 行为保留）
	metaComedy := &model.TorrentMetadata{Description: "◎片　　名　缩小人生\n◎类　　别　剧情 / 喜剧 / 科幻\n◎语　　言　英语"}
	if got := csptGenreTagValues(cfg, "财神", metaComedy); !reflect.DeepEqual(got, []string{"8"}) {
		t.Errorf("喜剧命中 = %v, want [8]", got)
	}

	// ③ 双命中（喜剧+儿童同现→双投，checkbox 多选语义）
	metaBoth := &model.TorrentMetadata{Description: "◎类　　别　喜剧 / 儿童"}
	if got := csptGenreTagValues(cfg, "财神", metaBoth); !reflect.DeepEqual(got, []string{"8", "24"}) {
		t.Errorf("双命中 = %v, want [8 24]", got)
	}

	// ④ 非题材（无喜剧/儿童词）→ 空
	metaNone := &model.TorrentMetadata{Description: "◎类　　别　剧情 / 科幻"}
	if got := csptGenreTagValues(cfg, "财神", metaNone); len(got) != 0 {
		t.Errorf("无题材词 = %v, want 空", got)
	}

	// ⑤ 非财神站零变化
	if got := csptGenreTagValues(cfg, "幸运", metaComedy); len(got) != 0 {
		t.Errorf("非财神站 = %v, want 空", got)
	}

	// ⑥ 无◎类别行（description 空）→ 空
	if got := csptGenreTagValues(cfg, "财神", &model.TorrentMetadata{}); len(got) != 0 {
		t.Errorf("空 description = %v, want 空", got)
	}

	// ⑦ 站方无对应词条 → 不投（跨站安全；部分词条只投在场项）
	cfgNoTags := &model.PublishFormConfig{
		ValueMappings: map[string][]model.FormValueMapping{
			model.FieldDomainTags: {{Label: "HDR", Value: "7"}},
		},
	}
	if got := csptGenreTagValues(cfgNoTags, "财神", metaBoth); len(got) != 0 {
		t.Errorf("无对应词条 = %v, want 空", got)
	}
	cfgKidsOnly := &model.PublishFormConfig{
		ValueMappings: map[string][]model.FormValueMapping{
			model.FieldDomainTags: {{Label: "儿童", Value: "24"}},
		},
	}
	if got := csptGenreTagValues(cfgKidsOnly, "财神", metaBoth); !reflect.DeepEqual(got, []string{"24"}) {
		t.Errorf("部分词条（仅儿童）= %v, want [24]", got)
	}
}
