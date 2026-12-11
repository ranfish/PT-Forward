package api

import (
	"fmt"
	"net/http"
	"testing"

	"github.com/ranfish/pt-forward/internal/model"
)

// §59.683 审计83 V-02 锚：任务动作状态机（原三缺陷——terminate no-op
// 返回 success·Updates 错误静默·零状态校验/审计）。锁：①finish 活跃态
// 任务→200+状态落库 ②终态幂等拒绝（409·防状态覆盖）③terminate 明确
// 400（动作集合收缩到 finish）④不存在 404 ⑤publish_candidate 同款。
func TestDashboardTaskAction_FinishStateMachine(t *testing.T) {
	env := setupTestEnv(t)

	// ① pending download_task finish → 200 + status=completed
	task := &model.DownloadTask{TorrentName: "Anchor Task 1", Status: model.DownloadStatusPending}
	if err := env.db.Create(task).Error; err != nil {
		t.Fatalf("create task: %v", err)
	}
	w := env.doRequest("POST", "/api/v1/system/tasks/action", map[string]string{
		"kind": "download_task", "id": fmt.Sprintf("%d", task.ID), "action": "finish",
	})
	if w.Code != http.StatusOK {
		t.Fatalf("finish pending task: expected 200, got %d: %s", w.Code, w.Body.String())
	}
	var updated model.DownloadTask
	if err := env.db.First(&updated, task.ID).Error; err != nil {
		t.Fatalf("reload task: %v", err)
	}
	if updated.Status != model.DownloadStatusCompleted {
		t.Errorf("expected completed, got %q", updated.Status)
	}

	// ② 终态（completed）幂等拒绝 → 409
	w = env.doRequest("POST", "/api/v1/system/tasks/action", map[string]string{
		"kind": "download_task", "id": fmt.Sprintf("%d", task.ID), "action": "finish",
	})
	if w.Code != http.StatusConflict {
		t.Errorf("finish completed task: expected 409, got %d: %s", w.Code, w.Body.String())
	}

	// ③ terminate → 400（原 no-op 返回 success——语义谎言修复锚）
	w = env.doRequest("POST", "/api/v1/system/tasks/action", map[string]string{
		"kind": "download_task", "id": fmt.Sprintf("%d", task.ID), "action": "terminate",
	})
	if w.Code != http.StatusBadRequest {
		t.Errorf("terminate: expected 400, got %d: %s", w.Code, w.Body.String())
	}
	// terminate 不得改变状态（no-op 修复验证——仍 completed）
	env.db.First(&updated, task.ID)
	if updated.Status != model.DownloadStatusCompleted {
		t.Errorf("terminate must not change status, got %q", updated.Status)
	}

	// ④ 不存在 → 404
	w = env.doRequest("POST", "/api/v1/system/tasks/action", map[string]string{
		"kind": "download_task", "id": "999999", "action": "finish",
	})
	if w.Code != http.StatusNotFound {
		t.Errorf("missing task: expected 404, got %d: %s", w.Code, w.Body.String())
	}

	// ⑤ publish_candidate：pending finish → done + skip_reason；done 终态 → 409
	cand := &model.PublishCandidate{TorrentName: "Anchor Cand 1", PublishStatus: model.CandidatePending}
	if err := env.db.Create(cand).Error; err != nil {
		t.Fatalf("create candidate: %v", err)
	}
	w = env.doRequest("POST", "/api/v1/system/tasks/action", map[string]string{
		"kind": "publish_candidate", "id": fmt.Sprintf("%d", cand.ID), "action": "finish",
	})
	if w.Code != http.StatusOK {
		t.Fatalf("finish pending candidate: expected 200, got %d: %s", w.Code, w.Body.String())
	}
	var updCand model.PublishCandidate
	if err := env.db.First(&updCand, cand.ID).Error; err != nil {
		t.Fatalf("reload candidate: %v", err)
	}
	if updCand.PublishStatus != model.CandidateDone || updCand.SkipReason != "manual_finish" {
		t.Errorf("expected done/manual_finish, got %q/%q", updCand.PublishStatus, updCand.SkipReason)
	}
	w = env.doRequest("POST", "/api/v1/system/tasks/action", map[string]string{
		"kind": "publish_candidate", "id": fmt.Sprintf("%d", cand.ID), "action": "finish",
	})
	if w.Code != http.StatusConflict {
		t.Errorf("finish done candidate: expected 409, got %d: %s", w.Code, w.Body.String())
	}

	// ⑥ 不支持的 kind → 400
	w = env.doRequest("POST", "/api/v1/system/tasks/action", map[string]string{
		"kind": "unknown_kind", "id": "1", "action": "finish",
	})
	if w.Code != http.StatusBadRequest {
		t.Errorf("unknown kind: expected 400, got %d: %s", w.Code, w.Body.String())
	}
}
