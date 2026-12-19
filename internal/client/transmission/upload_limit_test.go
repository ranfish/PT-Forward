package transmission

import (
	"context"
	"testing"
)

// §59.670 刀1 锚：ClearUploadLimit/SetUploadLimit 请求形态（限/解语义分叉）。
//
// tr 语义（quark.cc:703-704 权威字段）：
//
//	Set:   {uploadLimit: N/1024, uploadLimited: true}  = 限速 N bytes/s
//	Clear: {uploadLimited: false}                      = 解除
//
// 分叉点：Set(0) 会发 {uploadLimit:0, uploadLimited:true}=限 0 字节/秒（非解除）——
// 所以解除必须走独立 Clear 路径且【不得带 uploadLimit 数值】。
func TestTRClient_UploadLimit_RequestShape(t *testing.T) {
	mock := &trMock{}
	c := newTestTRClient(t, mock.handler())

	if err := c.Connect(context.Background()); err != nil {
		t.Fatal(err)
	}

	if err := c.SetUploadLimit(context.Background(), "hash1", 1024*1024); err != nil {
		t.Fatal(err)
	}
	if err := c.ClearUploadLimit(context.Background(), "hash1"); err != nil {
		t.Fatal(err)
	}

	mock.mu.Lock()
	defer mock.mu.Unlock()
	if mock.lastTorrentSet == nil {
		t.Fatal("expected torrent-set captured, got none")
	}
	// 最后一次调用是 Clear——形态断言
	args := mock.lastTorrentSet
	if got, ok := args["uploadLimited"]; !ok || got != false {
		t.Errorf("uploadLimited = %v(ok=%v), want false", got, ok)
	}
	if _, ok := args["uploadLimit"]; ok {
		t.Errorf("uploadLimit present in clear args %v, want absent (数值残留会与开关语义冲突)", args)
	}
	if got, ok := args["ids"]; !ok {
		t.Errorf("ids missing in args %v", args)
	} else if ids, ok2 := got.([]interface{}); !ok2 || len(ids) != 1 || ids[0] != "hash1" {
		t.Errorf("ids = %v, want [hash1]", got)
	}
}

// §59.670 刀1 锚：限速实态归一（uploadLimited 开关权威·数值 KB/s×1024=bytes/s）。
func TestTRTorrent_UploadLimitNormalization(t *testing.T) {
	cases := []struct {
		name    string
		limited bool
		kb      int64
		want    int64
	}{
		{"unlimited_switch_off", false, 500, 0},      // 开关关：数值残存不采信
		{"limited_kb_to_bytes", true, 1024, 1048576}, // 开关开：1024KB/s → 1MB/s
		{"limited_zero_kb_defensive", true, 0, 0},    // 开关开但数值 0：防御归未限
		{"limited_negative_kb_defensive", true, -5, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ti := trTorrent{
				HashString:    "h",
				UploadLimited: tc.limited,
				UploadLimitKB: tc.kb,
			}.toModel()
			if ti.UploadLimit != tc.want {
				t.Fatalf("UploadLimit = %d, want %d (limited=%v kb=%d)", ti.UploadLimit, tc.want, tc.limited, tc.kb)
			}
		})
	}
}
