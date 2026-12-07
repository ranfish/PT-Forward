package publish

import (
	"os"
	"strings"
	"testing"
)

// §59.653 刀3：三道门测试锚（收口）——门禁形态=源码扫描锚
// （§59.649 V-6/TestNoBarePublishStatusList 先例形态）。

// 点名册门：executor 包（发布链）禁区——FinalizeTitle/ReassembleFromTechProfile
// 零调用（标题重组=生产侧单点职责·发布=纯读列）。BuildTechProfile 允许
// （transient 字段+映射域合法现算——§59.103 季集/年份不落列）。
// 豁免登记：derived_columns.go（单点本体）+finalize_title.go（函数定义）+
// 测试文件。
func TestPublishChainNoTitleReassembly(t *testing.T) {
	exempt := map[string]bool{
		"derived_columns.go":       true, // 单点本体（生产侧）
		"derived_columns_test.go":  true,
		"finalize_title.go":        true, // 函数定义（生产侧消费）
		"finalize_title_test.go":   true,
		"consumer_gate_test.go":    true, // 本锚
	}
	ban := []string{"FinalizeTitle(", "ReassembleFromTechProfile(", "V105TitleFormat()"}
	files, err := os.ReadDir(".")
	if err != nil {
		t.Fatalf("readdir: %v", err)
	}
	for _, f := range files {
		if f.IsDir() || !strings.HasSuffix(f.Name(), ".go") || exempt[f.Name()] {
			continue
		}
		data, err := os.ReadFile(f.Name())
		if err != nil {
			continue
		}
		body := string(data)
		for _, b := range ban {
			// 测试文件允许引用（存量断言用）——仅拦生产文件
			if strings.HasSuffix(f.Name(), "_test.go") {
				continue
			}
			if strings.Contains(body, b) {
				t.Errorf("点名册门: %s 含 %s（发布链标题重组禁区——§59.653 刀3 退役·新调用点须走生产侧单点）",
					f.Name(), b)
			}
		}
	}
}

// 岗位红线门：executor 包（发布链）对 torrent_metadata 零写
// （消费者不写表——english_title 落列已迁单点·刀2）。
// 合法写白名单：发布记录/pushes/rule_executions 等业务表。
func TestPublishChainNoMetadataWrite(t *testing.T) {
	exempt := map[string]bool{
		"derived_columns.go":      true, // 单点本体（E1a 重读是读·updates 由调用方落）
		"derived_columns_test.go": true,
		"consumer_gate_test.go":   true,
		"finalize_title.go":       true, // 定义（内部无 Update——S3 锚已锁）
		"finalize_title_test.go":  true,
	}
	writePatterns := []string{
		"Model(&model.TorrentMetadata{}).Updates",
		"Model(&model.TorrentMetadata{}).Update(",
		"Model(&model.TorrentMetadata{}).Save",
		"Model(&model.TorrentMetadata{}).Create",
		"Model(model.TorrentMetadata{}).Updates",
		"Model(model.TorrentMetadata{}).Update(",
	}
	files, err := os.ReadDir(".")
	if err != nil {
		t.Fatalf("readdir: %v", err)
	}
	for _, f := range files {
		if f.IsDir() || !strings.HasSuffix(f.Name(), ".go") || exempt[f.Name()] {
			continue
		}
		if strings.HasSuffix(f.Name(), "_test.go") {
			continue
		}
		data, err := os.ReadFile(f.Name())
		if err != nil {
			continue
		}
		body := string(data)
		for _, wp := range writePatterns {
			if strings.Contains(body, wp) {
				t.Errorf("岗位红线门: %s 含 torrent_metadata 写（%s）——消费者零写表（§59.653 D2/刀2）·生产侧单点是唯一写者",
					f.Name(), wp)
			}
		}
	}
}
