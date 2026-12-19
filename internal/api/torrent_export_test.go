package api

// §59.710 锚测试：filterTorrents 三维矩阵 / CascadeOptions 聚合树 /
// SearchSeeds 过滤搜索 / 任务生命周期〔端到端 mock qB〕/ 孤儿恢复 /
// handler dispatch。
// 惯例：download_handler_audit65_test 同款（sqlite+AutoMigrate+直调）。
// 任务生命周期用真实 Manager+mock qB 服务器〔§59.338 真实组件离线驱动精神〕。

import (
	"archive/zip"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/ranfish/pt-forward/internal/client"
	"github.com/ranfish/pt-forward/internal/model"
	"github.com/ranfish/pt-forward/internal/reseed"
	"go.uber.org/zap"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"
)

func newExportDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(t.TempDir()+"/export.db"), &gorm.Config{
		Logger: gormlogger.Discard,
	})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := model.AutoMigrate(db); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return db
}

// seedExportSites 两站点〔TrackerMatcher 解析源〕。
func seedExportSites(t *testing.T, db *gorm.DB) {
	t.Helper()
	for _, s := range []model.Site{
		{Name: "农场", Domain: "pt.0ff.cc", BaseURL: "https://pt.0ff.cc", Framework: "nexusphp", AuthType: "cookie", Enabled: true, TrackerDomains: `["tracker.0ff.cc"]`},
		{Name: "樱花", Domain: "pt.yinghuapt.top", BaseURL: "https://pt.yinghuapt.top", Framework: "nexusphp", AuthType: "cookie", Enabled: true, TrackerDomains: `["pt.yinghuapt.top"]`},
	} {
		if err := db.Create(&s).Error; err != nil {
			t.Fatalf("seed site: %v", err)
		}
	}
}

// buildExportResolver 站点行→TrackerSiteResolver。
func buildExportResolver(t *testing.T, db *gorm.DB) *reseed.TrackerSiteResolver {
	t.Helper()
	var sites []model.Site
	if err := db.Where("enabled = ?", true).Find(&sites).Error; err != nil {
		t.Fatalf("load sites: %v", err)
	}
	res := reseed.NewTrackerSiteResolver()
	ptrs := make([]*model.Site, len(sites))
	for i := range sites {
		ptrs[i] = &sites[i]
	}
	res.BuildIndex(ptrs)
	return res
}

// newExportEnv 空池 Manager 环境〔纯函数测试〕。
func newExportEnv(t *testing.T) (*TorrentExporter, *gorm.DB) {
	t.Helper()
	db := newExportDB(t)
	seedExportSites(t, db)
	return NewTorrentExporter(db, client.NewManager(db, zap.NewNop()), buildExportResolver(t, db), nil, zap.NewNop()), db
}

// ===== mock qB 服务器 =====

// exportMockTorrents mock 种子集。
var exportMockTorrents = []map[string]interface{}{
	{"hash": "aabb000000000000000000000000000000000001", "name": "Movie A 2020", "save_path": "/downloads/movies", "tracker": "https://tracker.0ff.cc/announce.php?passkey=x", "trackers_count": 1},
	{"hash": "aabb000000000000000000000000000000000002", "name": "Movie B 2021", "save_path": "/downloads/movies", "tracker": "https://pt.yinghuapt.top/announce.php?passkey=x", "trackers_count": 1},
	{"hash": "aabb000000000000000000000000000000000003", "name": "Unknown Show", "save_path": "/downloads/tv", "tracker": "https://unknown.example/announce", "trackers_count": 1},
	{"hash": "aabb000000000000000000000000000000000004", "name": "No Tracker Show", "save_path": "/downloads/movies", "tracker": "", "trackers_count": 0},
}

// newExportMockQB mock qB 服务器〔login/info/export〕。
func newExportMockQB(t *testing.T) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/api/v2/auth/login", func(w http.ResponseWriter, r *http.Request) {
		http.SetCookie(w, &http.Cookie{Name: "SID", Value: "test-sid"})
		_, _ = w.Write([]byte("Ok."))
	})
	mux.HandleFunc("/api/v2/app/version", func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte("v5.0.0")) })
	mux.HandleFunc("/api/v2/app/webapiVersion", func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte("2.9")) })
	mux.HandleFunc("/api/v2/torrents/info", func(w http.ResponseWriter, r *http.Request) {
		b, _ := json.Marshal(exportMockTorrents)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(b)
	})
	mux.HandleFunc("/api/v2/torrents/export", func(w http.ResponseWriter, r *http.Request) {
		h := r.URL.Query().Get("hash")
		// 每颗返回可辨识的 bencode〔d5:helloi{N}e——N 序号〕
		body := fmt.Sprintf("d5:helloi%de", len(h)%10)
		_, _ = w.Write([]byte(body))
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

// newExportEnvWithQB 全栈环境〔真实 Manager+mock qB 连接〕。
func newExportEnvWithQB(t *testing.T) (*TorrentExporter, *client.Manager, *gorm.DB) {
	t.Helper()
	db := newExportDB(t)
	seedExportSites(t, db)
	srv := newExportMockQB(t)
	if err := db.Create(&model.ClientConfig{
		Name: "test-qb", Type: "qbittorrent", URL: srv.URL,
		Username: "admin", Password: "adminadmin", Role: "download", Enabled: true,
	}).Error; err != nil {
		t.Fatalf("client row: %v", err)
	}
	mgr := client.NewManager(db, zap.NewNop())
	if err := mgr.LoadClients(context.Background()); err != nil {
		t.Fatalf("LoadClients: %v", err)
	}
	return NewTorrentExporter(db, mgr, buildExportResolver(t, db), nil, zap.NewNop()), mgr, db
}

// ===== 纯函数锚 =====

// TestExportFilterTorrents §59.710 锚：三维过滤矩阵〔含未知站维度〕。
func TestExportFilterTorrents(t *testing.T) {
	e, _ := newExportEnv(t)
	torrents := []*model.TorrentInfo{
		{Hash: "01", SavePath: "/p1", TrackerURL: "https://tracker.0ff.cc/ann", Name: "a"},
		{Hash: "02", SavePath: "/p1", TrackerURL: "https://pt.yinghuapt.top/ann", Name: "b"},
		{Hash: "03", SavePath: "/p2", TrackerURL: "https://unknown.example/ann", Name: "c"},
		{Hash: "04", SavePath: "/p1", TrackerURL: "", Name: "d"},
	}
	cases := []struct {
		name, path, site string
		want             []string
	}{
		{"无约束", "", "", []string{"01", "02", "03", "04"}},
		{"路径过滤", "/p1", "", []string{"01", "02", "04"}},
		{"站点过滤", "", "农场", []string{"01"}},
		{"未知站过滤", "", unknownSite, []string{"03", "04"}},
		{"路径+站点", "/p1", "樱花", []string{"02"}},
	}
	for _, tc := range cases {
		got := e.filterTorrents(torrents, tc.path, tc.site)
		gotHashes := make([]string, len(got))
		for i, ti := range got {
			gotHashes[i] = ti.Hash
		}
		if strings.Join(gotHashes, ",") != strings.Join(tc.want, ",") {
			t.Errorf("%s: got %v want %v", tc.name, gotHashes, tc.want)
		}
	}
}

// TestExportSanitizeFileName §59.710 锚：zip 非法字符 sanitize。
func TestExportSanitizeFileName(t *testing.T) {
	cases := []struct{ in, want string }{
		{"normal name", "normal name"},
		{"a/b\\c:d*e?f\"g<h>i|j", "a_b_c_d_e_f_g_h_i_j"},
		{"电影/第1集", "电影_第1集"},
	}
	for _, tc := range cases {
		if got := sanitizeFileName(tc.in); got != tc.want {
			t.Errorf("sanitize(%q) = %q want %q", tc.in, got, tc.want)
		}
	}
}

// TestExportRecoverOrphans §59.710 锚：孤儿恢复——pending/running→failed·终态不动。
func TestExportRecoverOrphans(t *testing.T) {
	e, db := newExportEnv(t)
	now := time.Now()
	for _, s := range []string{taskPending, taskRunning, taskCompleted, taskFailed} {
		if err := db.Create(&model.TorrentExportTask{ClientUID: 1, Status: s, CreatedAt: now, UpdatedAt: now}).Error; err != nil {
			t.Fatalf("seed task: %v", err)
		}
	}
	e.RecoverOrphans()
	var tasks []model.TorrentExportTask
	if err := db.Order("id").Find(&tasks).Error; err != nil {
		t.Fatalf("load: %v", err)
	}
	want := []string{taskFailed, taskFailed, taskCompleted, taskFailed}
	for i, tk := range tasks {
		if tk.Status != want[i] {
			t.Errorf("task[%d] status=%s want %s", i, tk.Status, want[i])
		}
	}
	if tasks[0].ErrorMessage == "" {
		t.Error("孤儿恢复应写 error_message")
	}
}

// waitExportTaskDone 轮询任务终态〔公共 helper——goroutine 异步+sqlite
// 瞬态锁容忍：GetTask 错误重试·15s deadline CI 慢机余量〕。
func waitExportTaskDone(t *testing.T, e *TorrentExporter, taskID uint) *model.TorrentExportTask {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	var last *model.TorrentExportTask
	for time.Now().Before(deadline) {
		task, err := e.GetTask(context.Background(), taskID)
		if err == nil {
			last = task
			if task.Status == taskCompleted || task.Status == taskFailed {
				return task
			}
		}
		// err≠nil=瞬态锁/busy——继续轮询
		time.Sleep(100 * time.Millisecond)
	}
	if last == nil {
		t.Fatalf("任务 %d 轮询 15s 不可读", taskID)
	}
	t.Fatalf("任务 %d 轮询 15s 未到终态（status=%s）", taskID, last.Status)
	return nil
}

// ===== 级联+搜索〔全栈 mock〕 =====

// TestExportCascadeOptions §59.710 锚：聚合树〔路径字典序·站点计数降序〕。
func TestExportCascadeOptions(t *testing.T) {
	e, mgr, _ := newExportEnvWithQB(t)
	if len(mgr.ListClients()) == 0 {
		t.Fatal("mock qB 未连入池")
	}
	paths, total, err := e.CascadeOptions(context.Background(), 1)
	if err != nil {
		t.Fatalf("CascadeOptions: %v", err)
	}
	if total != 4 {
		t.Errorf("total=%d want 4", total)
	}
	if len(paths) != 2 {
		t.Fatalf("paths=%d want 2: %+v", len(paths), paths)
	}
	if paths[0].Path != "/downloads/movies" || paths[0].Total != 3 {
		t.Errorf("path[0]=%+v", paths[0])
	}
	// movies 站点: 未知站 2（No Tracker + …… 不——movies 是 农场1+樱花1+未知1）
	gotSites := map[string]int{}
	for _, s := range paths[0].Sites {
		gotSites[s.Site] = s.Count
	}
	wantSites := map[string]int{"农场": 1, "樱花": 1, unknownSite: 1}
	if fmt.Sprint(gotSites) != fmt.Sprint(wantSites) {
		t.Errorf("movies sites=%v want %v", gotSites, wantSites)
	}
	if paths[1].Path != "/downloads/tv" || paths[1].Total != 1 || paths[1].Sites[0].Site != unknownSite {
		t.Errorf("path[1]=%+v", paths[1])
	}
}

// TestExportSearchSeeds §59.710 锚：三维+模糊搜索+计数。
func TestExportSearchSeeds(t *testing.T) {
	e, _, _ := newExportEnvWithQB(t)
	ctx := context.Background()
	cases := []struct {
		name, path, site, search string
		wantItems, wantTotal     int
	}{
		{"全部", "", "", "", 4, 4},
		{"路径+模糊", "/downloads/movies", "", "movie", 2, 3},
		{"站点收窄", "", "农场", "", 1, 1},
		{"未知站", "", unknownSite, "", 2, 2},
		{"hash 命中", "", "", "aabb000000000000000000000000000000000002", 1, 4},
		{"无命中", "", "", "不存在的名字", 0, 4},
	}
	for _, tc := range cases {
		items, total, err := e.SearchSeeds(ctx, 1, tc.path, tc.site, tc.search)
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		if len(items) != tc.wantItems || total != tc.wantTotal {
			t.Errorf("%s: items=%d total=%d want items=%d total=%d", tc.name, len(items), total, tc.wantItems, tc.wantTotal)
		}
	}
}

// ===== 任务生命周期〔端到端〕 =====

// TestExportTaskLifecycle §59.710 锚：任务→completed+zip 产物+报告。
func TestExportTaskLifecycle(t *testing.T) {
	// zip 落盘相对 CWD〔data/exports——生产与 DB 同目录约定〕——
	// 测试切临时目录防产物污染仓库〔internal/api/data 不在 .gitignore〕
	t.Chdir(t.TempDir())
	e, _, _ := newExportEnvWithQB(t)
	taskID, err := e.StartExportTask(context.Background(), 1, "/downloads/movies", "农场",
		[]string{"aabb000000000000000000000000000000000001"})
	if err != nil {
		t.Fatalf("StartExportTask: %v", err)
	}
	// 轮询终态〔goroutine 异步·sqlite 并发读写瞬态锁容忍——CI 慢盘
	// 锁窗口大·GetTask 错误按瞬态重试不计失败〕
	task := waitExportTaskDone(t, e, taskID)
	if task.Status != taskCompleted {
		t.Fatalf("任务终态=%s err=%s want completed", task.Status, task.ErrorMessage)
	}
	if task.Total != 1 || task.Exported != 1 || task.Skipped != 0 {
		t.Errorf("计数: total=%d exported=%d skipped=%d", task.Total, task.Exported, task.Skipped)
	}
	// zip 产物
	if task.ZipPath == "" {
		t.Fatal("zip_path 为空")
	}
	if _, err := os.Stat(task.ZipPath); err != nil {
		t.Fatalf("zip 产物不存在: %v", err)
	}
	// zip 结构验证〔流式边导边写——Central Directory 闭合+entry 命名〕
	zr, err := zip.OpenReader(task.ZipPath)
	if err != nil {
		t.Fatalf("zip.OpenReader: %v", err)
	}
	defer zr.Close()
	entryNames := []string{}
	for _, f := range zr.File {
		entryNames = append(entryNames, f.Name)
	}
	if len(entryNames) != 1 || entryNames[0] != "农场/Movie A 2020.torrent" {
		t.Errorf("zip entries=%v want [农场/Movie A 2020.torrent]", entryNames)
	}
	// 报告
	rows := []model.ExportReportRow{}
	if err := json.Unmarshal([]byte(task.ReportJSON), &rows); err != nil {
		t.Fatalf("报告解析: %v", err)
	}
	if len(rows) != 1 || rows[0].Hash != "aabb000000000000000000000000000000000001" || rows[0].Source != "exported" {
		t.Errorf("报告行: %+v", rows)
	}
	// 下载+删除〔流式打开——验证可读+大小〕
	f, size, filename, err := e.OpenZip(taskID)
	if err != nil || size == 0 || !strings.Contains(filename, ".zip") {
		t.Fatalf("OpenZip: size=%d err=%v filename=%s", size, err, filename)
	}
	buf := make([]byte, 16)
	if _, err := f.Read(buf); err != nil {
		t.Fatalf("zip 读取: %v", err)
	}
	f.Close()
	if err := e.DeleteTask(context.Background(), taskID); err != nil {
		t.Fatalf("DeleteTask: %v", err)
	}
	if _, err := os.Stat(task.ZipPath); !os.IsNotExist(err) {
		t.Errorf("删除后产物应清理: %v", err)
	}
}

// ===== handler dispatch =====

// TestExportHandlerDispatch §59.710 锚：路由矩阵〔404/400/405〕。
func TestExportHandlerDispatch(t *testing.T) {
	e, _ := newExportEnv(t)
	h := NewTorrentExportHandler(e, zap.NewNop())
	cases := []struct {
		name, method, path string
		wantCode           int
	}{
		{"未知端点", http.MethodGet, "/api/v1/torrents/export/bogus", 404},
		{"裸前缀", http.MethodGet, "/api/v1/torrents/export", 404},
		{"缺 client_id", http.MethodGet, "/api/v1/torrents/export/options", 400},
		{"seeds 缺 client_id", http.MethodGet, "/api/v1/torrents/export/seeds", 400},
		{"任务不存在", http.MethodGet, "/api/v1/torrents/export/tasks/999", 404},
		{"任务方法不允许", http.MethodPut, "/api/v1/torrents/export/tasks/1", 405},
	}
	for _, tc := range cases {
		req := httptest.NewRequest(tc.method, tc.path, nil)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != tc.wantCode {
			t.Errorf("%s: %s %s → %d want %d", tc.name, tc.method, tc.path, rec.Code, tc.wantCode)
		}
	}
	// POST tasks 空 body → 400
	req := httptest.NewRequest(http.MethodPost, "/api/v1/torrents/export/tasks", strings.NewReader("{}"))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != 400 {
		t.Errorf("POST tasks 空 body → %d want 400", rec.Code)
	}
}

// TestExportTaskEmptyPoolFailed §59.710 锚：空池 Manager——任务诚实失败。
func TestExportTaskEmptyPoolFailed(t *testing.T) {
	t.Chdir(t.TempDir())
	e, _ := newExportEnv(t)
	taskID, err := e.StartExportTask(context.Background(), 99, "/x", "", nil)
	if err != nil {
		t.Fatalf("StartExportTask: %v", err)
	}
	task := waitExportTaskDone(t, e, taskID)
	if task.Status != taskFailed {
		t.Fatalf("空池任务终态=%s want failed（诚实失败）", task.Status)
	}
	if task.ErrorMessage == "" {
		t.Error("失败应携带 error_message")
	}
}

// §59.752/V-1965-05 锚：DeleteTask 状态门〔pending/running 拒删·
// completed/failed 可删——V-1911-03〕。
func TestDeleteTask_RunningRejected(t *testing.T) {
	e, db := newExportEnv(t)
	// running 任务。
	task := &model.TorrentExportTask{Status: "running"}
	if err := db.Create(task).Error; err != nil {
		t.Fatal(err)
	}
	err := e.DeleteTask(context.Background(), task.ID)
	if err == nil {
		t.Fatal("running 任务应拒删（V-1911-03）")
	}
	// completed 可删。
	task2 := &model.TorrentExportTask{Status: "completed"}
	if err := db.Create(task2).Error; err != nil {
		t.Fatal(err)
	}
	if err := e.DeleteTask(context.Background(), task2.ID); err != nil {
		t.Errorf("completed 任务应可删: %v", err)
	}
}
