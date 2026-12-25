package seeding

// §59.799: patrol 组件已解耦迁 internal/patrol（7 测随迁——HitKeyword/
// Cooldown/MarkUnregistered/Dispatch/CapAttempts/CursorRoundRobin），
// 本文件仅保留 TrackerDomain（model.TrackerMessage 行为测试，与解耦无关）。

import (
	"testing"

	"github.com/ranfish/pt-forward/internal/model"
)

func TestTrackerDomain(t *testing.T) {
	cases := []struct{ url, want string }{
		{"https://pt.keepfrds.com/announce/xxx", "pt.keepfrds.com"},
		{"http://tracker.example.com:8080/announce", "tracker.example.com"},
		{"https://chdbits.xyz/announce.php?passkey=secret", "chdbits.xyz"},
		{"tracker.no-scheme.com/announce", "tracker.no-scheme.com"},
	}
	for _, c := range cases {
		tm := model.TrackerMessage{URL: c.url, Msg: "x"}
		if got := tm.TrackerDomain(); got != c.want {
			t.Errorf("TrackerDomain(%q) = %q, want %q", c.url, got, c.want)
		}
	}
}
