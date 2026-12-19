package qbittorrent

import (
	"context"
	"testing"
)

// §59.670 刀1 锚：ClearUploadLimit/SetUploadLimit 请求形态（限/解语义分叉）。
//
// qB 语义（torrentscontroller.cpp:1616 源码铁证）：
//
//	setUploadLimit limit=0 → qB 内部转 -1 → cleanLimitValue(-1)=0 = 无限制（解除）
//	setUploadLimit limit=N(>0) → 限 N bytes/s
//
// 锚锁点：Clear 发 "0"·Set 发原值——形态分叉由下载器侧语义兜底，我方只发对数字。
func TestQBClient_UploadLimit_RequestShape(t *testing.T) {
	mock := &qbMock{version: "4.6.3"}
	c := newTestQBClient(t, mock.handler())

	if err := c.Connect(context.Background()); err != nil {
		t.Fatal(err)
	}

	// Set：限 1MB → limit=1048576
	if err := c.SetUploadLimit(context.Background(), testInfoHash, 1048576); err != nil {
		t.Fatal(err)
	}
	// Clear：解除 → limit=0（qB 侧即无限制）
	if err := c.ClearUploadLimit(context.Background(), testInfoHash); err != nil {
		t.Fatal(err)
	}

	if len(mock.setLimitForms) != 2 {
		t.Fatalf("expected 2 setUploadLimit calls, got %d", len(mock.setLimitForms))
	}
	if got := mock.setLimitForms[0]["limit"]; got != "1048576" {
		t.Errorf("Set limit = %q, want %q", got, "1048576")
	}
	if got := mock.setLimitForms[1]["limit"]; got != "0" {
		t.Errorf("Clear limit = %q, want %q (qB: 0→-1→无限制)", got, "0")
	}
	for i, form := range mock.setLimitForms {
		if got := form["hashes"]; got != testInfoHash {
			t.Errorf("call %d hashes = %q, want %q", i, got, testInfoHash)
		}
	}
}

// §59.670 刀1 锚：up_limit 实态归一（0=未限·>0=bytes/s）。
func TestQBTorrent_UpLimitNormalization(t *testing.T) {
	cases := []struct {
		name string
		raw  int64
		want int64
	}{
		{"unlimited_zero", 0, 0},
		{"unlimited_negative", -1, 0},
		{"limited_bytes", 1048576, 1048576},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ti := qbTorrent{Hash: "h", UpLimit: tc.raw}.toModel()
			if ti.UploadLimit != tc.want {
				t.Fatalf("UploadLimit = %d, want %d (raw up_limit=%d)", ti.UploadLimit, tc.want, tc.raw)
			}
		})
	}
}
