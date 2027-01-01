package publish

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/ranfish/pt-forward/internal/model"
	"go.uber.org/zap"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

// §59.859 B'': 截图终检行为锚——快路径 no-op/黑名单剔/凭证转存替换+写回
// 三件/转存失败拦发/空输入 no-op/source_direct 豁免/锁内重读采纳/域反查四态。

func newFinalCheckExec(t *testing.T) (*PublishExecutor, *gorm.DB) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.AutoMigrate(&model.TorrentMetadata{}, &model.Site{}, &model.ClusterScreenshotCache{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	pipe := NewPipeline(db, zap.NewNop(), nil)
	return NewPublishExecutor(pipe), db
}

func fcSeedMeta(t *testing.T, db *gorm.DB, hash, siteName, shots string) *model.TorrentMetadata {
	t.Helper()
	meta := &model.TorrentMetadata{InfoHash: hash, SiteName: siteName, Screenshots: shots, Title: "FC-Test"}
	if err := db.Create(meta).Error; err != nil {
		t.Fatalf("seed meta: %v", err)
	}
	return meta
}

func fcUC(meta *model.TorrentMetadata, rv *ResourceView) *executeUploadContext {
	return &executeUploadContext{
		in:   ExecuteInput{InfoHash: meta.InfoHash, TargetSite: "测试站"},
		meta: meta,
		rv:   rv,
	}
}

func TestFinalCheckAllTrustedNoOp(t *testing.T) {
	ex, db := newFinalCheckExec(t)
	shots := `["https://img3.pixhost.to/images/1/a.jpg","https://img3.pixhost.to/images/1/b.jpg"]`
	meta := fcSeedMeta(t, db, "fc1a00000000000000000000000000000000", "天空", shots)
	ex.shotDownload = func(context.Context, string, *model.Site) ([]byte, string, error) {
		return nil, "", errors.New("全可信快路径不应触发下载")
	}
	msg, blocked := ex.finalCheckScreenshots(context.Background(), fcUC(meta, nil))
	if blocked || msg != "" {
		t.Fatalf("全可信应 no-op，实际 (%q,%v)", msg, blocked)
	}
	if meta.Screenshots != shots {
		t.Error("全可信不得改写列")
	}
}

func TestFinalCheckEmptyNoOp(t *testing.T) {
	ex, db := newFinalCheckExec(t)
	meta := fcSeedMeta(t, db, "fc1b00000000000000000000000000000000", "天空", "[]")
	msg, blocked := ex.finalCheckScreenshots(context.Background(), fcUC(meta, nil))
	if blocked || msg != "" {
		t.Fatalf("空列应 no-op（音乐等——无输入无动作），实际 (%q,%v)", msg, blocked)
	}
}

func TestFinalCheckTemplateDropAndRehost(t *testing.T) {
	ex, db := newFinalCheckExec(t)
	if err := db.Create(&model.Site{Name: "天空", Domain: "hdsky.me", BaseURL: "https://hdsky.me/", Framework: "nexusphp", Cookie: "c=1"}).Error; err != nil {
		t.Fatalf("seed site: %v", err)
	}
	// 1 模板 + 1 hdsky 真图（转存替换）+ 2 pixhost（保留）→ final 3 ≥ Min 不拦
	shots := `["https://img.hdsky.me/images/2022/05/27/j60gH.png","https://img.hdsky.me/images/2026/12/31/real1.jpg","https://img3.pixhost.to/images/1/keep1.jpg","https://img3.pixhost.to/images/1/keep2.jpg"]`
	meta := fcSeedMeta(t, db, "fc1c00000000000000000000000000000000", "天空", shots)
	rv := &ResourceView{ClientUID: 1, SavePath: "/PT/qb", Name: "FC-Test", Hashes: []string{meta.InfoHash}}
	if err := db.Create(&model.ClusterScreenshotCache{ClientUID: 1, SavePath: "/PT/qb", Name: "FC-Test", Screenshots: `["stale"]`, UpdatedAt: time.Now()}).Error; err != nil {
		t.Fatalf("seed cache: %v", err)
	}
	var gotSite *model.Site
	ex.shotDownload = func(ctx context.Context, rawURL string, s *model.Site) ([]byte, string, error) {
		gotSite = s
		if s == nil || s.Domain != "hdsky.me" {
			return nil, "", errors.New("域反查未命中 hdsky.me")
		}
		if strings.Contains(rawURL, "2022/05/27") {
			return nil, "", errors.New("模板图不应进入转存")
		}
		return []byte("imgdata"), "real1.jpg", nil
	}
	ex.shotUpload = func(ctx context.Context, data []byte, filename string) (string, error) {
		if string(data) != "imgdata" || filename != "real1.jpg" {
			return "", errors.New("字节/文件名透传失败")
		}
		return "https://img3.pixhost.to/images/8313/new.jpg", nil
	}
	msg, blocked := ex.finalCheckScreenshots(context.Background(), fcUC(meta, rv))
	if blocked || msg != "" {
		t.Fatalf("清洗后 3 张不应拦发，实际 (%q,%v)", msg, blocked)
	}
	if gotSite == nil || gotSite.Domain != "hdsky.me" {
		t.Error("凭证反查应命中 hdsky.me site 行")
	}
	if strings.Contains(meta.Screenshots, "j60gH") {
		t.Error("模板图未剔除")
	}
	if !strings.Contains(meta.Screenshots, "8313/new.jpg") {
		t.Error("转存链未替换为 pixhost 新链")
	}
	for _, keep := range []string{"keep1.jpg", "keep2.jpg"} {
		if !strings.Contains(meta.Screenshots, keep) {
			t.Errorf("可信图 %s 未保留", keep)
		}
	}
	// DB 列写回
	var row model.TorrentMetadata
	if err := db.Where("info_hash = ?", meta.InfoHash).First(&row).Error; err != nil {
		t.Fatalf("reload: %v", err)
	}
	if row.Screenshots != meta.Screenshots {
		t.Errorf("列未写回: %s", row.Screenshots)
	}
	// 缓存 update-only：旧行被刷新·不新建
	var cnt int64
	db.Model(&model.ClusterScreenshotCache{}).Where("client_uid = ?", 1).Count(&cnt)
	if cnt != 1 {
		t.Errorf("缓存应保持 1 行（update-only 不建新锚），实际 %d", cnt)
	}
	var cacheRow model.ClusterScreenshotCache
	db.Where("client_uid = ?", 1).First(&cacheRow)
	if cacheRow.Screenshots != meta.Screenshots {
		t.Error("缓存锚未刷新（防撤销）")
	}
}

func TestFinalCheckRehostFailBlock(t *testing.T) {
	ex, db := newFinalCheckExec(t)
	shots := `["https://img.hdsky.me/1.jpg","https://img.hdsky.me/2.jpg","https://img.hdsky.me/3.jpg","https://img.hdsky.me/4.jpg"]`
	meta := fcSeedMeta(t, db, "fc1d00000000000000000000000000000000", "天空", shots)
	ex.shotDownload = func(context.Context, string, *model.Site) ([]byte, string, error) {
		return nil, "", errors.New("download status 403")
	}
	ex.shotUpload = func(context.Context, []byte, string) (string, error) {
		return "", errors.New("下载失败不应触发上传")
	}
	msg, blocked := ex.finalCheckScreenshots(context.Background(), fcUC(meta, nil))
	if !blocked {
		t.Fatal("全灭+剔除后 0<3 应拦发")
	}
	if !strings.Contains(msg, "截图不足") || !strings.Contains(msg, "转存失败 4") {
		t.Errorf("拦发文案应含「截图不足/转存失败 4」: %s", msg)
	}
}

func TestFinalCheckSourceDirectExemption(t *testing.T) {
	ex, db := newFinalCheckExec(t)
	ex.pipe.imageHostStrategy = "source_direct"
	// 3 真图源链（豁免保留）+ 1 模板（黑名单不豁免）→ final 3 ≥ Min 不拦
	shots := `["https://img.hdsky.me/real1.jpg","https://img.hdsky.me/real2.jpg","https://img.hdsky.me/real3.jpg","https://img.hdsky.me/images/2022/05/27/j60gH.png"]`
	meta := fcSeedMeta(t, db, "fc1e00000000000000000000000000000000", "天空", shots)
	dlCalls := 0
	ex.shotDownload = func(context.Context, string, *model.Site) ([]byte, string, error) {
		dlCalls++
		return nil, "", errors.New("source_direct 豁免不应凭证下载")
	}
	msg, blocked := ex.finalCheckScreenshots(context.Background(), fcUC(meta, nil))
	if blocked || msg != "" {
		t.Fatalf("豁免清洗后 3 张不应拦发，实际 (%q,%v)", msg, blocked)
	}
	if dlCalls != 0 {
		t.Error("source_direct 应跳过凭证转存（显式策略尊重）")
	}
	if !strings.Contains(meta.Screenshots, "real1.jpg") {
		t.Error("非可信源链应保留（豁免语义）")
	}
	if strings.Contains(meta.Screenshots, "j60gH") {
		t.Error("黑名单剔除不豁免（模板图非种子截图）")
	}
}

func TestFinalCheckLockRereadAdopt(t *testing.T) {
	ex, db := newFinalCheckExec(t)
	// 内存态=源图（旧）；DB 列已被「首站」写回净列
	shots := `["https://img.hdsky.me/stale.jpg"]`
	meta := fcSeedMeta(t, db, "fc1f00000000000000000000000000000000", "天空", shots)
	clean := `["https://img3.pixhost.to/images/1/clean.jpg"]`
	if err := db.Model(&model.TorrentMetadata{}).Where("info_hash = ?", meta.InfoHash).Update("screenshots", clean).Error; err != nil {
		t.Fatalf("preset clean: %v", err)
	}
	dlCalls := 0
	ex.shotDownload = func(context.Context, string, *model.Site) ([]byte, string, error) {
		dlCalls++
		return nil, "", errors.New("锁内重读采纳后不应下载")
	}
	msg, blocked := ex.finalCheckScreenshots(context.Background(), fcUC(meta, nil))
	if blocked || msg != "" {
		t.Fatalf("净列采纳应放行，实际 (%q,%v)", msg, blocked)
	}
	if meta.Screenshots != clean {
		t.Errorf("锁内重读应采纳净列（WriteBrief 全站共享），实际 %s", meta.Screenshots)
	}
	if dlCalls != 0 {
		t.Error("余站不应重复转存")
	}
}

func TestMatchSiteByImageURL(t *testing.T) {
	sites := []model.Site{
		{Name: "天空", Domain: "hdsky.me", BaseURL: "https://hdsky.me/"},
		{Name: "猫", Domain: "ptnp.com", BaseURL: "https://ptnp.com/"},
	}
	if s := matchSiteByImageURL(sites, "https://img.hdsky.me/images/2026/1.jpg"); s == nil || s.Domain != "hdsky.me" {
		t.Error("子域后缀匹配应命中 hdsky.me")
	}
	if s := matchSiteByImageURL(sites, "https://hdsky.me/a.jpg"); s == nil || s.Domain != "hdsky.me" {
		t.Error("精确域匹配应命中")
	}
	if s := matchSiteByImageURL(sites, "https://IMG.hdsky.ME/a.jpg"); s == nil {
		t.Error("大小写不敏感应命中")
	}
	// BaseURL host 形态（Domain 空）
	baseOnly := []model.Site{{Name: "X", BaseURL: "https://cdn.example.org/"}}
	if s := matchSiteByImageURL(baseOnly, "https://img.cdn.example.org/x.jpg"); s == nil {
		t.Error("BaseURL host 后缀应命中")
	}
	if s := matchSiteByImageURL(sites, "https://img.unknown.io/x.jpg"); s != nil {
		t.Error("miss 应返回 nil（无凭证——自引用 Referer 直连）")
	}
}
