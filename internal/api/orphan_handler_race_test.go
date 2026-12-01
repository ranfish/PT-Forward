package api

// §59.618（审计 32 刀2 锚）：handleScan 解锁后读共享字段竞态 + F-02
// Scanner.SetIgnoredPaths map 竞态（用户裁决并入）——-race 行为锚 +
// go/ast 静态位置锚。零值 orphan.Scanner（provider=nil 早返回空结果）
// 直驱生产 handler（真实组件离线驱动测试法·§59.338）。

import (
	"go/ast"
	"go/parser"
	"go/token"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ranfish/pt-forward/internal/orphan"
	"go.uber.org/zap"
)

func newRaceTestHandler() *OrphanHandler {
	sc := orphan.NewScanner(nil, nil, zap.NewNop()) // provider=nil → scan 早返回空结果
	return NewOrphanHandler(sc, nil, nil, nil, zap.NewNop())
}

func scanRequest() *http.Request {
	return httptest.NewRequest(http.MethodPost, "/api/v1/orphans/scan", nil)
}

// 阴案 A（整改后绿·整改前 -race 检出 :108 写/:114 读 DATA RACE）：
// handleScan 并发 + 同构锁内写 scannedAt——快照后零告警。
func TestOrphanScan_RaceUnlockedRead(t *testing.T) {
	h := newRaceTestHandler()
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		for i := 0; i < 2000; i++ {
			h.handleScan(httptest.NewRecorder(), scanRequest())
		}
	}()
	go func() {
		defer wg.Done()
		for i := 0; i < 2000; i++ {
			h.mu.Lock() // 与 handleScan :105-109 完全同构的锁内写
			h.lastResults = nil
			h.lastSkipped = nil
			h.scannedAt = time.Now()
			h.mu.Unlock()
		}
	}()
	wg.Wait()
}

// 阴案 A2（F-02·用户裁决并入·整改后零告警）：3 个真实 handleScan 并发
// 2000×3——原检出 scanner.go:28 写/写竞态（fatal 级）·写侧持锁整体替换后零。
func TestOrphanScan_RaceSetIgnoredPaths(t *testing.T) {
	h := newRaceTestHandler()
	var wg sync.WaitGroup
	for g := 0; g < 3; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 2000; i++ {
				h.handleScan(httptest.NewRecorder(), scanRequest())
			}
		}()
	}
	wg.Wait()
}

// 正例 P（常绿·防误改正例）：handleList 的 RLock 读并发锁内写——零告警。
func TestOrphanList_RaceRLock(t *testing.T) {
	h := newRaceTestHandler()
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		for i := 0; i < 2000; i++ {
			h.handleList(httptest.NewRecorder(), scanRequest())
		}
	}()
	go func() {
		defer wg.Done()
		for i := 0; i < 2000; i++ {
			h.mu.Lock()
			h.scannedAt = time.Now()
			h.mu.Unlock()
		}
	}()
	wg.Wait()
}

// 阳案 B（形态标杆·测试内同构修复版）：锁内快照+锁外局部值——零告警。
func TestOrphanScan_SnapshotFixed(t *testing.T) {
	h := newRaceTestHandler()
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		for i := 0; i < 2000; i++ {
			h.mu.Lock()
			h.lastResults = nil
			scannedAt := time.Now() // 同构：锁内快照
			h.scannedAt = scannedAt
			h.mu.Unlock()
			_ = scannedAt // 锁外只读局部值
		}
	}()
	go func() {
		defer wg.Done()
		for i := 0; i < 2000; i++ {
			h.mu.Lock()
			h.scannedAt = time.Now()
			h.mu.Unlock()
		}
	}()
	wg.Wait()
}

// ===== S 层静态位置锚（go/ast）=====

// parseScannedAtExpr 解析 handler 的 Success map 中 scanned_at 取值表达式：
// 返回（取值文本·是否裸读 h.scannedAt·是否在锁区间内）。
// 锁区间判定：Unlock/RUnlock 调用 Pos 之后=锁外（位置敏感——同文件
// handleList 有 RLock 弱锚会假绿）。
func parseScannedAtExpr(src, funcName string) (expr string, bareRead bool, inLock bool) {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "orphan_handler.go", src, 0)
	if err != nil {
		return "", false, false
	}
	ast.Inspect(f, func(n ast.Node) bool {
		fd, ok := n.(*ast.FuncDecl)
		if !ok || fd.Name.Name != funcName {
			return true
		}
		var lockEnd, unlockPos token.Pos
		deferUnlock := false
		ast.Inspect(fd.Body, func(n ast.Node) bool {
			if ds, ok := n.(*ast.DeferStmt); ok {
				if ce, ok := ds.Call.Fun.(*ast.SelectorExpr); ok {
					switch ce.Sel.Name {
					case "Unlock", "RUnlock":
						deferUnlock = true // §59.618: defer 释放点按函数末尾计（文档口径）
					}
				}
			}
			if ce, ok := n.(*ast.CallExpr); ok {
				if se, ok := ce.Fun.(*ast.SelectorExpr); ok {
					switch se.Sel.Name {
					case "Lock", "RLock":
						if !lockEnd.IsValid() {
							lockEnd = ce.End()
						}
					case "Unlock", "RUnlock":
						if !ce.Pos().IsValid() || unlockPos == token.NoPos || ce.Pos() < unlockPos {
							unlockPos = ce.Pos()
						}
					}
				}
			}
			if kv, ok := n.(*ast.KeyValueExpr); ok {
				if key, ok := kv.Key.(*ast.BasicLit); ok && key.Value == `"scanned_at"` {
					switch v := kv.Value.(type) {
					case *ast.SelectorExpr:
						if x, ok := v.X.(*ast.Ident); ok && x.Name == "h" && v.Sel.Name == "scannedAt" {
							expr = "h.scannedAt"
							bareRead = true
						}
					case *ast.Ident:
						expr = v.Name // 局部快照标识符
					}
					if lockEnd.IsValid() && (deferUnlock || (unlockPos.IsValid() && kv.Pos() > lockEnd && kv.Pos() < unlockPos)) {
						inLock = true
					}
				}
			}
			return true
		})
		return false
	})
	return expr, bareRead, inLock
}

// 静态锚 A（handleScan）+P（handleList 正例）。
func TestOrphanScan_StaticAnchor(t *testing.T) {
	src, err := os.ReadFile("orphan_handler.go")
	if err != nil {
		t.Fatalf("读源码失败: %v", err)
	}
	// A：handleScan 的 scanned_at 应为局部快照（非 h.scannedAt 裸读）
	exprA, bareA, _ := parseScannedAtExpr(string(src), "handleScan")
	if bareA {
		t.Errorf("A: handleScan scanned_at 裸读 h.scannedAt（%q·审计 32 刀1 整改锚）", exprA)
	}
	if exprA == "" {
		t.Error("A: handleScan scanned_at 取值表达式未解析到")
	}
	// P：handleList 的 scanned_at 为 h.scannedAt 且在 RLock 区间内（正例）
	exprP, bareP, inLockP := parseScannedAtExpr(string(src), "handleList")
	if !bareP || exprP != "h.scannedAt" {
		t.Errorf("P: handleList 正例形态被改（expr=%q bare=%v——须 h.scannedAt）", exprP, bareP)
	}
	if !inLockP {
		t.Error("P: handleList scanned_at 不在 RLock 区间（正例防误删）")
	}
}

// S 注入自证：基线（裸读）解析红→注入局部快照后解析绿（非恒红虚锚）。
func TestOrphanScan_StaticAnchorInjectionSelfTest(t *testing.T) {
	baseline := `package api
func (h *OrphanHandler) handleScan(w http.ResponseWriter, r *http.Request) {
	h.mu.Lock()
	h.scannedAt = time.Now()
	h.mu.Unlock()
	Success(w, map[string]interface{}{"scanned_at": h.scannedAt})
}`
	_, bare, _ := parseScannedAtExpr(baseline, "handleScan")
	if !bare {
		t.Fatal("基线自证失败: 裸读形态应判 bare=true")
	}
	injected := strings.Replace(baseline,
		`Success(w, map[string]interface{}{"scanned_at": h.scannedAt})`,
		`scannedAt := h.scannedAt
	Success(w, map[string]interface{}{"scanned_at": scannedAt})`, 1)
	injected = strings.Replace(injected,
		`h.mu.Unlock()`,
		`h.mu.Unlock()`, 1)
	expr, bare2, _ := parseScannedAtExpr(injected, "handleScan")
	if bare2 || expr == "" {
		t.Fatalf("注入自证失败: bare=%v expr=%q（应局部快照绿）", bare2, expr)
	}
}
