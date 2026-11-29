package api

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/ranfish/pt-forward/internal/model"
	"github.com/ranfish/pt-forward/internal/publish"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"go.uber.org/zap/zaptest/observer"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

// §59.598（classify 六态物化）: 三层锚——直读物化列/钩子更新/自愈+backfill。
//
// 阴性对照（三阴性）：
// A=删 buildSeedListItems 的物化列读取（退回恒现场 classify）→ 锚①场景
//   FAIL（预物化错误值行被现场计算纠正——物化失效不可检测）
// B=删审核钩子（reclassifyByMetaIDs 不再调用）→ 锚② FAIL（物化列不更新）
// C=删 selfHealPending → 锚③ FAIL（空值行走兜底不落库）

// 锚①: 物化列直读——预物化行（status 列有值·与现场计算不一致时）读列
// 不现场纠正（物化权威性·判定源唯一性——classifySeedStatusLite 结果的
// 缓存即真相·错误值由钩子/B2 自愈负责纠正·查询路径零计算）。
func TestSeedListMaterializedColumnAuthoritative(t *testing.T) {
	env := setupTestEnv(t)
	now := time.Now()
	// 预物化错误值：meta reviewed=true 现场应算 reviewed·但物化列写 forbidden
	env.db.Create(&model.TorrentSnapshot{
		Hash: "mat001", Name: "Mat Test 2020", ClientUID: 1, SavePath: "/data",
		Progress: 1.0, Status: "forbidden", // 预物化错误值
		CreatedAt: now, UpdatedAt: now,
	})
	env.db.Create(&model.TorrentMetadata{
		InfoHash: "mat001", SiteName: "站点A", Title: "Mat Test 2020",
		Reviewed: true, Description: "d", MediaInfo: "mi",
		FetchSource: "batch_fetch", CreatedAt: now, UpdatedAt: now,
	})
	total, names := seedListGet(t, env, "status=forbidden")
	if total != 1 || len(names) != 1 || names[0] != "Mat Test 2020" {
		t.Fatalf("锚①: 物化列权威性失败（forbidden 筛选应命中预物化行）: total=%v names=%v", total, names)
	}
	_, names = seedListGet(t, env, "status=reviewed")
	if len(names) != 0 {
		t.Fatalf("锚①: 物化列 forbidden 行不应出现在 reviewed 桶（若现场计算覆盖=物化失效）: %v", names)
	}
}

// 锚②: 审核钩子——PUT /seed-data/{id}（reviewed=true）后物化列更新。
func TestSeedListReviewUpdatesMaterialized(t *testing.T) {
	env := setupTestEnv(t)
	now := time.Now()
	env.db.Create(&model.TorrentSnapshot{
		Hash: "rev001", Name: "Rev Test 2020", ClientUID: 1, SavePath: "/data",
		Progress: 1.0, Status: "pending", // 预物化 pending
		CreatedAt: now, UpdatedAt: now,
	})
	var meta model.TorrentMetadata
	env.db.Create(&model.TorrentMetadata{
		InfoHash: "rev001", SiteName: "站点A", Title: "Rev Test 2020",
		Reviewed: false, Description: "d", MediaInfo: "mi",
		FetchSource: "batch_fetch", CreatedAt: now, UpdatedAt: now,
	})
	env.db.Where("info_hash = ?", "rev001").First(&meta)
	// 审核（handleSaveSeedData——含钩②）
	w := env.doRequest(http.MethodPut, "/api/v1/publish/seed-data/"+fmt.Sprint(meta.ID),
		map[string]interface{}{"title": "Rev Test 2020"})
	if w.Code != http.StatusOK {
		t.Fatalf("审核 PUT → %d: %s", w.Code, w.Body.String()[:min(200, w.Body.Len())])
	}
	var snap model.TorrentSnapshot
	env.db.Where("hash = ?", "rev001").First(&snap)
	if snap.Status != "reviewed" {
		t.Fatalf("锚②: 审核后物化列应 reviewed·实=%q（钩②断裂）", snap.Status)
	}
}

// 锚③: 自愈——空 status 行查询时补算落库（B2）。
func TestSeedListSelfHealEmptyStatus(t *testing.T) {
	env := setupTestEnv(t)
	now := time.Now()
	env.db.Create(&model.TorrentSnapshot{
		Hash: "heal001", Name: "Heal Test 2020", ClientUID: 1, SavePath: "/data",
		Progress: 1.0, Status: "", // 空值（syncer 新建行形态）
		CreatedAt: now, UpdatedAt: now,
	})
	env.db.Create(&model.TorrentMetadata{
		InfoHash: "heal001", SiteName: "站点A", Title: "Heal Test 2020",
		Reviewed: true, Description: "d", MediaInfo: "mi",
		FetchSource: "batch_fetch", CreatedAt: now, UpdatedAt: now,
	})
	// 一次查询触发自愈
	total, names := seedListGet(t, env, "status=reviewed")
	if total != 1 || len(names) != 1 || names[0] != "Heal Test 2020" {
		t.Fatalf("锚③: 自愈后应入 reviewed 桶: total=%v names=%v", total, names)
	}
	// 落库验证（B2：自 Heal 后 DB 有值·下次查询零自愈成本）
	var snap model.TorrentSnapshot
	env.db.Where("hash = ?", "heal001").First(&snap)
	if snap.Status != "reviewed" {
		t.Fatalf("锚③: 自愈未落库（B2 断裂·status=%q）", snap.Status)
	}
}

// ---- §59.599 四锚（三 P0 修复·22 复验实案）----
//
// 阴性对照（§59.599 三阴性）：
// D=回退 count 吞错（无重试无日志形态）→ 锚A FAIL（「gave up」日志消失）
// E=回退 heal Limit 5000/删闸门 → 锚B FAIL（1001 跳过/200 上限断言破坏）
// F=回退索引写法（三声明归一字段）→ 锚C FAIL（PRAGMA 形态=(status×3)）
// migration186 幂等锚（锚D）在 internal/db/migration186_snapshot_status_index_test.go

// 锚A（刀1 P0-A）: count 五连败必须 Error 级放弃可见——原实现吞错→
// pending=0 静默早退（22 实锤：启动期锁竞争→backfill goroutine 死亡无痕
// ·17 分钟零 start 日志）。
func TestBackfillCountFailureVisible(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, _ := db.DB()
	sqlDB.Close() // 模拟启动期锁竞争失败的 count（后续查询全错）

	core, logs := observer.New(zap.DebugLevel)
	logger := zap.New(core)
	h := NewPublishTorrentsHandler(context.Background(), db, logger, publish.NewPipeline(db, logger))

	orig := backfillRetryInterval
	backfillRetryInterval = time.Millisecond
	t.Cleanup(func() { backfillRetryInterval = orig })

	h.BackfillClassifyStatus(context.Background(), nil, logger)

	gaveUp := false
	started := false
	for _, l := range logs.All() {
		if l.Level == zapcore.ErrorLevel && strings.Contains(l.Message, "gave up") {
			gaveUp = true
		}
		if strings.Contains(l.Message, "classify backfill start") {
			started = true
		}
	}
	if !gaveUp {
		t.Fatal("锚A: count 五连败应 Error 级「gave up」日志（P0-A 静默死亡回归——失败不可见）")
	}
	if started {
		t.Fatal("锚A: count 失败后不应出现 start 日志（错误态不得进入 backfill 主流程）")
	}
}

// 锚B（刀2 P0-B）: 自愈上限+闸门双控——>1000 跳过（bulk 归 backfill·
// 请求路径零写风暴·22 复验 120s 超时根修）；≤1000 单轮 ≤200（trickle
// 尺寸——原 5000 在请求内=重算风暴）。
func TestSelfHealCapAndGate(t *testing.T) {
	env := setupTestEnv(t)
	now := time.Now()
	mkSnaps := func(n int, prefix, path string) []model.TorrentSnapshot {
		snaps := make([]model.TorrentSnapshot, 0, n)
		for i := 0; i < n; i++ {
			snaps = append(snaps, model.TorrentSnapshot{
				Hash: fmt.Sprintf("%s%04d", prefix, i), Name: fmt.Sprintf("%s Seed %d 2020", prefix, i),
				ClientUID: 1, SavePath: path, Progress: 1.0, Status: "",
				CreatedAt: now, UpdatedAt: now,
			})
		}
		return snaps
	}

	// 闸门态：1001 空值行（>1000）→ 跳过自愈·零写入
	gateRows := mkSnaps(1001, "gate", "/gate")
	env.db.Create(&gateRows)
	h := NewPublishTorrentsHandler(context.Background(), env.db, zap.NewNop(), publish.NewPipeline(env.db, zap.NewNop()))
	if n := h.selfHealPending(context.Background(), listSeedsQuery{}); n != 0 {
		t.Fatalf("锚B: 闸门态应跳过自愈（bulk 归 backfill）: n=%d", n)
	}
	var remain int64
	env.db.Model(&model.TorrentSnapshot{}).Where("status = ''").Count(&remain)
	if remain != 1001 {
		t.Fatalf("锚B: 闸门态不应写入（请求路径零写风暴）: remain=%d", remain)
	}

	// 上限态：250 空值行（≤1000）→ 单轮补算恰 200
	env.db.Where("save_path = ?", "/gate").Delete(&model.TorrentSnapshot{})
	capRows := mkSnaps(250, "cap", "/cap")
	env.db.Create(&capRows)
	n := h.selfHealPending(context.Background(), listSeedsQuery{})
	var filled int64
	env.db.Model(&model.TorrentSnapshot{}).Where("status != ''").Count(&filled)
	if filled != 200 || n != 200 {
		t.Fatalf("锚B: 上限态应单轮补 200: filled=%d n=%d（回退 5000 形态则=250——请求内风暴回归）", filled, n)
	}
}

// 锚E（§59.599 附·键集分页）: 多批 backfill 单趟全排空——OFFSET 分页
// 在收缩的 status=” 集合上会提前 break（29 实测 110483 趟内只消 56000
// ·done 日志 pending_was≠processed 暴露）；键集游标（id > lastID）必须
// 单趟清零。
func TestBackfillMultiBatchFullDrain(t *testing.T) {
	env := setupTestEnv(t)
	now := time.Now()
	const n = 4500 // > 2×batch(2000)——跨三批
	snaps := make([]model.TorrentSnapshot, 0, n)
	for i := 0; i < n; i++ {
		snaps = append(snaps, model.TorrentSnapshot{
			Hash: fmt.Sprintf("bkf%05d", i), Name: fmt.Sprintf("Backfill Seed %d 2020", i),
			ClientUID: 1, SavePath: "/bkf", Progress: 1.0, Status: "",
			CreatedAt: now, UpdatedAt: now,
		})
	}
	// 分块插入（500/块——单条多行 INSERT 参数量 500×17=8500 < SQLite
	// 变量上限 32766）+ 前置计数断言（防静默失败虚锚——本锚首版 4500 行
	// 单条 Create 超变量上限静默失败→空集上 remain==0 恒绿）
	for i := 0; i < n; i += 500 {
		end := i + 500
		if end > n {
			end = n
		}
		if err := env.db.Create(snaps[i:end]).Error; err != nil {
			t.Fatalf("锚E 前置: 分块插入失败: %v", err)
		}
	}
	var seeded int64
	env.db.Model(&model.TorrentSnapshot{}).Where("status = ''").Count(&seeded)
	if seeded != n {
		t.Fatalf("锚E 前置: 应种 %d 行实 %d（虚锚防线——插入静默失败）", n, seeded)
	}

	h := NewPublishTorrentsHandler(context.Background(), env.db, zap.NewNop(), publish.NewPipeline(env.db, zap.NewNop()))
	h.BackfillClassifyStatus(context.Background(), nil, zap.NewNop())

	var remain int64
	env.db.Model(&model.TorrentSnapshot{}).Where("status = ''").Count(&remain)
	if remain != 0 {
		t.Fatalf("锚E: backfill 单趟应全排空·剩 %d（OFFSET 分页在收缩集合上提前 break 回归·29 实测 110483 只消 56000）", remain)
	}
}

// 锚C（刀3 P0-C·新锚型——PRAGMA 形态断言）: 复合索引实际列序必须是
// (client_uid, save_path, status)。v0.0.1686 废件=(status,status,status)
// （三个 index 声明全写在 Status 一字段·GORM 同名声明按字段聚合——composite
// 值在显式命名时被忽略）。写法回归（三声明归一字段）本锚即 FAIL。
func TestSnapshotStatusCompositeIndexShape(t *testing.T) {
	env := setupTestEnv(t)
	var cols []struct{ Name string }
	if err := env.db.Raw("SELECT name FROM pragma_index_info('idx_snapshots_status')").Scan(&cols).Error; err != nil {
		t.Fatalf("锚C: 读索引形态: %v", err)
	}
	got := make([]string, 0, len(cols))
	for _, c := range cols {
		got = append(got, c.Name)
	}
	want := []string{"client_uid", "save_path", "status"}
	if len(got) != 3 || got[0] != want[0] || got[1] != want[1] || got[2] != want[2] {
		t.Fatalf("锚C: idx_snapshots_status 应为 %v·实=%v（GORM composite 写法回归·v0.0.1686 废件形态=(status,status,status)）", want, got)
	}
}
