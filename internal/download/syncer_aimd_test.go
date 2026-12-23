package download

import (
	"testing"
	"time"

	"go.uber.org/zap"
)

// TestAdjustAdaptive §59.784 刀3 锚：AIMD 契约——慢→翻倍〔上限 4〕；
// 连续 2 次快→折半〔防抖〕；边界不越界。
func TestAdjustAdaptive(t *testing.T) {
	s := &Syncer{logger: zap.NewNop()}
	// 慢→翻倍 1→2→4〔上限〕
	sched := &clientSchedule{adaptiveMult: 1}
	s.adjustAdaptive(sched, 6*time.Second)
	if sched.adaptiveMult != 2 {
		t.Errorf("慢应翻倍 1→2，实际 %d", sched.adaptiveMult)
	}
	s.adjustAdaptive(sched, 8*time.Second)
	if sched.adaptiveMult != 4 {
		t.Errorf("慢应翻倍 2→4，实际 %d", sched.adaptiveMult)
	}
	s.adjustAdaptive(sched, 9*time.Second)
	if sched.adaptiveMult != 4 {
		t.Errorf("上限 4 不越界，实际 %d", sched.adaptiveMult)
	}
	// 单次快不降〔防抖:需连续 2 次〕
	s.adjustAdaptive(sched, 1*time.Second)
	if sched.adaptiveMult != 4 {
		t.Errorf("单次快不应降〔防抖〕，实际 %d", sched.adaptiveMult)
	}
	// 连续 2 次快→折半
	s.adjustAdaptive(sched, 1*time.Second)
	if sched.adaptiveMult != 2 {
		t.Errorf("连续 2 快应折半 4→2，实际 %d", sched.adaptiveMult)
	}
	// 中间态〔2s-5s 之间〕重置 streak
	s.adjustAdaptive(sched, 3*time.Second)
	s.adjustAdaptive(sched, 1*time.Second)
	s.adjustAdaptive(sched, 3*time.Second) // streak 打断
	s.adjustAdaptive(sched, 1*time.Second)
	if sched.adaptiveMult != 2 {
		t.Errorf("streak 打断后单快不降，实际 %d", sched.adaptiveMult)
	}
	// mult<1 零值自愈
	s2 := &clientSchedule{}
	s.adjustAdaptive(s2, 3*time.Second)
	if s2.adaptiveMult != 1 {
		t.Errorf("零值应自愈为 1，实际 %d", s2.adaptiveMult)
	}
}
