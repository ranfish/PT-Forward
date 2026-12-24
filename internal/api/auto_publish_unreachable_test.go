package api

import (
	"context"
	"testing"

	"github.com/ranfish/pt-forward/internal/client"
	"github.com/ranfish/pt-forward/internal/model"
	"go.uber.org/zap"
)

// mockClientProvider isTaskClientUnreachable 测试桩〔V-2022-05 锚4〕。
type mockClientProvider struct {
	getErr map[uint]error
}

func (m *mockClientProvider) Get(clientUID uint) (model.DownloaderClient, error) {
	if err, ok := m.getErr[clientUID]; ok {
		return nil, err
	}
	return &stubDownloaderClient{}, nil
}

// stubDownloaderClient 嵌入接口零值桩。
type stubDownloaderClient struct {
	model.DownloaderClient
}

// TestIsTaskClientUnreachable §59.787 锚4: 失联判定契约——
// ErrClientUnreachable=真〔豁免〕；Disabled/NotFound/Get 成功=假。
func TestIsTaskClientUnreachable(t *testing.T) {
	h := newAutoPublishTestHandler(t)
	h.clientMgr = &mockClientProvider{getErr: map[uint]error{
		1: &model.AppError{Code: client.ErrClientUnreachable, Message: "下载器失联"},
		2: &model.AppError{Code: client.ErrClientDisabled, Message: "下载器已禁用"},
		3: &model.AppError{Code: client.ErrClientNotFound, Message: "不存在"},
	}}
	w := &AutoPublishWorker{h: h, db: h.db, logger: zap.NewNop()}
	db := h.db

	taskU := &model.AutoPublishTask{ClientUID: 1, Enabled: true}
	taskD := &model.AutoPublishTask{ClientUID: 2, Enabled: true}
	taskN := &model.AutoPublishTask{ClientUID: 3, Enabled: true}
	taskOK := &model.AutoPublishTask{ClientUID: 9, Enabled: true}
	for _, tk := range []*model.AutoPublishTask{taskU, taskD, taskN, taskOK} {
		if err := db.Create(tk).Error; err != nil {
			t.Fatal(err)
		}
	}
	ctx := context.Background()
	if !w.isTaskClientUnreachable(ctx, taskU.ID) {
		t.Error("失联任务应判 true〔R 段豁免〕")
	}
	if w.isTaskClientUnreachable(ctx, taskD.ID) {
		t.Error("禁用任务应判 false〔走常规〕")
	}
	if w.isTaskClientUnreachable(ctx, taskN.ID) {
		t.Error("不存在任务应判 false")
	}
	if w.isTaskClientUnreachable(ctx, taskOK.ID) {
		t.Error("Get 成功应判 false")
	}
}
