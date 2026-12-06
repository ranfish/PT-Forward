package api

// §59.608 专项锚（审计 24 案·刀2 双锚）：日志端点句柄生命周期。
// 案源：docs/代码质量审计/24-日志端点句柄泄漏.md——handleListLogs 循环内
// 函数级 defer 累积（V-02）+ gz 底层 gf 成功路径永不关闭（V-01·gzip.Reader.
// Close 不关底层 reader·标准库 gunzip.go:287 明示）。
// 刀1=闭包收口+gz 双关。本文件：端到端 fd 探针两场景 + go/ast 静态双形态锚。
// fd 探针姿势沿用取证（evidence/log-handle-leak-repro.txt）：chdir 临时目录
// 构造 60 份日志·直调生产 ServeHTTP·50µs 采样 /proc/self/fd。锚测试常驻同包
// ——chdir 必须经 t.Cleanup 复位 cwd（取证测试即删没踩的坑·logDir 是相对路径）。

import (
	"compress/gzip"
	"go/ast"
	"go/parser"
	"go/token"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"sync/atomic"
	"testing"
	"time"

	"go.uber.org/zap"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func countFD24() int {
	ents, err := os.ReadDir("/proc/self/fd")
	if err != nil {
		return -1
	}
	return len(ents)
}

// newHandler24 构造生产 SystemHandler（handleListLogs 不触 DB/clientMgr——
// 传内存库保构造稳妥）。构造在 base 测量之前完成，避免其 fd 混入请求窗口。
func newHandler24(t *testing.T) *SystemHandler {
	t.Helper()
	db, err := gorm.Open(sqlite.Open("file:" + t.Name() + "?mode=memory&cache=shared"), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	return NewSystemHandler("test", db, nil, zap.NewNop())
}

// setupLogs24 构造 60 份日志（gz=true 产 .log.gz·否则 .log）并 chdir 进临时
// 目录（t.Cleanup 复位 cwd）。每份 100 行——拉长请求窗口保障 50µs 采样命中。
func setupLogs24(t *testing.T, gz bool) {
	t.Helper()
	dir := t.TempDir()
	logDir := filepath.Join(dir, "logs")
	if err := os.MkdirAll(logDir, 0o755); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 60; i++ {
		name := filepath.Join(logDir, "pt-forward-2026-10-0"+string(rune('0'+i/10))+string(rune('0'+i%10))+".log")
		var content []byte
		for j := 0; j < 10; j++ {
			content = append(content, []byte(`{"level":"info","msg":"line"}`+"\n")...)
		}
		if gz {
			f, err := os.Create(name + ".gz")
			if err != nil {
				t.Fatal(err)
			}
			gw := gzip.NewWriter(f)
			if _, err := gw.Write(content); err != nil {
				t.Fatal(err)
			}
			if err := gw.Close(); err != nil {
				t.Fatal(err)
			}
			if err := f.Close(); err != nil {
				t.Fatal(err)
			}
		} else if err := os.WriteFile(name, content, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	orig, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(orig) })
}

// fdProbe24 三点测量：base（请求前·先 runtime.GC 两轮沉淀前场测试的
// finalizer）→ peak（请求期间 50µs 采样最大值·sampler 自身 ReadDir 持 1 个
// 目录 fd 已计入容差）→ after（返回后·等 sampler 退出再测——防其残留目录
// fd 污染）。
func fdProbe24(t *testing.T, h *SystemHandler) (base, peak, after int) {
	t.Helper()
	runtime.GC()
	runtime.GC()
	time.Sleep(2 * time.Millisecond)
	base = countFD24()

	var peakV atomic.Int64
	done := make(chan struct{})
	exited := make(chan struct{})
	go func() {
		defer close(exited)
		for {
			select {
			case <-done:
				return
			default:
			}
			if n := countFD24(); n > int(peakV.Load()) {
				peakV.Store(int64(n))
			}
			time.Sleep(50 * time.Microsecond)
		}
	}()

	req := httptest.NewRequest(http.MethodGet, "/api/v1/system/logs?limit=1000", nil)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("status=%d body=%.200s", w.Code, w.Body.String())
	}

	close(done)
	<-exited
	after = countFD24()
	peak = int(peakV.Load())
	t.Logf("[fd] base=%d peak=%d after=%d", base, peak, after)
	return base, peak, after
}

// 探针1: gz 场景——60 份 .log.gz。原基线 after-base=60（V-01 滞留）+peak-base
// =60（V-02 峰值）。刀1 修复后：after-base≤5 且 peak-base≤5（闭包内每轮即关）。
func Test24_GzipFDNotRetained(t *testing.T) {
	setupLogs24(t, true)
	base, peak, after := fdProbe24(t, newHandler24(t))
	if after-base > 5 {
		t.Errorf("gz after-base=%d 应≤5（V-01 底层 gf 修复·原基线滞留 60）", after-base)
	}
	if peak-base > 5 {
		t.Errorf("gz peak-base=%d 应≤5（V-02 循环内即关·原基线峰值 60）", peak-base)
	}
}

// 探针2: plain 场景——60 份 .log（正例锚：原基线 after-base=0·容差 5 防跨测试
// finalizer 抖动·负向泄漏 60 仍远超容差必红）。
func Test24_PlainFDProfileZero(t *testing.T) {
	setupLogs24(t, false)
	base, peak, after := fdProbe24(t, newHandler24(t))
	if after-base > 5 {
		t.Errorf("plain after-base=%d 应≤5（正例基线 0·函数级 defer 返回时执行）", after-base)
	}
	if peak-base > 5 {
		t.Errorf("plain peak-base=%d 应≤5（V-02 循环内即关）", peak-base)
	}
}

// find24HandleListLogs 解析 system_handler.go 并定位 handleListLogs FuncDecl。
func find24HandleListLogs(t *testing.T) (*token.FileSet, *ast.FuncDecl) {
	t.Helper()
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "system_handler.go", nil, 0)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	for _, d := range f.Decls {
		if fd, ok := d.(*ast.FuncDecl); ok && fd.Name.Name == "handleListLogs" {
			return fset, fd
		}
	}
	t.Fatal("handleListLogs 未找到")
	return nil, nil
}

// find24Closure 定位 for 直接体内的立即调用闭包（函数体内首个 FuncLit——
// 刀1 形态下即循环体闭包）。
func find24Closure(fd *ast.FuncDecl) *ast.FuncLit {
	var closure *ast.FuncLit
	ast.Inspect(fd.Body, func(n ast.Node) bool {
		if fl, ok := n.(*ast.FuncLit); ok {
			closure = fl
			return false
		}
		return true
	})
	return closure
}

// 静态锚形态1（V-02）：handleListLogs 函数体内任何 for 的直接语句体内不得
// 出现 defer（不下降进 FuncLit——闭包内的 defer 是修复本体·inner for-j 也
// 在闭包内）。阴性 C（for 直接体注入裸 defer）会被本锚点名。
func Test24_StaticNoDeferInForDirectBody(t *testing.T) {
	fset, fd := find24HandleListLogs(t)
	ast.Inspect(fd.Body, func(n ast.Node) bool {
		switch v := n.(type) {
		case *ast.FuncLit:
			return false // 闭包内部不在本锚管辖（defer 是修复本体）
		case *ast.ForStmt:
			for _, s := range v.Body.List {
				if ds, ok := s.(*ast.DeferStmt); ok {
					t.Errorf("for 直接语句体内出现 defer（%s）——defer 必须落在闭包内", fset.Position(ds.Pos()))
				}
			}
		}
		return true
	})
}

// 静态锚形态2（V-01）：循环体闭包必须对 gf 与 gz 各注册一个 defer 关闭；且
// gf 的 Close 只允许出现在 DeferStmt 子树内（原 :239 手动 Close 形态禁止回潮）。
func Test24_StaticGzDoubleClose(t *testing.T) {
	fset, fd := find24HandleListLogs(t)
	closure := find24Closure(fd)
	if closure == nil {
		t.Fatal("未找到循环体闭包 func(path string){...}(matches[i])")
	}
	// 1. 收集 DeferStmt 子树中的 Close 调用接收者
	deferCloses := map[string]bool{}
	ast.Inspect(closure, func(n ast.Node) bool {
		if ds, ok := n.(*ast.DeferStmt); ok {
			ast.Inspect(ds, func(m ast.Node) bool {
				if ce, ok := m.(*ast.CallExpr); ok {
					if sel, ok := ce.Fun.(*ast.SelectorExpr); ok && sel.Sel.Name == "Close" {
						if id, ok := sel.X.(*ast.Ident); ok {
							deferCloses[id.Name] = true
						}
					}
				}
				return true
			})
		}
		return true
	})
	if !deferCloses["gf"] {
		t.Error("gz 分支缺 defer gf.Close()（V-01 修复本体——底层句柄显式关闭）")
	}
	if !deferCloses["gz"] {
		t.Error("gz 分支缺 defer gz.Close()（包装层关闭）")
	}
	// 2. gf 的 Close 不得出现在 DeferStmt 之外（手动 Close 形态回潮）
	ast.Inspect(closure, func(n ast.Node) bool {
		if _, ok := n.(*ast.DeferStmt); ok {
			return false // defer 子树是合法位置
		}
		if ce, ok := n.(*ast.CallExpr); ok {
			if sel, ok := ce.Fun.(*ast.SelectorExpr); ok && sel.Sel.Name == "Close" {
				if id, ok := sel.X.(*ast.Ident); ok && id.Name == "gf" {
					t.Errorf("gf.Close() 出现在非 defer 位置（%s）——手动 Close 形态回潮", fset.Position(ce.Pos()))
				}
			}
		}
		return true
	})
}
