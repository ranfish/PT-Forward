package util

import "testing"

func TestExtractGroupName(t *testing.T) {
	tests := []struct {
		title string
		want  string
	}{
		// "-" 分隔符
		{"Title.2024-CMRG", "CMRG"},
		{"Movie.2024-CMRG.mkv", "CMRG"},
		// "-" 分隔符 + @
		{"Movie-hyb9373@CMCT", "CMCT"},
		// ￡ 分隔符 + 尾部中文
		{"乾隆王朝.2002.40集全￡CMCT小鱼", "CMCT"},
		{"2001太空漫游.4K修复版.1968.中英字幕￡CMCT旧梦", "CMCT"},
		// 年份范围 + ￡："-" 分支提取出含 CJK/点的无效组名 → fall through ￡
		{"超级工程Ⅰ.Ⅱ合集.2012-2016.国语中字￡CMCT梦幻", "CMCT"},
		{"皮克斯短片合集.1984-2012.中英字幕￡CMCT呆呆", "CMCT"},
		// NOGROUP 等忽略
		{"Movie.2024-NOGROUP", ""},
		{"Movie.2024-N/A", ""},
		// 无分隔符
		{"随机标题", ""},
	}
	for _, tt := range tests {
		t.Run(tt.title, func(t *testing.T) {
			got := ExtractGroupName(tt.title)
			if got != tt.want {
				t.Errorf("ExtractGroupName(%q) = %q, want %q", tt.title, got, tt.want)
			}
		})
	}
}

// §59.64: 尾部促销标记（克隆站把促销状态渲染进种子标题，NBSP 分隔）不阻断组名提取。
func TestExtractGroupName_PromoSuffix(t *testing.T) {
	cases := []struct{ in, want string }{
		// NBSP + 促销标记（243 The.Boys 实锤形态）
		{"The Boys S03 2022 1080p WEBRip DDP5.1 x265 10bit-Yumi@FRDS\u00a0\u00a0\u00a0 [2X 50%]", "FRDS"},
		// 多枚连贴
		{"Show.2024.1080p-CMRG [Free] [2X 50%]", "CMRG"},
		// 普通空格 + 单标记
		{"Movie.2023.2160p-BHD [Free]", "BHD"},
		// 干净标题不受影响（既有行为回归锚）
		{"The Boys S04 2024 1080p WEBRip DDP5.1 x265 10bit-Yumi@FRDS", "FRDS"},
		{"Title.2024-CMRG", "CMRG"},
	}
	for _, c := range cases {
		if got := ExtractGroupName(c.in); got != c.want {
			t.Errorf("ExtractGroupName(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

// TestExtractGroupNameSpecialTokens §59.843 锚: 特例 token 整体识别——
// YTS.MX（带点）/VCB-Studio（内部连字符）常规通道提取 miss 的形态激活；
// 前置分隔符锚定防误命中；常规组名通道不受影响。
func TestExtractGroupNameSpecialTokens(t *testing.T) {
	cases := []struct {
		name  string
		title string
		want  string
	}{
		{"YTS.MX 尾部提取", "Movie 2024 1080p WEB-DL x264-YTS.MX", "YTS.MX"},
		{"VCB-Studio 尾部提取", "Anime 2024 1080p BDRip x264-VCB-Studio", "VCB-Studio"},
		{"VCB-Studio 带扩展名", "Anime-VCB-Studio.mkv", "VCB-Studio"},
		{"大小写不敏感", "Movie 2024 x264-yts.mx", "yts.mx"},
		{"误命中防护：前置无分隔符", "Movie 2024 x264-XXYTS.MX", ""},
		{"非尾部形态走现状 dash 通道", "Show MyVCB-Studio 2024", "Studio 2024"},
		{"常规 dash 通道不受影响", "Movie 2024 1080p BluRay x264-CMCTV", "CMCTV"},
		{"词表层映射组不受影响", "Show S01 1080p BluRay DTS-HD-HDCTV", "HDCTV"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := ExtractGroupName(c.title); got != c.want {
				t.Errorf("ExtractGroupName(%q)=%q want %q", c.title, got, c.want)
			}
		})
	}
}
