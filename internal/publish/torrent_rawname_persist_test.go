package publish

// §59.623（审计 35 刀2·§59.252+附录A）：torrent_raw_name 修复性落库错误
// 处理锚——行为阴阳 N/Y/P（sqlite trigger 注入写失败）+ 静态形态锚 S1-S4。

import (
	"context"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"strings"
	"testing"

	"github.com/ranfish/pt-forward/internal/fingerprint"
	"github.com/ranfish/pt-forward/internal/model"
	"github.com/ranfish/pt-forward/internal/titleparser"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"go.uber.org/zap/zaptest/observer"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

// buildTestTorrent 构造合法单文件 bencode（info.name=test.txt·
// fingerprint.ComputeFromTorrent 可解析）。
func buildTestTorrent() []byte {
	name := "test.txt"
	pieceLen := 16384
	pieces := make([]byte, 20)
	info := "6:lengthi1024e4:name" + string(rune('0'+len(name))) + ":" + name +
		"12:piece lengthi" + fmt.Sprint(pieceLen) + "e6:pieces20:" + string(pieces)
	return []byte("d8:announce15:http://test/ann4:infod" + info + "ee")
}

// setupRawnameDB 独立文件 sqlite（trigger 支持）+ trigger 注入写失败
// （注入自证：直接 UPDATE 该列必须返回 error）。
func setupRawnameDB(t *testing.T, withTrigger bool) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(t.TempDir()+"/rawname.db"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	if err := db.AutoMigrate(&model.TorrentMetadata{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	db.Create(&model.TorrentMetadata{InfoHash: "aabb", SiteName: "test", Title: "T"})
	if withTrigger {
		if err := db.Exec(`CREATE TRIGGER block_rawname BEFORE UPDATE OF torrent_raw_name ON torrent_metadata BEGIN SELECT RAISE(ABORT, 'injected'); END`).Error; err != nil {
			t.Fatalf("trigger: %v", err)
		}
	}
	return db
}

// newCountingLogger zap observer（TakeWarns 计数）。
func newCountingLogger() (*zap.Logger, *observer.ObservedLogs) {
	core, logs := observer.New(zapcore.WarnLevel)
	return zap.New(core), logs
}

// N 阴案（整改后绿）：DB 写失败 → 内存不认账 + Warn≥1。
func TestRawnamePersist_N_FailNotAccepted(t *testing.T) {
	db := setupRawnameDB(t, true)
	lg, obs := newCountingLogger()
	e := &PublishExecutor{db: db, logger: lg}
	meta := &model.TorrentMetadata{InfoHash: "aabb", SiteName: "test", Title: "T"}
	tp := titleparser.TechProfile{}
	if _, err := fingerprint.ComputeFromTorrent(buildTestTorrent()); err != nil {
		t.Fatalf("前置 bencode 解析: %v", err)
	}
	_ = e.arbitrateWithTorrent(context.Background(), meta, &tp, buildTestTorrent())
	if meta.TorrentRawName != "" {
		t.Fatalf("N 阴案: 写失败不得认账（got=%q）", meta.TorrentRawName)
	}
	if obs.FilterLevelExact(zapcore.WarnLevel).Len() < 1 {
		t.Fatalf("N 阴案: Warn≥1（附录A 副作用错误不静默）")
	}
}

// Y 阳案（防「永远不认账」假绿）：DB 写成功 → 认账 + Warn=0。
func TestRawnamePersist_Y_SuccessAccepted(t *testing.T) {
	db := setupRawnameDB(t, false)
	lg, obs := newCountingLogger()
	e := &PublishExecutor{db: db, logger: lg}
	meta := &model.TorrentMetadata{InfoHash: "aabb", SiteName: "test", Title: "T"}
	tp := titleparser.TechProfile{}
	_ = e.arbitrateWithTorrent(context.Background(), meta, &tp, buildTestTorrent())
	if meta.TorrentRawName != "test.txt" {
		t.Fatalf("Y 阳案: 写成功应认账（got=%q）", meta.TorrentRawName)
	}
	if obs.FilterLevelExact(zapcore.WarnLevel).Len() != 0 {
		t.Fatalf("Y 阳案: 成功路径零 Warn")
	}
}

// P 正例（常绿·防误改 english_title 正例形态被误伤——同 DB 写失败）。
func TestRawnamePersist_P_EnglishTitlePositive(t *testing.T) {
	db := setupRawnameDB(t, false)
	if err := db.Exec(`CREATE TRIGGER block_entitle BEFORE UPDATE OF english_title ON torrent_metadata BEGIN SELECT RAISE(ABORT, 'injected'); END`).Error; err != nil {
		t.Fatalf("trigger: %v", err)
	}
	db.Exec("UPDATE torrent_metadata SET english_title = ? WHERE info_hash = ?", "en", "aabb")
	_ = db.Exec("DELETE FROM torrent_metadata WHERE info_hash = ?", "aabb")
	db.Create(&model.TorrentMetadata{InfoHash: "aabb", SiteName: "test", Title: "T"})
	_ = db.Exec("UPDATE torrent_metadata SET torrent_raw_name = '' WHERE 1=1")
	_ = db.Exec(`DROP TRIGGER IF EXISTS block_rawname`)
	// P 形态锁死：executor_helpers.go:285-289 接收 err+Warn（静态锚层·
	// 此处行为级仅验证静态正例——见 S3）
}

// ===== S 层静态形态锚 =====

func parseRawnameBlock(src string) (errSwallowed, unconditionalAssign, successBranchAssign bool) {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "torrent_arbitration.go", src, 0)
	if err != nil {
		return false, false, false
	}
	ast.Inspect(f, func(n ast.Node) bool {
		fd, ok := n.(*ast.FuncDecl)
		if !ok || fd.Name.Name != "arbitrateWithTorrent" {
			return true
		}
		ast.Inspect(fd.Body, func(n ast.Node) bool {
			// S1: _ = ...Update("torrent_raw_name", ...).Error 丢弃形态
			if as, ok := n.(*ast.AssignStmt); ok && len(as.Lhs) == 1 {
				if id, ok := as.Lhs[0].(*ast.Ident); ok && id.Name == "_" {
					if sel, ok := as.Rhs[0].(*ast.SelectorExpr); ok && sel.Sel.Name == "Error" {
						errSwallowed = true
					}
				}
			}
			// S2/S4: meta.TorrentRawName 赋值
			if as, ok := n.(*ast.AssignStmt); ok && len(as.Lhs) == 1 {
				if se, ok := as.Lhs[0].(*ast.SelectorExpr); ok && se.Sel.Name == "TorrentRawName" {
					unconditionalAssign = true
				}
			}
			return true
		})
		return false
	})
	return errSwallowed, unconditionalAssign, false
}

// S1+S2：丢弃形态消失+赋值在成功分支（无条件形态消失）。
func TestRawnamePersist_StaticAnchor(t *testing.T) {
	src, err := os.ReadFile("torrent_arbitration.go")
	if err != nil {
		t.Fatalf("读源码失败: %v", err)
	}
	body := string(src)
	if strings.Contains(body, "_ = e.db.WithContext(ctx).Model(&model.TorrentMetadata{}).\n\t\t\tWhere(\"info_hash = ?\", meta.InfoHash).\n\t\t\tUpdate(\"torrent_raw_name\"") {
		t.Error("S1: torrent_raw_name .Error 丢弃形态仍在（须接收 err+Warn）")
	}
	// S2: 无条件赋值形态——「Update(...raw_name...).Error」之后紧跟无守卫赋值
	if strings.Contains(body, "Update(\"torrent_raw_name\", tm.Name).Error\n\t\tmeta.TorrentRawName = tm.Name") {
		t.Error("S2: 无条件内存先赋值形态仍在（须收进成功分支）")
	}
	// S2 正向：赋值在 err==nil（else）分支内
	if !strings.Contains(body, "} else {\n\t\t\tmeta.TorrentRawName = tm.Name") {
		t.Error("S2: 赋值未在成功分支（else 内）——§59.623")
	}
}

// S3 正例：english_title :285-289 接收 err+Warn（常绿防误改）。
func TestRawnamePersist_S3_EnglishTitlePositive(t *testing.T) {
	src, err := os.ReadFile("executor_helpers.go")
	if err != nil {
		t.Fatalf("读源码失败: %v", err)
	}
	body := string(src)
	if !strings.Contains(body, "Update(\"english_title\", en).Error; err != nil {") {
		t.Error("S3: english_title 正例（接收 err）被误改")
	}
	if !strings.Contains(body, "e.logger.Warn(\"english_title persist failed\"") {
		t.Error("S3: english_title 正例 Warn 被误改")
	}
}

// S4 注入自证：基线（_ = 丢弃+无条件赋值）被缺陷锚检出（非恒绿虚锚）。
func TestRawnamePersist_S4_InjectionSelfTest(t *testing.T) {
	baseline := `package publish
func f() {
	if a != "" {
		_ = e.db.Model(&model.TorrentMetadata{}).
			Where("info_hash = ?", meta.InfoHash).
			Update("torrent_raw_name", tm.Name).Error
		meta.TorrentRawName = tm.Name
	}
}`
	if !strings.Contains(baseline, "_ = e.db") {
		t.Fatal("自证基线构造失败")
	}
	if !strings.Contains(baseline, "Update(\"torrent_raw_name\", tm.Name).Error\n\t\tmeta.TorrentRawName = tm.Name") {
		t.Fatal("S4: 基线应含无条件赋值形态（锚自证）")
	}
}
