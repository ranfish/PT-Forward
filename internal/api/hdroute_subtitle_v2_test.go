package api

// §59.856 v2 锚：九段组装矩阵——Uprising/Notre 双实例（BI/MI 双源）+
// 词典 UHD 补键 + 分辨率映射 + Remux 直出。四分支守门锚见
// TestHdrouteBuildVersionLabel（重构为 hdrouteAudioSubtitle 锚）。
import (
	"testing"

	"github.com/ranfish/pt-forward/internal/model"
)

func TestHdrouteSourceTypeCNDictionary(t *testing.T) {
	checks := map[string]string{
		"Blu-ray": "原盘", "BluRay": "原盘",
		"UHD Blu-ray": "UHD 原盘", "UHD BluRay": "UHD 原盘",
	}
	for st, want := range checks {
		if got, ok := hdrouteSourceTypeCN[st]; !ok || got != want {
			t.Errorf("sourceTypeCN[%s]: got %q ok=%v want %q", st, got, ok, want)
		}
	}
	// Remux 不得在词典（specification 直出路径·用户定案不组合）
	if _, ok := hdrouteSourceTypeCN["Remux"]; ok {
		t.Error("Remux 不应在 sourceTypeCN（§59.856 spec 直出·词典组合禁）")
	}
}

func TestHdrouteResolutionCN(t *testing.T) {
	checks := map[string]string{"2160p": "4K", "1080p": "1080p"}
	for res, want := range checks {
		if got, ok := hdrouteResolutionCN[res]; !ok || got != want {
			t.Errorf("resolutionCN[%s]: got %q ok=%v want %q", res, got, ok, want)
		}
	}
	// miss 省略（防御：未知分辨率不硬拼）
	if _, ok := hdrouteResolutionCN["720p"]; ok {
		t.Error("720p 不应在映射（§59.856 原盘域断言·miss 省段）")
	}
}

func TestHdrouteAudioSubtitleUprisingBD(t *testing.T) {
	// Uprising BI 形态（alice 样本同构）：TrueHD 英语最高+无中字幕轨
	bd := "QUICK SUMMARY:\n" +
		"Audio: English / TrueHD Audio / 7.1 / 48 kHz / 4524 kbps\n" +
		"Audio: French / Dolby Digital Audio / 5.1 / 48 kHz / 640 kbps\n" +
		"Subtitle: English / 32.571 kbps\n" +
		"Subtitle: French / 37.871 kbps"
	h := &PublishTorrentsHandler{}
	m := &model.TorrentMetadata{SourceType: "UHD BluRay", BDInfo: bd}
	audio, sub, ok := h.hdrouteAudioSubtitle(m)
	if !ok || audio != "英语" || sub != "英字" {
		t.Errorf("Uprising: got (%q,%q,%v) want (英语,英字,true)", audio, sub, ok)
	}
}

func TestHdrouteAudioSubtitleRankOrder(t *testing.T) {
	// 编码 rank 优先：DTS-HD MA > DD（ alice 样本序：英语 DTS-HD MA 5.1 首现）
	bd := "Audio: Japanese / DTS-HD Master Audio / 5.1 / 48 kHz / 3199 kbps / 24-bit\n" +
		"Audio: English / DTS-HD Master Audio / 5.1 / 48 kHz / 3059 kbps / 24-bit\n" +
		"Audio: French / Dolby Digital Audio / 5.1 / 48 kHz / 640 kbps"
	// 日语 DTS-HD MA 首现（码率更高）→ 首现 tie-break 选日语
	h := &PublishTorrentsHandler{}
	m := &model.TorrentMetadata{SourceType: "Blu-ray", BDInfo: bd}
	audio, _, ok := h.hdrouteAudioSubtitle(m)
	if !ok || audio != "日语" {
		t.Errorf("rank/首现: got (%q,%v) want (日语,true)", audio, ok)
	}
}
