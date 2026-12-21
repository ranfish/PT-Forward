package publish

// §59.758 附二复审核 V-1975-02: Execute 级接线锚——复审核探针〔已删〕固化。
// 删除 executor.go 字幕门调用后此锚必红（接线回归报警——原全仓无 Execute
// 级测试，守卫静默删失不可见）。同时覆盖 DryRun 不落库语义。
// V-1975-02 补全：23 扩展名全覆盖表驱动 + reason>3 限量分支 + 单文件种边界。
import (
	"context"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/ranfish/pt-forward/internal/mocks"
	"github.com/ranfish/pt-forward/internal/model"
	"go.uber.org/zap"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	glogger "gorm.io/gorm/logger"
)

func newSubtitleGateExecutor(t *testing.T) (*PublishExecutor, *gorm.DB) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(t.TempDir()+"/subgate.db"), &gorm.Config{
		Logger: glogger.Default.LogMode(glogger.Silent),
	})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := db.AutoMigrate(
		&model.TorrentSnapshot{},
		&model.TorrentMetadata{},
		&model.Site{},
		&model.PublishExclusion{},
		&model.PublishResultRecord{},
	); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	snap := &model.TorrentSnapshot{
		Hash:      "sub-gate-hash",
		Name:      "Big.Movie.2025",
		SavePath:  "/data",
		ClientUID: 1,
	}
	if err := db.Create(snap).Error; err != nil {
		t.Fatalf("create snap: %v", err)
	}
	meta := &model.TorrentMetadata{
		InfoHash: "sub-gate-hash",
		Title:    "Big Movie 2025 1080p",
		SiteName: "源站",
	}
	if err := db.Create(meta).Error; err != nil {
		t.Fatalf("create meta: %v", err)
	}
	site := &model.Site{
		Name:              "馒头",
		PublishFormConfig: `{"enabled": true}`,
	}
	if err := db.Create(site).Error; err != nil {
		t.Fatalf("create site: %v", err)
	}
	mc := &mocks.DownloaderClient{
		Name: "test-qb",
		Role: "download",
		ExportTorrentFn: func(ctx context.Context, hash string) ([]byte, error) {
			return guardTorrent(guardFile(10737418240, "movie.mkv"), guardFile(536870912, "Sub", "movie.zh.srt")), nil
		},
	}
	provider := &mocks.DownloaderProvider{Client: mc}
	pipe := &Pipeline{db: db, logger: zap.NewNop(), clientProvider: provider}
	return NewPublishExecutor(pipe), db
}

// TestExecute_MteamSubtitleGateWired Execute 级 DryRun 锚——守卫接线+DryRun 语义。
func TestExecute_MteamSubtitleGateWired(t *testing.T) {
	e, db := newSubtitleGateExecutor(t)

	res := e.Execute(context.Background(), ExecuteInput{
		InfoHash:   "sub-gate-hash",
		TargetSite: "馒头",
		DryRun:     true,
	})
	if res == nil || res.Status != "ineligible" {
		t.Fatalf("status=%v want ineligible（接线失效——守卫被删/移位？）", res)
	}
	if !strings.Contains(res.Message, "movie.zh.srt") {
		t.Errorf("message 应含字幕文件名: %q", res.Message)
	}
	if !strings.Contains(res.Message, "站方字幕庫") {
		t.Errorf("message 应含站规文案: %q", res.Message)
	}
	// DryRun 不落库语义
	var count int64
	db.Model(&model.PublishResultRecord{}).Count(&count)
	if count != 0 {
		t.Errorf("DryRun 不应落发布记录, got %d", count)
	}
}

// TestMteamSubtitleGuardAllExtensions 23 扩展名全覆盖——表驱动循环
// subtitleFileExts 逐个断言命中（新增扩展名无 case 即漏检）。
func TestMteamSubtitleGuardAllExtensions(t *testing.T) {
	e := &PublishExecutor{}
	if len(subtitleFileExts) < 20 {
		t.Fatalf("扩展名集异常缩水: %d", len(subtitleFileExts))
	}
	for ext := range subtitleFileExts {
		data := guardTorrent(
			guardFile(10737418240, "movie.mkv"),
			guardFile(536870912, "Sub", "movie.zh"+ext),
		)
		blocked, _ := e.mteamEmbeddedSubtitleGuard("馒头", data)
		if !blocked {
			t.Errorf("扩展名 %s 未被守卫命中", ext)
		}
	}
}

// TestMteamSubtitleGuardReasonLimit reason>3 限量分支。
func TestMteamSubtitleGuardReasonLimit(t *testing.T) {
	e := &PublishExecutor{}
	files := []string{guardFile(10737418240, "movie.mkv")}
	for i := 0; i < 5; i++ {
		files = append(files, guardFile(536870912, "Sub", "movie.zh."+string(rune('a'+i))+".srt"))
	}
	blocked, reason := e.mteamEmbeddedSubtitleGuard("馒头", guardTorrent(files...))
	if !blocked {
		t.Fatal("5 字幕文件应被拦")
	}
	if !strings.Contains(reason, "5 个字幕文件") {
		t.Errorf("reason 应含总数 5: %q", reason)
	}
	// V-1978 观察项: 文案改 Join 空格拼接〔原 %v 双括号观感〕——
	// 限量=路径条目数 ≤3（5 文件但只展示前 3）
	if got := strings.Count(reason, ".srt"); got > 3 {
		t.Errorf("reason 应限量前 3 条, got %d: %q", got, reason)
	}
}

// v0.0.1976 复审核观察项锚：3 条长路径 reason 按 200 字节截断。
func TestMteamSubtitleGuard_LongPathTruncated(t *testing.T) {
	e := &PublishExecutor{}
	longName := strings.Repeat("很长的目录名", 30) + "movie.zh.srt"
	data := guardTorrent(
		guardFile(10737418240, "movie.mkv"),
		guardFile(536870912, "Sub", longName),
	)
	blocked, reason := e.mteamEmbeddedSubtitleGuard("馒头", data)
	if !blocked {
		t.Fatal("长路径字幕应被拦")
	}
	if len(reason) > 200 {
		t.Errorf("reason 应按 200 截断, got %d bytes", len(reason))
	}
	// V-1976-01: 截断不产生非法 UTF-8〔字节截断切裂多字节字符〕
	if !utf8.ValidString(reason) {
		t.Errorf("reason 应为合法 UTF-8（V-1976-01 rune 边界截断）: %q", reason)
	}
}
