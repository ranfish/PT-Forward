// gen-manifest §59.759 刀C: 生成 tools-manifest.json（release workflow 消费）。
//
// 模式同 cmd/gen-dict〔§59.219——常量单源生成物，禁止手写 manifest〕：
//
//	workflow: go run ./cmd/gen-manifest > tools-manifest.json
//	并作为 release asset 上传（checkUpdateCore 拉取比对——stale 判定源）。
//
// 与 internal/model.RequiredToolVersions 物理单源：升工具时改常量，
// manifest 随 release 自动携带正确要求〔双源纪律见 model/tool_versions.go〕。
package main

import (
	"fmt"
	"os"

	"github.com/ranfish/pt-forward/internal/model"
)

func main() {
	b, err := model.MarshalManifest(&model.ToolsManifest{Tools: model.RequiredToolVersions})
	if err != nil {
		fmt.Fprintf(os.Stderr, "gen-manifest: marshal failed: %v\n", err)
		os.Exit(1)
	}
	if _, err := os.Stdout.Write(b); err != nil {
		fmt.Fprintf(os.Stderr, "gen-manifest: write failed: %v\n", err)
		os.Exit(1)
	}
	fmt.Fprintln(os.Stdout)
}
