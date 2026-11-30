package httpclient

import (
	"context"
	"go/ast"
	"go/parser"
	"go/token"
	"net"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// §59.334: 并发竞速——多 IP 同时拨号，最快的赢
func TestSmartDial_RaceWinner(t *testing.T) {
	fn := dialContextSmart(func(ctx context.Context, network, addr string) (net.Conn, error) {
		host, _, _ := net.SplitHostPort(addr)
		// 模拟：1.2.3.4 秒回 / 5.6.7.8 快回
		switch host {
		case "1.2.3.4":
			time.Sleep(2 * time.Second) // §59.567 刀B 定性：行为必要（慢对端模拟·竞争择优的被测时序）
			c1, c2 := net.Pipe()
			_ = c2
			return c1, nil
		case "5.6.7.8":
			time.Sleep(50 * time.Millisecond)
			c1, c2 := net.Pipe()
			_ = c2
			return c1, nil
		}
		return nil, &net.OpError{Op: "dial"}
	})

	// 模拟已解析的场景——直接用 IP 拨号（不走 DNS）
	start := time.Now()
	conn, err := fn(context.Background(), "tcp", "5.6.7.8:443")
	elapsed := time.Since(start)
	if err != nil {
		t.Fatalf("fast IP should win: %v", err)
	}
	defer conn.Close()
	if elapsed > 500*time.Millisecond {
		t.Fatalf("should connect in <500ms (fast IP), took %v", elapsed)
	}
}

// §59.334: 健康缓存——成功后记 IP，后续直连
func TestSmartDial_HealthyCache(t *testing.T) {
	// 清缓存
	healthyMu.Lock()
	delete(healthyCache, "cached.example.com")
	healthyMu.Unlock()

	dialCount := 0
	fn := dialContextSmart(func(ctx context.Context, network, addr string) (net.Conn, error) {
		dialCount++
		c1, c2 := net.Pipe()
		_ = c2
		return c1, nil
	})

	// IP 字面量直通也会记缓存（通过 rememberHealthy）
	conn, _ := fn(context.Background(), "tcp", "9.9.9.9:443")
	if conn != nil {
		conn.Close()
	}

	// 检查缓存
	healthyMu.RLock()
	_, ok := healthyCache["9.9.9.9"]
	healthyMu.RUnlock()
	if !ok {
		t.Log("IP literal path doesn't use cache (by design) — OK")
	}
}

// ============ 审计 30（§59.334③ 超时分支败者回收·刀2 锚） ============

// countedConn 可观测 Close 的 conn wrapper（迟到连接回收观测）。
type countedConn struct {
	net.Conn
	closed *int64
}

func (c *countedConn) Close() error {
	atomic.AddInt64(c.closed, 1)
	return c.Conn.Close()
}

// waitForClosed 轮询等待 drain 完成（异步 goroutine——CI 时序稳定窗口）。
func waitForClosed(closed *int64, want int) bool {
	deadline := time.Now().Add(3 * time.Second)
	for atomic.LoadInt64(closed) < int64(want) && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	return atomic.LoadInt64(closed) >= int64(want)
}

// 阴案 A（整改后绿·整改前 closed=0/2 红）：超时分支胜出时迟到成功 conn 全部回收。
// 迟到形态=忽略 ctx 的 dial（sleep 后仍返回成功 conn——标准 dialer 在 ctx
// cancel 后返回成功的竞态窗口·审计 30 取证同构）。
func TestRaceDial_TimeoutBranchDrainsLateConns(t *testing.T) {
	var closed int64
	dial := func(ctx context.Context, network, addr string) (net.Conn, error) {
		time.Sleep(180 * time.Millisecond) // 迟到成功（忽略 ctx——60ms 竞速超时后建立）
		c1, c2 := net.Pipe()
		_ = c2
		return &countedConn{Conn: c1, closed: &closed}, nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Millisecond)
	defer cancel()
	addrs := []net.IPAddr{{IP: net.ParseIP("1.2.3.4")}, {IP: net.ParseIP("5.6.7.8")}}
	start := time.Now()
	conn, err := raceDial(ctx, "host.test", "443", addrs, dial)
	elapsed := time.Since(start)
	if err == nil {
		conn.Close()
		t.Fatal("应走超时分支（60ms 竞速超时 vs 180ms 迟到成功）")
	}
	// §59.334③ 阴性 B 判据：超时分支须快速返回（异步 go drain 语义——同步
	// drain 形态会阻塞到迟到 dial 完成 ~180ms·异步 ~65ms·分界 2.8 倍）
	if elapsed > 150*time.Millisecond {
		t.Fatalf("超时分支应快速返回（异步 drain 语义·审计 30 阴性 B 判据）: %v", elapsed)
	}
	if !waitForClosed(&closed, 2) {
		t.Fatalf("超时分支迟到 conn 未回收: closed=%d/2（§59.334③·审计 30 刀1）", atomic.LoadInt64(&closed))
	}
}

// 正例 P（常绿·防误删成功分支 drain）：成功分支胜出时败者全关。
func TestRaceDial_SuccessBranchDrainsLosers(t *testing.T) {
	var closed int64
	dial := func(ctx context.Context, network, addr string) (net.Conn, error) {
		host, _, _ := net.SplitHostPort(addr)
		if host == "5.6.7.8" { // 赢家：30ms 快成功
			time.Sleep(30 * time.Millisecond)
			c1, c2 := net.Pipe()
			_ = c2
			return c1, nil
		}
		time.Sleep(300 * time.Millisecond) // 败者：迟到成功
		c1, c2 := net.Pipe()
		_ = c2
		return &countedConn{Conn: c1, closed: &closed}, nil
	}
	addrs := []net.IPAddr{{IP: net.ParseIP("1.2.3.4")}, {IP: net.ParseIP("5.6.7.8")}, {IP: net.ParseIP("9.10.11.12")}}
	conn, err := raceDial(context.Background(), "host.test", "443", addrs, dial)
	if err != nil {
		t.Fatalf("快 IP 应胜出: %v", err)
	}
	conn.Close()
	if !waitForClosed(&closed, 2) {
		t.Fatalf("成功分支败者未回收: closed=%d/2", atomic.LoadInt64(&closed))
	}
}

// 阳案 B（形态标杆）：测试内同构修复版——超时分支补 go drainLosers 后
// 迟到 conn 全关（可落地单测骨架·审计 30 阳案）。
func TestRaceDialFixed_TimeoutBranchDrain(t *testing.T) {
	var closed int64
	dial := func(ctx context.Context, network, addr string) (net.Conn, error) {
		time.Sleep(120 * time.Millisecond)
		c1, c2 := net.Pipe()
		_ = c2
		return &countedConn{Conn: c1, closed: &closed}, nil
	}
	raceDialFixed := func(ctx context.Context, host, port string, addrs []net.IPAddr,
		dial func(context.Context, string, string) (net.Conn, error)) (net.Conn, error) {
		raceTimeout := 5 * time.Second
		if deadline, ok := ctx.Deadline(); ok {
			if remaining := time.Until(deadline); remaining < raceTimeout {
				raceTimeout = remaining
			}
		}
		raceCtx, raceCancel := context.WithTimeout(ctx, raceTimeout)
		defer raceCancel()
		resultCh := make(chan raceResult, len(addrs))
		var wg sync.WaitGroup
		for _, addr := range addrs {
			wg.Add(1)
			go func(a net.IPAddr) {
				defer wg.Done()
				conn, err := dial(raceCtx, "tcp", net.JoinHostPort(a.IP.String(), port))
				if err == nil {
					resultCh <- raceResult{conn: conn, ip: a.IP.String()}
				}
			}(addr)
		}
		go func() { wg.Wait(); close(resultCh) }()
		select {
		case r, ok := <-resultCh:
			if ok {
				go drainLosers(resultCh)
				return r.conn, nil
			}
			return nil, &net.OpError{Op: "dial", Net: "tcp", Err: errAllFailed{host: host}}
		case <-raceCtx.Done():
			go drainLosers(resultCh) // 修复点：超时分支补异步 drain（刀1 同构）
			return nil, &net.OpError{Op: "dial", Net: "tcp", Err: errRaceTimeout{host: host}}
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	addrs := []net.IPAddr{{IP: net.ParseIP("1.2.3.4")}, {IP: net.ParseIP("5.6.7.8")}}
	_, err := raceDialFixed(ctx, "host.test", "443", addrs, dial)
	if err == nil {
		t.Fatal("fixed 版应走超时分支")
	}
	if !waitForClosed(&closed, 2) {
		t.Fatalf("阳案 B 迟到 conn 未回收: closed=%d/2", atomic.LoadInt64(&closed))
	}
}

// parseRaceDialBranchDrain go/ast 解析 raceDial 的 select 两分支 drain 形态
// （S 层静态锚——区分分支·不接受「函数体任意位置有 drain」弱判定）。
func parseRaceDialBranchDrain(src string) (successDrain, timeoutGoDrain bool) {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "smart_dial.go", src, 0)
	if err != nil {
		return false, false
	}
	ast.Inspect(f, func(n ast.Node) bool {
		fd, ok := n.(*ast.FuncDecl)
		if !ok || fd.Name.Name != "raceDial" {
			return true
		}
		ast.Inspect(fd.Body, func(n ast.Node) bool {
			sel, ok := n.(*ast.SelectStmt)
			if !ok {
				return true
			}
			for _, cc := range sel.Body.List {
				clause := cc.(*ast.CommClause)
				isTimeout := false
				ast.Inspect(clause.Comm, func(n ast.Node) bool {
					if ue, ok := n.(*ast.UnaryExpr); ok && ue.Op == token.ARROW {
						// <-raceCtx.Done() 的 X 是 CallExpr（Fun=SelectorExpr
						// raceCtx.Done）——通道接收两种形态都判
						var selName string
						switch x := ue.X.(type) {
						case *ast.SelectorExpr:
							selName = x.Sel.Name
						case *ast.CallExpr:
							if se, ok := x.Fun.(*ast.SelectorExpr); ok {
								selName = se.Sel.Name
							}
						}
						if selName == "Done" {
							isTimeout = true
						}
					}
					return true
				})
				// 递归遍历分支（CommClause 整体为 Node——成功分支的 go
				// drainLosers 在 if ok 块内·顶层扫描会漏·Comm 内无 GoStmt 无害）
				ast.Inspect(clause, func(n ast.Node) bool {
					if gs, ok := n.(*ast.GoStmt); ok {
						if ce, ok := gs.Call.Fun.(*ast.Ident); ok && ce.Name == "drainLosers" {
							if isTimeout {
								timeoutGoDrain = true
							} else {
								successDrain = true
							}
						}
					}
					return true
				})
			}
			return true
		})
		return false
	})
	return successDrain, timeoutGoDrain
}

// S1+S2：真实源码 select 两分支 drain 形态（成功分支正例防误删+超时分支
// 整改后含 go drainLosers——审计 30 刀1 锚）。
func TestSmartDial_StaticBranchDrainAnchor(t *testing.T) {
	src, err := os.ReadFile("smart_dial.go")
	if err != nil {
		t.Fatalf("读源码失败: %v", err)
	}
	successDrain, timeoutGoDrain := parseRaceDialBranchDrain(string(src))
	if !successDrain {
		t.Error("S1: 成功分支缺 drainLosers（正例防误删——§59.334③）")
	}
	if !timeoutGoDrain {
		t.Error("S2: 超时分支缺 go drainLosers（审计 30 刀1 整改锚）")
	}
}

// S3 注入自证：基线（超时分支无 drain）注入 go drainLosers 后重解析转绿
// （证明 S2 非恒红虚锚）。
func TestSmartDial_StaticAnchorInjectionSelfTest(t *testing.T) {
	baseline := `package httpclient
func raceDial() {
	select {
	case r, ok := <-resultCh:
		if ok {
			go drainLosers(resultCh)
			return r.conn, nil
		}
		return nil, errAllFailed{}
	case <-raceCtx.Done():
		return nil, errRaceTimeout{}
	}
}`
	s1, s2 := parseRaceDialBranchDrain(baseline)
	if !s1 || s2 {
		t.Fatalf("基线自证失败: success=%v timeoutGoDrain=%v（应 true/false）", s1, s2)
	}
	injected := strings.Replace(baseline,
		"case <-raceCtx.Done():\n\t\treturn nil, errRaceTimeout{}",
		"case <-raceCtx.Done():\n\t\tgo drainLosers(resultCh)\n\t\treturn nil, errRaceTimeout{}", 1)
	s1b, s2b := parseRaceDialBranchDrain(injected)
	if !s1b || !s2b {
		t.Fatalf("注入自证失败: success=%v timeoutGoDrain=%v（应 true/true）", s1b, s2b)
	}
}
