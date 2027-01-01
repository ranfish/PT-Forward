package api

import (
	"os"
	"strings"
	"testing"
)

// §59.860 接线锚：BI 守门——routeCluster 顶部拦截（reviewed/pending 双态）/
// incomplete 分支 missing 追加/onlyAsyncMissing 家族扩展/InFlight 方法——
// 源码字符串锚（TestOxipngWired 先例同型）。行为锚由
// TestBiScanInFlightGate+TestOnlyAsyncMissingBdinfo+publish 侧
// TestBDInfoQueueInFlight 覆盖。
func TestBDInfoGateWired(t *testing.T) {
	wb, err := os.ReadFile("auto_publish_worker.go")
	if err != nil {
		t.Fatalf("read auto_publish_worker.go: %v", err)
	}
	w := string(wb)
	// ① routeCluster 顶部守门（reviewed/pending 双态拦——系统性回归发现：
	// reviewed 分支不经 missing 计算，只挂 pending 会被绕过）
	if !strings.Contains(w, "biScanInFlightMissing(ctx, rec, meta)") {
		t.Error("接线锚: routeCluster 缺 biScanInFlightMissing 调用（§59.860 守门）")
	}
	if !strings.Contains(w, `st == "reviewed" || st == "pending"`) {
		t.Error("接线锚: 守门未覆盖 reviewed/pending 双态（§59.860——人抢审绕行洞）")
	}
	if !strings.Contains(w, "missing_async: bdinfo") {
		t.Error("接线锚: 缺守门回置 reason（§59.860 ⑱a 家族零计数回置）")
	}
	// ② incomplete 分支 missing 追加
	if !strings.Contains(w, "missing = append(missing, biMissing...)") {
		t.Error("接线锚: incomplete 分支缺 biMissing 追加（§59.860）")
	}
	// ③ onlyAsyncMissing 家族扩展（否则仅缺 bdinfo 落 pending_human 人工域）
	if !strings.Contains(w, `m != "screenshots" && m != "mediainfo" && m != "bdinfo"`) {
		t.Error("接线锚: onlyAsyncMissing 家族未扩展 bdinfo（§59.860）")
	}
	// ④ 判据四条件（队列在途镜像·本地下载器·BI 空·失败标记空）
	for _, want := range []string{
		"w.isClientLocal(rec.ClientUID)",
		"meta.BDInfo != \"\" || meta.BDScanFailedAt != nil",
		"bdinfoQueue.InFlight(rec.ClientUID, rec.SavePath, rec.Name)",
	} {
		if !strings.Contains(w, want) {
			t.Errorf("接线锚: 判据缺 %s（§59.860 镜像 enqueue 语义）", want)
		}
	}

	// ⑤ 队列 InFlight 方法（publish 侧）
	qb, err := os.ReadFile("../publish/bdinfo_queue.go")
	if err != nil {
		t.Fatalf("read bdinfo_queue.go: %v", err)
	}
	if !strings.Contains(string(qb), "func (q *BDInfoScanQueue) InFlight(clientUID uint, savePath, name string) bool") {
		t.Error("接线锚: 队列缺 InFlight 方法（§59.860）")
	}
}
