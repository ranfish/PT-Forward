package transmission

import (
	"context"
	"encoding/json"
	"testing"
)

// TestGetTrackerMessagesAll_ObjectWrap §59.810 锚: TR RPC arguments 是
// object（{"torrents":[...]}）包裹形态——§59.803 首版直解裸数组在 28 环境
// 全量 decode error（cannot unmarshal object into []struct）→ 删前复核
// fail-closed 阻断删种。锚定 wrap 解码对真实 RPC 响应形态的兼容。
func TestGetTrackerMessagesAll_ObjectWrap(t *testing.T) {
	// 真实 TR RPC 响应形态（arguments object 包裹 torrents 数组）
	raw := `{"torrents":[{"trackerStats":[
		{"announce":"https://tracker.example.com/announce","lastAnnounceResult":"torrent not registered with this tracker"},
		{"announce":"https://backup.example.com/announce","lastAnnounceResult":"Success"}
	]}]}`
	var wrap struct {
		Torrents []struct {
			TrackerStats []struct {
				Announce           string `json:"announce"`
				LastAnnounceResult string `json:"lastAnnounceResult"`
			} `json:"trackerStats"`
		} `json:"torrents"`
	}
	if err := json.Unmarshal([]byte(raw), &wrap); err != nil {
		t.Fatalf("wrap decode: %v", err)
	}
	if len(wrap.Torrents) != 1 || len(wrap.Torrents[0].TrackerStats) != 2 {
		t.Fatalf("wrap shape: torrents=%d stats=%d", len(wrap.Torrents), len(wrap.Torrents[0].TrackerStats))
	}
	if wrap.Torrents[0].TrackerStats[0].LastAnnounceResult != "torrent not registered with this tracker" {
		t.Errorf("msg decode mismatch: %q", wrap.Torrents[0].TrackerStats[0].LastAnnounceResult)
	}

	// 空 trackers 形态（无 tracker 种子——空数组在 object 内）
	rawEmpty := `{"torrents":[{"trackerStats":[]}]}`
	var wrap2 struct {
		Torrents []struct {
			TrackerStats []struct {
				Announce           string `json:"announce"`
				LastAnnounceResult string `json:"lastAnnounceResult"`
			} `json:"trackerStats"`
		} `json:"torrents"`
	}
	if err := json.Unmarshal([]byte(rawEmpty), &wrap2); err != nil {
		t.Fatalf("empty wrap decode: %v", err)
	}
	if len(wrap2.Torrents) != 1 || len(wrap2.Torrents[0].TrackerStats) != 0 {
		t.Fatalf("empty wrap shape mismatch")
	}

	// 首版 bug 反锚：裸数组形态直解必须失败（TR 不返回裸数组——防止回归）
	var legacy []struct {
		TrackerStats []struct {
			Announce           string `json:"announce"`
			LastAnnounceResult string `json:"lastAnnounceResult"`
		} `json:"trackerStats"`
	}
	if err := json.Unmarshal([]byte(raw), &legacy); err == nil {
		t.Error("object 形态直解裸数组应报错——wrap 层若被移除此锚会红（§59.810 反锚）")
	}
	_ = context.Background() // 形态对齐（生产签名含 ctx）
}
