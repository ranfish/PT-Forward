package publish

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

// fakeProbeScript §59.628：按参数分派的假 ffprobe——
// -read_intervals 调用返回帧级 JSON（DOVI 双态），否则返回 stream 级 JSON。
func fakeProbeScript(t *testing.T, streamJSON, frameJSON string) string {
	t.Helper()
	dir := t.TempDir()
	p := filepath.Join(dir, "ffprobe")
	script := "#!/bin/sh\n" +
		"case \" $* \" in\n" +
		"  *\" -read_intervals \"*)\n" +
		"    cat <<'JSON'\n" + frameJSON + "\nJSON\n" +
		"    ;;\n" +
		"  *)\n" +
		"    cat <<'JSON'\n" + streamJSON + "\nJSON\n" +
		"    ;;\n" +
		"esac\n"
	if err := os.WriteFile(p, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return p
}

// TestProbeVideoFrameLevelDOVIFallback §59.628 根因 B 锚：
// mkv 无容器级 DOVI configuration record（stream side_data 缺失）时，
// 帧级 Dolby Vision Metadata 兜底探测——命中即按 P5 挂链。
func TestProbeVideoFrameLevelDOVIFallback(t *testing.T) {
	// 无容器信令的 hevc 流（追恶HQ mkv 实测形态：color_transfer unknown）
	streamNoConf := `{"streams":[{"codec_name":"hevc","avg_frame_rate":"25/1","color_transfer":"unknown"}],"format":{"duration":"100.0","format_name":"matroska,webm"}}`
	// 带容器信令（DOVI configuration record dv_profile=5）
	streamWithConf := `{"streams":[{"codec_name":"hevc","avg_frame_rate":"25/1","color_transfer":"unknown","side_data_list":[{"side_data_type":"DOVI configuration record","dv_profile":5}]}],"format":{"duration":"100.0","format_name":"matroska,webm"}}`

	cases := []struct {
		name       string
		streamJSON string
		frameJSON  string
		want       int
	}{
		{
			name:       "根因B场景_无容器信令+帧级Metadata在(追恶HQ形态)→按P5挂链",
			streamJSON: streamNoConf,
			frameJSON:  `{"frames":[{"media_type":"video","pict_type":"I","side_data_list":[{"side_data_type":"Dolby Vision RPU Data"},{"side_data_type":"Dolby Vision Metadata"}]}]}`,
			want:       5,
		},
		{
			name:       "普通hevc_无DOVI帧级→不触发",
			streamJSON: streamNoConf,
			frameJSON:  `{"frames":[{"media_type":"video","pict_type":"I"}]}`,
			want:       0,
		},
		{
			name:       "仅RPU Data无Metadata(7.1解析失败形态)→不触发(非reshape可用信号)",
			streamJSON: streamNoConf,
			frameJSON:  `{"frames":[{"media_type":"video","pict_type":"I","side_data_list":[{"side_data_type":"Dolby Vision RPU Data"}]}]}`,
			want:       0,
		},
		{
			name:       "容器信令在(dv_profile=5)→信令优先_不依赖帧级",
			streamJSON: streamWithConf,
			frameJSON:  `{"frames":[{"media_type":"video","pict_type":"I"}]}`,
			want:       5,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := NewScreenshotEngine("", 1, 30, 85, "jpeg", nil)
			e.ffprobePath = fakeProbeScript(t, tc.streamJSON, tc.frameJSON)
			info, err := e.probeVideo(context.Background(), "/fake-video.mkv")
			if err != nil {
				t.Fatalf("probeVideo: %v", err)
			}
			if info.doviProfile != tc.want {
				t.Fatalf("doviProfile = %d, want %d", info.doviProfile, tc.want)
			}
		})
	}
}

// TestProbeFrameDOVIProbeFailure §59.628：帧级探测失败不致命——
// ffprobe 报错（exit≠0）时回落 false（等价容器级判定=不挂 P5 链）。
func TestProbeFrameDOVIProbeFailure(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "ffprobe")
	script := "#!/bin/sh\necho 'boom' >&2\nexit 1\n"
	if err := os.WriteFile(p, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	e := NewScreenshotEngine("", 1, 30, 85, "jpeg", nil)
	if e.probeFrameDOVI(context.Background(), p, "/fake.mkv") {
		t.Fatal("probeFrameDOVI should return false on ffprobe failure")
	}
}
