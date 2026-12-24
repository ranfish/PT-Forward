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
	// 失联任务 task1/task1b〔client 1 失联·Record=任务级 1:1〕
	// +健康任务 task2
	h.clientMgr = &mockClientProvider{getErr: map[uint]error{
		1: &model.AppError{Code: client.ErrClientUnreachable, Message: "失联"},
	}}
	db := h.db
	// §59.794 V-2022-05: task1b 用不同 SavePath——(client_uid, save_path)
	// 复合唯一索引〔原同空值 Create 静默失败→rec2.TaskID=0 锚失效〕
	task1 := &model.AutoPublishTask{ClientUID: 1, SavePath: "/p1", Enabled: true}
	task1b := &model.AutoPublishTask{ClientUID: 1, SavePath: "/p1b", Enabled: true}
	task2 := &model.AutoPublishTask{ClientUID: 2, SavePath: "/p2", Enabled: true}
	db.Create(task1)
	db.Create(task1b)
	db.Create(task2)
	// §59.791 V-2022-05②: 2 失联+1 健康〔quota=2 区分度——旧实现
	// 「Limit(2) 取最老 2 失联→循环跳过」时健康 rec3 饿死〕
	rec1 := &model.AutoPublishRecord{TaskID: task1.ID, Status: "failed", Retryable: 1, RetryCount: 0}
	rec2 := &model.AutoPublishRecord{TaskID: task1b.ID, Status: "failed", Retryable: 1, RetryCount: 1}
	rec3 := &model.AutoPublishRecord{TaskID: task2.ID, Status: "failed", Retryable: 1, RetryCount: 0}
	db.Create(rec1)
	db.Create(rec2)
	db.Create(rec3)
	w := &AutoPublishWorker{h: h, db: db, logger: zap.NewNop()}
	w.dispatchAutoRetries(context.Background())
	// 断言: rec1/rec2〔失联〕保持 failed 未回置；rec3〔健康〕被回置
	// 〔若 NOT IN 被移除: Limit(2) 取 rec1+rec2 循环跳过→rec3 饿死
	// →本断言 FAIL——回归防线成立〕
	var r1, r2, r3 model.AutoPublishRecord
	db.Where("id = ?", rec1.ID).First(&r1)
	db.Where("id = ?", rec2.ID).First(&r2)
	db.Where("id = ?", rec3.ID).First(&r3)
	if r1.Status != "failed" || r2.Status != "failed" {
		t.Errorf("失联任务的 rec 不应回置〔V-2022-02 排除契约〕，r1=%s r2=%s", r1.Status, r2.Status)
	}
	if r3.Status != "waiting_artifacts" {
		t.Errorf("健康任务 rec3 应被回置〔额度不被失联挤占——旧实现此例饿死〕，status=%s", r3.Status)
	}
}
