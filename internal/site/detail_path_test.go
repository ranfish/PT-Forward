package site

// §59.851 锚：generic 默认 Detail 路径必须含 {id} 占位符 + 影站单独配置。
import (
	"os"
	"strings"
	"testing"
)

func TestGenericDefaultDetailHasIDPlaceholder(t *testing.T) {
	data, err := os.ReadFile("provider.go")
	if err != nil {
		t.Fatalf("read provider.go: %v", err)
	}
	body := string(data)

	// §59.851: generic 默认路径必须含 {id} 占位符
	// （原 "/details.php" 无占位符 → buildGenericURL 替换无效 → 三个
	// generic 站详情页 URL 缺种子 ID 参数）
	if !strings.Contains(body, `"/details.php?id={id}"`) {
		t.Error("§59.851: generic 默认 Detail 路径应含 {id} 占位符")
	}
}

func TestStarSpaceDetailTemplate(t *testing.T) {
	// 影站 details_url_template 配置为 video_detail.php?tid={id}
	// （影站详情页参数名是 tid 非 id——不能走 generic 默认值）
	data, err := os.ReadFile("supported_sites.json")
	if err != nil {
		t.Fatalf("read supported_sites.json: %v", err)
	}
	body := string(data)
	if !strings.Contains(body, `"details_url_template": "video_detail.php?tid={id}"`) {
		t.Error("§59.851: star-space.net 应配置 details_url_template=video_detail.php?tid={id}")
	}
}
