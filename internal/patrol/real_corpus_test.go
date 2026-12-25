package patrol

import (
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

	// —— fnos 故障形态（关键词命中——聚合语义在实际检测时防住）——
	{"err torrent not registered with this tracker: redis timeout during torrent lookup", true},

	// —— 非删种形态（不命中）——
	{"Tracker did not respond", false},
	{"Tracker HTTP response 500 (Internal Server Error)", false},
	{"Could not connect to tracker", false},
	{"Request too frequent(h)", false},
	{"You cannot seed the same torrent in the same location from more than 1 client.", false},
	{"", false},
	{"success", false},
}

// TestRealCorpusRegression §59.800: 关键词对真实语料的命中回归。
// 聚合语义的行为锚见 TestHasWorkingTracker。
func TestRealCorpusRegression(t *testing.T) {
	kws := DefaultKeywords
	for i, c := range realCorpusFixture {
		hit := HitKeyword(c.msg, kws)
		if hit != c.wantHit {
			t.Errorf("[%d] %q HitKeyword=%v want %v", i, c.msg, hit, c.wantHit)
		}
	}
}

// TestHasWorkingTracker §59.800 聚合语义行为锚：任一 tracker 报工作
// （空/Success/OK）→ 种活 → 不标记。
func TestHasWorkingTracker(t *testing.T) {
	cases := []struct {
		msgs []model.TrackerMessage
		want bool
	}{
		// 全部空 → 工作（TR 未联系=安全方向）
		{[]model.TrackerMessage{{Msg: ""}, {Msg: ""}}, true},
		// 全部 Success → 工作
		{[]model.TrackerMessage{{Msg: "Success"}, {Msg: "Success"}}, true},
		// 混合：一个空+一个报删种 → 空=工作 → 种活（§59.800 核心保护）
		{[]model.TrackerMessage{{Msg: ""}, {Msg: "torrent not registered"}}, true},
		// 混合：一个 Success+一个报删种 → 工作 → 种活（pterclub 案例形态）
		{[]model.TrackerMessage{{Msg: "Success"}, {Msg: "err not registered: timeout"}}, true},
		// 全部报删种 → 无工作 → 标记
		{[]model.TrackerMessage{{Msg: "torrent not registered"}, {Msg: "torrent not registered"}}, false},
		// 全部报故障 → 无工作 → 不命中关键词 → 不标记
		{[]model.TrackerMessage{{Msg: "Tracker did not respond"}, {Msg: "HTTP 500"}}, false},
		// 空消息+Success 混合 → 工作
		{[]model.TrackerMessage{{Msg: ""}, {Msg: "Success"}}, true},
	}
	for i, c := range cases {
		if got := hasWorkingTracker(c.msgs); got != c.want {
			t.Errorf("[%d] hasWorkingTracker=%v want %v (msgs=%v)", i, got, c.want, c.msgs)
		}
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
}

// 编译期锚：model.UnregisteredMark 在 AutoMigrate 清单。
var _ = model.UnregisteredMark{}
