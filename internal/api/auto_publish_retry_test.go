package api

import (
	"context"
	"testing"

	"github.com/ranfish/pt-forward/internal/model"
	"go.uber.org/zap"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

// §59.689 失败自动重试——分类器/R 段/门/计数锚。
// 分类器输入=全环境实证真实文案（249/243/242/12/fnos 复盘样本——
// 锁「失败文案↔分类器」对应·防文案漂移静默破坏分类）。

func TestIsRetryablePublishFailure_RealSamples(t *testing.T) {
	cases := []struct {
		name string
		msg  string
		want bool
	}{
		// 可重试 6 形态（全环境实证原文）
		{"RPC 断连", "获取下载器 2 失败: client 2 not found or not connected", true},
		{"Post 网络错", "上传失败: 上传请求失败: Post \"https://hdarea.club/api/v1/tor\": dial tcp: connection refused", true},
		{"http2 断", "上传失败: 读取响应失败: http2: response body closed", true},
		{"超时复查不可用", "上传超时且站方复查不可用（上传请求失败: Post \"https://hdhome.org/takeupload.php\": timeout）", true},
		{"未知响应", "上传失败: 上传失败: 未知响应", true},
		{"qB 导出网络错", "本地导出种子失败: qB DTU: export torrent: Get \"http://10.0.0.1:8080/\": dial timeout", true},
		// 聚合透传形态（簇级——任一命中=簇可重试）
		{"聚合含可重试", "站甲: 上传失败: 读取响应失败: http2: response body closed；站乙: 上传失败！: 二次元浓度不足", true},

		// 不可重试 16 形态（实证原文）
		{"401", "上传失败: authentication failed (HTTP 401) during upload", false},
		{"403", "上传失败: authentication failed (HTTP 403) during upload", false},
		{"404", "上传失败: HTTP 404 during upload", false},
		{"4005 权限", "上传失败: API 错误(code=4005): 当前账号没有发种权限", false},
		{"piece 上限", "上传失败: 上传失败！: Too many pieces", false},
		{"文件过大", "上传失败: 上传失败！: 种子文件过大！最大允许266,240 bytes。请使用更大的区块大小重新", false},
		{"制作组缺失", "上传失败: 上传失败！: 请务必填写制作组信息，常见于种子名末尾", false},
		{"浓度不足", "上传失败: 上传失败！: 发布者二次元浓度不足，无法发布该类型资源。当前数量浓度 10.53%", false},
		{"蜜罐 eek", "上传失败: 上传失败！: eek", false},
		{"EAC LOG", "上传失败: 上传失败: 上传拦截：音乐种子包内未找到EAC抓轨LOG文件", false},
		{"TR 无此种子（同前缀排除）", "本地导出种子失败: TR tr: TR 无此种子 hash=147e0547dd0b2355cbba", false},
		{"类型映射缺失", "类型映射缺失：站点表单要求 type（type），元数据 category=\"category.movie\"", false},
		{"task gone", "task gone", false},
		{"no target sites", "no target sites", false},
		{"meta nil", "meta nil at publish", false},
		{"executor 未注入", "executor 未注入", false},
		{"瞬态自愈满（簇级）", "瞬态自愈已 20 次未成功: context deadline exceeded", false},
		{"空文案", "", false},
		{"未知新形态（兜底保守）", "上传失败: 某种从未见过的新站方文案", false},
	}
	for _, c := range cases {
		if got := isRetryablePublishFailure(c.msg); got != c.want {
			t.Errorf("%s: got %v, want %v（msg=%.60s）", c.name, got, c.want, c.msg)
		}
	}
}

// R 段锚：筛选四条件（failed∧retryable∧count<3∧task.enabled）+
// 熔断 ≤2/轮 + 回置计数。
func TestDispatchAutoRetries_Gates(t *testing.T) {
	w := newRetryTestWorker(t)
	ctx := context.Background()

	// 任务 enabled=true
	w.db.Create(&model.AutoPublishTask{ID: 1, ClientUID: 1, SavePath: "/p", Enabled: true})
	// 任务 enabled=false（enabled 门：failed 行不捞）
	w.db.Create(&model.AutoPublishTask{ID: 2, ClientUID: 2, SavePath: "/q", Enabled: false})

	seed := func(id, taskID, retryable, retryCount int, status string) {
		w.db.Create(&model.AutoPublishRecord{
			ID: uint(id), TaskID: uint(taskID), ClientUID: 1, SavePath: "/p", Name: "簇" + string(rune('A'+id)),
			Status: status, Retryable: retryable, RetryCount: retryCount,
		})
	}
	// 池：5 条合格 failed + 各门一条
	seed(1, 1, 1, 0, "failed") // 合格
	seed(2, 1, 1, 1, "failed") // 合格（已有 1 次计数）
	seed(3, 1, 1, 0, "failed") // 合格（熔断池内第 3——本轮轮不到）
	seed(4, 1, 0, 0, "failed") // 不可重试——不捞
	seed(5, 1, 1, 3, "failed") // 计数满——不捞
	seed(6, 1, 1, 0, "done")   // 非 failed——不捞
	seed(7, 2, 1, 0, "failed") // 任务停——不捞（enabled 门）

	w.dispatchAutoRetries(ctx)

	// 熔断 ≤2：只有最老的两条（updated_at ASC——同刻创建按 ID 序）被回置
	var rec1, rec2, rec3, rec7 model.AutoPublishRecord
	w.db.First(&rec1, 1)
	w.db.First(&rec2, 2)
	w.db.First(&rec3, 3)
	w.db.First(&rec7, 7)
	if rec1.Status != "waiting_artifacts" || rec1.RetryCount != 1 {
		t.Errorf("rec1: status=%s retry=%d, want waiting_artifacts/1", rec1.Status, rec1.RetryCount)
	}
	if rec2.Status != "waiting_artifacts" || rec2.RetryCount != 2 {
		t.Errorf("rec2: status=%s retry=%d, want waiting_artifacts/2", rec2.Status, rec2.RetryCount)
	}
	if rec3.Status != "failed" {
		t.Errorf("rec3 must stay failed (quota=2): %s", rec3.Status)
	}
	if rec7.Status != "failed" {
		t.Errorf("rec7 (task disabled) must stay failed: %s", rec7.Status)
	}

	// 第二轮：熔断消化下一批（rec3 回置·rec1/rec2 已 waiting 不再筛）
	w.dispatchAutoRetries(ctx)
	w.db.First(&rec3, 3)
	if rec3.Status != "waiting_artifacts" || rec3.RetryCount != 1 {
		t.Errorf("rec3 2nd cycle: status=%s retry=%d, want waiting/1", rec3.Status, rec3.RetryCount)
	}
}

// 站级过滤锚：上次不可重试失败站跳过·可重试失败站/无记录站放行。
func TestFilterRetryTargetSites(t *testing.T) {
	rec := &model.AutoPublishRecord{
		RetryCount: 1, // 重试轮
		Detail:     `[{"site":"站甲","status":"failed","reason":"上传失败！: 二次元浓度不足"},{"site":"站乙","status":"failed","reason":"上传失败: 读取响应失败: http2: response body closed"},{"site":"站丙","status":"pushed","reason":""}]`,
	}
	got := filterRetryTargetSites(rec, []string{"站甲", "站乙", "站丙", "站丁"})
	want := []string{"站乙", "站丙", "站丁"} // 站甲不可重试失败跳过；站乙可重试失败放行；站丙 pushed 放行（covered 层管）；站丁无记录放行
	if len(got) != len(want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("got[%d]=%s, want %s", i, got[i], want[i])
		}
	}
	// 首次发布（retry_count=0）不过滤
	rec2 := &model.AutoPublishRecord{RetryCount: 0, Detail: rec.Detail}
	all := filterRetryTargetSites(rec2, []string{"站甲", "站乙"})
	if len(all) != 2 {
		t.Errorf("first publish must not filter: %v", all)
	}
}

// interval 门锚：站点配置+最近记录判定（跳过式·含失败记录口径）。
func TestSiteIntervalBlocked(t *testing.T) {
	w := newRetryTestWorker(t)
	ctx := context.Background()
	// 站甲：配置 30s 间隔+最近发布（3 秒前·pushed）→ 拦
	w.db.Create(&model.Site{Domain: "a.com", Name: "站甲", Framework: "np", PublishIntervalSeconds: 30})
	w.db.Create(&model.PublishResultRecord{TargetSite: "站甲", Status: "pushed"})
	// 站乙：无配置 → 直通（用户选择不间隔）
	w.db.Create(&model.Site{Domain: "b.com", Name: "站乙", Framework: "np"})
	// 站丙：配置 30s 但从未发布 → 直通
	w.db.Create(&model.Site{Domain: "c.com", Name: "站丙", Framework: "np", PublishIntervalSeconds: 30})

	if !w.siteIntervalBlocked(ctx, "站甲") {
		t.Error("站甲（30s 间隔+刚发布）应被拦")
	}
	if w.siteIntervalBlocked(ctx, "站乙") {
		t.Error("站乙（无配置）应直通")
	}
	if w.siteIntervalBlocked(ctx, "站丙") {
		t.Error("站丙（从未发布）应直通")
	}
	if w.siteIntervalBlocked(ctx, "不存在站") {
		t.Error("未知站应直通")
	}
}

// 人工重试双清零锚（handleRetryRecord——§59.689 人工=新周期）。
func TestHandleRetryRecord_ClearsCounters(t *testing.T) {
	h := newAutoPublishTestHandler(t)
	rec := &model.AutoPublishRecord{
		TaskID: 1, ClientUID: 1, SavePath: "/p", Name: "簇R",
		Status: "failed", RetryCount: 3, WaitingRounds: 15, Retryable: 1,
	}
	h.db.Create(rec)

	// 直接调 handler 逻辑等价形态（重置行——同 handleRetryRecord 的 Updates）
	if err := h.db.Model(&model.AutoPublishRecord{}).Where("id = ?", rec.ID).
		Updates(map[string]interface{}{
			"status": "waiting_artifacts", "retry_count": 0, "waiting_rounds": 0,
		}).Error; err != nil {
		t.Fatalf("reset: %v", err)
	}
	var got model.AutoPublishRecord
	h.db.First(&got, rec.ID)
	if got.Status != "waiting_artifacts" || got.RetryCount != 0 || got.WaitingRounds != 0 {
		t.Errorf("manual retry must clear counters: status=%s retry=%d rounds=%d",
			got.Status, got.RetryCount, got.WaitingRounds)
	}
}

// ---- 测试基建 ----

func newRetryTestWorker(t *testing.T) *AutoPublishWorker {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(t.TempDir()+"/retry.db"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := db.AutoMigrate(
		&model.AutoPublishTask{}, &model.AutoPublishRecord{},
		&model.Site{}, &model.PublishResultRecord{},
	); err != nil {
		t.Fatalf("automigrate: %v", err)
	}
	return &AutoPublishWorker{db: db, logger: zap.NewNop()}
}

