package model


// CalcDiskMinBytes §59.655 刀4：磁盘保护阈值计算（公共单点——GB 绝对值/
// 百分比/紧急缓冲取 max）。原 seeding 包私有 calcDiskMinBytes 提升公共
// （§59.156 私有跨包先提升惯例）：刷流域（consumer/flush）与 RSS 下载器
// 级守卫共用一份判定。
func CalcDiskMinBytes(minGB, percent, emergencyBuffer float64, totalSpace int64) int64 {
	minBytes := int64(minGB * 1024 * 1024 * 1024)
	if totalSpace > 0 {
		if percent > 0 {
			if pct := int64(float64(totalSpace) * percent / 100.0); pct > minBytes {
				minBytes = pct
			}
		}
		if emergencyBuffer > 0 {
			if buf := int64(float64(totalSpace) * emergencyBuffer); buf > minBytes {
				minBytes = buf
			}
		}
	}
	return minBytes
}
