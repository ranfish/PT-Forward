// Package metadata 三源 JSON 类型（§56.8）。
// 三源 = 详情页采集 / PTGen API / 本地产物。
package metadata

import (
	"time"

	"github.com/ranfish/pt-forward/internal/metadata/extract"
	"github.com/ranfish/pt-forward/internal/model"
)

// DetailSourceJSON 详情页采集原始结果。
type DetailSourceJSON struct {
	Title         string            `json:"title"`
	Subtitle      string            `json:"subtitle"`
	Intro         extract.IntroData `json:"intro"`
	MediaInfo     string            `json:"mediainfo"`
	BDInfo        string            `json:"bdinfo"`
	Type          string            `json:"type"`
	Medium        string            `json:"medium"`
	VideoCodec    string            `json:"video_codec"`
	AudioCodec    string            `json:"audio_codec"`
	Resolution    string            `json:"resolution"`
	Source        string            `json:"source"`
	ReleaseGroup  string            `json:"release_group"`
	Tags          []string          `json:"tags"`
	Flags         []string          `json:"flags"`
	IMDbLink      string            `json:"imdb_link"`
	DoubanLink    string            `json:"douban_link"`
	TMDbLink      string            `json:"tmdb_link"`
	FetchedAt     time.Time         `json:"fetched_at"`
	ExtractorInfo extract.Meta      `json:"extractor_info"`
	// §59.466 L4: 音乐结构化元数据（detail_source_json 落库资产——
	// 详情页重构/目标站发布消费；影视种恒 nil 零开销）。
	Music *model.MusicMeta `json:"music,omitempty"`
	// §59.757 附二: 文件树预留字段——**当前全仓无生产者**（提取链不产出·
	// V-1973-03 复审核指正：原注释「recompute 链信号源」与事实矛盾——
	// recompute 走 torrentData 现解析不读本字段）。保留作提取链未来接线
	// 契约；接线前 detail_source_json 无此键（omitempty）。
	FileTree []model.FileInfo `json:"file_tree,omitempty"`
}

// PTGenSourceJSON PTGen API 原始结果（内嵌 PTGenResult，字段不重复定义）。
type PTGenSourceJSON struct {
	model.PTGenResult
	FetchedAt time.Time `json:"fetched_at"`
}

// LocalSourceJSON 本地产物原始结果。
type LocalSourceJSON struct {
	MediaInfo   string    `json:"mediainfo"`
	BDInfo      string    `json:"bdinfo"`
	Screenshots []string  `json:"screenshots"`
	GeneratedAt time.Time `json:"generated_at"`
}
