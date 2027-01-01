// Package util §59.864: 日志体系治理刀三——磁盘空间预警（启动+每小时）。
// 99 案实证：磁盘满→SQLite 拒写→auto migration 崩溃循环（database or
// disk is full）——预警必须先于崩塌可见。error 级输出（error 文件一眼
// 可见〔§59.863 后 error-only 语义〕·磁盘满是即将致命非「可注意」）。
package util

import (
	"context"
	"fmt"
	"syscall"
	"time"

	"go.uber.org/zap"
)

const (
	// logDiskWatchInterval §59.864: 预警检查周期（1h——周期本身即限频）。
	logDiskWatchInterval = time.Hour
	// diskWarnFreeBytes §59.864: 绝对门槛（5GB·用户定案）。
	diskWarnFreeBytes = uint64(5) << 30
	// diskWarnFreePct §59.864: 相对门槛（10%·用户定案——小盘 65G 与
	// 15T fnOS 共用双门槛：先命中者预警）。
	diskWarnFreePct = 0.10
)

// statfsFunc 可注入（测试替身）——返回（剩余字节, 总字节）。
type statfsFunc func(path string) (freeBytes, totalBytes uint64, err error)

// realStatfs 生产实现（linux syscall.Statfs）。Bsize 显式正性判定后转
// （gosec G115：int64→uint64 理论溢出——Bsize 文件系统块大小恒正·
// 病理负值按 statfs 失败处理〔DiskSpaceWarning 静默跳过语义一致〕）。
func realStatfs(path string) (uint64, uint64, error) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(path, &st); err != nil {
		return 0, 0, err
	}
	if st.Bsize <= 0 {
		return 0, 0, fmt.Errorf("invalid bsize %d", st.Bsize)
	}
	bsize := uint64(st.Bsize)
	return uint64(st.Bavail) * bsize, uint64(st.Blocks) * bsize, nil
}

// DiskSpaceWarning §59.864: 预警检查（纯函数·可测）——双门槛判定，返回
// 预警文案行（空=无预警）。statfs 失败静默跳过（预警自身不制造噪声）；
// 路径去重+空路径跳过。
func DiskSpaceWarning(statfs statfsFunc, paths []string) []string {
	var warns []string
	seen := map[string]bool{}
	for _, p := range paths {
		if p == "" || seen[p] {
			continue
		}
		seen[p] = true
		free, total, err := statfs(p)
		if err != nil || total == 0 {
			continue
		}
		if free < diskWarnFreeBytes || float64(free)/float64(total) < diskWarnFreePct {
			warns = append(warns, fmt.Sprintf(
				"磁盘剩余空间不足: %s 剩余 %.1fGB / 总 %.1fGB (%.0f%%)——请清理（日志清理/数据盘自查）",
				p, float64(free)/(1<<30), float64(total)/(1<<30), 100*float64(free)/float64(total)))
		}
	}
	return warns
}

// StartDiskSpaceWatchdog §59.864: 预警 watchdog（启动首查+每小时）。
// 接入停机（ctx.Done 附录 A 规范）。logger nil=静默关（防御）。
func StartDiskSpaceWatchdog(ctx context.Context, logger *zap.Logger, paths ...string) {
	if logger == nil {
		return
	}
	check := func() {
		for _, w := range DiskSpaceWarning(realStatfs, paths) {
			logger.Error(w)
		}
	}
	check() // 启动首查
	ticker := time.NewTicker(logDiskWatchInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			check()
		}
	}
}
