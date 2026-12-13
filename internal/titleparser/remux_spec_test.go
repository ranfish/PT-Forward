package titleparser

import "testing"

// §59.34: 片源写法忠实原文（v1.05 qingwapt.md:114-118）
//   - 原盘类写法带连字符：Blu-ray / UHD Blu-ray / 3D Blu-ray
//   - 压制类写法无连字符：BluRay / UHD BluRay / 3D BluRay
//   - Encode 规格为空，由片源写法/编码族区分（IsEncode）
func TestVerifyRemux(t *testing.T) {
	cases := []struct{ title, wantSrc, wantSpec, wantRelVer string }{
		{"Movie 2160p UHD BluRay Remux DTS GRP", "UHD BluRay", "Remux", ""},
		{"Movie 1080p BluRay Remux GRP", "BluRay", "Remux", ""},
		{"Movie 1080p WEB-DL x264 GRP", "WEB", "WEB-DL", ""}, // §59.226 附六: ST 扩展
		{"Movie 1080p BluRay x264 PROPER GRP", "BluRay", "", "PROPER"},
		{"Movie 1080p BluRay x264 REPACK GRP", "BluRay", "", "REPACK"},
		{"Movie 2160p UHD BluRay x265 GRP", "UHD BluRay", "", ""},
		// 原盘写法（带连字符/点分隔）
		{"Movie 2160p UHD Blu-ray AVC GRP", "UHD Blu-ray", "", ""},
		{"Movie 1080p Blu-ray AVC GRP", "Blu-ray", "", ""},
		{"Movie 2160p UHD.Blu-ray AVC GRP", "UHD Blu-ray", "", ""},
		// 用户案例：Encode 资源（压制写法 + 压制编码族）
		{"Stand by Me 1986 UHD BluRay 2160p x265 DV HDR TrueHD7.1 Atmos mUHD-FRDS", "UHD BluRay", "", ""},
	}
	for _, c := range cases {
		p := ParseTitleTech(c.title)
		if p.SourceType != c.wantSrc || p.Specification != c.wantSpec {
			t.Errorf("%q: src=%q spec=%q, want (%q,%q)", c.title, p.SourceType, p.Specification, c.wantSrc, c.wantSpec)
		}
		if p.ReleaseVersion != c.wantRelVer {
			t.Errorf("%q: relVer=%q want %q", c.title, p.ReleaseVersion, c.wantRelVer)
		}
	}
}

// §59.34: Encode 判定（v1.05：Encode 规格为空，由片源写法/编码族区分）
func TestIsEncode(t *testing.T) {
	cases := []struct {
		title string
		want  bool
	}{
		// Encode：压制写法片源 或 压制编码族
		{"Stand by Me 1986 UHD BluRay 2160p x265 DV HDR TrueHD7.1 Atmos mUHD-FRDS", true},
		{"Movie 1080p BluRay x264 DD5.1 GRP", true},
		{"Movie 2160p UHD BluRay x265 GRP", true},
		// 原盘：片源带连字符
		{"Movie 2160p UHD Blu-ray HEVC TrueHD GRP", false},
		{"Movie 1080p Blu-ray AVC DTS GRP", false},
		// Remux：规格排除
		{"Movie 2160p UHD BluRay Remux HEVC GRP", false},
		// WEB/HDTV：规格排除
		{"Movie 1080p WEB-DL x264 DDP5.1 GRP", false},
		{"Movie 1080p HDTV x264 GRP", false},
		// §59.319 附三十二修订（§59.34 边界条款废止）：x264/x265/Xvid
		// 是 CLI 编码器标记，真原盘恒无——压制写法覆盖连字符片源
		{"Movie 1080p Blu-ray x264 GRP", true},
	}
	for _, c := range cases {
		p := ParseTitleTech(c.title)
		if got := IsEncode(p); got != c.want {
			t.Errorf("%q: IsEncode=%v want %v (src=%q spec=%q codec=%q)", c.title, got, c.want, p.SourceType, p.Specification, p.VideoCodec)
		}
	}
}

// §59.694（HDH 案）：MI 原生分支合取标题自报——四锚。
// 案源：242→瓷器 HDH 四颗〔Matroska+纯封装器+Video 无 WL+标题 x265〕
// 被 :188 原生分支短路——错投 Blu-ray〔站方评论「媒介选择错误」〕。
func TestIsEncode_MITitleReencodeArbitration(t *testing.T) {
	// HDH 形态 MI：Matroska+General 仅封装器〔libmatroska 词表正确排除〕
	// +Video 段无 Writing library+4.17Mbps 压制码率
	mkvMI := "General\nFormat           : Matroska\nWriting library  : libebml v1.4.5 + libmatroska v1.7.1\n\nVideo\nFormat           : HEVC\nFormat profile   : Main 10@L4@High\nWidth            : 1920 pixels\nHeight           : 804 pixels\nBit rate         : 4 173 kb/s\n"

	// ① HDH 形态：MI 无工具痕+标题 x265 自报 → true（修复前 :188 短路→false）
	tp := BuildTechProfile("Ghost in the Cell 2026 1080p Blu-ray Atmos TrueHD7.1 x265-HDH", mkvMI, "", "", "", "")
	if !IsEncode(tp) {
		t.Error("§59.694: HDH 形态〔MI 无工具痕+标题 x265 自报〕应判 Encode——:188 原生分支短路回归")
	}
	// 仲裁层验证：标题 x265 → SourceType 降格连写
	if tp.SourceType != "BluRay" {
		t.Errorf("§59.694: 仲裁层应降格连写〔标题 x265〕·got %q", tp.SourceType)
	}

	// ② Remux 保护〔piggo 57292 镜像〕：Remux spec+标题 x265 → false〔:194 先拦〕
	tp2 := BuildTechProfile("Movie 1080p BluRay Remux x265-GRP", mkvMI, "", "", "", "")
	if IsEncode(tp2) {
		t.Error("§59.694: Remux spec 应受 :194 排除保护——标题标记不得越权覆盖显式 Remux 声明")
	}

	// ③ 真原生保护：无标题标记+MI 无工具痕 → false〔进原生分支·合取不误伤〕
	origMI := "General\nFormat           : Matroska\n\nVideo\nFormat           : HEVC\nWidth            : 1920 pixels\n"
	tp3 := BuildTechProfile("Movie 2026 1080p Blu-ray HEVC TrueHD-GRP", origMI, "", "", "", "")
	if IsEncode(tp3) {
		t.Error("§59.694: 真原生〔无标题标记+MI 无工具痕〕应判原生——合取条件误伤")
	}

	// ④ WEB-DL 保护〔§59.626 十二颗形态〕：WEB-DL spec+标题编码器词 → false
	tp4 := BuildTechProfile("Show 2024 1080p WEB-DL H.264-GRP", mkvMI, "", "", "", "")
	if IsEncode(tp4) {
		t.Error("§59.694: WEB-DL spec 应受 :194 排除保护〔§59.626 WEB-DL 标注语境让位〕")
	}
}
