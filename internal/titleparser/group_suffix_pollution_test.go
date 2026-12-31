package titleparser

// §59.854 锚：组名段污染矩阵 + tech 前缀保护——v1.05 第 17 槽「音轨数-制作组」
// 最先剥除（组名剥除前移），组名段子串不再污染前 16 槽任何提取。
// 根因案：The.Uprising.2026.COMPLETE.UHD.BLURAY-4KDVS 的组名中嵌 "DV" 被
// reHDRTitleToken 无词边界正则吞成 HDR="DoVi" → reseed 验证门5 HDR 冲突拒
// 站内正确候选（tid=150510）→ 获取链 no match。
import "testing"

func TestGroupSuffixPollutionMatrix(t *testing.T) {
	cases := []struct {
		title  string
		hdr    string
		group  string
		video  string
	}{
		// §59.854 案主：组名中嵌 DV（Uprising 4KDVS 案——修复前 HDR="DoVi"）
		{"The.Uprising.2026.COMPLETE.UHD.BLURAY-4KDVS", "", "4KDVS", ""},
		// 组名 DV 前缀（修复前 HDR="DoVi"）
		{"Movie.2020.1080p.BluRay.x265-DVGroup", "", "DVGroup", "x265"},
		// 媒介槽词表缺口（刀2a 补——修复前 "DV" 残留被 HDR 吞）
		{"Movie.2020.DVDScr.XviD-GRP", "", "GRP", "Xvid"},
		{"Some.2020.BluRay.DVDR-GRP", "", "GRP", ""},
		// 媒介整词先行剥除（既有行为保持）
		{"Movie.2020.DVDRip.XviD-GRP", "", "GRP", "Xvid"},
		// 合法 DoVi 形态保持
		{"Movie.2020.2160p.UHD.BluRay.DoVi.HDR10.HEVC", "DoVi HDR", "", "HEVC"},
		// 无 HDR 词
		{"Movie.2020.1080p.BluRay.x264.DTS-HD.MA", "", "", "x264"},
		// Notre 金标题（22 环境已验证行为——全字段不变回归锚）
		{"Notre.Dame.on.Fire.2022.1080p.HKG.Blu-ray.AVC.DTS-HD.MA.7.1-badboy", "", "badboy", "AVC"},
	}
	for _, c := range cases {
		p := ParseTitleTech(c.title)
		if p.HDR != c.hdr {
			t.Errorf("HDR 污染: %q -> HDR=%q want %q", c.title, p.HDR, c.hdr)
		}
		if p.ReleaseGroup != c.group {
			t.Errorf("组名提取: %q -> Group=%q want %q", c.title, p.ReleaseGroup, c.group)
		}
		if p.VideoCodec != c.video {
			t.Errorf("编码提取: %q -> Video=%q want %q", c.title, p.VideoCodec, c.video)
		}
	}
}

// TestGroupSuffixTechPrefixProtection §59.854 刀1 补丁锚：tech 前缀-组名连写
// （v1.05 编码〔12 槽〕/复合音频尾与组名〔17 槽〕间槽省略直连）禁整段剥除——
// token_registry round-trip 两案（x265-FRDS/DTS-HD MA-FRDS）修复前整段剥丢词。
func TestGroupSuffixTechPrefixProtection(t *testing.T) {
	cases := []struct {
		title string
		video string
		audio string
	}{
		{"Snatch 2000 2160p DoVi HDR TrueHD x265-FRDS", "x265", "TrueHD"},
		{"Carrie 1976 2160p DoVi HDR x265 DTS-HD MA-FRDS", "x265", "DTS-HD MA"},
		{"Old Movie 1990 1080p DD AVC-GRP", "AVC", "DD"},
	}
	for _, c := range cases {
		p := ParseTitleTech(c.title)
		if p.VideoCodec != c.video {
			t.Errorf("编码丢失: %q -> Video=%q want %q", c.title, p.VideoCodec, c.video)
		}
		if p.AudioCodec != c.audio {
			t.Errorf("音频丢失: %q -> Audio=%q want %q", c.title, p.AudioCodec, c.audio)
		}
	}
}
