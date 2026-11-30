package api

// §59.611 设计锚（审计 27 刀2）：docs/31 §59.611 须记录 WS store stopped
// 一次性主动断开标志口径（connect 入口复位+迟到关闭守卫+永久门闩废弃）——
// 防设计文档回潮（原实现 if (stopped) return 永久门闩为设计外状态·设计权威
// §34.13.8/§34.12.9/§34.4 均无此语义）。
// 驻 Go 侧原因：vite fs.allow 拒绝 web 根外 ?raw 导入（审计 25 实施中实证
// Denied ID），Go 读 docs/31 为 16-18/25/26 篇静态锚先例形态。

import (
	"os"
	"strings"
	"testing"
)

func Test27_DesignAnchor_StoppedLifecycle(t *testing.T) {
	data, err := os.ReadFile("../../docs/31-模块设计决策记录.md")
	if err != nil {
		t.Fatalf("read docs/31: %v", err)
	}
	docs := string(data)
	idx := strings.Index(docs, "### §59.611")
	if idx <= 0 {
		t.Fatal("docs/31 未找到 §59.611 章节")
	}
	end := idx + 4000
	if end > len(docs) {
		end = len(docs)
	}
	region := docs[idx:end]
	for _, marker := range []string{
		"一次性标志",  // stopped 语义定义
		"入口复位",   // 复位点口径
		"迟到关闭守卫", // 刀1 配套守卫
		"永久门闩",   // 废弃声明（if (stopped) return 禁止回归）
		"复位语义锚",  // 阴性 A 行为级检出层
	} {
		if !strings.Contains(region, marker) {
			t.Errorf("§59.611 段缺形态标记: %s", marker)
		}
	}
}
