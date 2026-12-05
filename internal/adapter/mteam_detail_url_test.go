package adapter

import (
	"testing"

	"github.com/ranfish/pt-forward/internal/model"
)

// §59.643 锚：馒头详情页 URL 模板优先——三态（模板命中/缺省回落/
// 相对形态拼域）。

// M1：模板命中（绝对 URL——supported_sites 配置形态）→ web 域直出。
func TestMTeamDetailURL_Template(t *testing.T) {
	cfg := &model.SiteConfig{
		Domain:             "api.m-team.cc",
		DetailsURLTemplate: "https://kp.m-team.cc/detail/{id}",
	}
	if got := mteamDetailURL(cfg, "1305307"); got != "https://kp.m-team.cc/detail/1305307" {
		t.Errorf("M1: %q·want kp 域模板渲染", got)
	}
}

// M2：无模板 → 回落现状（baseURL+"/detail/"——API 域·兼容形态）。
func TestMTeamDetailURL_Fallback(t *testing.T) {
	cfg := &model.SiteConfig{Domain: "api.m-team.cc"}
	if got := mteamDetailURL(cfg, "123"); got != "https://api.m-team.cc/detail/123" {
		t.Errorf("M2: %q·want 缺省回落", got)
	}
}

// M3：相对模板形态 → 拼 resolveBaseURL 域（对齐 buildDetailsURL 语义）。
func TestMTeamDetailURL_RelativeTemplate(t *testing.T) {
	cfg := &model.SiteConfig{
		Domain:             "api.m-team.cc",
		DetailsURLTemplate: "/detail/{id}",
	}
	if got := mteamDetailURL(cfg, "456"); got != "https://api.m-team.cc/detail/456" {
		t.Errorf("M3: %q·want 相对形态拼域", got)
	}
}
