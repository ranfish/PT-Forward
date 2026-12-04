package notification

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/ranfish/pt-forward/internal/model"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
	"go.uber.org/zap"
)

// §59. 审计 50 刀1 锚：V-2/V-3/V-4/V-5+health——错误处理与失败退避收口。

func newAudit50Service(t *testing.T) (*Service, *gorm.DB) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(t.TempDir()+"/audit50.db"), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := db.AutoMigrate(&model.NotificationChannel{}, &model.NotificationHistory{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return NewService(db, zap.NewNop()), db
}

// B1（V-2·重试统一）：realtime 失败→重试 1 次（间隔 5s）→总尝试 2 次。
// 服务器第 2 次成功→成功。计数断言=2（原嵌套最多 6 次·现单层 2 次）。
func TestAudit50_V2_RetryOnceSuccess(t *testing.T) {
	svc, db := newAudit50Service(t)

	attempts := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		attempts++
		if attempts == 1 {
			w.WriteHeader(500)
			return
		}
		w.WriteHeader(200)
	}))
	defer srv.Close()

	db.Create(&model.NotificationChannel{
		Name: "ch1", Type: "webhook", Enabled: true, Healthy: true,
		Config: fmt.Sprintf(`{"url":"%s"}`, srv.URL), Events: "*",
	})
	svc.client = srv.Client()

	start := time.Now()
	ok, errMsg := svc.sendToChannel(context.Background(), &model.NotificationChannel{
		Type: "webhook", Config: fmt.Sprintf(`{"url":"%s"}`, srv.URL),
	}, model.FormattedMessage{Title: "t", Message: "m"})
	elapsed := time.Since(start)

	if !ok {
		t.Fatalf("B1: 第二次应成功·err=%s", errMsg)
	}
	if attempts != 2 {
		t.Errorf("B1: 总尝试应 2 次（1 原始+1 重试 U-P1-3）·got %d", attempts)
	}
	if elapsed < 5*time.Second {
		t.Errorf("B1: 重试间隔应 5s（U-P1-3）·elapsed %v", elapsed)
	}
}

// B2（V-2·重试耗尽）：两次都 500→失败·尝试 2 次封顶。
func TestAudit50_V2_RetryExhausted(t *testing.T) {
	svc, _ := newAudit50Service(t)

	attempts := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		attempts++
		w.WriteHeader(500)
	}))
	defer srv.Close()
	svc.client = srv.Client()

	ok, errMsg := svc.sendToChannel(context.Background(), &model.NotificationChannel{
		Type: "webhook", Config: fmt.Sprintf(`{"url":"%s"}`, srv.URL),
	}, model.FormattedMessage{Title: "t", Message: "m"})

	if ok {
		t.Fatal("B2: 全 500 应失败")
	}
	if attempts != 2 {
		t.Errorf("B2: 尝试应 2 次封顶（原嵌套 6 次）·got %d", attempts)
	}
	if errMsg == "" {
		t.Error("B2: 失败应含错误信息")
	}
}

// B3（V-3·健康判定·最小复现）：连续 5 次失败→unhealthy·4 次不触发·
// 成功重置（三态一锚）——GORM Model(指针) 行为防御用值拷贝。
func TestAudit50_V3_HealthyThreshold(t *testing.T) {
	svc, db := newAudit50Service(t)
	ctx := context.Background()

	ch := &model.NotificationChannel{Name: "ch", Type: "webhook", Enabled: true, Healthy: true, MaxErrorsPerHour: 5}
	db.Create(ch)

	// 4 次：不触发
	for i := 0; i < 4; i++ {
		var fresh model.NotificationChannel
		db.First(&fresh, ch.ID)
		svc.incrementFailures(ctx, &fresh)
	}
	var u model.NotificationChannel
	db.First(&u, ch.ID)
	if !u.Healthy {
		t.Errorf("B3: 4 次失败不应触发 unhealthy·cf=%d", u.ConsecutiveFailures)
	}

	// 第 5 次：触发
	var fresh model.NotificationChannel
	db.First(&fresh, ch.ID)
	svc.incrementFailures(ctx, &fresh)
	db.First(&u, ch.ID)
	if u.Healthy {
		t.Errorf("B3: 5 次失败应 unhealthy·cf=%d", u.ConsecutiveFailures)
	}

	// 成功重置
	svc.resetFailures(ctx, ch)
	db.First(&u, ch.ID)
	if !u.Healthy || u.ConsecutiveFailures != 0 {
		t.Error("B3: 成功应重置 healthy+清零")
	}
}

// B3a（V-3 顺序耦合排除）：两通道独立递增互不污染
func TestAudit50_V3_TwoChannels(t *testing.T) {
	svc, db := newAudit50Service(t)
	ctx := context.Background()

	a := &model.NotificationChannel{Name: "a", Type: "webhook", Enabled: true, Healthy: true, MaxErrorsPerHour: 5}
	db.Create(a)
	b := &model.NotificationChannel{Name: "b", Type: "webhook", Enabled: true, Healthy: true, MaxErrorsPerHour: 5}
	db.Create(b)

	// a 5 次触发·b 4 次不触发（交叉递增——顺序耦合防御）
	for i := 0; i < 5; i++ {
		var fa, fb model.NotificationChannel
		db.First(&fa, a.ID)
		svc.incrementFailures(ctx, &fa)
		if i < 4 {
			db.First(&fb, b.ID)
			svc.incrementFailures(ctx, &fb)
		}
	}
	var ua, ub model.NotificationChannel
	db.First(&ua, a.ID)
	db.First(&ub, b.ID)
	if ua.Healthy {
		t.Error("B3a: a 5 次应 unhealthy")
	}
	if !ub.Healthy {
		t.Errorf("B3a: b 4 次不应 unhealthy·cf=%d", ub.ConsecutiveFailures)
	}
}

// B4（V-4·failover 语义——已在 TestService_Send_Failover 更新断言·此处轻锚：
// Send fallback 成功→nil 已被既有锚覆盖）。
func TestAudit50_V4_CoveredByFailoverTest(t *testing.T) {
	// 语义锚在 TestService_Send_Failover（断言已更新为 V-4 新语义）。
	// 此处仅防误删标记。
}
