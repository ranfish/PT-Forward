package model

import "encoding/json"

// RequiredToolVersions §59.759 刀C: 自动更新「镜像依赖检测」单源——
// 本版二进制要求的最低外部工具版本（编译时锚定）。
//
// RequiredToolVersions = 编译时锚定的本版二进制最低工具版本。
// 消费方两处〔物理单源〕：
//
//	① internal/api checkUpdateCore——manifest 缺失/拉取失败时的 fallback 兜底
//	② cmd/gen-manifest——release workflow 生成 tools-manifest.json
//
// 值锚定 = 当前镜像层实际版本（§59.756 mediainfo v26.12 / §59.628 mpv v0.41
// 静态链 FFmpeg 9.1）。升级工具时必须同步改这里 + Dockerfile/构建脚本
// 〔双源纪律——docker-publish workflow 构建后比对可作为后续 CI 门〕。
var RequiredToolVersions = map[string]string{
	"mediainfo": "26.12",
	"mpv":       "0.41",
	"ffmpeg":    "9.1",
}

// ToolsManifest §59.759 刀C: release 附带的工具版本要求清单
// 〔tools-manifest.json asset——新版本对工具层的要求，区别于当前二进制
// 常量：stale 判定源=新版本 manifest 而非本地常量（八轮回归 C2 盲区根修）〕。
type ToolsManifest struct {
	SchemaVersion int               `json:"schema_version"`
	Tools         map[string]string `json:"tools"`
}

// MarshalManifest §59.759 刀C: gen-manifest 与测试共用——确定性序列化
// 〔key 排序——同输入同输出，CI 校验可比对〕。
func MarshalManifest(m *ToolsManifest) ([]byte, error) {
	if m.SchemaVersion == 0 {
		m.SchemaVersion = 1
	}
	return json.MarshalIndent(m, "", "  ")
}
