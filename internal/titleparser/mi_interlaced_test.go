package titleparser

// §59.820 锚：MI Scan type 隔行判据——Height 1080 + Interlaced → 1080i。
// 242 实证：CWJDTV Guerrillas/Bell.Sound 1080i HDTV AVC 族。

import (
	"testing"
)

// 锚①：1080p + Scan type Interlaced → 1080i（242 真实形态）
func TestMIInterlaced_1080i(t *testing.T) {
	mi := `General
Format                                   : MPEG-TS

Video
Format                                   : AVC
Width                                    : 1920 pixels
Height                                   : 1080 pixels
Scan type                                : Interlaced
Scan type, store method                  : Separated fields
Scan order                               : Top Field First
Frame rate                               : 25.000 FPS`

	tech := ExtractMediaInfo(mi)
	if tech.Resolution != "1080i" {
		t.Errorf("Resolution = %q, want 1080i (Interlaced)", tech.Resolution)
	}
}

// 锚②：1080p + Scan type Progressive → 1080p（正常形态）
func TestMIInterlaced_Progressive(t *testing.T) {
	mi := `General
Format                                   : Matroska

Video
Format                                   : AVC
Width                                    : 1920 pixels
Height                                   : 1080 pixels
Scan type                                : Progressive
Frame rate                               : 23.976 FPS`

	tech := ExtractMediaInfo(mi)
	if tech.Resolution != "1080p" {
		t.Errorf("Resolution = %q, want 1080p (Progressive)", tech.Resolution)
	}
}

// 锚③：Scan type 缺失 → 1080p（默认 progressive）
func TestMIInterlaced_NoScanType(t *testing.T) {
	mi := `General
Format                                   : Matroska

Video
Format                                   : AVC
Width                                    : 1920 pixels
Height                                   : 1080 pixels
Frame rate                               : 23.976 FPS`

	tech := ExtractMediaInfo(mi)
	if tech.Resolution != "1080p" {
		t.Errorf("Resolution = %q, want 1080p (no scan type = progressive default)", tech.Resolution)
	}
}

// 锚④：isInterlacedScan 单元矩阵
func TestIsInterlacedScan(t *testing.T) {
	cases := []struct {
		in   string
		want bool
	}{
		{"Interlaced", true},
		{"interlaced", true},
		{"INTERLACED", true},
		{"Progressive", false},
		{"", false},
		{"Mixed", false},
	}
	for _, c := range cases {
		if got := isInterlacedScan(c.in); got != c.want {
			t.Errorf("isInterlacedScan(%q) = %v, want %v", c.in, got, c.want)
		}
	}
}

// 锚⑤：MergeMediaInfoInto MI 1080i 覆盖标题 1080i（一致性——MI 值与标题值相同）
func TestMIInterlaced_MergeKeepsTitle(t *testing.T) {
	mi := `Video
Format                                   : AVC
Width                                    : 1920 pixels
Height                                   : 1080 pixels
Scan type                                : Interlaced`

	title := "Guerrillas on the Plain 1955 1080i HDTV AVC DD5.1-QHstudIo"
	profile := ParseTitleTech(title)
	if profile.Resolution != "1080i" {
		t.Fatalf("title parser should extract 1080i, got %q", profile.Resolution)
	}

	miTech := ExtractMediaInfo(mi)
	MergeMediaInfoInto(&profile, &miTech)
	if profile.Resolution != "1080i" {
		t.Errorf("merged Resolution = %q, want 1080i (both title and MI say 1080i)", profile.Resolution)
	}
}

// 锚⑥：4K + Interlaced → 仍为 2160p（隔行修正仅限 1080p）
func TestMIInterlaced_4KNotAffected(t *testing.T) {
	mi := `Video
Format                                   : AVC
Width                                    : 3840 pixels
Height                                   : 2160 pixels
Scan type                                : Interlaced`

	tech := ExtractMediaInfo(mi)
	if tech.Resolution != "2160p" {
		t.Errorf("Resolution = %q, want 2160p (4K interlaced stays 2160p)", tech.Resolution)
	}
}
