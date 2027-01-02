package adapter

import (
	"os"
	"strings"
	"testing"
)

// §59.869: framework 注册面一致性锚——结构性防线（防 §59.868 案再犯）。
//
// 元教训：新 framework 需在 6 处注册（factory.Create/FrameworkDefaults/
// defaultPaths/defaultPublishConfig/detectFramework/framework defaults
// switch），散布在 3 个包 4 个文件——只写 adapter 不扫注册面=必漏。
// 本锚从 FrameworkDefaults 提取注册 framework 全集，逐 framework 断言
// 三面注册完整（Create/defaultPaths/defaultPublishConfig）。例外=有意
// 不注册的 framework 在此显式声明（例外即文档）。
//
// detectFramework 与 framework defaults switch 为字符串匹配自由形态
// （非 case 键值对），源码锚形态各异——不做通用断言，由各站回归
// 锚覆盖（§59.868 附的 cangbao 检测锚已覆盖）。

// frameworkSurfaceExceptions 有意不覆盖的 framework×面（例外即文档）。
// 添加新 framework 时：要么六面全注册，要么在此声明例外+注释理由。
var frameworkSurfaceExceptions = map[string][]string{
	// framework → 有意缺失的面列表
	"luminance": {"defaultPaths", "defaultPublishConfig"}, // gazelle 同型——使用 gazelle 路径/发布配置即可（Create 有 case 但走 Gazelle 复用）
	"sunnypt":   {"defaultPaths", "defaultPublishConfig"},  // §59.752 新注册——RSS 策略已补但路径/表单靠 seed
	"tnode":     {"defaultPublishConfig"},                  // NP 同型表单（Create 有 case+defaultPaths 有——表单走 nexusphp 兜底）
	"yemapt":    {"defaultPublishConfig"},                  // 同 tnode
}

func TestFrameworkRegistrationSurface(t *testing.T) {
	// ① 从 FrameworkDefaults 提取注册 framework 全集（排除 generic fallback）
	registered := make([]string, 0, len(FrameworkDefaults))
	for fw := range FrameworkDefaults {
		if fw == "generic" {
			continue // generic=默认 fallback 非 case 分派
		}
		registered = append(registered, fw)
	}
	if len(registered) == 0 {
		t.Fatal("FrameworkDefaults 为空——注册面锚无意义")
	}

	// ② 读三个注册面源码
	factorySrc := readSrcFile(t, "factory.go")
	providerSrc := readSrcFile(t, "../site/provider.go")

	// ③ 逐 framework×面断言
	for _, fw := range registered {
		exceptions := frameworkSurfaceExceptions[fw]
		isExcepted := func(surface string) bool {
			for _, e := range exceptions {
				if e == surface {
					return true
				}
			}
			return false
		}

		// ① factory.Create() 有 case
		if !strings.Contains(factorySrc, `case "`+fw+`":`) {
			t.Errorf("注册面缺口: %s 缺 factory.Create() case（FrameworkDefaults 有键但 Create 不分派——RSS 链断）", fw)
		}

		// ② defaultPaths() 有 case
		if !isExcepted("defaultPaths") {
			if !hasCaseInFunc(providerSrc, "defaultPaths", fw) {
				t.Errorf("注册面缺口: %s 缺 defaultPaths() case（GenericAdapter 兜底路径空——dedup/覆盖 fetch 断）", fw)
			}
		}

		// ③ defaultPublishConfig() 有 case
		if !isExcepted("defaultPublishConfig") {
			if !hasCaseInFunc(providerSrc, "defaultPublishConfig", fw) {
				t.Errorf("注册面缺口: %s 缺 defaultPublishConfig() case（新装链表单兜底空）", fw)
			}
		}
	}

	// ④ 例外清单自身一致性——声明的例外必须是 FrameworkDefaults 里的键
	for fw := range frameworkSurfaceExceptions {
		if _, ok := FrameworkDefaults[fw]; !ok {
			t.Errorf("例外清单幽灵键: %q 不在 FrameworkDefaults（例外清单过期？）", fw)
		}
	}
}

// hasCaseInFunc 检查 provider.go 中指定函数体内是否含 case "fw":
// （函数边界定位——从 func 名到下一个 func）
func hasCaseInFunc(src, funcName, fw string) bool {
	start := strings.Index(src, "func "+funcName)
	if start < 0 {
		return false
	}
	rest := src[start:]
	next := strings.Index(rest[startOf(rest):], "\nfunc ")
	end := len(rest)
	if next > 0 {
		end = next + startOf(rest)
	}
	body := rest[:end]
	return strings.Contains(body, `case "`+fw+`":`)
}

func startOf(s string) int {
	// 跳过函数签名行找下一个 func 开头
	return 0
}

func readSrcFile(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("读 %s: %v", path, err)
	}
	return string(b)
}
