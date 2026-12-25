package patrol

import (
	"strings"
	"testing"

	"github.com/ranfish/pt-forward/internal/model"
)

// realCorpusFixture §59.800 数据驱动锚：12 环境全网语料实证导出
// （2026-12-25 全网拉取——29/242/243/249/28/fnos 六环境有语料，
// 99/22/245/12/65/49 零标记，源=unregistered_marks/unregistered_msg
// 去重全集 + fnos redis timeout 形态）。
//
// §59.800 排除词已删除（聚合语义覆盖）——断言只测关键词命中。
var realCorpusFixture = []struct {
	msg     string
	wantHit bool
}{
	// —— 真删种形态（12 环境实证，全部应命中）——
	{"torrent not registered with this tracker", true},
	{"torrent not registered with this tracker (deleted)", true},
	{"Torrent not exists", true},
	{"Torrent not found.", true},
	{"torrent not registered with this tracker 2022.3", true},
	{"torrent not registered with this tracker 2022.4", true},
	{"err torrent not registered with this tracker", true},
	{"Torrent not registered with this tracker", true},
	{"torrent not found", true},
	{"unregistered torrent", true},
	{"Torrent not registered with this tracker 2022.4", true},

	// —— fnos 故障形态（§59.803 窄故障文案守卫——含 redis timeout 片段不视为删种）——
	{"err torrent not registered with this tracker: redis timeout during torrent lookup", false},

	// —— 非删种形态（不命中）——
	{"Tracker did not respond", false},
	{"Tracker HTTP response 500 (Internal Server Error)", false},
	{"Tracker HTTP response 404 (Not Found)", false},
	{"Your IP is banned", false},
	{"Tracker not found", false},
	{"Could not connect to tracker", false},
	{"Request too frequent(h)", false},
	{"You cannot seed the same torrent in the same location from more than 1 client.", false},
	{"", false},
	{"success", false},
}

// TestDefaultKeywordsCoverage §59.802: 旧 13 条每条都被新 11 条以子串覆盖
// （13→11 收敛不丢识别能力——数学锚）。
func TestDefaultKeywordsCoverage(t *testing.T) {
	legacy13 := []string{
		"unregistered torrent", "unregistered", "torrent not found",
		"torrent not exist", "not registered", "unknown torrent",
		"invalid torrent", "torrent has been deleted", "已经被删除",
		"木有了", "种子不存在", "deleted due to dupe", "torrent banned",
	}
	if len(DefaultKeywords) != 11 {
		t.Fatalf("DefaultKeywords 应为 11 条·实 %d", len(DefaultKeywords))
	}
	for _, old := range legacy13 {
		covered := false
		for _, nw := range DefaultKeywords {
			if strings.Contains(old, nw) {
				covered = true
				break
			}
		}
		if !covered {
			t.Errorf("旧关键词 %q 未被新 11 条覆盖（收敛丢召回）", old)
		}
	}
	// 旧 13 条内的真实消息用新表也必须命中
	for _, oldMsg := range legacy13 {
		if !HitKeyword(oldMsg, DefaultKeywords) {
			t.Errorf("旧词 %q 作为消息在新表下未命中", oldMsg)
		}
	}
}

// TestRealCorpusRegression §59.803: 关键词对真实语料的命中回归
// （含 fnos 窄故障文案守卫负样本）。纯关键词多 tracker 行为锚见
// TestHitTrackerMessagesPureKeyword。
func TestRealCorpusRegression(t *testing.T) {
	kws := DefaultKeywords
	for i, c := range realCorpusFixture {
		hit := HitKeyword(c.msg, kws)
		if hit != c.wantHit {
			t.Errorf("[%d] %q HitKeyword=%v want %v", i, c.msg, hit, c.wantHit)
		}
	}
}

// TestHitTrackerMessagesPureKeyword §59.803 纯关键词行为锚：遍历全部
// tracker 消息，任一命中即删种信号（Success/空串不再构成聚合门保护）。
func TestHitTrackerMessagesPureKeyword(t *testing.T) {
	kws := DefaultKeywords
	cases := []struct {
		name    string
		msgs    []model.TrackerMessage
		wantHit bool
		wantMsg string
	}{
		{"all_empty", []model.TrackerMessage{{Msg: ""}, {Msg: ""}}, false, ""},
		{"all_success", []model.TrackerMessage{{Msg: "Success"}, {Msg: "Success"}}, false, ""},
		{"mixed_empty_and_deleted", []model.TrackerMessage{{Msg: ""}, {Msg: "torrent not registered"}}, true, "torrent not registered"},
		{"mixed_success_and_deleted", []model.TrackerMessage{{Msg: "Success"}, {Msg: "torrent not found"}}, true, "torrent not found"},
		{"qingwa_success_plus_not_registered", []model.TrackerMessage{
			{URL: "https://tracker.qingwa.pro/announce", Msg: "Success"},
			{URL: "https://tracker.qingwapt.com/announce", Msg: "torrent not registered with this tracker"},
			{URL: "https://tracker.qingwapt.org/announce", Msg: "torrent not registered with this tracker"},
		}, true, "torrent not registered with this tracker"},
		{"all_deleted", []model.TrackerMessage{{Msg: "torrent not registered"}, {Msg: "unregistered torrent"}}, true, "torrent not registered"},
		{"all_fault_non_keyword", []model.TrackerMessage{{Msg: "Tracker did not respond"}, {Msg: "HTTP 500"}}, false, ""},
		{"fnos_timeout_guard", []model.TrackerMessage{
			{Msg: ""},
			{Msg: "err torrent not registered with this tracker: redis timeout during torrent lookup"},
		}, false, ""},
		{"fnos_timeout_case_insensitive", []model.TrackerMessage{{Msg: "err torrent not registered with this tracker: Redis Timeout During Torrent Lookup"}}, false, ""},
		{"whitespace_real_deletion", []model.TrackerMessage{{Msg: "  "}, {Msg: " torrent not found "}}, true, "torrent not found"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			hit, msg, _ := HitTrackerMessages(c.msgs, kws)
			if hit != c.wantHit {
				t.Errorf("hit=%v want %v (msgs=%v)", hit, c.wantHit, c.msgs)
			}
			if msg != c.wantMsg {
				t.Errorf("msg=%q want %q", msg, c.wantMsg)
			}
		})
	}
}

// TestEvaluateMsg §59.800: 判定函数（简化签名——无排除词）。
func TestEvaluateMsg(t *testing.T) {
	kws := DefaultKeywords

	matched := EvaluateMsg("torrent not registered with this tracker", kws)
	if len(matched) == 0 {
		t.Errorf("真删种应命中, matched=%v", matched)
	}

	matched = EvaluateMsg("all ok, seeding normally", kws)
	if matched != nil {
		t.Errorf("正常消息应零命中, matched=%v", matched)
	}

	// §59.803 窄故障文案守卫：含关键词但属于 tracker 查询故障 → 零命中
	matched = EvaluateMsg("err torrent not registered with this tracker: redis timeout during torrent lookup", kws)
	if matched != nil {
		t.Errorf("fnos 故障文案应零命中, matched=%v", matched)
	}
}

// 编译期锚：model.UnregisteredMark 在 AutoMigrate 清单。
var _ = model.UnregisteredMark{}
