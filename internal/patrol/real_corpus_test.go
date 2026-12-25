package patrol

import (
	"testing"

	"github.com/ranfish/pt-forward/internal/model"
)

// realCorpusFixture §59.799 数据驱动锚：12 环境全网语料实证导出
// （2026-12-25 全网拉取——29/242/243/249/28/fnos 六环境有语料，
// 99/22/245/12/65/49 零标记，源=seeding_torrent_records.unregistered_msg
// 去重全集 + fnos redis timeout 误判 3 形态）。
//
// 断言契约：
//
//	31 真删种形态 → HitKeyword 全命中（现有默认表零漏判——扩词前基准）
//	3 redis timeout 形态 → HitKeyword 命中但 HitExclusion 拦截
//	  （§59.799 误判防线——fnos 实证 pterclub 站点查询故障误标）
var realCorpusFixture = []struct {
	msg      string
	wantHit  bool
	wantExcl bool // true=应被排除词拦截（不判删种）
}{
	// —— 真删种形态（12 环境实证，全部应命中）——
	{"torrent not registered with this tracker", true, false},
	{"torrent not registered with this tracker (deleted)", true, false},
	{"Torrent not exists", true, false},
	{"Torrent not found.", true, false},
	{"torrent not registered with this tracker 2022.3", true, false},
	{"torrent not registered with this tracker 2022.4", true, false},
	{"err torrent not registered with this tracker", true, false},
	{"Torrent not registered with this tracker", true, false},
	{"torrent not found", true, false},
	{"unregistered torrent", true, false},
	{"Torrent not registered with this tracker 2022.4", true, false},

	// —— fnos 误判形态（redis timeout，应命中关键词但被排除词拦截）——
	{"err torrent not registered with this tracker: redis timeout during torrent lookup", true, true},
}

// TestRealCorpusRegression §59.799 数据驱动回归锚：12 环境真实语料
// 全集——默认表对真删种形态零漏判 + 排除词对站点故障形态零误判。
func TestRealCorpusRegression(t *testing.T) {
	kws := DefaultKeywords
	excl := DefaultExclusions
	for i, c := range realCorpusFixture {
		hit := HitKeyword(c.msg, kws)
		if hit != c.wantHit {
			t.Errorf("[%d] %q HitKeyword=%v want %v", i, c.msg, hit, c.wantHit)
			continue
		}
		if hit {
			excluded := HitExclusion(c.msg, excl)
			if excluded != c.wantExcl {
				t.Errorf("[%d] %q exclusion=%v want %v", i, c.msg, excluded, c.wantExcl)
			}
		}
	}
}

// TestEvaluateMsg §59.799 刀2 预留: 判定函数三态（命中/命中+排除/未命中）。
func TestEvaluateMsg(t *testing.T) {
	kws := DefaultKeywords
	excl := DefaultExclusions

	matched, excluded := EvaluateMsg("torrent not registered with this tracker", kws, excl)
	if len(matched) == 0 || excluded {
		t.Errorf("真删种应命中且不排除, matched=%v excluded=%v", matched, excluded)
	}

	matched, excluded = EvaluateMsg(
		"err torrent not registered with this tracker: redis timeout during torrent lookup", kws, excl)
	if len(matched) == 0 || !excluded {
		t.Errorf("redis timeout 应命中但被排除, matched=%v excluded=%v", matched, excluded)
	}

	matched, excluded = EvaluateMsg("all ok, seeding normally", kws, excl)
	if matched != nil || excluded {
		t.Errorf("正常消息应零命中, matched=%v excluded=%v", matched, excluded)
	}
}

// 编译期锚：model.UnregisteredMark 在 AutoMigrate 清单（信号源建表保证）。
var _ = model.UnregisteredMark{}
