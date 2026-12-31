package adapter

// §59.850 锚：在脚下详情页 div 解析。
//   - 用真实页面 HTML 驱动（id=150917 实测页面结构）。
//   - 验证 8 字段提取：Title/Subtitle/Description/IMDbURL/DoubanURL/PosterURL/MediaInfo/Size。
//   - 接线锚：GetTorrentDetail 必须含 details-title-section 门控。
import (
	"os"
	"strings"
	"testing"

	"github.com/ranfish/pt-forward/internal/model"
)

// hdrouteDetailHTML §59.850: 真实页面骨架（id=150917 实测结构精简版）。
const hdrouteDetailHTML = `
<html><head><title>燃烧的巴黎圣母院-HDR-详情页</title></head><body>
<div class="details-title-section">
  <p class="title_chs">【燃烧的巴黎圣母院】</p>
  <p class="title_eng">Notre-Dame brûle 2022 1080p HKG Blu-ray AVC DTS-HD MA 7.1-badboy</p>
</div>
<div class="details-info-middle fl">
  资源大小: 21.963&nbsp;GB (23582182734字节)
</div>
<div class="details-info-section">
  当前做种 / 当前下载: 13 / 0
</div>
<div class="details-description-section">
  ◎译　名 燃烧的巴黎圣母院/Notre-Dame Is Burning
  ◎片　名 Notre-Dame brûle
  ◎年　代 2022
  ◎产　地 法国,意大利
  ◎豆瓣链接　https://movie.douban.com/subject/35101439/
</div>
<img src="https://images.static-bluray.com/movies/covers/335627_front.jpg" alt="poster">
<div class="details-tech-section">
  Video: MPEG-4 AVC Video / 18601 kbps / 1080p / 24 fps / 16:9 / High Profile 4.1<br />
  Audio: French / DTS-HD Master Audio / 7.1 / 48 kHz / 2374 kbps / 16-bit<br />
  Subtitle: Chinese / 20.777 kbps<br />
</div>
<a href="http://www.imdb.com/title/tt12264966">IMDb</a>
</body></html>
`

func TestParseHdrouteDetail(t *testing.T) {
	detail := &model.TorrentDetail{
		// 模拟 <title> 标签已提取的错误值
		Title: "燃烧的巴黎圣母院-HDR-详情页",
	}

	parseHdrouteDetail(hdrouteDetailHTML, detail)

	// Title（覆盖 <title> 标签错误值）
	if !strings.Contains(detail.Title, "Notre-Dame brûle 2022 1080p HKG") {
		t.Errorf("Title: got %q, want contains 'Notre-Dame brûle 2022 1080p HKG'", detail.Title)
	}
	// Subtitle（【中文】提取）
	if detail.Subtitle != "燃烧的巴黎圣母院" {
		t.Errorf("Subtitle: got %q, want '燃烧的巴黎圣母院'", detail.Subtitle)
	}
	// Description（PTGen ◎ 格式）
	if !strings.Contains(detail.Description, "◎译") {
		t.Errorf("Description: got %q, want contains '◎译'", detail.Description)
	}
	// IMDb
	if !strings.Contains(detail.IMDbURL, "tt12264966") {
		t.Errorf("IMDbURL: got %q, want contains 'tt12264966'", detail.IMDbURL)
	}
	// Douban
	if !strings.Contains(detail.DoubanURL, "35101439") {
		t.Errorf("DoubanURL: got %q, want contains '35101439'", detail.DoubanURL)
	}
	// PosterURL（外部图链）
	if !strings.Contains(detail.PosterURL, "static-bluray.com") {
		t.Errorf("PosterURL: got %q, want contains 'static-bluray.com'", detail.PosterURL)
	}
	// MediaInfo（BDInfo 格式）
	if !strings.Contains(detail.MediaInfo, "Video: MPEG-4") {
		t.Errorf("MediaInfo: got %q, want contains 'Video: MPEG-4'", detail.MediaInfo)
	}
	// Size（21.963 GB ≈ 23,582,182,734 bytes）
	if detail.Size < 23000000000 || detail.Size > 24000000000 {
		t.Errorf("Size: got %d, want ~23582182734", detail.Size)
	}
}

// TestParseHdrouteDetailWired 接线锚——GetTorrentDetail 必须含门控。
func TestParseHdrouteDetailWired(t *testing.T) {
	// 读取 adapter_generic.go 源码
	body, err := readFileForTest("adapter_generic.go")
	if err != nil {
		t.Skipf("read source: %v", err)
	}
	if !strings.Contains(body, "parseHdrouteDetail(") {
		t.Error("接线锚: adapter_generic.go 缺 parseHdrouteDetail 调用（§59.850 在脚下 div 解析被删/移位？）")
	}
	if !strings.Contains(body, "details-title-section") {
		t.Error("接线锚: adapter_generic.go 缺 details-title-section 门控（§59.850）")
	}
}

// readFileForTest: 测试辅助（读取同包源文件）。
func readFileForTest(name string) (string, error) {
	b, err := os.ReadFile(name)
	return string(b), err
}
