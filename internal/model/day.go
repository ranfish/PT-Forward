package model


// CalcDiskMinBytes §59.720: 磁盘保护阈值计算（公共单点——GB 绝对值 only）。
// §59.720 砍除 percent/emergencyBuffer 两比例参数：TotalDiskSpace 伪容量
// （free+种子体积≠真盘容量——跨盘/大库环境失真成灾：242 实证 0.2×42TB=9.3TB
// 阈值 vs free 321GB 恒拦）——绝对值方式语义直够用〔用户定案〕。
func CalcDiskMinBytes(minGB float64) int64 {
	return int64(minGB * 1024 * 1024 * 1024)
}
