package site

import "testing"

// §59.692 锚：维度二定向数据〔瓷器迁移+A 类 4 站〕。
func TestBannedGroups_V2Data(t *testing.T) {
	// 瓷器迁移终态
	hd := BannedGroupsForSite("hdwing.org")
	if hd == nil {
		t.Fatal("瓷器 banned_groups 缺失")
	}
	if !hd.Match("HDArea") || !hd.Match("EPiC") {
		t.Error("瓷器应含 HDArea/EPiC〔维度二定向〕")
	}
	// 已迁入 109 的组不再在瓷器 banned_groups
	for _, g := range []string{"SeeHD", "RARBG", "FGT", "Mp4Ba", "NSBC", "Xiaomi", "BitsTV", "HQC", "WEBHD"} {
		if hd.Match(g) {
			t.Errorf("瓷器不应再含 %q〔已入 109 全局〕", g)
		}
	}
	// 前缀族保留
	if !hd.Match("CHDBits") || !hd.Match("HyperayX") {
		t.Error("瓷器前缀族 CHD/Hyperay 应保留")
	}

	// A 类 4 站
	ss := BannedGroupsForSite("springsunday.net")
	if ss == nil || !ss.Match("13City") || !ss.Match("GodDramas") || !ss.Match("FRDS") {
		t.Error("不可说应含 13City/GodDramas/FRDS")
	}
	pt := BannedGroupsForSite("ptlgs.org")
	if pt == nil || !pt.Match("GodDramas") || pt.Match("FRDS") {
		t.Error("劳改所应含 GodDramas〔不含 FRDS——用户实测推翻〕")
	}
	ob := BannedGroupsForSite("ourbits.club")
	if ob == nil || !ob.Match("FRDS") {
		t.Error("我堡应含 FRDS")
	}
	gp := BannedGroupsForSite("greatposterwall.com")
	if gp == nil || !gp.Match("BMDru") {
		t.Error("海豹应含 BMDru")
	}
	// 站中文名回查〔消费方实际传的是站名/域名——测试中文名也能命中〕
	if BannedGroupsForSite("不可说") == nil {
		t.Error("站中文名「不可说」应能回查〔辅种 siteInfo.Name 形态〕")
	}
}
