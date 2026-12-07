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
