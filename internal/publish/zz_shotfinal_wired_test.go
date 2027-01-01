package publish

import (
	"os"
	"strings"
	"testing"
)

// §59.859 接线锚：B'' 发布终检——挂载点+顺序/四通道 meta 改写/singleflight/
// 生产装配/source_direct 豁免/凭证链/缓存 update-only——源码字符串锚
// （TestOxipngWired 先例同型）。行为锚由 screenshot_final_check_test.go 覆盖。
func TestShotFinalWired(t *testing.T) {
	// ① 挂载点+顺序：审核门（unreviewed）之后、pubReq 之前
	ub, err := os.ReadFile("executor_upload.go")
	if err != nil {
		t.Fatalf("read executor_upload.go: %v", err)
	}
	u := string(ub)
	if !strings.Contains(u, "e.finalCheckScreenshots(ctx, uc)") {
		t.Error("接线锚: 上传段缺终检调用（§59.859 B''——收口单点）")
	}
	if iReviewed, iFinal := strings.Index(u, `"unreviewed"`), strings.Index(u, "finalCheckScreenshots"); iReviewed < 0 || iFinal < 0 || iReviewed > iFinal {
		t.Error("接线锚: 终检应在审核门之后（§59.859——未审核快闪不付转存成本）")
	}
	if iPub, iFinal := strings.Index(u, "pubReq := &model.PublishRequest{"), strings.Index(u, "finalCheckScreenshots"); iPub >= 0 && iFinal >= 0 && iPub < iFinal {
		t.Error("接线锚: 终检应在 pubReq 构造之前（§59.859——四通道吃改写后 meta）")
	}

	// ② singleflight+生产装配（executor.go）
	eb, err := os.ReadFile("executor.go")
	if err != nil {
		t.Fatalf("read executor.go: %v", err)
	}
	e := string(eb)
	for _, want := range []string{
		"shotCleanMu sync.Map",
		"ex.shotDownload = ex.shotDownloadImage",
		"ex.shotUpload = ex.shotUploadImage",
	} {
		if !strings.Contains(e, want) {
			t.Errorf("接线锚: 缺 %s（§59.859 singleflight/生产装配）", want)
		}
	}

	// ③ 核心语义（screenshot_final_check.go）
	fb, err := os.ReadFile("screenshot_final_check.go")
	if err != nil {
		t.Fatalf("read screenshot_final_check.go: %v", err)
	}
	f := string(fb)
	if !strings.Contains(f, "shotCleanMu.LoadOrStore") {
		t.Error("接线锚: 缺 per-hash singleflight（§59.859——67 站共享一次转存）")
	}
	if !strings.Contains(f, `== "source_direct"`) {
		t.Error("接线锚: 缺 source_direct 豁免门（§59.859 用户定案）")
	}
	if !strings.Contains(f, "uc.meta.Screenshots = raw") {
		t.Error("接线锚: 缺 meta 改写（§59.859——四通道单点）")
	}
	if !strings.Contains(f, "reloadScreenshots") {
		t.Error("接线锚: 缺锁内重读（§59.859——余站采纳首站净列）")
	}
	// 凭证链三件：§59.156 单点代理+§59.704 安全校验+cookie/Referer
	for _, want := range []string{
		"site.ResolveSiteProxy",
		"middleware.ValidateSafeURL",
		`req.Header.Set("Cookie", s.Cookie)`,
		`req.Header.Set("Referer", referer)`,
		"httpclient.NewSiteHTTPClient",
	} {
		if !strings.Contains(f, want) {
			t.Errorf("接线锚: 凭证链缺 %s（§59.859 探针实证设计）", want)
		}
	}
	// 缓存 update-only（防撤销·不建新锚——§59.859 演进一）
	if !strings.Contains(f, "Model(&model.ClusterScreenshotCache{})") {
		t.Error("接线锚: 缺缓存刷新（§59.859 防撤销）")
	}
	if strings.Contains(f, "db.Clauses(clause.OnConflict") {
		t.Error("接线锚: 终检不得 upsert 缓存（§59.859 演进一——update-only 不建新锚）")
	}
}
