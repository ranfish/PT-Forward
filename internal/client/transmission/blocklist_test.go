package transmission

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/ranfish/pt-forward/internal/model"
	"go.uber.org/zap"
)

// TestTRBlocklistRPC §59.792 锚: TR 黑名单三方法 RPC 契约——
// session-set〔url+enabled〕/blocklist-update〔size 回报〕。
func TestTRBlocklistRPC(t *testing.T) {
	var gotSessionSet, gotUpdate bool
	var sessionSetArgs map[string]interface{}
	var updateSize int64 = 12345
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Method    string                 `json:"method"`
			Arguments map[string]interface{} `json:"arguments"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		w.Header().Set("Content-Type", "application/json")
		switch req.Method {
		case "session-get":
			_, _ = w.Write([]byte(`{"result":"success","arguments":{}}`))
		case "session-set":
			gotSessionSet = true
			sessionSetArgs = req.Arguments
			_, _ = w.Write([]byte(`{"result":"success"}`))
		case "blocklist-update":
			gotUpdate = true
			_, _ = w.Write([]byte(`{"result":"success","arguments":{"blocklist-size":12345}}`))
		default:
			t.Errorf("unexpected rpc method: %s", req.Method)
			_, _ = w.Write([]byte(`{"result":"error"}`))
		}
	}))
	defer srv.Close()
	cfg := &model.ClientConfig{ID: 1, Name: "t", Type: "transmission", URL: srv.URL, Username: "u", Password: "p"}
	c, err := NewTRClient(cfg, nil, zap.NewNop())
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Connect(context.Background()); err != nil {
		t.Fatalf("connect: %v", err)
	}
	// SetBlocklist
	if err := c.SetBlocklist(context.Background(), "http://localhost:8765/x.gz", true); err != nil {
		t.Fatalf("SetBlocklist: %v", err)
	}
	if !gotSessionSet {
		t.Fatal("session-set 未发出")
	}
	if sessionSetArgs["blocklist-enabled"] != true {
		t.Errorf("blocklist-enabled 期望 true，实际 %v", sessionSetArgs["blocklist-enabled"])
	}
	if sessionSetArgs["blocklist-url"] != "http://localhost:8765/x.gz" {
		t.Errorf("blocklist-url 期望本地地址，实际 %v", sessionSetArgs["blocklist-url"])
	}
	// BlocklistUpdate
	size, err := c.BlocklistUpdate(context.Background())
	if err != nil {
		t.Fatalf("BlocklistUpdate: %v", err)
	}
	if !gotUpdate {
		t.Fatal("blocklist-update 未发出")
	}
	if size != updateSize {
		t.Errorf("blocklist-size 期望 %d，实际 %d", updateSize, size)
	}
	// Disable 形态〔enabled=false 无 url 覆盖〕
	if err := c.SetBlocklist(context.Background(), "", false); err != nil {
		t.Fatalf("SetBlocklist disable: %v", err)
	}
	if sessionSetArgs["blocklist-enabled"] != false {
		t.Errorf("disable 后 blocklist-enabled 期望 false，实际 %v", sessionSetArgs["blocklist-enabled"])
	}
}
