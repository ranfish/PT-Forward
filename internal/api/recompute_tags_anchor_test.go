package api

import (
	"encoding/json"
	"testing"

	"github.com/ranfish/pt-forward/internal/model"
)

// TestRecomputeTagsProductionPath §59.796 V-2033-01 锚（替代原自归一化
// 无效锚）: 直接调 recomputeRow 的生产单点 inferRecomputeTags/
// normalizeTagsForStore——归一化从生产代码删除本锚即红。
// 契约: ①River Wild veto 不产 diy ②全否决落 "[]" 非 "null"
// ③素材全缺 hasMaterial=false ④big_pack>1TB 判据入链。
func TestRecomputeTagsProductionPath(t *testing.T) {
	// ①River Wild 实据形态: MI x265 + 副标题 DIY 文案 → 不产 diy
	m := model.TorrentMetadata{
		Title:     "The River Wild 1994 UHD BluRay 2160p x265 10bit DV HDR mUHD-FRDS",
		Subtitle:  "【狂野之河/惊涛骇浪】DIY官译简繁字幕",
		MediaInfo: "General\nVideo\nFormat : HEVC\nWriting library : x265 - 3.4",
	}
	inferred, hasMaterial := inferRecomputeTags(m, 0)
	if !hasMaterial {
		t.Fatal("有 MI+副标题应 hasMaterial=true")
	}
	for _, tag := range inferred {
		if tag == "diy" {
			t.Error("x265 encode + DIY 副标题文案 → diy 不产出〔§59.788 veto〕")
		}
	}

	// ②全否决场景〔x265+diy-only〕: InferFull nil → 归一后落 "[]"
	vetoed := model.TorrentMetadata{
		Title:     "Movie 2020 1080p BluRay x265",
		Subtitle:  "自DIY原盘压制",
		MediaInfo: "General\nVideo\nFormat : HEVC\nWriting library : x265",
	}
	vetoInferred, vetoMaterial := inferRecomputeTags(vetoed, 0)
	if !vetoMaterial {
		t.Fatal("有副标题+MI 应 hasMaterial=true")
	}
	d, _ := json.Marshal(normalizeTagsForStore(vetoInferred))
	if string(d) != "[]" {
		t.Errorf("归一化后应落 \"[]\"，实际 %q", string(d))
	}
	if vetoInferred == nil {
		if raw, _ := json.Marshal(vetoInferred); string(raw) != "null" {
			t.Errorf("原始 nil 序列化应为 null（契约前提）, got %q", string(raw))
		}
	}

	// ③素材全缺: hasMaterial=false（防御跳过语义）
	empty := model.TorrentMetadata{Title: "Movie 2020"}
	if _, mat := inferRecomputeTags(empty, 0); mat {
		t.Error("MI/Description/Subtitle/BDInfo 全缺应 hasMaterial=false")
	}

	// ④big_pack>1TB: Size 入链（V-2028-01 主路径——重算通道同 fetch）
	big := model.TorrentMetadata{Title: "Big Movie 2020 UHD BluRay 2160p Remux", MediaInfo: "General\nVideo\nFormat : HEVC"}
	tags, _ := inferRecomputeTags(big, 2199023255552) // 2TB
	foundBig := false
	for _, tag := range tags {
		if tag == "big_pack" {
			foundBig = true
		}
	}
	if !foundBig {
		t.Errorf("2TB 行重算应产 big_pack, got %v", tags)
	}
}
