package publish

// §59.757 附二复审核 V-1973-02: 主通道接线锚——RefreshDerivedColumns 的
// torrentData〔真 bencode〕→ isMusicAudio → category 走向。此前全部用例
// 传 nil（主通道零锚——接线回归只能靠线上）。
import (
	"context"
	"testing"

	"github.com/ranfish/pt-forward/internal/model"
)

// mkAudioTorrent 手拼最小单文件音频 .torrent（bencode 长度必须精确）
func mkAudioTorrent() []byte {
	return []byte("d8:announce12:http://x/ann4:infod6:lengthi1000e4:name8:xxx.flac12:piece lengthi16384eee")
}

// mkVideoTorrent 同构视频形态（name=xxx.mkv=7 字节）
func mkVideoTorrent() []byte {
	return []byte("d8:announce12:http://x/ann4:infod6:lengthi1000e4:name7:xxx.mkv12:piece lengthi16384eee")
}

func TestRefreshDerivedColumns_MusicAudioChannel(t *testing.T) {
	e, db := newDerivedTestExecutor(t)

	cases := []struct {
		name       string
		torrent    []byte
		genre      string
		source     string
		want       string
		wantReason string
	}{
		// 主通道核心：纯音频 torrentData → music（genre/genre 混合均救）
		{"纯音频_拉错条目genre", mkAudioTorrent(), "剧情 / 惊悚 / 音乐", "", "category.music", "文件树救场"},
		{"纯音频_无genre", mkAudioTorrent(), "", "", "category.music", ""},
		// 视频形态 → genre 门工作（混合 genre → movie）
		{"视频_混合genre", mkVideoTorrent(), "剧情 / 惊悚 / 音乐", "", "category.movie", "保镖案形态"},
		{"视频_纯音乐genre", mkVideoTorrent(), "音乐", "", "category.music", "演唱会形态"},
		// 无 torrentData → 降级 genre 门（现状安全）
		{"无树_混合genre降级", nil, "剧情 / 惊悚 / 音乐", "", "category.movie", "降级路径"},
	}
	for _, tt := range cases {
		meta := &model.TorrentMetadata{
			InfoHash: "test-hash-" + tt.name,
			Title:    "Test " + tt.name,
			PTGenSourceJSON: func() string {
				if tt.genre == "" {
					return ""
				}
				return `{"genre":["` + tt.genre + `"],"fetched_at":"2026-12-21T00:00:00Z"}`
			}(),
			SourceCategory: tt.source,
		}
		if err := db.Create(meta).Error; err != nil {
			t.Fatalf("create meta: %v", err)
		}
		updates, _ := e.RefreshDerivedColumns(context.Background(), meta, tt.torrent)
		if got := updates["category"]; got != tt.want {
			t.Errorf("[%s] category=%v, want %v（%s）", tt.name, got, tt.want, tt.wantReason)
		}
	}
}
