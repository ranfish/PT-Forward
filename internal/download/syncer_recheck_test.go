package download

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/ranfish/pt-forward/internal/model"
	"github.com/ranfish/pt-forward/internal/rule"
	"go.uber.org/zap"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

type recheckDownloadClient struct {
	model.DownloaderClient
	id       uint
	msgs     []model.TrackerMessage
	queryErr error
	deleted  []string
	lookups  int
}

func (m *recheckDownloadClient) GetID() uint     { return m.id }
func (m *recheckDownloadClient) GetName() string { return "mock" }
func (m *recheckDownloadClient) DeleteTorrent(_ context.Context, hash string, _ bool) error {
	m.deleted = append(m.deleted, hash)
	return nil
}
func (m *recheckDownloadClient) GetTrackerMessagesAll(_ context.Context, _ string) ([]model.TrackerMessage, error) {
	m.lookups++
	return m.msgs, m.queryErr
}
func (m *recheckDownloadClient) Reannounce(_ context.Context, _ string) error { return nil }

func newSyncerRecheckEnv(t *testing.T, msgs []model.TrackerMessage, qerr error) (*Syncer, *gorm.DB, *recheckDownloadClient, *rule.Context, *model.RuleTask, []*model.TorrentInfo, []*rule.Context) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(t.TempDir()+"/srecheck.db"), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := db.AutoMigrate(&model.DeleteRule{}, &model.DownloadTask{}, &model.RuleTask{}, &model.RuleExecution{}, &model.UnregisteredMark{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	dr := &model.DeleteRule{Alias: "unr", Action: "delete", Enabled: true,
		Conditions: `[{"field":"unregistered","operator":"equals","value":"true"}]`}
	if err := db.Create(dr).Error; err != nil {
		t.Fatalf("create rule: %v", err)
	}
	task := &model.RuleTask{ClientUID: 7, Role: "download", Name: "T", RuleIDs: fmt.Sprintf("[%d]", dr.ID), Enabled: true, Scope: "all"}
	if err := db.Create(task).Error; err != nil {
		t.Fatalf("create task: %v", err)
	}
	dt := &model.DownloadTask{ClientUID: 7, InfoHash: "h1", Status: model.DownloadStatusDownloading}
	db.Create(dt)
	db.Create(&model.UnregisteredMark{ClientUID: 7, InfoHash: "h1", Msg: "torrent not found", MarkedAt: time.Now().Add(-time.Minute)})

	s := &Syncer{
		db:              db,
		logger:          zap.NewNop(),
		ruleModule:      rule.NewModule(db),
		fitTimer:        rule.NewFitTimer(),
		releaseFitTimer: rule.NewFitTimer(),
		taskScheds:      make(map[uint]taskEvalMark),
	}
	mc := &recheckDownloadClient{id: 7, msgs: msgs, queryErr: qerr}
	torrents := []*model.TorrentInfo{{Hash: "h1", Name: "n1", SavePath: "/p"}}
	rc := &rule.Context{InfoHash: "h1", Name: "n1", SavePath: "/p", Unregistered: true, UnregisteredMsg: "torrent not found"}
	contexts := []*rule.Context{rc}
	return s, db, mc, rc, task, torrents, contexts
}

// TestEvaluateTaskRulesPreDeleteRecheck §59.803: 下载域三态集成——
// skip 不推进 DownloadTask=deleted、清 mark、共享上下文同步清零；
// 查询失败 fail-closed 不删、保留 mark、不标记 deleted。
func TestEvaluateTaskRulesPreDeleteRecheck(t *testing.T) {
	ctx := context.Background()
	t.Run("skip_clears_mark_and_context", func(t *testing.T) {
		s, db, mc, rc, task, torrents, contexts := newSyncerRecheckEnv(t, []model.TrackerMessage{{Msg: "Success"}}, nil)
		s.evaluateTaskRules(ctx, mc, task, torrents, contexts, nil, time.Now())
		if len(mc.deleted) != 0 {
			t.Fatalf("skip should not delete, got %v", mc.deleted)
		}
		if rc.Unregistered || rc.UnregisteredMsg != "" {
			t.Errorf("shared context should be cleared, got %+v", rc)
		}
		var marks int64
		db.Model(&model.UnregisteredMark{}).Count(&marks)
		if marks != 0 {
			t.Errorf("mark should be cleared, got %d", marks)
		}
		var dt model.DownloadTask
		db.Where("client_uid = ? AND info_hash = ?", 7, "h1").First(&dt)
		if dt.Status == model.DownloadStatusDeleted {
			t.Errorf("DownloadTask must not be marked deleted on skip")
		}
		var execRec model.RuleExecution
		db.Last(&execRec)
		if execRec.Result != "skip" {
			t.Errorf("execution result=%q want skip", execRec.Result)
		}
	})

	t.Run("query_fail_keeps_mark", func(t *testing.T) {
		s, db, mc, rc, task, torrents, contexts := newSyncerRecheckEnv(t, nil, errors.New("timeout"))
		s.evaluateTaskRules(ctx, mc, task, torrents, contexts, nil, time.Now())
		if len(mc.deleted) != 0 {
			t.Fatalf("query failure must not delete, got %v", mc.deleted)
		}
		if !rc.Unregistered {
			t.Error("shared context should keep signal on query failure")
		}
		var marks int64
		db.Model(&model.UnregisteredMark{}).Count(&marks)
		if marks != 1 {
			t.Errorf("mark should be kept on query failure, got %d", marks)
		}
		var dt model.DownloadTask
		db.Where("client_uid = ? AND info_hash = ?", 7, "h1").First(&dt)
		if dt.Status == model.DownloadStatusDeleted {
			t.Errorf("DownloadTask must not be marked deleted on query failure")
		}
		var execRec model.RuleExecution
		db.Last(&execRec)
		if execRec.Result != "fail" {
			t.Errorf("execution result=%q want fail", execRec.Result)
		}
	})

	t.Run("still_present_deletes", func(t *testing.T) {
		s, db, mc, _, task, torrents, contexts := newSyncerRecheckEnv(t, []model.TrackerMessage{{Msg: "torrent not found"}}, nil)
		s.evaluateTaskRules(ctx, mc, task, torrents, contexts, nil, time.Now())
		if len(mc.deleted) != 1 || mc.deleted[0] != "h1" {
			t.Fatalf("still present should delete h1, got %v", mc.deleted)
		}
		var dt model.DownloadTask
		db.Where("client_uid = ? AND info_hash = ?", 7, "h1").First(&dt)
		if dt.Status != model.DownloadStatusDeleted {
			t.Errorf("DownloadTask should be deleted, got %s", dt.Status)
		}
	})
}
