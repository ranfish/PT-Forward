package util

import (
	"os"
	"strings"
	"testing"
)

// §59.864 接线锚：生命周期刀三——writer 轨天数接线/指针压缩消费/
// loader 兜底/磁盘 watchdog 挂载——源码字符串锚。
func TestLogLifecycleWired(t *testing.T) {
	mb, err := os.ReadFile("../../cmd/pt-forward/main.go")
	if err != nil {
		t.Fatalf("read main.go: %v", err)
	}
	m := string(mb)
	// ① setRetainDays 接线（此前全库零调用——config 域与 writer 轨统一）
	if strings.Count(m, "setRetainDays(cfg.MaxAgeDays)") < 2 {
		t.Errorf("接线锚: main/error 双 writer 应接 setRetainDays（§59.864——发现 %d 处）", strings.Count(m, "setRetainDays(cfg.MaxAgeDays)"))
	}
	// ② 指针压缩消费（nil 兜底 true）
	if !strings.Contains(m, "logCompressEnabled(cfg)") || !strings.Contains(m, "cfg.Compress == nil || *cfg.Compress") {
		t.Error("接线锚: 缺指针压缩消费（§59.864 bool 零值歧义指针化）")
	}
	// ③ 磁盘 watchdog 挂载（启动+每小时·双路径）
	if !strings.Contains(m, "util.StartDiskSpaceWatchdog(ctx, log, logDir, filepath.Dir(cfg.Database.SQLitePath))") {
		t.Error("接线锚: 缺磁盘预警 watchdog 挂载（§59.864）")
	}
	// ④ Compress 指针化 struct
	cb, err := os.ReadFile("../model/config_structs.go")
	if err != nil {
		t.Fatalf("read config_structs.go: %v", err)
	}
	if !strings.Contains(string(cb), "Compress *bool") {
		t.Error("接线锚: LogConfig.Compress 应为 *bool（§59.864）")
	}
	// ⑤ loader 兜底（MaxAgeDays<=0→30 / Compress nil→true）
	lb, err := os.ReadFile("../config/loader.go")
	if err != nil {
		t.Fatalf("read loader.go: %v", err)
	}
	l := string(lb)
	if !strings.Contains(l, "cfg.Log.MaxAgeDays <= 0") || !strings.Contains(l, "cfg.Log.Compress == nil") {
		t.Error("接线锚: 缺 loader 兜底（§59.864——99 型空态防御）")
	}
}
