package qbittorrent

import (
	"testing"

	"github.com/ranfish/pt-forward/internal/model"
)

// §59.635 锚：qb IsStorageMoving 五态（content_path 主门+state 辅门+空防御）。
func TestQBIsStorageMoving(t *testing.T) {
	c := &QBClient{}
	cases := []struct {
		name    string
		torrent *model.TorrentInfo
		want    bool
	}{
		{"content_path 未就位（缓存路径≠save+name）", &model.TorrentInfo{
			Name: "n1", SavePath: "/PT5", ContentPath: "/cache/n1", State: "stalledUP"}, true},
		{"content_path 就位", &model.TorrentInfo{
			Name: "n1", SavePath: "/PT5", ContentPath: "/PT5/n1", State: "stalledUP"}, false},
		{"state=moving（辅门）", &model.TorrentInfo{
			Name: "n1", SavePath: "/PT5", ContentPath: "/PT5/n1", State: "moving"}, true},
		{"ContentPath 空（旧版防御——只走 state 门）", &model.TorrentInfo{
			Name: "n1", SavePath: "/PT5", State: "stalledUP"}, false},
		{"nil torrent 防御", nil, false},
	}
	for _, tc := range cases {
		got, err := c.IsStorageMoving(nil, tc.torrent)
		if err != nil {
			t.Errorf("%s: err=%v", tc.name, err)
			continue
		}
		if got != tc.want {
			t.Errorf("%s: got %v·want %v", tc.name, got, tc.want)
		}
	}
}
