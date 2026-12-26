package seeding

// §59.813 锚：createRecordFromPush 正向检测——推送成功但 seeding_torrent_records
// 写入失败时可见（返回 error）可恢复（免费种标 blocked 走 retryBlocked 重推）。
// 六态：①创建失败→blocked ②终态不覆盖 ③blocked 不刷 updated_at
// ④幽灵不短路 ⑤复活 Updates 失败返回 error ⑥非免费不标 blocked。

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/ranfish/pt-forward/internal/model"
	"github.com/ranfish/pt-forward/internal/pusher"
	"go.uber.org/zap"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func setupCreateRecordDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(uniqueSQLiteDSN()), &gorm.Config{})
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	if err := db.AutoMigrate(&model.SeedingTorrentRecord{}, &model.RSSTorrentSeen{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return db
}

func makePushEvent(isFree bool) *pusher.PushedEvent {
	return &pusher.PushedEvent{
		ClientUID:      1,
		SiteName:       "site1",
		TorrentID:      "t100",
		SubscriptionID: "1",
		InfoHash:       "hash100",
		Size:           1024,
		IsFree:         isFree,
	}
}

func makeSeenRow(t *testing.T, db *gorm.DB, status string, updatedAt time.Time) {
	t.Helper()
	if err := db.Create(&model.RSSTorrentSeen{
		SiteName:       "site1",
		TorrentID:      "t100",
		SubscriptionID: "1",
		Status:         status,
		UpdatedAt:      updatedAt,
	}).Error; err != nil {
		t.Fatalf("create seen: %v", err)
	}
}

func getSeenStatus(t *testing.T, db *gorm.DB) (string, time.Time) {
	t.Helper()
	var seen model.RSSTorrentSeen
	if err := db.Where("site_name = ? AND torrent_id = ?", "site1", "t100").First(&seen).Error; err != nil {
		t.Fatalf("query seen: %v", err)
	}
	return seen.Status, seen.UpdatedAt
}

// injectCreateError: GORM callback 注入 Create 错误（unregistered_marks_extra_test.go:76 同款模式）。
// 返回解除函数。
func injectCreateError(db *gorm.DB) func() {
	db.Callback().Create().Before("gorm:create").Register("test:fail_create", func(tx *gorm.DB) {
		tx.AddError(errors.New("injected create failure"))
	})
	return func() {
		db.Callback().Create().Remove("test:fail_create")
	}
}

// injectUpdateError: GORM callback 注入 Update 错误。
func injectUpdateError(db *gorm.DB) func() {
	db.Callback().Update().Before("gorm:update").Register("test:fail_update", func(tx *gorm.DB) {
		tx.AddError(errors.New("injected update failure"))
	})
	return func() {
		db.Callback().Update().Remove("test:fail_update")
	}
}

// 锚①：创建失败 → 返回 error + seen 标 blocked（免费种）
func TestCreateRecordFromPush_FailureMarksBlocked(t *testing.T) {
	db := setupCreateRecordDB(t)
	e := NewEngine(db, zap.NewNop())
	makeSeenRow(t, db, "seen", time.Now())

	restore := injectCreateError(db)
	defer restore()

	err := e.createRecordFromPush(context.Background(), 1, makePushEvent(true), "")
	if err == nil {
		t.Fatal("expected error from create failure")
	}

	status, _ := getSeenStatus(t, db)
	if status != "blocked" {
		t.Errorf("expected seen status=blocked, got %q", status)
	}

	var count int64
	db.Model(&model.SeedingTorrentRecord{}).Where("client_uid = ?", 1).Count(&count)
	if count != 0 {
		t.Errorf("expected 0 records, got %d", count)
	}
}

// 锚②：seen 终态（pushed/expired）不被失败覆盖为 blocked
func TestCreateRecordFromPush_TerminalSeenNotOverwritten(t *testing.T) {
	for _, terminal := range []string{"pushed", "expired"} {
		t.Run(terminal, func(t *testing.T) {
			db := setupCreateRecordDB(t)
			e := NewEngine(db, zap.NewNop())
			makeSeenRow(t, db, terminal, time.Now())

			restore := injectCreateError(db)
			defer restore()

			_ = e.createRecordFromPush(context.Background(), 1, makePushEvent(true), "")

			status, _ := getSeenStatus(t, db)
			if status != terminal {
				t.Errorf("terminal %q should not be overwritten to blocked, got %q", terminal, status)
			}
		})
	}
}

// 锚③：已有 blocked + 旧 updated_at 再次失败不刷新 updated_at（7 天上限防线）
func TestCreateRecordFromPush_BlockedUpdatedAtPreserved(t *testing.T) {
	db := setupCreateRecordDB(t)
	e := NewEngine(db, zap.NewNop())
	oldTime := time.Now().Add(-3 * 24 * time.Hour)
	makeSeenRow(t, db, "blocked", oldTime)

	restore := injectCreateError(db)
	defer restore()

	_ = e.createRecordFromPush(context.Background(), 1, makePushEvent(true), "")

	status, updatedAt := getSeenStatus(t, db)
	if status != "blocked" {
		t.Errorf("expected blocked, got %q", status)
	}
	// updated_at 不应被刷新（保留旧时间——7 天 blockedRetryMaxAge 才能正常到期）
	if updatedAt.After(oldTime.Add(time.Hour)) {
		t.Errorf("updated_at should be preserved (old=%v, got=%v)", oldTime, updatedAt)
	}
}

// 锚④：recordMap 幽灵不短路——内存有但 DB 无时必须真实落库
func TestCreateRecordFromPush_GhostDoesNotShortCircuit(t *testing.T) {
	db := setupCreateRecordDB(t)
	e := NewEngine(db, zap.NewNop())

	// 造幽灵：recordMap 有 key 但 DB 无记录
	ghostKey := recordKey(1, "hash100")
	e.mu.Lock()
	e.recordMap[ghostKey] = &model.SeedingTorrentRecord{
		ClientUID: 1, InfoHash: "hash100", Status: model.SeedingStatusSeeding,
	}
	e.mu.Unlock()

	if err := e.createRecordFromPush(context.Background(), 1, makePushEvent(true), ""); err != nil {
		t.Fatalf("ghost should not prevent creation: %v", err)
	}

	var count int64
	db.Model(&model.SeedingTorrentRecord{}).Where("client_uid = ? AND info_hash = ?", 1, "hash100").Count(&count)
	if count != 1 {
		t.Errorf("expected DB record to be created (DB truth), got %d rows", count)
	}
}

// 锚⑤：已有 deleted 记录 + 注入 Update error → 复活失败返回 error
func TestCreateRecordFromPush_RestoreDeletedUpdateError(t *testing.T) {
	db := setupCreateRecordDB(t)
	e := NewEngine(db, zap.NewNop())

	// 预置 deleted 记录（模拟 24h 清理后种子被重推）
	old := time.Now().Add(-time.Hour)
	if err := db.Create(&model.SeedingTorrentRecord{
		ClientUID: 1, InfoHash: "hash100", Status: model.SeedingStatusDeleted,
		UpdatedAt: old, CreatedAt: old,
	}).Error; err != nil {
		t.Fatalf("create deleted record: %v", err)
	}
	makeSeenRow(t, db, "seen", time.Now())

	// 注入 Update 错误（Create 走 OnConflict DoNothing → RowsAffected=0 → 加载 → 复活 Updates 失败）
	restore := injectUpdateError(db)
	defer restore()

	err := e.createRecordFromPush(context.Background(), 1, makePushEvent(true), "")
	if err == nil {
		t.Fatal("expected error from restore deleted record update failure")
	}

	// DB 记录状态应该仍是 deleted（Updates 失败未生效）
	var rec model.SeedingTorrentRecord
	if err := db.Where("client_uid = ? AND info_hash = ?", 1, "hash100").First(&rec).Error; err != nil {
		t.Fatalf("query record: %v", err)
	}
	if rec.Status != model.SeedingStatusDeleted {
		t.Errorf("expected record status=deleted (update failed), got %q", rec.Status)
	}
}

// 锚⑥：非免费 event 失败不标 blocked 保留 seen（retryBlocked 无条件免费门会标 expired）
func TestCreateRecordFromPush_NonFreeKeepsSeen(t *testing.T) {
	db := setupCreateRecordDB(t)
	e := NewEngine(db, zap.NewNop())
	makeSeenRow(t, db, "seen", time.Now())

	restore := injectCreateError(db)
	defer restore()

	_ = e.createRecordFromPush(context.Background(), 1, makePushEvent(false), "")

	status, _ := getSeenStatus(t, db)
	if status != "seen" {
		t.Errorf("non-free event failure should keep seen (not blocked), got %q", status)
	}
}

// 补充锚：成功路径已有 deleted 记录 → 复活成功 → 状态变 seeding + seen 标 pushed
func TestCreateRecordFromPush_RestoreDeletedSuccess(t *testing.T) {
	db := setupCreateRecordDB(t)
	e := NewEngine(db, zap.NewNop())

	old := time.Now().Add(-time.Hour)
	if err := db.Create(&model.SeedingTorrentRecord{
		ClientUID: 1, InfoHash: "hash100", Status: model.SeedingStatusDeleted,
		UpdatedAt: old, CreatedAt: old,
	}).Error; err != nil {
		t.Fatalf("create deleted record: %v", err)
	}
	makeSeenRow(t, db, "seen", time.Now())

	if err := e.createRecordFromPush(context.Background(), 1, makePushEvent(true), ""); err != nil {
		t.Fatalf("restore should succeed: %v", err)
	}

	var rec model.SeedingTorrentRecord
	if err := db.Where("client_uid = ? AND info_hash = ?", 1, "hash100").First(&rec).Error; err != nil {
		t.Fatalf("query record: %v", err)
	}
	if rec.Status != model.SeedingStatusSeeding {
		t.Errorf("expected record status=seeding (restored), got %q", rec.Status)
	}

	status, _ := getSeenStatus(t, db)
	if status != "pushed" {
		t.Errorf("expected seen status=pushed, got %q", status)
	}
}
