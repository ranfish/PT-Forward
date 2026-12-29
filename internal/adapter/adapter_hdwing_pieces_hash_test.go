package adapter

// §59.620/§59.835（hdwing.md §5.8）瓷器 pieces-hash 辅种 API 站特化锚：
// 独立域+Bearer+<hash> 映射响应（DATA 单对象兼容）·≤100 数组批量+切块·
// 特化路由（hdwing 走专用/其它 NP 站走通用）。

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/ranfish/pt-forward/internal/model"
	"go.uber.org/zap"
)

type hdwingPiecesHashReqBody struct {
	PiecesHash        []string `json:"pieces_hash"`
	ReturnDownloadURL bool     `json:"return_download_url"`
}

func hdwingAPITestConfig(apiBase string) *model.SiteConfig {
	return &model.SiteConfig{
		Domain:  "hdwing.org",
		Passkey: "testpasskey0123456789abcdef012345",
		// APIDomain 指向 httptest（回退阀字段复用——测试注入）
		APIDomain: apiBase,
	}
}

func newHdwingNexus(t *testing.T) *NexusPHPAdapter {
	t.Helper()
	return NewNexusPHPAdapter(NewHTTPDoer(), zap.NewNop())
}

// 命中：ret=0+data.<pieces_hash> 映射（实测形态·2026-12-01 843248 端到端
// 验证）+ DATA 键兼容（用户规范示例形态）。
func TestHdwingPiecesHash_Hit(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/comp/pieces-hash" {
			t.Errorf("路径错: %s", r.URL.Path)
		}
		if r.Header.Get("Authorization") != "Bearer testpasskey0123456789abcdef012345" {
			t.Errorf("Bearer 认证头错: %q", r.Header.Get("Authorization"))
		}
		if !strings.Contains(r.Header.Get("User-Agent"), "Mozilla") {
			t.Errorf("浏览器 UA 缺失（§59.543 追记四 UA 判罚教训）")
		}
		// 实测主形态：data 键=查询 hash 本身
		_, _ = w.Write([]byte(`{"ret":0,"msg":"torrent.querybypieceshash","data":{"aabbccdd":{"torrent_id":843248,"download_url":"https://hdwing.org/download.php?hash=abc.123&uid=1"}},"time":1,"rid":"r"}`))
	}))
	defer srv.Close()

	a := newHdwingNexus(t)
	cfg := hdwingAPITestConfig(srv.URL)
	out, err := a.SearchByPiecesHash(context.Background(), cfg, []string{"aabbccdd"})
	if err != nil {
		t.Fatalf("Hit: %v", err)
	}
	if out["aabbccdd"] != 843248 {
		t.Fatalf("tid=%d want 843248", out["aabbccdd"])
	}
}

// DATA 键兼容（规范示例形态——主形态实测为 hash 键·此为防站方形态演进
// 的保守双形态解析锚）。
func TestHdwingPiecesHash_DataKeyCompat(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"ret":0,"msg":"torrent.querybypieceshash","data":{"DATA":{"torrent_id":999,"download_url":""}}}`))
	}))
	defer srv.Close()

	a := newHdwingNexus(t)
	cfg := hdwingAPITestConfig(srv.URL)
	out, err := a.SearchByPiecesHash(context.Background(), cfg, []string{"phx"})
	if err != nil {
		t.Fatalf("DATA 兼容: %v", err)
	}
	if out["phx"] != 999 {
		t.Fatalf("tid=%d want 999（DATA 键兼容）", out["phx"])
	}
}

// miss：ret=0+DATA 空 torrent_id=0 → 不入 map（无错误）。
func TestHdwingPiecesHash_Miss(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"ret":0,"msg":"torrent.querybypieceshash","data":{"DATA":{"torrent_id":0,"download_url":""}}}`))
	}))
	defer srv.Close()

	a := newHdwingNexus(t)
	cfg := hdwingAPITestConfig(srv.URL)
	out, err := a.SearchByPiecesHash(context.Background(), cfg, []string{"missph"})
	if err != nil {
		t.Fatalf("Miss 应无错: %v", err)
	}
	if len(out) != 0 {
		t.Fatalf("miss 应空 map: %v", out)
	}
}

// 错误：ret≠0 → authError 透传（辅种链容错）；校验错误 data 为数组形态时
// 仍须先解信封保留站方 msg（§59.835 实测 >100 报 message 形态）。
func TestHdwingPiecesHash_Error(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"ret":-1,"msg":"The pieces hash field must not have more than 100 items.","data":{"pieces_hash":["The pieces hash field must not have more than 100 items."]}}`))
	}))
	defer srv.Close()

	a := newHdwingNexus(t)
	cfg := hdwingAPITestConfig(srv.URL)
	_, err := a.SearchByPiecesHash(context.Background(), cfg, []string{"ph"})
	if err == nil || !strings.Contains(err.Error(), "must not have more than 100 items") {
		t.Fatalf("ret≠0 应返回站方 msg（got=%v）", err)
	}
}

// 批量：一次请求传数组≤100，data.<hash> 映射多命中逐项返回、miss 不入 map
// （§59.835：避免逐 hash 单查 779 次串行请求）。
func TestHdwingPiecesHash_BatchHit(t *testing.T) {
	var mu sync.Mutex
	var bodies []hdwingPiecesHashReqBody
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body hdwingPiecesHashReqBody
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("解析请求体失败: %v", err)
		}
		mu.Lock()
		bodies = append(bodies, body)
		mu.Unlock()
		_, _ = w.Write([]byte(`{"ret":0,"msg":"torrent.querybypieceshash","data":{"ph1":{"torrent_id":101,"download_url":"u1"},"ph3":{"torrent_id":303,"download_url":"u3"}}}`))
	}))
	defer srv.Close()

	a := newHdwingNexus(t)
	cfg := hdwingAPITestConfig(srv.URL)
	out, err := a.SearchByPiecesHash(context.Background(), cfg, []string{"ph1", "ph2", "ph3"})
	if err != nil {
		t.Fatalf("BatchHit: %v", err)
	}
	mu.Lock()
	gotBodies := append([]hdwingPiecesHashReqBody(nil), bodies...)
	mu.Unlock()
	if len(gotBodies) != 1 {
		t.Fatalf("应一次批量请求（got=%d 次）", len(gotBodies))
	}
	if len(gotBodies[0].PiecesHash) != 3 || gotBodies[0].PiecesHash[0] != "ph1" || gotBodies[0].PiecesHash[2] != "ph3" {
		t.Fatalf("请求数组错: %v", gotBodies[0].PiecesHash)
	}
	if !gotBodies[0].ReturnDownloadURL {
		t.Fatal("return_download_url 应恒 true")
	}
	if len(out) != 2 || out["ph1"] != 101 || out["ph3"] != 303 {
		t.Fatalf("批量命中映射错: %v", out)
	}
}

// 切块：调用方传 >100 个 hash 时按 100 切块发送（250→100/100/50），各块
// 命中合并返回（站方 >100 报 ret=-1 must not have more than 100 items）。
func TestHdwingPiecesHash_BatchChunk100(t *testing.T) {
	var mu sync.Mutex
	var sizes []int
	reqSeq := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body hdwingPiecesHashReqBody
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("解析请求体失败: %v", err)
		}
		mu.Lock()
		reqSeq++
		id := reqSeq
		sizes = append(sizes, len(body.PiecesHash))
		mu.Unlock()
		if len(body.PiecesHash) == 0 {
			t.Errorf("空批量不应发出")
			_, _ = w.Write([]byte(`{"ret":0,"data":{}}`))
			return
		}
		_, _ = fmt.Fprintf(w, `{"ret":0,"msg":"torrent.querybypieceshash","data":{%q:{"torrent_id":%d,"download_url":"u"}}}`, body.PiecesHash[0], id)
	}))
	defer srv.Close()

	hashes := make([]string, 0, 250)
	for i := 0; i < 250; i++ {
		hashes = append(hashes, fmt.Sprintf("ph-%03d", i))
	}
	a := newHdwingNexus(t)
	cfg := hdwingAPITestConfig(srv.URL)
	out, err := a.SearchByPiecesHash(context.Background(), cfg, hashes)
	if err != nil {
		t.Fatalf("BatchChunk100: %v", err)
	}
	mu.Lock()
	gotSizes := append([]int(nil), sizes...)
	mu.Unlock()
	if len(gotSizes) != 3 || gotSizes[0] != 100 || gotSizes[1] != 100 || gotSizes[2] != 50 {
		t.Fatalf("切块尺寸错: %v（want [100 100 50]）", gotSizes)
	}
	if len(out) != 3 || out["ph-000"] != 1 || out["ph-100"] != 2 || out["ph-200"] != 3 {
		t.Fatalf("跨块命中合并错: %v", out)
	}
}

// 特化路由锚：hdwing 走专用（APIDomain 生效）；其它 NP 站不进特化
// （configError 语义差异区分——非 hdwing 站缺 passkey 走通用分支报
// 「需要 passkey 或 cookie」）。
func TestHdwingPiecesHash_RouteBranch(t *testing.T) {
	a := newHdwingNexus(t)
	// 非 hdwing 站：空 passkey+空 cookie → 通用分支错误文案
	nonHd := &model.SiteConfig{Domain: "example.org"}
	_, err := a.SearchByPiecesHash(context.Background(), nonHd, []string{"ph"})
	if err == nil || !strings.Contains(err.Error(), "passkey 或 cookie") {
		t.Fatalf("非 hdwing 站应走通用分支（错误文案区分·got=%v）", err)
	}
	// hdwing 站：空 passkey → 特化分支错误文案
	hd := &model.SiteConfig{Domain: "hdwing.org"}
	_, err2 := a.SearchByPiecesHash(context.Background(), hd, []string{"ph"})
	if err2 == nil || !strings.Contains(err2.Error(), "Bearer") {
		t.Fatalf("hdwing 站应走特化分支（Bearer 文案区分·got=%v）", err2)
	}
}
