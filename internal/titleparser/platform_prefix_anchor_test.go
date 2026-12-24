package titleparser

import "testing"

// TestPlatformPrefixInLockedMain §59.786 锚：年份锚锁定段的前缀平台词
// 剥离〔249 CCTV6 案〕——原缺陷：年份存在时锁定段含前缀平台词→
// :102 提取面〔剩余 title〕无该词→漏进 MainTitle。矩阵：有年份修复/
// 无年份保持/纯剧名不扰/NF 前缀连带。
func TestPlatformPrefixInLockedMain(t *testing.T) {
	cases := []struct {
		name     string
		platform string
		main     string
	}{
		// 249 实测形态〔修复目标〕
		{"CCTV6 Old Boys The Way of the Dragon 2014 1080p HDTV H264 AAC-CMCTV", "CCTV", "Old Boys The Way of the Dragon"},
		{"CCTV6.Dee.Renjie.Thunder.Fire.Xuanlong.2023.1080p.HDTV.H264.AAC-CMCTV", "CCTV", "Dee Renjie Thunder Fire Xuanlong"},
		{"CCTV Old Boys 2014 1080p HDTV H264 AAC-CMCTV", "CCTV", "Old Boys"},
		// NF 前缀+年份〔webCtx 路径连带〕
		{"NF Old Boys 2014 1080p WEB-DL H264 AAC-CMCTV", "NF", "Old Boys"},
		// 无锚形态〔title 完整——:102 前置提取——本刀不动〕
		{"CCTV6 Old Boys 1080p HDTV H264 AAC-CMCTV", "CCTV", "Old Boys"},
		// 纯剧名〔词表不命中——零影响〕
		{"Old Boys The Way of the Dragon 2014 1080p HDTV H264 AAC-CMCTV", "", "Old Boys The Way of the Dragon"},
	}
	for _, c := range cases {
		tc := ParseTitle(c.name)
		if tc.SourcePlatform != c.platform {
			t.Errorf("%q Platform=%q 期望 %q", c.name, tc.SourcePlatform, c.platform)
		}
		if tc.MainTitle != c.main {
			t.Errorf("%q MainTitle=%q 期望 %q", c.name, tc.MainTitle, c.main)
		}
	}
}
