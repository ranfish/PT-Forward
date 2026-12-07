package titleparser

import "testing"

// §59.653 刀1：qualifier 源限定全段——DiY 收录+@ 分隔符三形态锚。
// • DiY@HDHome（本案形态：DiY 前缀 @ 分隔——之前被剥）
// • MNHD-FRDS（既有形态回归：连字符分隔不受影响）
// • @FRDS（成员署名形态：@ 开头无 qualifier 前缀——不受扩集影响）
func TestExtractGroupFullQualifierForms(t *testing.T) {
	cases := []struct {
		name  string
		title string
		group string
		want  string
	}{
		{"DiY@HDHome（本案·@分隔）", "I.Want.Your.Sex.2026.1080p.Blu-ray.AVC.Atmos.TrueHD7.1-DiY@HDHome", "HDHome", "DiY@HDHome"},
		{"MNHD-FRDS（连字符回归）", "Some.Movie.2024.1080p.BluRay.x265-MNHD-FRDS", "FRDS", "MNHD-FRDS"},
		{"@FRDS（署名·不受影响）", "Some.Movie.2024.1080p.BluRay.x265@FRDS", "FRDS", "FRDS"},
		{"mUHD-FRDS（小写忠实）", "Some.Movie.2024.2160p.BluRay.x265-mUHD-FRDS", "FRDS", "mUHD-FRDS"},
		{"无 qualifier（纯组名）", "Some.Movie.2024.1080p.BluRay.x265-FRDS", "FRDS", "FRDS"},
	}
	for _, tc := range cases {
		got := extractGroupFull(tc.title, tc.group)
		if got != tc.want {
			t.Errorf("%s: got=%q want=%q", tc.name, got, tc.want)
		}
	}
}

// §59.653 追记三：精简版 BDI 兜底锚——AUDIO 表段（列式）解析。
// 完整版（QUICK SUMMARY 行式）+ 精简版（表段列式）双形态。
func TestExtractBDInfoTableFallback(t *testing.T) {
	full := "QUICK SUMMARY:\n\nDisc Title: X\nVideo: MPEG-4 AVC Video / 25009 kbps / 1080p\nAudio: English / DTS-HD Master Audio / 5.1 / 48 kHz / 3417 kbps\nAudio: Spanish / DTS-HD Master Audio / 5.1 / 48 kHz / 3727 kbps\n"
	mi := ExtractBDInfo(full)
	if mi.AudioCodec != "DTS-HD MA" || mi.AudioChannels != "5.1" {
		t.Errorf("完整版回归失败: codec=%q channels=%q", mi.AudioCodec, mi.AudioChannels)
	}

	compact := "DISC INFO:\n\nDisc Title: X\n\nAUDIO:\n\nCodec Language Bitrate Description\n----- ------- ------- -----------\nDTS-HD Master Audio English 3417 kbps 5.1 / 48 kHz / 24-bit\nDTS-HD Master Audio Spanish 3727 kbps 5.1 / 48 kHz / 24-bit\n\nSUBTITLES:\n"
	mi2 := ExtractBDInfo(compact)
	if mi2.AudioCodec != "DTS-HD MA" || mi2.AudioChannels != "5.1" {
		t.Errorf("精简版兜底失败: codec=%q channels=%q（§59.653 追记三·重获虚标案）", mi2.AudioCodec, mi2.AudioChannels)
	}
	if mi2.AudioTracks != 2 {
		t.Errorf("精简版轨数: %d want=2", mi2.AudioTracks)
	}
}

// §59.653 追记三补：分流锚扩展（ExtractMediaInfo 的精简版 BDI 判定——
// DISC INFO+AUDIO 双锚）——BuildTechProfile 三源合并的正确分派。
func TestExtractMediaInfoCompactBDIRouting(t *testing.T) {
	// 精简版 BDI（无 QUICK SUMMARY——源站详情转述形态）
	compact := "DISC INFO:\n\nDisc Title: X\n\nAUDIO:\n\nDTS-HD Master Audio English 3417 kbps 5.1 / 48 kHz\n"
	mi := ExtractMediaInfo(compact)
	if mi.AudioCodec != "DTS-HD MA" {
		t.Errorf("精简版分流失败: codec=%q（应走 ExtractBDInfo 表段兜底）", mi.AudioCodec)
	}
	// MI 格式回归（不误分流）
	miText := "General\nFormat: Matroska\n\nAudio\nFormat: TrueHD\nChannels: 8"
	mi2 := ExtractMediaInfo(miText)
	if mi2.ContainerFormat != "Matroska" {
		t.Errorf("MI 格式误分流: container=%q（应走 MI 解析）", mi2.ContainerFormat)
	}
}
