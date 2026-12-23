package publish

import (
	"sync"
	"testing"
	"time"

	"go.uber.org/zap"
)

// fakeCircuitNotifier 计数通知的 fake〔DispatchBackground 可观测〕。
type fakeCircuitNotifier struct {
	mu   sync.Mutex
	logs []string // "event|title"
}

func (f *fakeCircuitNotifier) DispatchBackground(event, title, message string) {
	f.mu.Lock()
	f.logs = append(f.logs, event+"|"+title)
	f.mu.Unlock()
}

func newCircuitTest(t *testing.T) (*SiteCircuit, *fakeCircuitNotifier) {
	t.Helper()
	fn := &fakeCircuitNotifier{}
	return NewSiteCircuit(fn, zap.NewNop()), fn
}

// 核心矩阵：连败熔断→冷却拒发→惰性恢复→成功清零→恢复通知。
func TestSiteCircuit_Lifecycle(t *testing.T) {
	c, fn := newCircuitTest(t)

	// ① 未熔断放行
	if ok, _ := c.AllowPublish("城市"); !ok {
		t.Fatal("初始态应放行")
	}
	// ② 2 连败未到阈值〔3〕不熔断
	c.RecordFailure("城市", 3, 30*time.Minute)
	c.RecordFailure("城市", 3, 30*time.Minute)
	if ok, _ := c.AllowPublish("城市"); !ok {
		t.Fatal("2 连败未到阈值应放行")
	}
	if len(fn.logs) != 0 {
		t.Fatalf("未熔断不应通知, got %v", fn.logs)
	}
	// ③ 第 3 次→熔断+通知〔进程周期一次〕
	c.RecordFailure("城市", 3, 30*time.Minute)
	if ok, rem := c.AllowPublish("城市"); ok || rem <= 0 {
		t.Fatalf("3 连败应熔断, ok=%v rem=%d", ok, rem)
	}
	if len(fn.logs) != 1 || fn.logs[0] != "publish.site_paused|站点发布熔断" {
		t.Fatalf("熔断通知形态, got %v", fn.logs)
	}
	// ④ 熔断期间继续失败——计数已清零（熔断时 reset），AllowPublish 仍拒发〔冷却中〕
	c.RecordFailure("城市", 3, 30*time.Minute)
	if ok, _ := c.AllowPublish("城市"); ok {
		t.Fatal("冷却期第 4 次失败仍应拒发（熔断态未过期）")
	}
	// ⑤ 冷却到期惰性恢复
	fakeExpire := func() {
		c.mu.Lock()
		for k, v := range c.pausedUntil {
			c.pausedUntil[k] = v.Add(-time.Hour) // 回拨=到期
		}
		c.mu.Unlock()
	}
	fakeExpire()
	if ok, _ := c.AllowPublish("城市"); !ok {
		t.Fatal("冷却到期应惰性放行")
	}
	// ⑥ 恢复后首次成功→site_resumed〔状态转换通知〕
	c.RecordSuccess("城市")
	if len(fn.logs) != 2 || fn.logs[1] != "publish.site_resumed|站点发布恢复" {
		t.Fatalf("恢复通知, got %v", fn.logs)
	}
	// ⑦ 再成功不重复发〔状态变化才发〕
	c.RecordSuccess("城市")
	if len(fn.logs) != 2 {
		t.Fatalf("普通成功不重复通知, got %v", fn.logs)
	}
}

// 拒发不计数〔防死循环计数器——§59.768 M2〕。
func TestSiteCircuit_RejectDoesNotCount(t *testing.T) {
	c, _ := newCircuitTest(t)
	// 熔断
	for i := 0; i < 3; i++ {
		c.RecordFailure("阿玲", 3, 30*time.Minute)
	}
	// AllowPublish 多次〔模拟 30s poll 轰炸判定〕——不计数
	for i := 0; i < 50; i++ {
		c.AllowPublish("阿玲")
	}
	sts := c.Statuses()
	if len(sts) != 1 || sts[0].Failures != 0 {
		t.Fatalf("拒发不应累积计数, got %+v", sts)
	}
}

// threshold=0 禁用门。
func TestSiteCircuit_Disabled(t *testing.T) {
	c, _ := newCircuitTest(t)
	for i := 0; i < 100; i++ {
		c.RecordFailure("海的宝", 0, 30*time.Minute)
	}
	if ok, _ := c.AllowPublish("海的宝"); !ok {
		t.Fatal("threshold=0 应禁用〔永不熔断〕")
	}
}

// Reset 清态。
func TestSiteCircuit_Reset(t *testing.T) {
	c, fn := newCircuitTest(t)
	for i := 0; i < 3; i++ {
		c.RecordFailure("樱花", 3, 30*time.Minute)
	}
	if ok, _ := c.AllowPublish("樱花"); ok {
		t.Fatal("熔断应拒发")
	}
	c.Reset("樱花")
	if ok, _ := c.AllowPublish("樱花"); !ok {
		t.Fatal("重置后应放行")
	}
	// Reset 后首次成功不发 resumed〔hadPause 已清〕
	c.RecordSuccess("樱花")
	if len(fn.logs) != 1 {
		t.Fatalf("Reset 后成功不重复通知, got %v", fn.logs)
	}
}

// 成功清零连败〔半开确认〕。
func TestSiteCircuit_SuccessResetsFailures(t *testing.T) {
	c, _ := newCircuitTest(t)
	c.RecordFailure("碟粉", 3, 30*time.Minute)
	c.RecordFailure("碟粉", 3, 30*time.Minute)
	c.RecordSuccess("碟粉") // 2 连败后成功
	c.RecordFailure("碟粉", 3, 30*time.Minute)
	c.RecordFailure("碟粉", 3, 30*time.Minute)
	if ok, _ := c.AllowPublish("碟粉"); !ok {
		t.Fatal("清零后重数 2 次未到阈值应放行")
	}
}

// 并发安全〔49 站并行判定+计数〕。
func TestSiteCircuit_Concurrent(t *testing.T) {
	c, _ := newCircuitTest(t)
	var wg sync.WaitGroup
	for i := 0; i < 100; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			site := "站" + string(rune('A'+n%10))
			c.AllowPublish(site)
			c.RecordFailure(site, 3, 30*time.Minute)
			c.RecordSuccess(site)
		}(i)
	}
	wg.Wait()
	// 无 panic 无 race（-race 下跑）即通过
}

// §59.770〔锚正名〕: 原名 TimeoutCounts 名不副实（变异实证：删
// executor_upload.go:233 计数行本测试仍 PASS——组件直调不经执行器路径）。
// 组件级语义=连败计数对任意失败源一致；执行器超时路径的真实锚需 fake
// adapter〔返回 DeadlineExceeded+复查无命中的执行器级测试〕——当前为
// 已知测试缺口〔观察项〕，防 V-2002-02 回归靠代码审查+变异探针。
func TestSiteCircuit_FailureCountSemantics(t *testing.T) {
	c, fn := newCircuitTest(t)
	// 3 次超时型失败〔挂点：超时早退分支的 recordCircuitFailure〕
	for i := 0; i < 3; i++ {
		c.RecordFailure("超时站", 3, 30*time.Minute)
	}
	if ok, _ := c.AllowPublish("超时站"); ok {
		t.Fatal("超时 3 连败应熔断〔V-2002-02 语义——超时=站方类〕")
	}
	if len(fn.logs) != 1 || fn.logs[0] != "publish.site_paused|站点发布熔断" {
		t.Fatalf("超时熔断通知, got %v", fn.logs)
	}
}
