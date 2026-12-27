package titleparser

// §59.818 锚：CWJDTV（中国广电重温经典频道）平台词——段头前缀剥除验证。
// 242 实证：QHstudIo 组「重温经典」族标题 CWJDTV 前缀漏入主标题。

import (
	"testing"
)

// 锚①：真实形态（中文方括号 + CWJDTV 前缀 + 年份锚锁定）→ SourcePlatform 提取 + MainTitle 不含 CWJDTV
func TestCWJDTV_PlatformPrefix(t *testing.T) {
	title := `[中国广电重温经典频道 平原游击队].CWJDTV.Guerrillas.on.the.Plain.1955.1080i.HDTV.AVC.DD5.1-QHstudIo`
	p := ParseTitleTech(title)

	if p.SourcePlatform != "CWJDTV" {
		t.Errorf("SourcePlatform = %q, want CWJDTV", p.SourcePlatform)
	}
	// MainTitle 不应包含 CWJDTV
	for _, bad := range []string{"CWJDTV", "cwjdtv"} {
		if containsIgnoreCase(p.MainTitle, bad) {
			t.Errorf("MainTitle %q contains %q — platform prefix leaked into title", p.MainTitle, bad)
		}
	}
	if p.MainTitle == "" {
		t.Error("MainTitle is empty — expected 'Guerrillas on the Plain' family")
	}
}

// 锚②：无中文前缀形态（纯英文段头）→ 同样剥除
func TestCWJDTV_BarePrefix(t *testing.T) {
	title := "CWJDTV Guerrillas on the Plain 1955 1080p HDTV H264 DD 5.1-QHstudIo"
	p := ParseTitleTech(title)

	if p.SourcePlatform != "CWJDTV" {
		t.Errorf("SourcePlatform = %q, want CWJDTV", p.SourcePlatform)
	}
	if containsIgnoreCase(p.MainTitle, "CWJDTV") {
		t.Errorf("MainTitle %q contains CWJDTV — platform prefix leaked", p.MainTitle)
	}
}

// 锚③：无年份形态（无锚·:102 常规提取面）→ 同样提取
func TestCWJDTV_NoYear(t *testing.T) {
	title := "CWJDTV Guerrillas on the Plain 1080p HDTV H264 DD 5.1-QHstudIo"
	p := ParseTitleTech(title)

	if p.SourcePlatform != "CWJDTV" {
		t.Errorf("SourcePlatform = %q, want CWJDTV (no-year form)", p.SourcePlatform)
	}
	if containsIgnoreCase(p.MainTitle, "CWJDTV") {
		t.Errorf("MainTitle %q contains CWJDTV (no-year form)", p.MainTitle)
	}
}

func containsIgnoreCase(s, sub string) bool {
	if len(s) < len(sub) {
		return false
	}
	for i := 0; i+len(sub) <= len(s); i++ {
		if equalFold(s[i:i+len(sub)], sub) {
			return true
		}
	}
	return false
}

func equalFold(a, b string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := 0; i < len(a); i++ {
		ca, cb := a[i], b[i]
		if ca >= 'A' && ca <= 'Z' {
			ca += 32
		}
		if cb >= 'A' && cb <= 'Z' {
			cb += 32
		}
		if ca != cb {
			return false
		}
	}
	return true
}
