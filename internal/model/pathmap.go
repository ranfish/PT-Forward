package model

import "strings"

// MapPathHit §59.635: 共享路径映射带命中标志（miss 返回原路径——调用方须
// 区分「映射后路径」与「未映射原路径」：tr 源目录探测 miss 时跳过〔Stat
// 原路径必不存在会被误读为就位〕）。model 层定位：作用于 SharedPathMapping
// 的纯函数·client 父包与 transmission/qbittorrent 子包双向可引（父包
// MapPath 保持原位——存量调用面不动）。
func MapPathHit(sourcePath string, mappings []SharedPathMapping) (string, bool) {
	for _, mapping := range mappings {
		if strings.HasPrefix(sourcePath, mapping.SourcePath) {
			return mapping.ReseedPath + strings.TrimPrefix(sourcePath, mapping.SourcePath), true
		}
	}
	return sourcePath, false
}
