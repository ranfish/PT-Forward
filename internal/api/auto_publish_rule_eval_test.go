package api

import (
	"context"
	"testing"
	"time"

	"go.uber.org/zap"

	"github.com/ranfish/pt-forward/internal/model"
)

// §59.631 刀4 锚：任务级评估轮——enrich/过滤/评估入口。

// B1：loadTaskPublishTime enrich（发布锚批量查——最早成功发布时刻）
func TestLoadTaskPublishTime_Enrich(t *testing.T) {
	w := &AutoPublishWorker{h: newAutoPublishTestHandler(t), logger: zap.NewNop()}
	w.db = w.h.db
	db := w.h.db

	// 发布记录：hashP 最早成功（2h 前）·hashQ 无发布
	past := time.Now().Add(-2 * time.Hour)
	db.Create(&model.PublishCandidate{InfoHash: "hashP", PublishStatus: model.CandidatePublishing})
	var cand model.PublishCandidate
	db.First(&cand, "info_hash = ?", "hashP")
	db.Create(&model.PublishResultRecord{CandidateID: cand.ID, TargetSite: "s", Status: "pushed", CreatedAt: past})

	recs := []model.AutoPublishRecord{
		{TaskID: 1, InfoHash: "hashP"},
		{TaskID: 1, InfoHash: "hashQ"},
	}
	got := w.loadTaskPublishTime(context.Background(), recs, nil)
	if v, ok := got["hashP"]; !ok || v < 7190 || v > 7210 { // ~2h=7200s（容差）
		t.Errorf("B1: hashP enrich 应 ~7200s·got %v ok=%v", v, ok)
	}
	if v, ok := got["hashQ"]; ok || v != 0 {
		t.Errorf("B1: hashQ 无发布应零值·got %v ok=%v", v, ok)
	}
}

// B2：runRuleEvaluation 无规则任务零动作（空 RuleIDs 快速返回——不 panic）
func TestRunRuleEvaluation_NoRules(t *testing.T) {
	w := &AutoPublishWorker{h: newAutoPublishTestHandler(t), logger: zap.NewNop()}
	w.db = w.h.db
	db := w.h.db
	db.Create(&model.AutoPublishTask{Name: "noRules", Enabled: true, ClientUID: 1, SavePath: "/p",
		TargetSites: `["s"]`, RuleIDs: `[]`})
	// 不 panic 即过（clientMgr nil → evalTaskRules 内 Get 失败 return）
	w.runRuleEvaluation(context.Background())
}
