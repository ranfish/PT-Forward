package adapter

import (
	"net/http"
	"os"
	"strings"
	"testing"
)

// §59.868 附: 藏宝阁系统性回归四缺口修复锚。
// ① FrameworkDefaults 注册（RSS 链断裂修复——六键断言）
// ② defaultPaths（五路径断言——dedup/覆盖 fetch 兜底修复）
// ③ auth_type 命名约定（apikey 无下划线——防再犯）

func TestCangbaoFrameworkDefaults(t *testing.T) {
	d, ok := FrameworkDefaults["cangbao"]
	if !ok {
		t.Fatal("FrameworkDefaults 应注册 cangbao（§59.868 附——RSS 发现链断裂修复）")
	}
	if d.HashStrategy != "guid" {
		t.Errorf("HashStrategy=%q want guid", d.HashStrategy)
	}
	if d.SizeStrategy != "enclosure" {
		t.Errorf("SizeStrategy=%q want enclosure", d.SizeStrategy)
	}
	if d.IDStrategy != "guid_regex" {
		t.Errorf("IDStrategy=%q want guid_regex", d.IDStrategy)
	}
	if d.IDPattern != `/torrents/(\d+)` {
		t.Errorf("IDPattern=%q", d.IDPattern)
	}
	if !d.RequiresSideLoading {
		t.Error("RequiresSideLoading 应 true")
	}
	if d.DownloadURLTemplate != "api/torrents/{id}/download" {
		t.Errorf("DownloadURLTemplate=%q", d.DownloadURLTemplate)
	}
}

func TestCangbaoDefaultPaths(t *testing.T) {
	b, err := os.ReadFile("../site/provider.go")
	if err != nil {
		t.Fatalf("读 provider.go: %v", err)
	}
	body := string(b)
	if !strings.Contains(body, `case "cangbao":`) {
		t.Error("defaultPaths 缺 cangbao case（§59.868 附）")
	}
	if !strings.Contains(body, `"/api/torrents"`) {
		t.Error("cangbao Browse 路径缺 /api/torrents")
	}
	if !strings.Contains(body, `"/#/torrents/{id}"`) {
		t.Error("cangbao Detail 路径缺 /#/torrents/{id}")
	}
}

func TestCangbaoAuthTypeConvention(t *testing.T) {
	// auth_type 命名约定：apikey（无下划线）——v0.0.2127 笔误防再犯
	b, err := os.ReadFile("../site/supported_sites.json")
	if err != nil {
		t.Fatalf("读 supported_sites.json: %v", err)
	}
	if strings.Contains(string(b), `"auth_type": "api_key"`) {
		t.Error("supported_sites.json 不得出现 api_key（下划线）——全库约定 apikey")
	}
	if !strings.Contains(string(b), `"auth_type": "apikey"`) {
		t.Error("supported_sites.json 应含 apikey 值")
	}
	m, err := os.ReadFile("../db/migration244_cangbao_retarget.go")
	if err != nil {
		t.Fatalf("读 migration244: %v", err)
	}
	if strings.Contains(string(m), `auth_type = 'api_key'`) {
		t.Error("migration244 不得写 api_key（下划线）——应为 apikey")
	}
}

func TestCangbaoFrameworkDefaultsWired(t *testing.T) {
	f := NewFactory(nil, nil)
	a := f.Create("cangbao", &HTTPDoer{Client: &http.Client{}})
	if a == nil || a.Framework() != "cangbao" {
		t.Fatal("factory 应分派 cangbao adapter")
	}
	if _, ok := FrameworkDefaults[a.Framework()]; !ok {
		t.Errorf("factory 分派 cangbao 但 FrameworkDefaults 未注册（不一致）")
	}
}
