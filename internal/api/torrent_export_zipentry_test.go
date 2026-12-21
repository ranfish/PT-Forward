package api

// V-1966-03 锚：writeZipEntry 重名去重与短 hash 守卫（§59.710/V-1911-02/
// §59.752 观察项——历轮复审核挂账的导出测试锚缺口）。
import (
	"archive/zip"
	"bytes"
	"io"
	"testing"

	"github.com/ranfish/pt-forward/internal/model"
)

func newZipEntryExporter(t *testing.T) *TorrentExporter {
	t.Helper()
	db := newExportDB(t)
	seedExportSites(t, db)
	return NewTorrentExporter(db, nil, nil, nil, nil)
}

func zipEntryNames(t *testing.T, buf *bytes.Buffer) []string {
	t.Helper()
	zr, err := zip.NewReader(bytes.NewReader(buf.Bytes()), int64(buf.Len()))
	if err != nil {
		t.Fatalf("zip reader: %v", err)
	}
	names := make([]string, 0, len(zr.File))
	for _, f := range zr.File {
		names = append(names, f.Name)
	}
	return names
}

// TestWriteZipEntry_DedupShortHash 重名同站去重——短 hash 后缀保逐颗独立。
func TestWriteZipEntry_DedupShortHash(t *testing.T) {
	e := newZipEntryExporter(t)
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	seen := map[string]int{}

	s1 := &model.TorrentInfo{Hash: "abcdef1234567890abcdef", Name: "Movie.2026.1080p", TrackerURL: ""}
	s2 := &model.TorrentInfo{Hash: "1234567890abcdef123456", Name: "Movie.2026.1080p", TrackerURL: ""}

	if err := e.writeZipEntry(zw, s1, []byte("data1"), seen); err != nil {
		t.Fatalf("entry1: %v", err)
	}
	if err := e.writeZipEntry(zw, s2, []byte("data2"), seen); err != nil {
		t.Fatalf("entry2: %v", err)
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}

	names := zipEntryNames(t, &buf)
	if len(names) != 2 {
		t.Fatalf("重名应两个独立 entry, got %v", names)
	}
	// 首条原名、次条 [短hash8] 后缀
	if names[1] != "未知站/Movie.2026.1080p [12345678].torrent" {
		t.Errorf("次条应含短 hash 后缀: %q", names[1])
	}
}

// TestWriteZipEntry_ShortHashGuard 异常短 hash（<8）用完整 hash——防 panic。
func TestWriteZipEntry_ShortHashGuard(t *testing.T) {
	e := newZipEntryExporter(t)
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	seen := map[string]int{}

	s1 := &model.TorrentInfo{Hash: "abcdefgh", Name: "Movie", TrackerURL: ""}
	s2 := &model.TorrentInfo{Hash: "ab", Name: "Movie", TrackerURL: ""} // 异常短

	if err := e.writeZipEntry(zw, s1, nil, seen); err != nil {
		t.Fatalf("entry1: %v", err)
	}
	if err := e.writeZipEntry(zw, s2, nil, seen); err != nil {
		t.Fatalf("短 hash entry 不应 panic/报错: %v", err)
	}
	_ = zw.Close()

	names := zipEntryNames(t, &buf)
	if len(names) != 2 {
		t.Fatalf("应两个 entry, got %v", names)
	}
	if names[1] != "未知站/Movie [ab].torrent" {
		t.Errorf("短 hash 应用完整值: %q", names[1])
	}
}

// TestWriteZipEntry_DataWritten 数据完整性——entry 内容逐颗独立。
func TestWriteZipEntry_DataWritten(t *testing.T) {
	e := newZipEntryExporter(t)
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	seen := map[string]int{}

	s1 := &model.TorrentInfo{Hash: "hash1fullvalue123456", Name: "A", TrackerURL: ""}
	s2 := &model.TorrentInfo{Hash: "hash2fullvalue123456", Name: "A", TrackerURL: ""}
	_ = e.writeZipEntry(zw, s1, []byte("DATA_A"), seen)
	_ = e.writeZipEntry(zw, s2, []byte("DATA_B"), seen)
	_ = zw.Close()

	zr, _ := zip.NewReader(bytes.NewReader(buf.Bytes()), int64(buf.Len()))
	contents := map[string]string{}
	for _, f := range zr.File {
		rc, _ := f.Open()
		b, _ := io.ReadAll(rc)
		_ = rc.Close()
		contents[f.Name] = string(b)
	}
	// 首条原名 DATA_A；重名条目独立 DATA_B——两值各出现一次
	vals := map[string]int{}
	for _, data := range contents {
		vals[data]++
	}
	if vals["DATA_A"] != 1 || vals["DATA_B"] != 1 {
		t.Errorf("数据应逐颗独立: %v", contents)
	}
}
