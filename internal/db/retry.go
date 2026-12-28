package db

// RetryOnce §59.832 刀B：写操作错误重试一次（200ms 退避）——
// §59.653/§59.691 五处手写同款收敛单点。
//
// 行为等价收敛（历史语义保持）：任何错误（非仅 database is locked）
// → 200ms 退避 → 重试一次 → 仍败返回错误，由调用方处理（各处终败
// 日志语义保留——Warn/静默不等）。闭包形态天然消除「重试块重复
// gorm 语句」的漂移面（五处历史的双跑拷贝）。
//
// §59.832 policy 矩阵（接线纪律——新写点照表归类）：
//   - 终态/高价值低频写（丢=数据真丢失）：RetryOnce 接线——
//     updateStatus / recordSiteDetail(stamp) / fetch·编辑链刷列 /
//     fetch_select_events / publish result persist
//   - 高频自愈写（下轮全量重写天然自愈）：禁重试·吞错+可见——
//     syncer UpdateProgress / engine_sync / rss fetch log / engine_stats
//     （接重试=队列放大：busy_timeout 15s×N 次串行灾难）
//
// 可测注入：retryOnceWith 暴露 sleep 供测试计数（§59.759
// waitIdleOrTimeout 可构造先例同款）。

import "time"

// RetryBackoff 重试退避时长（§59.653 定值——五处历史同款）。
const RetryBackoff = 200 * time.Millisecond

// RetryOnce 执行 fn；出错退避 200ms 后重试一次，仍败返回第二次错误。
// 首次成功零重试。
func RetryOnce(fn func() error) error {
	return retryOnceWith(fn, time.Sleep)
}

func retryOnceWith(fn func() error, sleep func(time.Duration)) error {
	if err := fn(); err == nil {
		return nil
	}
	sleep(RetryBackoff)
	return fn()
}
