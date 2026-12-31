package reseed

// §59.854 端到端锚：组名段 DV 误吞 DoVi 案的验证命中链——The.Uprising 案
// （22 环境实抓 browse.html 三候选 + 本地种精确字节）。修复前 4KDVS 候选被
// 门5 TechRefute 拒（src.HDR="DoVi"〔4KDVS 组名段 DV 误吞〕vs cand "DoVi HDR"
// 冲突）；修复后组名剥除前移 → src.HDR="" → 无冲突 → 命中 tid=150510。
import (
	"testing"

	"github.com/ranfish/pt-forward/internal/model"
)

func TestUprising4KDVSVerifyMatch(t *testing.T) {
	// 22 browse.php?s=The%20Uprising 实抓 3 候选（size=parseSizeStr("91.79 GB") 产出）
	results := []*model.SeedingSearchResult{
		{TorrentID: "150510", Title: "The Uprising 2026 2160p UHD Blu-ray DoVi HDR10 HEVC TrueHD 7.1 Atmos-4KDVS", Size: 98555752161},
		{TorrentID: "150499", Title: "The Uprising 2026 2160p UHD Blu-ray DoVi HDR10 HEVC TrueHD 7.1 Atmos-MTeam", Size: 98555752161},
		{TorrentID: "150495", Title: "The Uprising 2026 1080p USA Blu-ray AVC TrueHD 7.1 Atmos-MTeam", Size: 40000000000},
	}
	// 源参数：本地种名（COMPLETE 贫瘠命名）+ 精确字节（du -sb）
	m, stats := VerifyMatchWithStatsAndSource(results, "4KDVS", 98560122669, "The.Uprising.2026.COMPLETE.UHD.BLURAY-4KDVS")
	if m == nil {
		t.Fatalf("Uprising 4KDVS 候选被拒（§59.854 修复回归？）stats=%+v", stats)
	}
	if m.TorrentID != "150510" {
		t.Errorf("命中错误候选: %s want 150510", m.TorrentID)
	}
	if stats.TechRefute != 0 {
		t.Errorf("TechRefute=%d want 0（组名 DV 误吞复发？）", stats.TechRefute)
	}
	if stats.GroupRefute != 2 {
		t.Errorf("GroupRefute=%d want 2（MTeam 候选组名门拒）", stats.GroupRefute)
	}
}
