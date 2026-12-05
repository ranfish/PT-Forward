package publish

import (
	"testing"

	"github.com/ranfish/pt-forward/internal/model"
)

// §59.643 锚：detailURLOf 模板优先——dedup/超时复查场景的链接同修。

// D1：模板命中（馒头形态）→ kp 域直出（dedup 场景不再产出 api 域错链）。
func TestDetailURLOf_Template(t *testing.T) {
	cfg := &model.SiteConfig{
		Domain:             "api.m-team.cc",
		DetailsURLTemplate: "https://kp.m-team.cc/detail/{id}",
	}
	if got := detailURLOf(cfg, "1305307"); got != "https://kp.m-team.cc/detail/1305307" {
		t.Errorf("D1: %q·want kp 域模板渲染", got)
	}
}

// D2：无模板 → 现状回落（NP 站 Domain=web 域·details.php 形态零变化）。
func TestDetailURLOf_Fallback(t *testing.T) {
	cfg := &model.SiteConfig{Domain: "hdsky.me"}
	if got := detailURLOf(cfg, "123"); got != "https://hdsky.me/details.php?id=123" {
		t.Errorf("D2: %q·want NP 现状形态", got)
	}
}

// D3：tid 空 → 空串（边界——现状语义保持）。
func TestDetailURLOf_EmptyTid(t *testing.T) {
	cfg := &model.SiteConfig{Domain: "api.m-team.cc", DetailsURLTemplate: "https://kp.m-team.cc/detail/{id}"}
	if got := detailURLOf(cfg, ""); got != "" {
		t.Errorf("D3: %q·want 空串", got)
	}
}
