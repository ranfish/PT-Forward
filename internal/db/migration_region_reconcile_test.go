package db

// §59.823 对账门：migration 源码里出现的 region.* 字面量必须 ⊆
// dict/region.json 实际键集——手写 standard_keys 的死键（§59.823
// ru_eu 型：migration155 抄到 216，dict 从无此键）当场红，防复发。
// 例外白名单：死键出现在「删除逻辑」语境合法（217/219 清理 ru_eu）。
import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
)

func TestMigrationRegionKeysInDict(t *testing.T) {
	// ① dict 实际键集（唯一真相源）
	raw, err := os.ReadFile(filepath.Join("..", "titleparser", "dict", "region.json"))
	if err != nil {
		t.Fatalf("read region.json: %v", err)
	}
	var d struct {
		Tokens []struct {
			StandardKey string `json:"standard_key"`
		} `json:"tokens"`
	}
	if err := json.Unmarshal(raw, &d); err != nil {
		t.Fatalf("parse region.json: %v", err)
	}
	dictKeys := map[string]bool{}
	for _, tok := range d.Tokens {
		dictKeys[tok.StandardKey] = true
	}
	if len(dictKeys) < 90 { // §59.823 摸底全收后 98 键——缩水即异常
		t.Errorf("dict region 键集异常缩水: %d（§59.823 全收后应 ~98）", len(dictKeys))
	}

	// ② 扫 migration 源码（生产文件——测试文件豁免）
	files, err := filepath.Glob("migration*.go")
	if err != nil || len(files) == 0 {
		t.Fatalf("glob migrations: %v (%d)", err, len(files))
	}
	re := regexp.MustCompile(`"region\.[a-z_]+"`)
	// 死键删除语境白名单（§59.823 ru_eu——migration155 原产地，217/219 清理）
	deadKeyDeletionCtx := map[string]bool{"region.ru_eu": true}

	violations := map[string][]string{}
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		body, err := os.ReadFile(f)
		if err != nil {
			t.Fatalf("read %s: %v", f, err)
		}
		for _, m := range re.FindAllString(string(body), -1) {
			key := strings.Trim(m, `"`)
			if dictKeys[key] {
				continue
			}
			if deadKeyDeletionCtx[key] {
				continue // 删除逻辑语境（出现即删除目标）
			}
			violations[key] = append(violations[key], f)
		}
	}
	if len(violations) > 0 {
		keys := make([]string, 0, len(violations))
		for k := range violations {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			t.Errorf("对账门: 死键 %q 出现于 %v（dict region.json 无此键——手写 standard_keys 必须引用 dict 实际键）",
				k, violations[k])
		}
	}
}
