package model

import "testing"

// §59.720 锚：磁盘守卫阈值（绝对值 GB only——比例双参砍除后签名 1 参）。
func TestCalcDiskMinBytes(t *testing.T) {
	cases := []struct {
		name  string
		minGB float64
		want  int64
	}{
		{"50GB", 50, 50 * 1024 * 1024 * 1024},
		{"100GB", 100, 100 * 1024 * 1024 * 1024},
		{"0 不限制", 0, 0},
		{"小数", 0.5, 536870912},
	}
	for _, tc := range cases {
		got := CalcDiskMinBytes(tc.minGB)
		if got != tc.want {
			t.Errorf("[%s] CalcDiskMinBytes(%v)=%d·want %d", tc.name, tc.minGB, got, tc.want)
		}
	}
}
