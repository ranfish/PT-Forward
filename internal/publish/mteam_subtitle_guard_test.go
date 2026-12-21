package publish

// §59.758 锚：馒头内嵌字幕檔案站规门——Frostbite/Bouma/Ramayana 4 颗
// QHstudIo 种案。bencode 程序化拼接〔手数字符串 4 轮全错——含 bench 原生
// announce=36 错值（bench `_,_` 吞 err 未暴露）——程序化零手数风险〕。
import (
	"fmt"
	"strings"
	"testing"
)

func bs(s string) string { return fmt.Sprintf("%d:%s", len(s), s) }
func bi(i int) string    { return fmt.Sprintf("i%de", i) }
func bd(kv ...string) string {
	var b strings.Builder
	b.WriteByte('d')
	for i := 0; i+1 < len(kv); i += 2 {
		b.WriteString(kv[i])
		b.WriteString(kv[i+1])
	}
	b.WriteByte('e')
	return b.String()
}
func bl(items ...string) string {
	var b strings.Builder
	b.WriteByte('l')
	for _, it := range items {
		b.WriteString(it)
	}
	b.WriteByte('e')
	return b.String()
}

func guardFile(length int, path ...string) string {
	var pl []string
	for _, seg := range path {
		pl = append(pl, bs(seg))
	}
	return bd("6:length", bi(length), "4:path", bl(pl...))
}

func guardTorrent(files ...string) []byte {
	info := bd(
		"5:files", bl(files...),
		"4:name", bs("Big.Movie.2025"),
		"12:piece length", bi(4194304),
	)
	return []byte(bd("8:announce", bs("http://tracker.example.com/announce"), "4:info", info))
}

func TestMteamEmbeddedSubtitleGuard(t *testing.T) {
	e := &PublishExecutor{}

	subSrt := guardTorrent(guardFile(10737418240, "movie.mkv"), guardFile(536870912, "Sub", "movie.zh.srt"))
	subSup := guardTorrent(guardFile(10737418240, "movie.mkv"), guardFile(536870912, "Sub", "movie.zh.sup"))
	noSub := guardTorrent(guardFile(10737418240, "movie.mkv"))

	cases := []struct {
		name      string
		site      string
		torrent   []byte
		wantBlock bool
		wantIn    string
	}{
		{"馒头_含srt字幕", "馒头", subSrt, true, "movie.zh.srt"},
		{"馒头_大写扩展名SRT", "馒头", guardTorrent(guardFile(10737418240, "movie.mkv"), guardFile(536870912, "Sub", "Movie.ZH.SRT")), true, "Movie.ZH.SRT"},
		{"馒头_含sup图形字幕", "馒头", subSup, true, "movie.zh.sup"},
		{"馒头_含ass字幕", "馒头", guardTorrent(guardFile(10737418240, "movie.mkv"), guardFile(536870912, "Sub", "movie.ass")), true, "movie.ass"},
		{"馒头_含idx+vobsub对", "馒头", guardTorrent(guardFile(10737418240, "movie.mkv"), guardFile(1, "Sub", "movie.idx"), guardFile(9000, "Sub", "movie.sub")), true, "movie.sub"},
		{"馒头_无字幕", "馒头", noSub, false, ""},
		{"非馒头_含字幕不拦", "青蛙", subSrt, false, ""},
		{"馒头_空数据不拦", "馒头", nil, false, ""},
		{"馒头_非法bencode降级放行", "馒头", []byte("not-bencode"), false, ""},
	}
	for _, tt := range cases {
		blocked, reason := e.mteamEmbeddedSubtitleGuard(tt.site, tt.torrent)
		if blocked != tt.wantBlock {
			t.Errorf("[%s] blocked=%v, want %v（reason=%q）", tt.name, blocked, tt.wantBlock, reason)
			continue
		}
		if tt.wantBlock && tt.wantIn != "" && !strings.Contains(reason, tt.wantIn) {
			t.Errorf("[%s] reason=%q 应含 %q", tt.name, reason, tt.wantIn)
		}
	}
}
