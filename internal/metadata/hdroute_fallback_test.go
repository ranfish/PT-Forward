package metadata

// §59.849 锚：在脚下 token 截断回退。
//   - 表驱动：剥组名 / 逐级截断 / 翻页 / 组命中 / 验证层精筛 / 全级耗尽。
//   - 接线锚：FetchAndStoreBySearch 必须含回退调用。
import (
	"context"
	"os"
	"strings"
	"testing"

	"github.com/ranfish/pt-forward/internal/model"
	"go.uber.org/zap"
)

// mockSearchAdapter §59.849: 按关键词返回预设结果的 mock。
type mockSearchAdapter struct {
	results map[string][]*model.SeedingSearchResult
}

func (m *mockSearchAdapter) SearchTorrents(ctx context.Context, config *model.SiteConfig, keyword string, opts *model.SearchOptions) ([]*model.SeedingSearchResult, error) {
	return m.results[keyword], nil
}

// 实现完整 SiteAdapter 接口的空方法集（仅 SearchTorrents 有行为）。
func (m *mockSearchAdapter) Framework() string                                                 { return "generic" }
func (m *mockSearchAdapter) ParseRSS(ctx context.Context, feedURL string, config *model.SiteConfig) ([]*model.RSSTorrentEvent, error) {
	return nil, nil
}
func (m *mockSearchAdapter) DownloadTorrent(ctx context.Context, config *model.SiteConfig, torrentID string) ([]byte, error) {
	return nil, nil
}
func (m *mockSearchAdapter) GetTorrentDetail(ctx context.Context, config *model.SiteConfig, torrentID string) (*model.TorrentDetail, error) {
	return nil, nil
}
func (m *mockSearchAdapter) GetBatchSLData(ctx context.Context, config *model.SiteConfig, torrentIDs []string) (map[string]*model.SLData, error) {
	return nil, nil
}
func (m *mockSearchAdapter) GetPreciseSLData(ctx context.Context, config *model.SiteConfig, torrentID string) (*model.SLData, error) {
	return nil, nil
}
func (m *mockSearchAdapter) DetectDiscount(ctx context.Context, config *model.SiteConfig, torrentID string) (*model.DiscountResult, error) {
	return nil, nil
}
func (m *mockSearchAdapter) DetectHR(ctx context.Context, config *model.SiteConfig, torrentID string) (*model.HRResult, error) {
	return nil, nil
}
func (m *mockSearchAdapter) UploadTorrent(ctx context.Context, config *model.SiteConfig, req *model.PublishRequest) (*model.PublishResponse, error) {
	return nil, nil
}
func (m *mockSearchAdapter) SupportsSearchByPiecesHash() bool { return false }
func (m *mockSearchAdapter) VerifyExists(ctx context.Context, config *model.SiteConfig, torrentID string) (bool, error) {
	return false, nil
}
func (m *mockSearchAdapter) FetchUserStats(ctx context.Context, config *model.SiteConfig) (*model.UserStatsResult, error) {
	return nil, nil
}
func (m *mockSearchAdapter) GetTorrentInfoHash(ctx context.Context, config *model.SiteConfig, torrentID string) (string, error) {
	return "", nil
}

func TestHdrouteTokenFallback(t *testing.T) {
	f := &Fetcher{logger: zap.NewNop()}
	config := &model.SiteConfig{Domain: "hdroute.org", BaseURL: "http://hdroute.org"}

	cases := []struct {
		name     string
		keyword  string
		group    string
		title    string
		size     int64
		mock     map[string][]*model.SeedingSearchResult
		wantHit  bool
		wantTID  string
	}{
		{
			name:    "L1 单 token 命中（Notre Dame 场景）",
			keyword: "Notre Dame on Fire 2022 badboy",
			group:   "badboy",
			title:   "Notre.Dame.on.Fire.2022.1080p.HKG.Blu-ray.AVC.DTS-HD.MA.7.1-badboy",
			size:    43477735424,
			mock: map[string][]*model.SeedingSearchResult{
				"Notre Dame on Fire 2022": {}, // 剥组名零结果
				"Notre Dame on Fire":      {}, // L4 零
				"Notre Dame on":           {}, // L3 零
				"Notre Dame":              {}, // L2 零
				"Notre": { // L1 命中
					{TorrentID: "122776", Title: "Notre-Dame brûle 2022 1080p HKG Blu-ray AVC DTS-HD MA 7.1-badboy", Size: 43477735424},
				},
			},
			wantHit: true,
			wantTID: "122776",
		},
		{
			name:    "L3 有结果无组→L2 继续截断命中（Bone Lake 场景）",
			keyword: "Bone Lake 2024",
			group:   "ifpd",
			title:   "Bone.Lake.2024.DUAL.COMPLETE.UHD.BLURAY-iFPD",
			size:    65892425728,
			mock: map[string][]*model.SeedingSearchResult{
				"Bone Lake": { // L2 命中
					{TorrentID: "150001", Title: "Bone Lake 2024 1080p GER Blu-ray AVC DTS-HD MA 5.1-MAMA", Size: 30000000000},
					{TorrentID: "150002", Title: "Bone Lake 2024 DUAL COMPLETE UHD BLURAY-iFPD", Size: 65892425728},
				},
			},
			wantHit: true,
			wantTID: "150002",
		},
		{
			name:    "全级耗尽（Naked Weapon 场景——站上无此版本）",
			keyword: "Naked Weapon 2002 bloz",
			group:   "bloz",
			title:   "Naked.Weapon.2002.1080p.AUS.Blu-ray.AVC.DTS-HD.MA.5.1-BLoz",
			size:    34880000000,
			mock: map[string][]*model.SeedingSearchResult{
				"Naked Weapon 2002": {
					{TorrentID: "110088", Title: "Naked.Weapon.2002.BluRay.1080p.x264.DTS.AC3.DualAudio-MySilu", Size: 8000000000},
				},
				"Naked Weapon": {
					{TorrentID: "110087", Title: "Naked.Weapon.2002.BluRay.720p.x264.DTS-WiKi", Size: 4000000000},
				},
			},
			wantHit: false,
		},
	}

	for _, c := range cases {
		adapter := &mockSearchAdapter{results: c.mock}
		got := f.hdrouteTokenFallback(context.Background(), adapter, config, c.keyword, c.group, c.size, c.title)
		if c.wantHit {
			if got == nil {
				t.Errorf("%s: 期望命中，got nil", c.name)
				continue
			}
			if got.TorrentID != c.wantTID {
				t.Errorf("%s: got tid=%s want %s", c.name, got.TorrentID, c.wantTID)
			}
		} else if got != nil {
			t.Errorf("%s: 期望 nil，got tid=%s", c.name, got.TorrentID)
		}
	}
}

// TestHdrouteFallbackWired 接线锚——FetchAndStoreBySearch 必须含回退调用。
func TestHdrouteFallbackWired(t *testing.T) {
	data, err := os.ReadFile("fetcher.go")
	if err != nil {
		t.Fatalf("read fetcher.go: %v", err)
	}
	body := string(data)
	if !strings.Contains(body, "hdrouteTokenFallback(") {
		t.Error("接线锚: fetcher.go 缺 hdrouteTokenFallback 调用（§59.849 在脚下回退被删/移位？）")
	}
	if !strings.Contains(body, `siteName == "在脚下"`) {
		t.Error("接线锚: fetcher.go 回退门控缺在脚下判定（§59.849）")
	}
}

// TestGenericAdapterPageWired 接线锚——GenericAdapter 必须支持 opts.Page。
func TestGenericAdapterPageWired(t *testing.T) {
	data, err := os.ReadFile("../adapter/adapter_generic.go")
	if err != nil {
		t.Fatalf("read adapter_generic.go: %v", err)
	}
	body := string(data)
	if !strings.Contains(body, "opts.Page") {
		t.Error("接线锚: GenericAdapter 缺 opts.Page 支持（§59.849 翻页）")
	}
}
