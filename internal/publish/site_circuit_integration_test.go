package publish

import (
	"context"
	"testing"

	"go.uber.org/zap"
)

// 集成锚：Execute 头部判定接线——被熔断站拒发（site_paused status）。
func TestExecute_SiteCircuitBlocked(t *testing.T) {
	pipe := NewPipeline(nil, zap.NewNop(), nil)
	fn := &fakeCircuitNotifier{}
	pipe.siteCircuit = NewSiteCircuit(fn, zap.NewNop())
	// 熔断碟粉
	for i := 0; i < 3; i++ {
		pipe.siteCircuit.RecordFailure("碟粉", 3, 30*60e9)
	}
	e := NewPublishExecutor(pipe)
	res := e.Execute(context.Background(), ExecuteInput{InfoHash: "x", TargetSite: "碟粉"})
	if res == nil || res.Status != "site_paused" {
		t.Fatalf("熔断站应 site_paused, got %+v", res)
	}
}

// 集成锚：未熔断站不受影响〔熔断门放行——后续流走 ineligible 前置
// 快速失败（空 InfoHash 的 resolver nil 短路）——证明熔断判定通过〕。
func TestExecute_SiteCircuitPass(t *testing.T) {
	pipe := NewPipeline(nil, zap.NewNop(), nil)
	pipe.siteCircuit = NewSiteCircuit(nil, zap.NewNop())
	e := NewPublishExecutor(pipe)
	// 空 InfoHash：resolver 返回 nil→ineligible 快速返回〔不触碰 db〕
	res := e.Execute(context.Background(), ExecuteInput{InfoHash: "", TargetSite: "健康站"})
	if res == nil || res.Status == "site_paused" {
		t.Fatalf("健康站应通过熔断门走 ineligible, got %+v", res)
	}
	if res.Status != "ineligible" {
		t.Fatalf("放行后应走 ineligible 快速路径, got %s", res.Status)
	}
}
