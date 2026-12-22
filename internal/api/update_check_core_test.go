package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/ranfish/pt-forward/internal/model"
)

// ===== §59.759 刀C: 检查链核锚 =====

// isNewerVersion 锚——含删 tag 回退 case〔§59.759 防降级+紧急停更语义基础〕。
func TestIsNewerVersion(t *testing.T) {
	tests := []struct {
		current, latest string
		want            bool
	}{
		// 正常更新
		{"v0.0.1980", "v0.0.1981", true},
		{"v0.0.999", "v0.1.0", true},  // 999→0.1.0: [0,0,999]<[0,1,0]
		{"v0.0.9", "v0.0.10", true},   // 数字比较非字典序
		{"v0.0.1980", "v1.0.0", true}, // 主版本
		// 相等（已是最新）
		{"v0.0.1981", "v0.0.1981", false},
		{"v0.0.1981", "0.0.1981", false}, // 无 v 前缀等价
		// 删 tag 回退〔紧急停更场景——latest 落回旧版必须判「无更新」〕
		{"v0.0.1981", "v0.0.1980", false},
		{"v0.0.1981", "v0.0.9", false}, // 多位数 vs 个位数
		{"v1.0.0", "v0.9.99", false},
		// 脏版本后缀（git describe --dirty 形态——段内取前导数字容错）
		{"v0.0.1981-2-gabc", "v0.0.1982", true},
		{"v0.0.1982", "v0.0.1982-dirty", false},
	}
	for _, tt := range tests {
		if got := isNewerVersion(tt.current, tt.latest); got != tt.want {
			t.Errorf("isNewerVersion(%q, %q) = %v, want %v", tt.current, tt.latest, got, tt.want)
		}
	}
}

// parseVersionParts 锚——前缀/后缀/缺段容错。
func TestParseVersionParts(t *testing.T) {
	tests := []struct {
		in   string
		want [3]int
	}{
		{"v0.0.1981", [3]int{0, 0, 1981}},
		{"0.0.1981", [3]int{0, 0, 1981}},
		{"26.12", [3]int{26, 12, 0}},
		{"9.1", [3]int{9, 1, 0}},
		{"", [3]int{0, 0, 0}},
		{"v1", [3]int{1, 0, 0}},
		{"1981-2-gabc", [3]int{1981, 0, 0}}, // 段内取前导数字
	}
	for _, tt := range tests {
		if got := parseVersionParts(tt.in); got != tt.want {
			t.Errorf("parseVersionParts(%q) = %v, want %v", tt.in, got, tt.want)
		}
	}
}

// compareNumericParts 锚——工具版本分段比较。
func TestCompareNumericParts(t *testing.T) {
	tests := []struct {
		a, b string
		want int
	}{
		{"26.12", "26.12", 0},
		{"26.12", "25.04", 1},
		{"25.04", "26.12", -1},
		{"9.1", "10", -1},     // 9 < 10（数字非字典序——"9">"10" 字典序反例）
		{"0.41", "0.41.0", 0}, // 尾零段等价
	}
	for _, tt := range tests {
		if got := compareNumericParts(tt.a, tt.b); got != tt.want {
			t.Errorf("compareNumericParts(%q, %q) = %d, want %d", tt.a, tt.b, got, tt.want)
		}
	}
}

// parseToolVersionOutput 锚——真实输出格式样本〔29 bin/amd64 实测 mediainfo
// 两行输出；mpv/ffmpeg 通行首行格式——构建脚本版本锚定〕。
func TestParseToolVersionOutput(t *testing.T) {
	// mediainfo 29 实测输出（两行——版本在第二行 MediaInfoLib）
	miOut := "MediaInfo Command line, \nMediaInfoLib - v26.12\n"
	if got := parseToolVersionOutput("mediainfo", miOut); got != "26.12" {
		t.Errorf("mediainfo 解析 got %q, want 26.12", got)
	}
	// 无版本行的输出 → 空（fail-open 上游处理）
	if got := parseToolVersionOutput("mediainfo", "unexpected"); got != "" {
		t.Errorf("mediainfo 无匹配应空, got %q", got)
	}
	// mpv 首行第二 token
	mpvOut := "mpv 0.41.0 (C) 2000-2025 mpv/MPlayer/mplayer2 projects\n built on ..."
	if got := parseToolVersionOutput("mpv", mpvOut); got != "0.41.0" {
		t.Errorf("mpv 解析 got %q, want 0.41.0", got)
	}
	// ffmpeg 首行第三 token 截 '-'
	ffOut := "ffmpeg version 9.1-CUSTOM Copyright (c) 2000-2025 the FFmpeg developers\n"
	if got := parseToolVersionOutput("ffmpeg", ffOut); got != "9.1" {
		t.Errorf("ffmpeg 解析 got %q, want 9.1", got)
	}
}

// compareToolVersionsWith 锚——三态语义〔stale/达标/未知 fail-open〕。
func TestCompareToolVersionsWith(t *testing.T) {
	required := map[string]string{"mediainfo": "26.12", "mpv": "0.41"}

	// ⓪ §59.762+§59.764〔锚空转根修〕: FFmpeg master 构建形态——N 前缀
	// 恒满足不进 stale。原用例 required 未含 ffmpeg〔fakeMaster 的 ffmpeg
	// 分支永不进——审计 1996 探针实证删修复分支测试仍 PASS〕——独立
	// required 含 ffmpeg 修复空转 + 旧版本正例防误跳。
	reqFF := map[string]string{"ffmpeg": "9.1"}

	// master 形态（243 实测镜像 N-129419-...）→ 不进 stale
	fakeMaster := func(tool string) (string, bool) { return "N-129419-gf45a79f629", true }
	staleM, knownM := compareToolVersionsWith(reqFF, fakeMaster)
	if !knownM || len(staleM) != 0 {
		t.Fatalf("master 构建应不进 stale+known, got stale=%v known=%v", staleM, knownM)
	}

	// 真实旧版本 ffmpeg → 仍判 stale（防 master 特判误跳旧版——锚区分力）
	fakeOldFF := func(tool string) (string, bool) { return "4.4", true }
	staleO, knownO := compareToolVersionsWith(reqFF, fakeOldFF)
	if !knownO || len(staleO) != 1 || staleO[0] != "ffmpeg: 需 9.1, 实际 4.4" {
		t.Fatalf("旧版 ffmpeg 应 stale, got stale=%v known=%v", staleO, knownO)
	}

	// ① stale：旧版本 → 进明细〔按工具分别给旧值——mpv 要求 0.41，给 0.40 才旧〕
	fakeOld := func(tool string) (string, bool) {
		if tool == "mpv" {
			return "0.40", true
		}
		return "25.04", true
	}
	stale, known := compareToolVersionsWith(required, fakeOld)
	if !known || len(stale) != 2 {
		t.Fatalf("全旧应 stale×2+known, got stale=%v known=%v", stale, known)
	}
	// §59.761 修：map 迭代顺序随机（range required）——stale 元素顺序不定，
	// 断言改 contains 顺序无关〔原 stale[0] 断言 50% 概率 flake——曾误记
	// 「F6 偶发」两轮 CI 挂的真因〕
	if !containsStr(stale, "mediainfo: 需 26.12, 实际 25.04") || !containsStr(stale, "mpv: 需 0.41, 实际 0.40") {
		t.Errorf("stale 明细应含两工具条目, got %v", stale)
	}

	// ② 达标：新版本 → 空 stale
	fakeNew := func(tool string) (string, bool) { return "27.0", true }
	stale, known = compareToolVersionsWith(required, fakeNew)
	if !known || len(stale) != 0 {
		t.Fatalf("全新应无 stale+known, got stale=%v known=%v", stale, known)
	}

	// ③ 未知 fail-open：检测失败 → 不进 stale + known=false〔第七轮定案〕
	fakeUnknown := func(tool string) (string, bool) { return "", false }
	stale, known = compareToolVersionsWith(required, fakeUnknown)
	if known || len(stale) != 0 {
		t.Fatalf("未知应 stale 空+known=false, got stale=%v known=%v", stale, known)
	}

	// ④ 混合：一个 stale 一个未知 → 只 stale 进明细，known=false
	fakeMixed := func(tool string) (string, bool) {
		if tool == "mediainfo" {
			return "25.04", true
		}
		return "", false
	}
	stale, known = compareToolVersionsWith(required, fakeMixed)
	if known || len(stale) != 1 || !containsStr(stale, "mediainfo: 需 26.12, 实际 25.04") {
		t.Fatalf("混合应仅确定 stale 进明细+known=false, got stale=%v known=%v", stale, known)
	}
}

// resultToCache/resultFromCache 往返锚〔§59.354 核化缓存形态〕。
func TestResultCacheRoundTrip(t *testing.T) {
	r := &UpdateCheckResult{
		HasUpdate:       true,
		CurrentVersion:  "v0.0.1980",
		LatestVersion:   "v0.0.1981",
		ReleaseNotes:    "notes",
		DownloadURL:     "https://example.com/binary",
		ToolsOK:         false,
		ToolsKnown:      true,
		ImageLayerStale: []string{"mediainfo: 需 26.12, 实际 25.04"},
	}
	r.RolledBack = true
	got := resultFromCache(resultToCache(r), "v0.0.1980")
	if got == nil {
		t.Fatal("往返结果 nil")
	}
	if got.HasUpdate != r.HasUpdate || got.LatestVersion != r.LatestVersion ||
		got.ToolsOK != r.ToolsOK || got.ToolsKnown != r.ToolsKnown || got.RolledBack != r.RolledBack ||
		len(got.ImageLayerStale) != 1 || got.ImageLayerStale[0] != r.ImageLayerStale[0] {
		t.Errorf("往返字段失真: %+v", got)
	}
}

// gen-manifest 单源锚：常量→manifest 结构完整（workflow fail 门的行为基础）。
func TestRequiredToolVersionsManifest(t *testing.T) {
	if len(model.RequiredToolVersions) == 0 {
		t.Fatal("RequiredToolVersions 不应为空")
	}
	for _, k := range []string{"mediainfo", "mpv", "ffmpeg"} {
		if _, ok := model.RequiredToolVersions[k]; !ok {
			t.Errorf("常量缺关键工具 %s", k)
		}
	}
	b, err := model.MarshalManifest(&model.ToolsManifest{Tools: model.RequiredToolVersions})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if len(b) == 0 {
		t.Fatal("manifest 序列化为空")
	}
}

// containsStr §59.761: 顺序无关断言辅助（map 迭代顺序随机的测试消费）。
func containsStr(list []string, want string) bool {
	for _, s := range list {
		if s == want {
			return true
		}
	}
	return false
}

// §59.764〔V-1982-02 整改锚〕: manifest 拉取失败〔HTTP 500/坏 JSON〕→
// ToolsKnown=false 诚实未知〔原静默保持 true 伪装已知——审计 1982 探针
// 实证 500 非 JSON 时 toolsKnown=true〕。
func TestManifestFailureUnknown(t *testing.T) {
	cases := []struct {
		name    string
		handler http.HandlerFunc
	}{
		{"HTTP500", func(w http.ResponseWriter, r *http.Request) {
			http.Error(w, "server error", http.StatusInternalServerError)
		}},
		{"坏JSON", func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte("not-json{"))
		}},
	}
	for _, c := range cases {
		func() {
			h, _ := newUpdateTestHandler(t)
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if strings.Contains(r.URL.Path, "manifest") {
					c.handler(w, r)
					return
				}
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"tag_name":"v0.0.9999","prerelease":false,"assets":[` +
					`{"name":"pt-forward-linux-amd64","browser_download_url":"http://example.com/b"},` +
					`{"name":"tools-manifest.json","browser_download_url":"http://` + r.Host + `/manifest.json"}]}`))
			}))
			defer srv.Close()
			orig := githubAPI
			githubAPI = srv.URL
			defer func() { githubAPI = orig }()

			res := h.checkUpdateCore(context.Background(), true)
			if res.Err != nil {
				t.Fatalf("%s: check err %v", c.name, res.Err)
			}
			if res.ToolsKnown {
				t.Errorf("%s: manifest 失败应 ToolsKnown=false（诚实未知）", c.name)
			}
			if !res.ToolsOK {
				t.Errorf("%s: fail-open 应保持 ToolsOK=true（未知≠stale）", c.name)
			}
		}()
	}
}
