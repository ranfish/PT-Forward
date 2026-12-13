package api

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/ranfish/pt-forward/internal/model"
	"go.uber.org/zap"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// §59.633 锚：禁转解除联动复活——cleared 时 forbidden 烙印记录重置
// waiting_artifacts（unsupported 不误伤·无 detail 不复活）。

func newReactivateTestHandler(t *testing.T) *PublishTorrentsHandler {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(t.TempDir()+"/reactivate.db"), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := db.AutoMigrate(&model.TorrentMetadata{}, &model.AutoPublishRecord{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return &PublishTorrentsHandler{db: db, logger: zap.NewNop()}
}

func seedReactivatedRecord(t *testing.T, h *PublishTorrentsHandler, hash, status, detail string) uint {
	t.Helper()
	rec := &model.AutoPublishRecord{
		// Name 含完整 hash 尾（簇键唯一性——前缀截断会撞）
		TaskID: 1, ClientUID: 1, SavePath: "/data", Name: "seed-" + hash,
		InfoHash: hash, Status: status, Detail: detail,
	}
	if err := h.db.Create(rec).Error; err != nil {
		t.Fatalf("seed record: %v", err)
	}
	return rec.ID
}

// R1（主链）：forbidden 烙印记录被复活为 waiting_artifacts。
func TestReactivateAutoPublish_ForbiddenRevived(t *testing.T) {
	h := newReactivateTestHandler(t)
	hash := "r1hash0000000000000000000000000000"
	detail, _ := json.Marshal([]autoPublishSiteDetail{
		{Site: "", Status: "skipped", Reason: "forbidden"},
	})
	id := seedReactivatedRecord(t, h, hash, "skipped", string(detail))

	h.reactivateAutoPublishForHash(context.Background(), hash)

	var rec model.AutoPublishRecord
	if err := h.db.First(&rec, id).Error; err != nil {
		t.Fatalf("load: %v", err)
	}
	if rec.Status != "waiting_artifacts" {
		t.Errorf("R1: forbidden 烙印应复活为 waiting_artifacts·got %q", rec.Status)
	}
	// 回归审核修⑤：detail 应清空（旧残留挡后续 note 落库——流转可溯性）
	if rec.Detail != "" {
		t.Errorf("R1: 复活应清 detail（防残留挡 note）·got %q", rec.Detail)
	}
}

// R2（精确区分）：unsupported 烙印不复活（§59.578 尊重不重试）。
func TestReactivateAutoPublish_UnsupportedUntouched(t *testing.T) {
	h := newReactivateTestHandler(t)
	hash := "r2hash0000000000000000000000000000"
	detail, _ := json.Marshal([]autoPublishSiteDetail{
		{Site: "", Status: "skipped", Reason: "unsupported（烙印）"},
	})
	id := seedReactivatedRecord(t, h, hash, "skipped", string(detail))

	h.reactivateAutoPublishForHash(context.Background(), hash)

	var rec model.AutoPublishRecord
	h.db.First(&rec, id)
	if rec.Status != "skipped" {
		t.Errorf("R2: unsupported 烙印不应复活·got %q", rec.Status)
	}
}

// R3（保守面）：无 detail / 空 hash / 非 skipped 状态——零副作用。
func TestReactivateAutoPublish_Conservative(t *testing.T) {
	h := newReactivateTestHandler(t)
	hash := "r3hash0000000000000000000000000000"

	// 无 detail=不可识别来源
	idNoDetail := seedReactivatedRecord(t, h, hash, "skipped", "")
	// 非 skipped（如 done）
	detail, _ := json.Marshal([]autoPublishSiteDetail{{Reason: "forbidden"}})
	idDone := seedReactivatedRecord(t, h, hash+"x", "done", string(detail))

	h.reactivateAutoPublishForHash(context.Background(), hash)
	h.reactivateAutoPublishForHash(context.Background(), "") // 空 hash 防御

	var rec model.AutoPublishRecord
	if err := h.db.First(&rec, idNoDetail).Error; err != nil {
		t.Fatalf("R3: load idNoDetail: %v", err)
	}
	if rec.Status != "skipped" {
		t.Errorf("R3: 无 detail 应保守不复活·got %q", rec.Status)
	}
	var recDone model.AutoPublishRecord
	if err := h.db.First(&recDone, idDone).Error; err != nil {
		t.Fatalf("R3: load idDone: %v", err)
	}
	if recDone.Status != "done" {
		t.Errorf("R3: done 不应被触碰·got %q", recDone.Status)
	}
}

// R4（端到端）：复检 cleared → 记录复活（挂点接线实证——非 fake 的
// resolveNoTransferState 路径不可离线驱动·直调 applyNoTransferResult
// 返回 cleared 的 meta 后验证挂点函数效果）。
func TestReactivateAutoPublish_ClearedFlow(t *testing.T) {
	h := newReactivateTestHandler(t)
	hash := "r4hash0000000000000000000000000000"

	// meta 带禁转标记（cleared 前态）
	fj, _ := json.Marshal([]string{"禁转"})
	meta := &model.TorrentMetadata{
		InfoHash: hash, SiteName: "朋友", TorrentID: "2782403", Flags: string(fj),
	}
	if err := h.db.Create(meta).Error; err != nil {
		t.Fatalf("seed meta: %v", err)
	}
	// 登记表 forbidden 烙印
	detail, _ := json.Marshal([]autoPublishSiteDetail{
		{Site: "", Status: "skipped", Reason: "forbidden"},
	})
	id := seedReactivatedRecord(t, h, hash, "skipped", string(detail))

	// 站方标记消失（新禁转集=空）→ apply 返回 cleared
	action := h.applyNoTransferResult(context.Background(), meta, nil, nil)
	if action != "cleared" {
		t.Fatalf("R4: apply 应返回 cleared·got %q", action)
	}

	// 挂点联动（主循环 case "cleared" 内调用——此处直调等价验证）
	h.reactivateAutoPublishForHash(context.Background(), hash)

	var rec model.AutoPublishRecord
	h.db.First(&rec, id)
	if rec.Status != "waiting_artifacts" {
		t.Errorf("R4: cleared 后记录应复活·got %q", rec.Status)
	}
	// flags 已清（cleared 副作用——apply 写 DB·从 DB 重读）
	var metaReloaded model.TorrentMetadata
	if err := h.db.First(&metaReloaded, "info_hash = ?", hash).Error; err != nil {
		t.Fatalf("reload: %v", err)
	}
	var flags []string
	_ = json.Unmarshal([]byte(metaReloaded.Flags), &flags)
	for _, f := range flags {
		if strings.Contains(f, "禁转") {
			t.Errorf("R4: cleared 后 flags 应无禁转词·got %v", flags)
		}
	}
	_ = time.Now
}

// §59.695（千王案·方案 A）：全站禁转拦截形态的复活命中——
// detail=65 站 skipped_exclusion 行+簇级 forbidden 行的混合形态
// 〔publishCluster 直写〕——reactivate 逐行扫 reason=="forbidden"
// 命中簇级行——第二次解除时二次复活。
func TestReactivateAutoPublish_AllExcludedForm(t *testing.T) {
	h := newReactivateTestHandler(t)
	hash := "aehash00000000000000000000000000000"
	detail, _ := json.Marshal([]autoPublishSiteDetail{
		{Site: "站A", Status: "skipped_exclusion"},
		{Site: "站B", Status: "skipped_exclusion"},
		{Site: "", Status: "skipped", Reason: "forbidden"},
	})
	id := seedReactivatedRecord(t, h, hash, "skipped", string(detail))

	h.reactivateAutoPublishForHash(context.Background(), hash)

	var rec model.AutoPublishRecord
	if err := h.db.First(&rec, id).Error; err != nil {
		t.Fatalf("load: %v", err)
	}
	if rec.Status != "waiting_artifacts" {
		t.Errorf("§59.695: 全站禁转拦截形态应复活〔混合 detail 簇级行命中〕·got %q", rec.Status)
	}
	if rec.Detail != "" {
		t.Errorf("§59.695: 复活应清 detail·got %q", rec.Detail)
	}
}
