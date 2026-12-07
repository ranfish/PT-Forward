package extract

import "testing"

func TestDirectedNoTransferUbitsCase(t *testing.T) {
	p := &PublicExtractor{}
	// 优堡 368602 原文形态（定向禁转到 PTTime·其余可转）
	text := "Scary Movie 2026 UHD BluRay\n\n" +
		"4. 禁止转载到PTTime。其余转载请注明出处！\n"
	flags := p.extractFlags("Scary Movie 2026 USA UHD BluRay 2160p DV HDR x265 10bit Atmos TrueHD 7.1-Philia@UBits", "", "10_bit dolby_atmos", text)
	for _, f := range flags {
		t.Logf("flag: %q", f)
	}
	if len(flags) != 0 {
		t.Errorf("§59.653 案外附：定向禁转「禁止转载到PTTime」应零 flag，got %v", flags)
	}
	// 对照：真禁转（无定向后缀）
	text2 := "本资源禁止转载。请尊重发布者。"
	flags2 := p.extractFlags("title", "", "", text2)
	if len(flags2) == 0 {
		t.Errorf("真禁转「禁止转载」应命中")
	}
	// 对照：定向禁转 PTTime（无「到」隔）
	text3 := "禁止转载PTTime"
	flags3 := p.extractFlags("title", "", "", text3)
	if len(flags3) != 0 {
		t.Errorf("定向「禁止转载PTTime」应零 flag")
	}
}
