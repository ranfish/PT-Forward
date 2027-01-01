package util

import (
	"os"
	"strings"
	"testing"
)

// §59.865 接线锚：限频聚合 core——reconfigureLogger 最外层包裹/三常量。
func TestRateLimitWired(t *testing.T) {
	mb, err := os.ReadFile("../../cmd/pt-forward/main.go")
	if err != nil {
		t.Fatalf("read main.go: %v", err)
	}
	m := string(mb)
	// ① 最外层包裹形态
	if !strings.Contains(m, "util.NewRateLimitCore(zapcore.NewTee(cores...)") {
		t.Error("接线锚: 缺限频 core 最外层包裹（§59.865——tee 之后 zap.New 之前）")
	}
	// ② 三常量存在（§59.403 命名常量纪律）
	rb, err := os.ReadFile("ratelimit.go")
	if err != nil {
		t.Fatalf("read ratelimit.go: %v", err)
	}
	r := string(rb)
	for _, want := range []string{
		"logRateKeyPerMinute = 10",
		"logRateGlobalPerMinute = 2000",
		"logStormSummaryInterval = 5 * time.Minute",
	} {
		if !strings.Contains(r, want) {
			t.Errorf("接线锚: 缺常量 %s（§59.865）", want)
		}
	}
	// ③ 委托语义（禁 §59.863 旁路形态回涨——不得 AddCore 自身）
	if strings.Contains(r, "ce.AddCore(entry, r)") {
		t.Error("接线锚: 限频层不得 AddCore 自身（§59.863 旁路教训——应委托 inner Check）")
	}
}
