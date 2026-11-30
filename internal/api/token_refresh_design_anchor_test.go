package api

// §59.609 设计锚（审计 25 案·刀2 第三锚）：docs/31 §34.12.8 前端 Token 刷新
// 伪代码须含队列失败通知形态——防设计文档回潮（原伪代码 catch 只 clearTokens
// +reject 当前请求不通知排队者·与实现同型盲点·刀1 已连同修订）。
// 驻 Go 侧原因：vite fs.allow 拒绝 web 根外 ?raw 导入（实施中实证 Denied ID），
// Go 读 docs/31 为 16-18 篇静态锚先例形态。

import (
	"os"
	"strings"
	"testing"
)

func Test25_DesignAnchor_RefreshQueueFailureNotify(t *testing.T) {
	data, err := os.ReadFile("../../docs/31-模块设计决策记录.md")
	if err != nil {
		t.Fatalf("read docs/31: %v", err)
	}
	docs := string(data)
	idx := strings.Index(docs, "#### §34.12.8")
	if idx <= 0 {
		t.Fatal("docs/31 未找到 §34.12.8 章节")
	}
	region := docs[idx : idx+4000]
	// 1. 伪代码 catch 补入队列失败通知（刀1 文档同步本体）
	if !strings.Contains(region, "refreshSubscribers.forEach((cb) => cb('', refreshErr))") {
		t.Error("§34.12.8 伪代码缺队列失败通知（refreshSubscribers.forEach(cb => cb('', refreshErr))——文档回潮风险）")
	}
	// 2. 伪代码排队 Promise 含 reject 通道
	if !strings.Contains(region, "(resolve, reject)") {
		t.Error("§34.12.8 伪代码排队 Promise 缺 reject 通道")
	}
	// 3. 口径标注在场（HTTP 401 vs 业务码 40101 演进差异如实记录）
	if !strings.Contains(region, "§59.609 口径标注") {
		t.Error("§34.12.8 缺口径标注（设计 40101 vs 实现 HTTP 401 差异记录）")
	}
}
