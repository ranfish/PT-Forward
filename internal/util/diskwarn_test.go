package util

import (
	"errors"
	"strings"
	"testing"
)

// §59.864: 磁盘空间预警双门槛判定（注入 statfs 替身）。
func TestDiskSpaceWarning(t *testing.T) {
	gb := uint64(1) << 30
	fake := func(free, total uint64) statfsFunc {
		return func(path string) (uint64, uint64, error) { return free, total, nil }
	}

	// ① 剩余 4GB（<5GB 绝对门槛）·总量 100GB（>10% 相对门槛）→ 绝对命中
	if w := DiskSpaceWarning(fake(4*gb, 100*gb), []string{"/logs"}); len(w) != 1 {
		t.Errorf("绝对门槛（<5GB）应预警: %v", w)
	}
	// ② 剩余 20GB（>5GB）·总量 1000GB（2% <10% 相对门槛）→ 相对命中
	if w := DiskSpaceWarning(fake(20*gb, 1000*gb), []string{"/logs"}); len(w) != 1 {
		t.Errorf("相对门槛（<10%%）应预警: %v", w)
	}
	// ③ 双门槛均未命中（20GB/100GB=20%）→ 无预警
	if w := DiskSpaceWarning(fake(20*gb, 100*gb), []string{"/logs"}); len(w) != 0 {
		t.Errorf("健康盘不应预警: %v", w)
	}
	// ④ 多路径：一病一健（路径感知替身）→ 只报病路径
	pathFake := func(path string) (uint64, uint64, error) {
		if path == "/logs" {
			return 2 * gb, 100 * gb, nil // 病（<5GB）
		}
		return 50 * gb, 100 * gb, nil // 健（50%）
	}
	w := DiskSpaceWarning(pathFake, []string{"/logs", "/data"})
	if len(w) != 1 || !strings.Contains(w[0], "/logs") {
		t.Errorf("多路径只报病路径: %v", w)
	}
	// ⑤ statfs 失败静默跳过（预警不制造噪声）
	errFn := func(path string) (uint64, uint64, error) { return 0, 0, errors.New("x") }
	if w := DiskSpaceWarning(errFn, []string{"/logs"}); len(w) != 0 {
		t.Errorf("statfs 失败应静默: %v", w)
	}
	// ⑥ 空路径/去重
	if w := DiskSpaceWarning(fake(2*gb, 100*gb), []string{"", "/logs", "/logs"}); len(w) != 1 {
		t.Errorf("空路径跳过+去重: %v", w)
	}
}
