package adapter

// §59.620（hdwing.md §5.8）瓷器 pieces-hash 辅种 API 站特化锚：
// 独立域+Bearer+DATA 单对象响应·逐 hash 单查·特化路由（hdwing 走专用/
// 其它 NP 站走通用）。

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/ranfish/pt-forward/internal/model"
	"go.uber.org/zap"
)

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

// 错误：ret≠0 → authError 透传（辅种链容错）。
func TestHdwingPiecesHash_Error(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"ret":1,"msg":"invalid passkey"}`))
	}))
	defer srv.Close()

	a := newHdwingNexus(t)
	cfg := hdwingAPITestConfig(srv.URL)
	if _, err := a.SearchByPiecesHash(context.Background(), cfg, []string{"ph"}); err == nil {
		t.Fatal("ret≠0 应返回错误")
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
