package util

import (
	"os"
	"strings"
	"testing"
)

// §59.863 接线锚：日志治理刀一——逐 sink sanitize 组合/禁 tee 整包回涨/
// 两考古锚 info 级——源码字符串锚（TestOxipngWired 先例同型）。
func TestLogGovernanceWired(t *testing.T) {
	mb, err := os.ReadFile("../../cmd/pt-forward/main.go")
	if err != nil {
		t.Fatalf("read main.go: %v", err)
	}
	m := string(mb)
	// ① 逐 sink 包裹形态存在
	if !strings.Contains(m, "cores[i] = util.NewSanitizerCore(cores[i])") {
		t.Error("接线锚: 缺逐 sink sanitize 包裹（§59.863 组合修复）")
	}
	// ② 禁 tee 整包回涨（原旁路形态：zap.New(util.NewSanitizerCore(core))
	// 仅 newDefaultLogger 单 sink 合法——reconfigureLogger 处必须消失）
	if n := strings.Count(m, "zap.New(util.NewSanitizerCore(core)"); n > 1 {
		t.Errorf("接线锚: tee 整包 sanitize 形态回涨（§59.863——单 sink bootstrap 1 处合法·发现 %d 处）", n)
	}

	// ③ 考古锚升级 info（fetch 落库时刻·242 两案时间线起点）
	fb, err := os.ReadFile("../metadata/fetcher.go")
	if err != nil {
		t.Fatalf("read fetcher.go: %v", err)
	}
	if !strings.Contains(string(fb), `f.logger.Info("metadata fetched and stored"`) {
		t.Error("接线锚: fetch 落库锚应 info 级（§59.863 考古锚升级）")
	}

	// ④ 考古锚升级 info（完整性门轨迹·65 案判定链证据）
	pb, err := os.ReadFile("../api/publish_torrents_handler_fetch_postprocess.go")
	if err != nil {
		t.Fatalf("read postprocess: %v", err)
	}
	p := string(pb)
	if !strings.Contains(p, `h.logger.Info("infer final gated: incomplete"`) {
		t.Error("接线锚: 完整性门轨迹锚应 info 级（§59.863 考古锚升级）")
	}
	// ⑤ 考古锚存在性契约 → §59.866 zz_log_anchor_contract_test.go 契约表
	// （21 锚硬断言·唯一来源——本测试不再承载松散清单）
	_ = pb
}
