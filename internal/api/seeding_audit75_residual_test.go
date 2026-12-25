package api

// §59.673 附锚：75 复审两残留——①enabled 列错位（评分开关误写订阅主开关）
// ②三处写接口审计缺口（scoring-config 双版本+未注册关键词）。

import (
	"testing"

	"github.com/ranfish/pt-forward/internal/model"
	"github.com/ranfish/pt-forward/internal/patrol"
)

// 残留②行为锚：by-ID 版评分开关→scoring_enabled（订阅主开关 enabled 不动）。
func TestScoringConfigByID_EnabledColumnFix(t *testing.T) {
	db, shSrv, _, flush := newSD75Env(t)
	defer flush()

	// 造订阅：主开关=true·评分开关=false
	db.Create(&model.RSSSubscription{ID: 1, Name: "s75", Enabled: true})
	db.Exec("UPDATE rss_subscriptions SET scoring_enabled = 0 WHERE id = 1")

	// PUT by-ID：评分开 true
	code, out := apiCall(t, shSrv, "PUT", "/api/v1/seeding/scoring-config/1",
		map[string]any{"enabled": true})
	if code != 200 {
		t.Fatalf("PUT scoring-config %d: %v", code, out)
	}

	// 列级断言：scoring_enabled=1 且 enabled 仍=1（主开关不被劫持——原缺陷）
	var scoring, master int
	db.Raw("SELECT scoring_enabled FROM rss_subscriptions WHERE id = 1").Scan(&scoring)
	db.Raw("SELECT enabled FROM rss_subscriptions WHERE id = 1").Scan(&master)
	if scoring != 1 {
		t.Errorf("scoring_enabled 应=1·实 %d（列修复失效）", scoring)
	}
	if master != 1 {
		t.Errorf("订阅主开关 enabled 应保持 1·实 %d（评分开关劫持主开关——复审残留②复现）", master)
	}

	// query 版对称：PUT 关 false
	code, _ = apiCall(t, shSrv, "PUT", "/api/v1/seeding/scoring-config?subscriptionId=1",
		map[string]any{"enabled": false})
	if code != 200 {
		t.Fatalf("PUT scoring-config query %d", code)
	}
	db.Raw("SELECT scoring_enabled FROM rss_subscriptions WHERE id = 1").Scan(&scoring)
	if scoring != 0 {
		t.Errorf("query 版 scoring_enabled 应=0·实 %d", scoring)
	}

	flush()

	// 残留①审计断言：scoring_config_update 两行落库
	var n int64
	db.Model(&model.OperationAuditLog{}).
		Where("module = ? AND action = ?", "seeding", "scoring_config_update").Count(&n)
	if n < 2 {
		t.Errorf("scoring_config_update 审计应≥2 行（query+byID）·实 %d", n)
	}
}

// 残留①行为锚：未注册关键词写审计。
func TestUnregisteredKeywords_Audit(t *testing.T) {
	db, shSrv, _, flush := newSD75Env(t)
	defer flush()

	code, out := apiCall(t, shSrv, "PUT", "/api/v1/seeding/unregistered-keywords",
		map[string]any{"keywords": append(patrol.DefaultKeywords, "my-custom-keyword")})
	if code != 200 {
		t.Fatalf("PUT keywords %d: %v", code, out)
	}

	flush()

	var n int64
	db.Model(&model.OperationAuditLog{}).
		Where("module = ? AND action = ?", "seeding", "unregistered_keywords_update").Count(&n)
	if n != 1 {
		t.Errorf("unregistered_keywords_update 审计应 1 行·实 %d", n)
	}
}
