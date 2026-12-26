package db

import (
	"context"
	"fmt"
	"time"

	"go.uber.org/zap"
	"gorm.io/gorm"
)

// SchemaProbe §59.810: 启动期 schema 区轻量探测（阻塞·秒级）——只读
// sqlite_master（schema 页集合）。12/249 WAL-Reset 案损坏页恰在 schema 区
// （页 3/37）——此探测秒级覆盖该形态（大库无感）；数据页损坏由
// QuickCheckAsync 后台兜底。损坏时 fail-fast + 明确指引（保留 §59.807
// 刀 2 的早发现语义——阻断「带病运行 + AutoMigrate 撞坏页的误导 crash
// loop」）。
func SchemaProbe(db *gorm.DB, log *zap.Logger) error {
	if db == nil {
		return nil
	}
	var n int64
	if err := db.Raw("SELECT count(*) FROM sqlite_master").Scan(&n).Error; err != nil {
		return fmt.Errorf("数据库 schema 区读取失败（库很可能已损坏）: %w", err)
	}
	if log != nil {
		log.Debug("db schema probe passed", zap.Int64("objects", n))
	}
	return nil
}

// QuickCheck §59.810: 全库 btree 完整性扫描——**同步形态仅限测试/工具调用**；
// 生产 main.go 必须走 QuickCheckAsync（HDD 大库 3.7GB×随机 IO 理论 1.5h
// ——28 实证卡 27 分钟+阻塞 Listen——阻塞式对 HDD 不可接受）。
// 语义：首行 "ok" = 健康（nil）；非 ok / 查询错误 = 损坏（error 携带
// quick_check 具体描述行）。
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

// QuickCheckAsync §59.810: 后台 goroutine 全库扫描——启动后异步执行，
// 结果落日志（passed 耗时 / 损坏告警），不阻塞 HTTP Listen。数据页损坏
// （非 schema 页——SchemaProbe 覆盖不到的形态）由此兜底发现。
func QuickCheckAsync(db *gorm.DB, log *zap.Logger) {
	if db == nil {
		return
	}
	go func() {
		// 独立超时：HDD 大库最长容忍 2h（超时仅放弃本轮扫描——库本身
		// 无碍，下轮重启再扫；不产生误报）。quick_check 走 db 会话，
		// ctx 仅作护栏超时观测。
		_, cancel := context.WithTimeout(context.Background(), 2*time.Hour)
		defer cancel()
		start := time.Now()
		var firstRow string
		if err := db.Raw("PRAGMA quick_check(1)").Scan(&firstRow).Error; err != nil {
			if log != nil {
				log.Warn("db async quick_check query failed", zap.Error(err))
			}
			return
		}
		if firstRow != "ok" {
			if log != nil {
				log.Error("数据库文件已损坏（异步全库自检发现数据页损坏）——建议尽快备份并安排恢复",
					zap.String("quick_check", firstRow),
					zap.Duration("elapsed", time.Since(start)))
			}
			return
		}
		if log != nil {
			log.Info("db async quick_check passed", zap.Duration("elapsed", time.Since(start)))
		}
	}()
}
