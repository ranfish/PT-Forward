package util

import (
	"os"
	"strings"
	"testing"
)

// §59.863 附: 刷屏点扫清源码锚——九处常态路径逐条日志禁回涨（信号通道
// 已存在：metrics 计数器/完成汇总行/return 值/progressCB 前端通道）。
// 舰队实测证据：99/243 rule:184 数百万条/天（今日 12GB）·242 rss 四门
// ~5 万条/天·7 环境 cookiecloud 1.2 万条/天（info 级）·22 bdinfo 6.3 万条/天。
// §59.872 第九处：builtin push 变体（249 实测 2865 条/天——原锚闭合
// 引号形态让后缀变体逃逸子串匹配）。
func TestLogNoiseSwept(t *testing.T) {
	files := map[string]string{
		"engine.go":          "../../internal/rss/engine.go",
		"sync.go":            "../../internal/cookiecloud/sync.go",
		"action_executor.go": "../../internal/rule/action_executor.go",
		"bdinfo.go":          "../../internal/publish/bdinfo.go",
	}
	bodies := map[string]string{}
	for name, path := range files {
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read %s: %v", name, err)
		}
		bodies[name] = string(b)
	}
	get := func(name, want string) bool { return strings.Contains(bodies[name], want) }

	// ① 八处刷屏消息禁回涨
	banned := []struct{ file, msg string }{
		{"engine.go", `"torrent already seen, skipping"`},
		{"engine.go", `"torrent skipped by publish time gate"`},
		{"engine.go", `"torrent skipped by official-only gate"`},
		{"engine.go", `"torrent skipped: not free"`},
		{"sync.go", `"cookie synced"`},
		{"sync.go", `"cookie synced (builtin push)"`},
		{"action_executor.go", `"rule action skipped: target state already reached"`},
		{"action_executor.go", `"rule release skipped: not limited (reality gate)"`},
		{"bdinfo.go", `"BDInfo progress"`},
	}
	for _, b := range banned {
		if get(b.file, b.msg) {
			t.Errorf("刷屏回涨: %s 含 %s（§59.863 附——信号通道已承载）", b.file, b.msg)
		}
	}

	// ② 信号通道仍在（删日志不删信号）
	if !get("engine.go", `RSSTorrentsFiltered.WithLabelValues(sub.SiteName, "already_seen")`) {
		t.Error("信号通道缺失: rss already_seen metrics 计数器")
	}
	if !get("engine.go", `RSSTorrentsFiltered.WithLabelValues(sub.SiteName, "not_free")`) {
		t.Error("信号通道缺失: rss not_free metrics 计数器")
	}
	if !get("sync.go", `history.SyncedSites = synced`) {
		t.Error("信号通道缺失: cookiecloud 完成汇总 synced 计数")
	}
	// ③ 里程碑锚保留（bdinfo 起止 info）
	if !get("bdinfo.go", `"BDInfo scan starting"`) {
		t.Error("里程碑锚缺失: BDInfo scan starting（§59.863 附——起止锚保留）")
	}
	// ④ 真失败信号不动（2123 限频刀治理域——本刀不得误删）
	if !get("engine.go", `"torrent skipped by disk guard"`) {
		t.Error("真失败信号误删: disk guard warn（§59.863 附——携 error 的 warn 保留）")
	}
}
