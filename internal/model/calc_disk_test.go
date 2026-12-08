package model

import "testing"

// §59.655 刀4 锚：公共磁盘守卫阈值（GB/百分比/缓冲取 max）。
func TestCalcDiskMinBytes(t *testing.T) {
	const TB = int64(1024 * 1024 * 1024 * 1024)
	cases := []struct {
		name       string
		minGB      float64
		percent    float64
		buffer     float64
		total      int64
		want       int64
	}{
		{"纯 GB", 50, 0, 0, TB, 50 * 1024 * 1024 * 1024},
		{"百分比更大", 50, 10, 0, TB, TB / 10},
		{"缓冲更大", 50, 5, 0.2, TB, TB / 5},
		{"GB 最大", 500, 5, 0.1, TB, 500 * 1024 * 1024 * 1024},
		{"无总量仅 GB", 50, 10, 0.5, 0, 50 * 1024 * 1024 * 1024},
	}
	for _, tc := range cases {
		got := CalcDiskMinBytes(tc.minGB, tc.percent, tc.buffer, tc.total)
		if got != tc.want {
			t.Errorf("[%s] CalcDiskMinBytes(%v,%v,%v,%d)=%d·want %d",
				tc.name, tc.minGB, tc.percent, tc.buffer, tc.total, got, tc.want)
		}
	}
}
