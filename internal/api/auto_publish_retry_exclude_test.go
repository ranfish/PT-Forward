package api

import (
	"context"
	"testing"

	"github.com/ranfish/pt-forward/internal/client"
	"github.com/ranfish/pt-forward/internal/model"
	"go.uber.org/zap"
)

// TestDispatchAutoRetries_ExcludeUnreachable §59.790 锚③:
// V-2022-02 R 段 NOT IN 排除的永久锚〔饿死修复回归防线〕——
// 失联任务的 failed rec 不入回置集〔健康任务不被挤占额度〕。
func TestDispatchAutoRetries_ExcludeUnreachable(t *testing.T) {
	h := newAutoPublishTestHandler(t)
	// 失联任务 task1〔client 1 Unreachable〕+健康任务 task2
	h.clientMgr = &mockClientProvider{getErr: map[uint]error{
		1: &model.AppError{Code: client.ErrClientUnreachable, Message: "失联"},
	}}
	db := h.db
	task1 := &model.AutoPublishTask{ClientUID: 1, Enabled: true}
	task2 := &model.AutoPublishTask{ClientUID: 2, Enabled: true}
	db.Create(task1)
	db.Create(task2)
	// rec1 失联任务最老 failed〔原饿死形态：最老失联占 Limit〕
	// rec2 健康任务 failed
	db.Create(&model.AutoPublishRecord{TaskID: task1.ID, Status: "failed", Retryable: 1, RetryCount: 0})
	db.Create(&model.AutoPublishRecord{TaskID: task2.ID, Status: "failed", Retryable: 1, RetryCount: 0})
	w := &AutoPublishWorker{h: h, db: db, logger: zap.NewNop()}
	w.dispatchAutoRetries(context.Background())
	// 断言: rec1〔失联〕保持 failed 未回置；rec2〔健康〕被回置
	var r1, r2 model.AutoPublishRecord
	db.Where("task_id = ?", task1.ID).First(&r1)
	db.Where("task_id = ?", task2.ID).First(&r2)
	if r1.Status != "failed" {
		t.Errorf("失联任务的 rec 不应回置〔V-2022-02 排除契约〕，status=%s", r1.Status)
	}
	if r2.Status != "waiting_artifacts" {
		t.Errorf("健康任务的 rec 应被回置〔额度不被失联挤占〕，status=%s", r2.Status)
	}
}
