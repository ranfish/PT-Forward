package db

// DeleteInBatches §59.832 刀A-A2：分批 DELETE 单点（§59.37 scoring 模板提取）。
//
// 根因（§59.832 七轮回归实证）：单事务巨 DELETE 持锁分钟级——fnos
// torrent_traffic 27M 行·retention 7d → 日删 364 万行单事务 2.5 分钟持锁
// （03:00 风暴·受害者=seeding 引擎群）；28 同款（14.5T HDD·删 35 万行
// 耗时 2.7~28min）；243 静音同款（日删 ~310 万）。行数级删除索引救不了
// （索引定位快但删除+索引维护本身分钟级）——分批把单事务拆成 N 个短
// 事务，批间释放写锁给并发写方与 checkpoint。
//
// 形态（§59.37 模板）：`DELETE FROM t WHERE id IN (SELECT id FROM t WHERE
// <cond> LIMIT <batch>)` 循环至 RowsAffected < batch 终止——SQLite 无需
// DELETE...LIMIT 编译选项；要求表有 id 主键（traffic 三表全满足·
// §59.832 已核）。cond 参数化（args 透传），batch 拼整型常量无注入面。
//
// 语义：首批错误即返回（调用方决定重试/上抛——批间失败自愈=下一轮
// cron 重删，与 §59.657 快照批语义一致）；返回累计删除行数。

import (
	"context"
	"fmt"

	"gorm.io/gorm"
)

// DefaultDeleteBatch 分批默认批大小（§59.37 同值——5 万行/批在 HDD 上
// 单事务秒级，锁窗口足够短）。
const DefaultDeleteBatch = 50000

// DeleteInBatches 按主键 id 分批删除 table 中满足 cond 的行。
// table 为表名（model.TableName() 值），cond 为 WHERE 片段（不含 WHERE，
// 占位符参数经 args 透传）。batch<=0 时用 DefaultDeleteBatch。
func DeleteInBatches(ctx context.Context, gdb *gorm.DB, table, cond string, batch int, args ...any) (int64, error) {
	if batch <= 0 {
		batch = DefaultDeleteBatch
	}
	stmt := fmt.Sprintf("DELETE FROM %s WHERE id IN (SELECT id FROM %s WHERE %s LIMIT %d)",
		table, table, cond, batch)
	var total int64
	for {
		res := gdb.WithContext(ctx).Exec(stmt, args...)
		if res.Error != nil {
			return total, res.Error
		}
		total += res.RowsAffected
		if res.RowsAffected < int64(batch) {
			return total, nil
		}
	}
}
