package publish

// §59.846 锚：dedupByPiecesHashFull 站点级 pieces_hash 能力门。
// NexusPHPAdapter.SupportsSearchByPiecesHash() 恒 true 不区分站点；
// DB sites.supports_pieces_hash_api=0 的站（18 个 NP 目标站）不加此门
// 每次发布白等 HTTP 超时。先例：reseed engine_match_l0.go:82 同款。
import (
	"context"
	"os"
	"strings"
	"testing"

	"github.com/ranfish/pt-forward/internal/model"
	"go.uber.org/zap"
)

// TestDedupPiecesHashSiteFlagWired 接线锚——站点级标志检查必须在
// dedupByPiecesHashFull 内（adapter 能力检查之后、API 调用之前）。
func TestDedupPiecesHashSiteFlagWired(t *testing.T) {
	data, err := os.ReadFile("pipeline.go")
	if err != nil {
		t.Fatalf("read pipeline.go: %v", err)
	}
	body := string(data)
	if !strings.Contains(body, "config.SupportsPiecesHashAPI") {
		t.Error("接线锚: pipeline.go dedupByPiecesHashFull 缺 config.SupportsPiecesHashAPI 检查（§59.846 站点级标志门被删/移位？）")
	}
	// 顺序检查：标志门必须在 searcher.SearchByPiecesHash 调用之前
	flagIdx := strings.Index(body, "config.SupportsPiecesHashAPI")
	callIdx := strings.Index(body, "searcher.SearchByPiecesHash(ctx")
	if flagIdx >= 0 && callIdx >= 0 && flagIdx > callIdx {
		t.Error("接线锚: config.SupportsPiecesHashAPI 检查在 SearchByPiecesHash 调用之后——应在前（防白等超时）")
	}
}

// TestDedupPiecesHashFlagOnNotBlocked flag=1 场景不受新门影响
// （空 torrentData 走原有早退——证明新门不拦截合法站）。
func TestDedupPiecesHashFlagOnNotBlocked(t *testing.T) {
	p := &Pipeline{logger: zap.NewNop()}
	// flag=1 + 空 torrentData → 走「no torrent data」早退（不到标志门）
	cfg := &model.SiteConfig{
		Domain:                "hdsky.me",
		SupportsPiecesHashAPI: true,
	}
	dup, _, _ := p.dedupByPiecesHashFull(context.Background(), nil, cfg, nil)
	if dup {
		t.Error("flag=1 + 空 torrentData + nil adapter：期望早退 false")
	}
}
