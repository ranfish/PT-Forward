package orphan

// §59.618（审计 32 F-02 刀2 锚·用户裁决并入）：Scanner.SetIgnoredPaths
// 写侧持锁整体替换 + scanDirectory 读侧锁内快照——静态形态锚 S4 + -race
// 行为锚（写/写 + 写/读双形态零告警）。

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"sync"
	"testing"

	"go.uber.org/zap"
)

// S4 静态形态锚：写侧 s.ignoredPaths 赋值在 ignoredMu.Lock/Unlock 区间 +
// scanDirectory 读用局部快照标识符（非 s.ignoredPaths 裸读）。
func TestScannerIgnoredSync_StaticAnchor(t *testing.T) {
	src, err := os.ReadFile("scanner.go")
	if err != nil {
		t.Fatalf("读源码失败: %v", err)
	}
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "scanner.go", src, 0)
	if err != nil {
		t.Fatalf("解析失败: %v", err)
	}
	writeInLock, readSnapshot := false, false
	ast.Inspect(f, func(n ast.Node) bool {
		fd, ok := n.(*ast.FuncDecl)
		if !ok {
			return true
		}
		switch fd.Name.Name {
		case "SetIgnoredPaths":
			var lockEnd, unlockPos token.Pos
				// 两遍遍历：第一遍收集锁区间（Unlock 在 Assign 之后遍历——单遍
			// 判定拿不到后置 Pos·§59.618 锚工程坑）
			ast.Inspect(fd.Body, func(n ast.Node) bool {
				if ce, ok := n.(*ast.CallExpr); ok {
					if se, ok := ce.Fun.(*ast.SelectorExpr); ok {
						// s.ignoredMu.Lock()：Fun=SelectorExpr{X:SelectorExpr{s,ignoredMu}, Sel:Lock}
						muName := ""
						if inner, ok := se.X.(*ast.SelectorExpr); ok {
							muName = inner.Sel.Name
						} else if id, ok := se.X.(*ast.Ident); ok {
							muName = id.Name
						}
						if muName == "ignoredMu" {
							switch se.Sel.Name {
							case "Lock":
								if !lockEnd.IsValid() {
									lockEnd = ce.End()
								}
							case "Unlock":
								unlockPos = ce.Pos()
							}
						}
					}
				}
				return true
			})
			ast.Inspect(fd.Body, func(n ast.Node) bool {
				if as, ok := n.(*ast.AssignStmt); ok {
					for _, l := range as.Lhs {
						if se, ok := l.(*ast.SelectorExpr); ok && se.Sel.Name == "ignoredPaths" {
							if lockEnd.IsValid() && unlockPos.IsValid() && as.Pos() > lockEnd && as.Pos() < unlockPos {
								writeInLock = true
							}
						}
					}
				}
				return true
			})
		case "scanDirectory":
			// 读侧：快照局部名 ignored := s.ignoredPaths（SelectorExpr 赋给 Ident）
			ast.Inspect(fd.Body, func(n ast.Node) bool {
				if as, ok := n.(*ast.AssignStmt); ok && len(as.Lhs) == 1 {
					if id, ok := as.Lhs[0].(*ast.Ident); ok && id.Name == "ignored" {
						if se, ok := as.Rhs[0].(*ast.SelectorExpr); ok && se.Sel.Name == "ignoredPaths" {
							readSnapshot = true
						}
					}
				}
				// 裸读防御：函数体内不得再有 s.ignoredPaths[...] 索引读
				if ix, ok := n.(*ast.IndexExpr); ok {
					if se, ok := ix.X.(*ast.SelectorExpr); ok && se.Sel.Name == "ignoredPaths" {
						if x, ok := se.X.(*ast.Ident); ok && x.Name == "s" {
							t.Error("S4: scanDirectory 仍有 s.ignoredPaths 裸读（须锁内快照局部名）")
						}
					}
				}
				return true
			})
		}
		return true
	})
	if !writeInLock {
		t.Error("S4: SetIgnoredPaths 写不在 ignoredMu.Lock/Unlock 区间（写侧持锁整体替换）")
	}
	if !readSnapshot {
		t.Error("S4: scanDirectory 缺锁内快照（ignored := s.ignoredPaths）")
	}
}

// -race 行为锚：并发 SetIgnoredPaths（写/写）+ 并发快照读（写/读）——零告警。
func TestScannerIgnoredSync_Race(t *testing.T) {
	s := NewScanner(nil, nil, zap.NewNop())
	var wg sync.WaitGroup
	for g := 0; g < 3; g++ {
		wg.Add(1)
		go func(g int) {
			defer wg.Done()
			for i := 0; i < 2000; i++ {
				s.SetIgnoredPaths([]string{"/path/a", "/path/b"})
			}
		}(g)
	}
	// 并发读（快照同构 scanDirectory 消费形态）
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 0; i < 2000; i++ {
			s.ignoredMu.RLock()
			ignored := s.ignoredPaths
			s.ignoredMu.RUnlock()
			if ignored != nil {
				_ = ignored["/path/a"]
			}
		}
	}()
	wg.Wait()
}
