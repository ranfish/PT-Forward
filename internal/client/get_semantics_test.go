package client

import (
	"errors"
	"testing"

	"github.com/ranfish/pt-forward/internal/model"
	"go.uber.org/zap"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// TestGetThreeWaySemantics §59.784 刀4 锚：Get 错误三分离契约——
// 不存在〔ErrClientNotFound〕/禁用〔ErrClientDisabled〕/失联
// 〔ErrClientUnreachable·Retryable〕/在池成功。
func TestGetThreeWaySemantics(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&model.ClientConfig{}); err != nil {
		t.Fatal(err)
	}
	m := NewManager(db, zap.NewNop())
	db.Create(&model.ClientConfig{ID: 1, Name: "qB1", Type: "qbittorrent", Enabled: true})
	db.Create(&model.ClientConfig{ID: 2, Name: "TR2", Type: "transmission"})
	// GORM bool 零值陷阱:Create 跳过 false（DB 默认 true）——显式 Update
	db.Model(&model.ClientConfig{}).Where("id = ?", 2).Update("enabled", false)

	// ① 在池〔成功〕——绕过（池注入手段有限——直测错误路径）
	// ② 不存在〔uid=99 无行〕
	_, err = m.Get(99)
	var appErr *model.AppError
	if !errors.As(err, &appErr) || appErr.Code != ErrClientNotFound {
		t.Errorf("uid=99 应 ErrClientNotFound，实际 %v", err)
	}
	// ③ 禁用〔id=2 enabled=false〕
	_, err = m.Get(2)
	if !errors.As(err, &appErr) || appErr.Code != ErrClientDisabled {
		t.Errorf("id=2 禁用应 ErrClientDisabled，实际 %v", err)
	}
	if appErr != nil && appErr.Retryable {
		t.Error("禁用不可重试")
	}
	// ④ 失联〔id=1 enabled=true 池空〕
	_, err = m.Get(1)
	if !errors.As(err, &appErr) || appErr.Code != ErrClientUnreachable {
		t.Errorf("id=1 失联应 ErrClientUnreachable，实际 %v", err)
	}
	if appErr != nil && !appErr.Retryable {
		t.Error("失联应 Retryable〔熔断自愈语义——R 段豁免+恢复续跑〕")
	}
	// ⑤ 错误文案含中文语义〔用户可读〕
	if appErr != nil && !containsCN(appErr.Message) {
		t.Errorf("失联文案应含语义「失联」，实际: %s", appErr.Message)
	}
}

func containsCN(s string) bool {
	for _, r := range s {
		if r > 0x4e00 && r < 0x9fff {
			return true
		}
	}
	return false
}
