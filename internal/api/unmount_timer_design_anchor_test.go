package api

// §59.612 设计锚（审计 28 刀2）：docs/31 §59.612 须记录组件内 timer 卸载
// 清理通用铁律（全集⊆已清集+递归轮询停机门闩+续期竞态口径）——防设计文档
// 回潮（§59.32 第 6 项既有口径的通用化落实三处漏网组件）。
// 驻 Go 侧原因：vite fs.allow 拒绝 web 根外 ?raw 导入（审计 25 实施中实证），
// Go 读 docs/31 为 25/26/27 篇静态锚先例形态。

import (
	"os"
	"strings"
	"testing"
)

func Test28_DesignAnchor_TimerUnmountCleanup(t *testing.T) {
	data, err := os.ReadFile("../../docs/31-模块设计决策记录.md")
	if err != nil {
		t.Fatalf("read docs/31: %v", err)
	}
	docs := string(data)
	idx := strings.Index(docs, "### §59.612")
	if idx <= 0 {
		t.Fatal("docs/31 未找到 §59.612 章节")
	}
	end := idx + 4000
	if end > len(docs) {
		end = len(docs)
	}
	region := docs[idx:end]
	for _, marker := range []string{
		"卸载钩子",    // 铁律核心：每个 timer 句柄须在卸载钩子清理
		"停机门闩",    // 递归轮询续期竞态形态
		"续期竞态",    // 在途回调 await 后续上句柄的竞态口径
		"登记待后续审计", // pollTimer 同型竞态诚实边界
	} {
		if !strings.Contains(region, marker) {
			t.Errorf("§59.612 段缺形态标记: %s", marker)
		}
	}
}
