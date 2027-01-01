package api

// §59.857 锚：预览描述槽位直读——MediaInfoText 必须直读 media_info 列
// （原盘 D8 清空恒空·BDInfoText 独占单段），禁用 miForProfileText（P2 tech
// 源语义——「BDInfo 优先」为 BuildTechProfile 计算设计，误用展示槽致原盘
// 双 BI 段：「MediaInfo」标题+BI/「BDInfo」标题+BI）。
import (
	"os"
	"strings"
	"testing"
)

func TestPreviewDescMediaSlotDirect(t *testing.T) {
	data, err := os.ReadFile("publish_torrents_handler_seed_detail.go")
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	body := string(data)

	// ① descData 的 MediaInfoText 直读列（修复接线）
	if !strings.Contains(body, "MediaInfoText: updated.MediaInfo,") {
		t.Error("接线锚: descData MediaInfoText 应直读 updated.MediaInfo（§59.857 修复被回滚？）")
	}
	// ② 展示槽禁用 miForProfileText（P2 tech 语义错位——防回涨）
	if strings.Contains(body, "MediaInfoText: miForProfileText(") {
		t.Error("接线锚: MediaInfoText 不得走 miForProfileText（§59.857 展示槽误用回涨）")
	}
	// ③ miForProfileText 本体保留（BuildTechProfile 的 tech 计算用途不动）
	if !strings.Contains(body, "func miForProfileText") {
		t.Error("接线锚: miForProfileText 本体应保留（tech 计算用途·§59.319 P2）")
	}
}
