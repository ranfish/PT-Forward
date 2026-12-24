package pusher

import (
	"bytes"
	"context"
	"fmt"
	"testing"

	"github.com/ranfish/pt-forward/internal/fingerprint"
	"github.com/ranfish/pt-forward/internal/model"
)

// §59.798 二级锚定锚组：路径+指纹（PiecesHash+FilesHash+Name）九/十态。

// buildMinimalTorrent 构造最小 v1 单文件种（pieces=20 字节单 piece）。
// pieceByte 区分 pieces 内容；length 进 FilesHash。
func buildMinimalTorrent(t *testing.T, name string, length int64, pieceByte byte) []byte {
	t.Helper()
	raw := bytes.Repeat([]byte{pieceByte}, 20)
	info := fmt.Sprintf("d6:lengthi%de4:name%d:%s6:pieces20:%s", length, len(name), name, raw)
	// 内层 info dict + 外层根 dict 各需一个终止 e。
	return []byte("d4:info" + info + "ee")
}

// fakePathClient §59.798: 二级锚桩（嵌入一级 fake——GetTorrentByHash 恒 nil
// 模拟源种已删形态）。
type fakePathClient struct {
	fakeGateClient
	byPath    []*model.TorrentInfo
	pathErr   error
	exported  map[string][]byte
	exportErr map[string]error
}

func (f *fakePathClient) GetTorrentsByPath(ctx context.Context, savePath string) ([]*model.TorrentInfo, error) {
	return f.byPath, f.pathErr
}

func (f *fakePathClient) ExportTorrent(ctx context.Context, hash string) ([]byte, error) {
	if err, ok := f.exportErr[hash]; ok {
		return nil, err
	}
	return f.exported[hash], nil
}

func newPathAnchorEnv(t *testing.T, name string) (*Pusher, *fakePathClient, *fingerprint.TorrentMeta) {
	t.Helper()
	p, db := newSkipGateEnv(t)
	db.Create(&model.ClientConfig{ID: 901, Name: "qb", Type: "qbittorrent",
		URL: "http://x", Role: "download", Enabled: true, SkipChecking: true})
	newData := buildMinimalTorrent(t, name, 100, 0x01)
	newMeta, err := fingerprint.ComputeFromTorrent(newData)
	if err != nil {
		t.Fatalf("parse new torrent: %v", err)
	}
	fc := &fakePathClient{exported: map[string][]byte{}}
	return p, fc, newMeta
}

// P1：二级锚命中——同路径做种态候选 pieces+files+name 全等 → true。
func TestResolveSkipCheckingByPath_Hit(t *testing.T) {
	p, fc, newMeta := newPathAnchorEnv(t, "Movie.2020.mkv")
	fc.byPath = []*model.TorrentInfo{{Hash: "m1", State: "uploading", Name: "Movie.2020.mkv"}}
	fc.exported["m1"] = buildMinimalTorrent(t, "Movie.2020.mkv", 100, 0x01)

	req := &PushRequest{ClientUID: 901, InfoHash: "srchash", SavePath: "/PT/qb"}
	if !p.resolveSkipChecking(context.Background(), req, fc, newMeta) {
		t.Error("P1: 同数据做种候选应 skip=true（源种已删形态）")
	}
}

// P2：pieces 不等（换 piece size/不同数据）→ false。
func TestResolveSkipCheckingByPath_PiecesMismatch(t *testing.T) {
	p, fc, newMeta := newPathAnchorEnv(t, "Movie.2020.mkv")
	fc.byPath = []*model.TorrentInfo{{Hash: "m1", State: "uploading", Name: "Movie.2020.mkv"}}
	fc.exported["m1"] = buildMinimalTorrent(t, "Movie.2020.mkv", 100, 0x02)

	req := &PushRequest{ClientUID: 901, InfoHash: "srchash", SavePath: "/PT/qb"}
	if p.resolveSkipChecking(context.Background(), req, fc, newMeta) {
		t.Error("P2: pieces 不等应回退校验")
	}
}

// P3：FilesHash 不等（同 pieces 不同文件长度——路径面差异）→ false。
func TestResolveSkipCheckingByPath_FilesMismatch(t *testing.T) {
	p, fc, newMeta := newPathAnchorEnv(t, "Movie.2020.mkv")
	fc.byPath = []*model.TorrentInfo{{Hash: "m1", State: "uploading", Name: "Movie.2020.mkv"}}
	fc.exported["m1"] = buildMinimalTorrent(t, "Movie.2020.mkv", 200, 0x01)

	req := &PushRequest{ClientUID: 901, InfoHash: "srchash", SavePath: "/PT/qb"}
	if p.resolveSkipChecking(context.Background(), req, fc, newMeta) {
		t.Error("P3: files 不等应回退校验")
	}
}

// P4：候选 Name 不同（改名重发——磁盘路径不存在形态）→ false。
func TestResolveSkipCheckingByPath_NameMismatch(t *testing.T) {
	p, fc, newMeta := newPathAnchorEnv(t, "Movie.2020.mkv")
	fc.byPath = []*model.TorrentInfo{{Hash: "m1", State: "uploading", Name: "Movie.2020.REPACK.mkv"}}

	req := &PushRequest{ClientUID: 901, InfoHash: "srchash", SavePath: "/PT/qb"}
	if p.resolveSkipChecking(context.Background(), req, fc, newMeta) {
		t.Error("P4: name 不同应回退校验")
	}
}

// P5：候选非做种态（checkingUP 校验中不可锚）→ false。
func TestResolveSkipCheckingByPath_NotReady(t *testing.T) {
	p, fc, newMeta := newPathAnchorEnv(t, "Movie.2020.mkv")
	fc.byPath = []*model.TorrentInfo{{Hash: "m1", State: "checkingUP", Name: "Movie.2020.mkv"}}

	req := &PushRequest{ClientUID: 901, InfoHash: "srchash", SavePath: "/PT/qb"}
	if p.resolveSkipChecking(context.Background(), req, fc, newMeta) {
		t.Error("P5: 候选校验中应回退校验")
	}
}

// P6：路径下无候选（群被清光——首次补推校验一次的自锚定前提）→ false。
func TestResolveSkipCheckingByPath_NoCandidates(t *testing.T) {
	p, fc, newMeta := newPathAnchorEnv(t, "Movie.2020.mkv")

	req := &PushRequest{ClientUID: 901, InfoHash: "srchash", SavePath: "/PT/qb"}
	if p.resolveSkipChecking(context.Background(), req, fc, newMeta) {
		t.Error("P6: 无候选应回退校验")
	}
}

// P7：export 失败（qB<5.0 端点 404 形态）→ false（降级现状）。
func TestResolveSkipCheckingByPath_ExportFail(t *testing.T) {
	p, fc, newMeta := newPathAnchorEnv(t, "Movie.2020.mkv")
	fc.byPath = []*model.TorrentInfo{{Hash: "m1", State: "uploading", Name: "Movie.2020.mkv"}}
	fc.exportErr = map[string]error{"m1": fmt.Errorf("404")}

	req := &PushRequest{ClientUID: 901, InfoHash: "srchash", SavePath: "/PT/qb"}
	if p.resolveSkipChecking(context.Background(), req, fc, newMeta) {
		t.Error("P7: export 失败应回退校验")
	}
}

// P8：SavePath 空 / newMeta nil（v2-hybrid 无 pieces 解析形态）→ false。
func TestResolveSkipCheckingByPath_MissingInputs(t *testing.T) {
	p, fc, newMeta := newPathAnchorEnv(t, "Movie.2020.mkv")

	reqNoPath := &PushRequest{ClientUID: 901, InfoHash: "srchash"}
	if p.resolveSkipChecking(context.Background(), reqNoPath, fc, newMeta) {
		t.Error("P8a: 空 SavePath 应回退")
	}
	req := &PushRequest{ClientUID: 901, InfoHash: "srchash", SavePath: "/PT/qb"}
	if p.resolveSkipChecking(context.Background(), req, fc, nil) {
		t.Error("P8b: newMeta nil 应回退")
	}
	noPieces := &fingerprint.TorrentMeta{Name: "x", PiecesHash: ""}
	if p.resolveSkipChecking(context.Background(), req, fc, noPieces) {
		t.Error("P8c: pieces 空（v2-hybrid 形态）应回退")
	}
}

// P9：客户端不具备二级锚能力（无 GetTorrentsByPath/ExportTorrent）→ false。
func TestResolveSkipCheckingByPath_NotCapable(t *testing.T) {
	p, db := newSkipGateEnv(t)
	db.Create(&model.ClientConfig{ID: 902, Name: "qb", Type: "qbittorrent",
		URL: "http://x", Role: "download", Enabled: true, SkipChecking: true})
	fc := &fakeGateClient{torrent: nil}
	newData := buildMinimalTorrent(t, "Movie.2020.mkv", 100, 0x01)
	newMeta, err := fingerprint.ComputeFromTorrent(newData)
	if err != nil {
		t.Fatal(err)
	}
	req := &PushRequest{ClientUID: 902, InfoHash: "srchash", SavePath: "/PT/qb"}
	if p.resolveSkipChecking(context.Background(), req, fc, newMeta) {
		t.Error("P9: 非二级锚能力客户端应回退")
	}
}
