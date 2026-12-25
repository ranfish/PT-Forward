package db

import (
	"fmt"
	"time"

	"go.uber.org/zap"
	"gorm.io/gorm"
)

// QuickCheck §59.807 刀2: SQLite 库启动自检——PRAGMA quick_check(1)（大库
// 秒级：只查 btree 页结构，不查索引一致性——早发现「database disk image
// is malformed」类损坏，终结「crash loop 撞 AutoMigrate 报 migration 失败」
// 的误导形态（12/249 WAL-Reset 案：损坏后带病运行数小时才爆、爆点报错
// 指向 migration 而非库本身）。main.go 在 AutoMigrate 之前调用。
//
// 语义：首行 "ok" = 健康（nil）；非 ok / 查询错误 = 损坏（error 携带
// quick_check 的具体描述行——页号/错误类型）。空库（全新部署）quick_check
// 同样返回 "ok"（无表也合法——AutoMigrate 随后建表）。
func QuickCheck(db *gorm.DB, log *zap.Logger) error {
	if db == nil {
		return nil
	}
	start := time.Now()
	var firstRow string
	if err := db.Raw("PRAGMA quick_check(1)").Scan(&firstRow).Error; err != nil {
		return fmt.Errorf("数据库自检失败（库无法读取）: %w", err)
	}
	elapsed := time.Since(start)
	if firstRow != "ok" {
		return fmt.Errorf("数据库文件已损坏（quick_check: %s）——请从备份恢复或重建数据库；损坏常见于异常断电或 SQLite 竞态缺陷（v0.0.2047 前版本）", firstRow)
	}
	if log != nil {
		log.Info("db quick_check passed", zap.Duration("elapsed", elapsed))
	}
	return nil
}
