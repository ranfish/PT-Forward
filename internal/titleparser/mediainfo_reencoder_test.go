package titleparser

import "testing"

// §59.319 附三十二: General 段重编码器词表——ShanaEncoder 等压制前端的
// Writing library 写在 General 段（Video 段扫描漏检——雀起乡案）。
func TestExtractMediaInfo_GeneralReencoder(t *testing.T) {
	// 雀起乡 MI 实录形态：General 段 ShanaEncoder，Video 段无 writing library
	mi := `General
Unique ID                                : 173356742009558425531373210285870817254
Complete name                            : /home/pt/雀起乡/lark.mkv
Format                                   : Matroska
Writing application                      : mkvmerge v8.3.0 ('Over the Horizon') 64bit
Writing library                          : libebml v1.3.1 + libmatroska v1.4.2 / ShanaEncoder

Video
ID                                       : 1
Format                                   : HEVC
Format/Info                              : High Efficiency Video Coding
Codec ID                                 : V_MPEGH/ISO/HEVC
Bit depth                                : 10 bits

Audio
ID                                      : 2
Format                                  : AC-3
Codec ID                                : A_AC3
Channel(s)                              : 2 channels`
	tech := ExtractMediaInfo(mi)
	if !tech.Encoded {
		t.Fatal("General 段 ShanaEncoder 应触发 MIEncoded 铁证（雀起乡案）")
	}
}

func TestExtractMediaInfo_MuxerNotReencoder(t *testing.T) {
	// mkvmerge/libebml 封装器（Remux 重封装同样写入）不触发
	mi := `General
Format                                   : Matroska
Writing application                      : mkvmerge v8.3.0 ('Over the Horizon') 64bit
Writing library                          : libebml v1.3.1 + libmatroska v1.4.2

Video
Format                                  : HEVC
Bit depth                               : 10 bits`
	tech := ExtractMediaInfo(mi)
	if tech.Encoded {
		t.Fatal("纯封装器 Writing library 不应判重编码（Remux 误伤）")
	}
}

func TestExtractMediaInfo_VideoLayerStillWorks(t *testing.T) {
	// §59.626 域分离：Video 段 WL=原始信号（VideoWLPresent）·Encoded 收敛
	// General 词表。纯 CLI 压制（无 General 前端标记）的压制判定走 IsEncode
	// spec 复合（非 WEB 语境 VideoWL 保留 §59.151 语义）。
	mi := `General
Format                                   : Matroska

Video
Format                                  : AVC
Writing library                          : x264 core 148`
	tech := ExtractMediaInfo(mi)
	if tech.Encoded {
		t.Fatal("§59.626: Video 段 WL 不再直接置 Encoded（域分离）")
	}
	if !tech.VideoWLPresent {
		t.Fatal("Video 段 WL 应置 VideoWLPresent 原始信号")
	}
	// IsEncode spec 复合：无 WEB spec 标题（MKV 压制语料语境）→ 保留压制判定
	tp := BuildTechProfile("Show 2024 1080p BluRay x264-GRP", mi, "", "", "", "")
	if !IsEncode(tp) {
		t.Fatal("非 WEB 语境 VideoWL+x264 应保留 §59.151 压制判定（IsEncode spec 复合）")
	}
}
