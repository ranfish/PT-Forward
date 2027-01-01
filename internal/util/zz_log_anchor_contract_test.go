package util

import (
	"os"
	"strings"
	"testing"
)

// §59.866: 考古锚契约测试——21 锚表驱动硬断言（附录B-日志分级与锚约
// 规范 §3 契约的执行体）。重构挪走/误删任何锚=红=强制有意识更新契约表
// （与 TestOxipngWired 防参数回涨同一哲学：锚进测试·不靠记忆）。
// 删锚流程：语义废弃确需删除 → 同步更新本表+附录B 文档 → 绿。
func TestLogAnchorContract(t *testing.T) {
	contract := []struct {
		anchor string // 锚消息（源码内字符串字面量子串）
		file   string // 相对本测试文件的源文件路径
	}{
		// fetch 链
		{"metadata fetched and stored", "../../internal/metadata/fetcher.go"},
		{"infer final gated: incomplete", "../../internal/api/publish_torrents_handler_fetch_postprocess.go"},
		{"infer final tags applied", "../../internal/api/publish_torrents_handler_fetch_postprocess.go"},
		{"mainline ptgen: applied", "../../internal/api/publish_torrents_handler_fetch_postprocess.go"},
		// 截图链（§59.858）
		{"screenshot subtitle selection", "../../internal/publish/artifact_generator.go"},
		{"local screenshots captured", "../../internal/publish/artifact_generator.go"},
		{"uploaded local screenshots", "../../internal/publish/artifact_generator.go"},
		{"screenshot strategy applied", "../../internal/api/publish_torrents_handler_fetch_postprocess.go"},
		{"screenshot cache hit", "../../internal/api/publish_torrents_handler_fetch_postprocess.go"},
		{"screenshot strategy total failure", "../../internal/api/publish_torrents_handler_fetch_postprocess.go"},
		// BI 链（§59.860）
		{"bdinfo scan enqueued", "../../internal/publish/bdinfo_queue.go"},
		{"bdinfo rescan requested", "../../internal/api/publish_torrents_handler_bdinfo.go"},
		{"BDInfo scan starting", "../../internal/publish/bdinfo.go"},
		// 盖章与发布
		{"cluster reviewed propagated", "../../internal/api/publish_helpers_cluster.go"},
		{"push: infohash changed by site", "../../internal/pusher/pusher.go"},
		{"skip_checking applied", "../../internal/pusher/pusher.go"},
		{"upload multipart fields", "../../internal/adapter/adapter_nexusphp_upload.go"},
		// 治理基建锚（§59.864/§59.865）
		{"log storm suppressed", "ratelimit.go"},
		{"磁盘剩余空间不足", "diskwarn.go"},
		{"starting pt-forward", "../../cmd/pt-forward/main.go"},
		{"screenshot engine enabled for publish", "../../cmd/pt-forward/main.go"},
	}

	// 源文件缓存（同文件多锚只读一次）
	cache := map[string]string{}
	read := func(path string) string {
		if s, ok := cache[path]; ok {
			return s
		}
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("读契约源文件失败 %s: %v（文件挪位？更新契约表）", path, err)
		}
		cache[path] = string(b)
		return cache[path]
	}

	for _, c := range contract {
		body := read(c.file)
		if !strings.Contains(body, c.anchor) {
			t.Errorf("考古锚缺失: %q 不在 %s（删锚须同步更新契约表+附录B 文档——附录B-日志分级与锚约规范 §3）", c.anchor, c.file)
		}
	}
}
