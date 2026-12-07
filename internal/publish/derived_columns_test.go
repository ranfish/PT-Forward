package publish

import (
	"context"
	"os"
	"testing"

	"github.com/ranfish/pt-forward/internal/model"
	"github.com/ranfish/pt-forward/internal/titleparser"
	"go.uber.org/zap"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	glogger "gorm.io/gorm/logger"
)

// §59.653 刀2：单点填表人测试锚（考试卷——输入输出矩阵）。
// 核心题型=本案（BDI 实测与标题虚标冲突——单点必须以 BDI 为准）。

func newDerivedTestExecutor(t *testing.T) (*PublishExecutor, *gorm.DB) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(t.TempDir()+"/dc.db"), &gorm.Config{
		Logger: glogger.Default.LogMode(glogger.Silent),
	})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := db.AutoMigrate(&model.TorrentMetadata{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	e := NewPublishExecutor(&Pipeline{db: db, logger: zap.NewNop()})
	return e, db
}

// 本案题型：BDI 实测 DTS-HD MA 5.1 vs 标题虚标 TrueHD 7.1 Atmos——
// 单点产出的 audio_codec/channels 必须以 BDI 为准（MI>标题优先级）·
// 重组列=BDI 真值+规范序+DiY 保留（三合一验收判据）。
func TestRefreshDerivedColumns_BDIVerdictWins(t *testing.T) {
	e, db := newDerivedTestExecutor(t)
	bdi, err := os.ReadFile("/tmp/opencode/hdwing_case/bdi.txt")
	if err != nil {
		t.Skip("BDI 报告夹具不在（本机复现环境）——跳过")
	}
	meta := &model.TorrentMetadata{
		InfoHash: "hash-bdi-case",
		Title:    "I.Want.Your.Sex.2026.1080p.Blu-ray.AVC.Atmos.TrueHD7.1-DiY@HDHome",
		BDInfo:   string(bdi),
	}
	if err := db.Create(meta).Error; err != nil {
		t.Fatalf("create meta: %v", err)
	}
	updates, profile := e.RefreshDerivedColumns(context.Background(), meta, nil)
	if updates == nil || profile == nil {
		t.Fatalf("单点产出空")
	}
	if got := updates["audio_codec"]; got != "DTS-HD MA" {
		t.Errorf("① BDI 真值胜出失败: audio_codec=%v want=DTS-HD MA（本案核心题型）", got)
	}
	if got := updates["audio_channels"]; got != "5.1" {
		t.Errorf("② audio_channels=%v want=5.1", got)
	}
	rt, _ := updates["reassembled_title"].(string)
	want := "I Want Your Sex 2026 1080p Blu-ray AVC DTS-HD MA 5.1 2Audios-DiY@HDHome" // 2Audios=v1.05 多音轨标注（BDI 实测 2 轨）
	if rt != want {
		t.Errorf("③ 重组三合一失败: %q\n  want: %q", rt, want)
	}
}

// E1a 守卫题型：调用方传入旧快照（BDI 未就绪）——DB 已有 BDI——
// 单点必须用最新（重读守卫·输入收敛）。
func TestRefreshDerivedColumns_FreshGuard(t *testing.T) {
	e, db := newDerivedTestExecutor(t)
	// DB 行：BDI 就绪（新值）
	dbMeta := &model.TorrentMetadata{
		InfoHash:   "hash-guard",
		Title:      "Movie.2024.1080p.BluRay.x264-DTS.MA.5.1-GROUP",
		BDInfo:     "QUICK SUMMARY:\nVideo: AVC\nAudio: DTS-HD Master Audio / 5.1\n",
	}
	if err := db.Create(dbMeta).Error; err != nil {
		t.Fatalf("create: %v", err)
	}
	// 调用方旧快照：BDI 空（fetch 慢链形态）
	stale := &model.TorrentMetadata{
		InfoHash: "hash-guard",
		Title:    "Movie.2024.1080p.BluRay.x264-TrueHD.7.1.Atmos-GROUP",
		BDInfo:   "",
	}
	updates, _ := e.RefreshDerivedColumns(context.Background(), stale, nil)
	if updates == nil {
		t.Fatalf("产出空")
	}
	if got := updates["audio_codec"]; got != "DTS-HD MA" {
		t.Errorf("E1a 守卫失败（旧快照应被 DB 最新覆盖）: audio_codec=%v want=DTS-HD MA", got)
	}
}

// 纯标题题型（无 BDI/MI）：标题值直通（三源全无=标题为准）。
func TestRefreshDerivedColumns_TitleOnly(t *testing.T) {
	e, db := newDerivedTestExecutor(t)
	meta := &model.TorrentMetadata{
		InfoHash: "hash-title-only",
		Title:    "Movie.2024.2160p.WEB-DL.H.265.DDP5.1-GROUP",
	}
	if err := db.Create(meta).Error; err != nil {
		t.Fatalf("create: %v", err)
	}
	updates, _ := e.RefreshDerivedColumns(context.Background(), meta, nil)
	if updates == nil {
		t.Fatalf("产出空")
	}
	if got := updates["audio_codec"]; got != "DDP" {
		t.Errorf("标题直通失败: audio_codec=%v want=DDP", got)
	}
	if got := updates["audio_channels"]; got != "5.1" {
		t.Errorf("标题声道: %v want=5.1", got)
	}
}

// 全产出面断言（计算型派生列 16 键齐——级联完整性）。
func TestRefreshDerivedColumns_AllKeysPresent(t *testing.T) {
	e, db := newDerivedTestExecutor(t)
	meta := &model.TorrentMetadata{
		InfoHash: "hash-keys",
		Title:    "Movie.2024.1080p.BluRay.x264.DTS-GROUP",
		BDInfo:   "QUICK SUMMARY:\nVideo: AVC\nAudio: DTS / 5.1\n",
	}
	if err := db.Create(meta).Error; err != nil {
		t.Fatalf("create: %v", err)
	}
	updates, _ := e.RefreshDerivedColumns(context.Background(), meta, nil)
	required := []string{
		"reassembled_title", "reassembled_notes", "category",
		"resolution", "video_codec", "audio_codec", "audio_channels",
		"audio_tech", "audio_tracks", "hdr", "bit_depth", "source_type",
		"specification", "source_platform", "edition_info", "region_code",
	}
	for _, k := range required {
		if _, ok := updates[k]; !ok {
			t.Errorf("级联完整性缺失: 键 %q 不在产出面（§59.653 四形态乙修复判据）", k)
		}
	}
}

var _ = titleparser.V105TitleFormat
