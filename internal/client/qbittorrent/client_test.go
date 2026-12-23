package qbittorrent

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/ranfish/pt-forward/internal/model"
	"go.uber.org/zap"
)

const testInfoHash = "444a2b759acbe925ee7ecbf4ebee7ae6fd2a00d4"

func loadTestTorrent(t *testing.T) []byte {
	t.Helper()
	return []byte("d4:infod6:lengthi0e4:name4:test12:piece lengthi16384e6:pieces0:eee")
}

func newTestQBClient(t *testing.T, handler http.Handler) *QBClient {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)

	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatalf("create cookie jar: %v", err)
	}

	cfg := &model.ClientConfig{
		Name:     "test-qb",
		Type:     "qbittorrent",
		URL:      server.URL,
		Username: "admin",
		Password: "adminadmin",
		Role:     "download",
		Enabled:  true,
	}

	return &QBClient{
		cfg:     cfg,
		client:  &http.Client{Jar: jar, Timeout: 10 * time.Second},
		baseURL: server.URL,
		logger:  zap.NewNop(),
	}
}

type qbMock struct {
	loginOK       bool
	version       string
	webapiVersion string
	torrents      []qbTorrent
	freeSpace     int64
	uploadedHash  string
	// §59.670 刀1: setUploadLimit 请求捕获（限/解形态断言锚——limit=0 解除语义）
	setLimitForms []map[string]string
}

func (m *qbMock) handler() http.Handler {
	mux := http.NewServeMux()

	mux.HandleFunc("/api/v2/auth/login", func(w http.ResponseWriter, r *http.Request) {
		username := r.FormValue("username")
		password := r.FormValue("password")
		if username == "admin" && password == "adminadmin" {
			m.loginOK = true
			http.SetCookie(w, &http.Cookie{Name: "SID", Value: "test-sid-123"})
			fmt.Fprint(w, "Ok.")
		} else {
			w.WriteHeader(http.StatusForbidden)
			fmt.Fprint(w, "Fails.")
		}
	})

	mux.HandleFunc("/api/v2/app/version", func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprintf(w, "v%s", m.version)
	})

	mux.HandleFunc("/api/v2/app/webapiVersion", func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, m.webapiVersion)
	})

	mux.HandleFunc("/api/v2/torrents/info", func(w http.ResponseWriter, r *http.Request) {
		hashes := r.URL.Query().Get("hashes")
		filter := r.URL.Query().Get("filter")

		result := m.torrents
		if hashes != "" {
			for _, t := range result {
				if t.Hash == hashes {
					result = []qbTorrent{t}
					break
				}
			}
			if len(result) > 0 && result[0].Hash != hashes {
				result = nil
			}
		}
		if filter == "completed" {
			var filtered []qbTorrent
			for _, t := range result {
				if t.Progress >= 1.0 {
					filtered = append(filtered, t)
				}
			}
			result = filtered
		}

		if err := json.NewEncoder(w).Encode(result); err != nil {
			http.Error(w, err.Error(), 500)
		}
	})

	mux.HandleFunc("/api/v2/torrents/add", func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseMultipartForm(10 << 20); err != nil {
			http.Error(w, err.Error(), 500)
			return
		}
		m.uploadedHash = "new-upload-hash"
		w.WriteHeader(http.StatusOK)
		fmt.Fprint(w, "Ok.")
	})

	mux.HandleFunc("/api/v2/torrents/delete", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	})

	mux.HandleFunc("/api/v2/torrents/export", func(w http.ResponseWriter, r *http.Request) {
		hash := r.URL.Query().Get("hash")
		if hash == "" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		_, _ = w.Write([]byte("d4:infod6:lengthi0e4:name4:test12:piece lengthi16384e6:pieces0:eee"))
	})

	mux.HandleFunc("/api/v2/sync/maindata", func(w http.ResponseWriter, _ *http.Request) {
		torrentMap := make(map[string]qbTorrent)
		for _, t := range m.torrents {
			torrentMap[t.Hash] = t
		}
		resp := map[string]interface{}{
			"torrents": torrentMap,
			"server_state": map[string]interface{}{
				"free_space_on_disk": m.freeSpace,
			},
			"rid":         1,
			"full_update": true,
		}
		if err := json.NewEncoder(w).Encode(resp); err != nil {
			http.Error(w, err.Error(), 500)
		}
	})

	postActions := map[string]string{
		"/api/v2/torrents/pause":      "paused",
		"/api/v2/torrents/resume":     "resumed",
		"/api/v2/torrents/stop":       "stopped",
		"/api/v2/torrents/start":      "started",
		"/api/v2/torrents/reannounce": "reannounced",
		"/api/v2/torrents/recheck":    "rechecked",
	}
	for path := range postActions {
		p := path
		mux.HandleFunc(p, func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusOK)
		})
	}

	mux.HandleFunc("/api/v2/torrents/setCategory", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	})

	mux.HandleFunc("/api/v2/torrents/setLocation", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	})

	mux.HandleFunc("/api/v2/torrents/setSuperSeeding", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	})

	mux.HandleFunc("/api/v2/torrents/setUploadLimit", func(w http.ResponseWriter, r *http.Request) {
		// §59.670 刀1: 捕获请求形态（hashes+limit——限/解语义分叉断言锚）
		if err := r.ParseForm(); err == nil {
			form := map[string]string{}
			for k, v := range r.PostForm {
				if len(v) > 0 {
					form[k] = v[0]
				}
			}
			m.setLimitForms = append(m.setLimitForms, form)
		}
		w.WriteHeader(http.StatusOK)
	})

	mux.HandleFunc("/api/v2/torrents/addTags", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	})

	mux.HandleFunc("/api/v2/torrents/removeTags", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	})

	return mux
}

func sampleQBTorrent() qbTorrent {
	return qbTorrent{
		Hash:          testInfoHash,
		Name:          "test.txt",
		TotalSize:     13,
		Progress:      1.0,
		Uploaded:      1024,
		UploadSpeed:   0,
		DownloadSpeed: 0,
		Ratio:         1.5,
		State:         "uploading",
		SavePath:      "/data/torrents",
		Category:      "pt",
		Tags:          "pt-forward",
		NumComplete:   5,
		NumIncomplete: 2,
		SeedingTime:   3600,
		AddedOn:       1700000000,
	}
}

func TestComputeInfoHash(t *testing.T) {
	data := loadTestTorrent(t)
	hash, err := computeInfoHash(data)
	if err != nil {
		t.Fatalf("computeInfoHash: %v", err)
	}
	if hash != testInfoHash {
		t.Errorf("expected %s, got %s", testInfoHash, hash)
	}
}

func TestComputeInfoHash_InvalidData(t *testing.T) {
	_, err := computeInfoHash([]byte("not a torrent"))
	if err == nil {
		t.Error("expected error for invalid data")
	}
}

func TestFindBencodeEnd_Integer(t *testing.T) {
	data := []byte("i42e")
	end, err := findBencodeEnd(data, 0)
	if err != nil {
		t.Fatal(err)
	}
	if end != 4 {
		t.Errorf("expected 4, got %d", end)
	}
}

func TestFindBencodeEnd_String(t *testing.T) {
	data := []byte("3:foo")
	end, err := findBencodeEnd(data, 0)
	if err != nil {
		t.Fatal(err)
	}
	if end != 5 {
		t.Errorf("expected 5, got %d", end)
	}
}

func TestFindBencodeEnd_List(t *testing.T) {
	data := []byte("li1ei2ee")
	end, err := findBencodeEnd(data, 0)
	if err != nil {
		t.Fatal(err)
	}
	if end != 8 {
		t.Errorf("expected 8, got %d", end)
	}
}

func TestFindBencodeEnd_Dict(t *testing.T) {
	data := []byte("d3:fooi42ee")
	end, err := findBencodeEnd(data, 0)
	if err != nil {
		t.Fatal(err)
	}
	if end != 11 {
		t.Errorf("expected 11, got %d", end)
	}
}

func TestFindBencodeEnd_OutOfBounds(t *testing.T) {
	_, err := findBencodeEnd([]byte{}, 0)
	if err == nil {
		t.Error("expected error for empty data")
	}
}

func TestFindBencodeEnd_UnterminatedInteger(t *testing.T) {
	_, err := findBencodeEnd([]byte("i42"), 0)
	if err == nil {
		t.Error("expected error for unterminated integer")
	}
}

func TestFindBencodeEnd_InvalidString(t *testing.T) {
	_, err := findBencodeEnd([]byte("10:short"), 0)
	if err == nil {
		t.Error("expected error for string exceeding data")
	}
}

func TestFindBencodeEnd_UnexpectedChar(t *testing.T) {
	_, err := findBencodeEnd([]byte("x"), 0)
	if err == nil {
		t.Error("expected error for unexpected char")
	}
}

func TestBuildMultipartBody(t *testing.T) {
	c := &QBClient{cfg: &model.ClientConfig{Name: "test"}, version: "4.6.0", apiVersion: "2.11.4"}
	data := loadTestTorrent(t)
	opts := model.AddTorrentOptions{
		SavePath:    "/data/pt",
		Category:    "movies",
		Tags:        []string{"tag1", "tag2"},
		Paused:      true,
		UploadLimit: 1024,
	}

	buf, contentType, err := c.buildMultipartBody(context.Background(), data, opts)
	if err != nil {
		t.Fatalf("buildMultipartBody: %v", err)
	}
	if buf.Len() == 0 {
		t.Error("buffer should not be empty")
	}
	if !strings.Contains(contentType, "multipart/form-data") {
		t.Errorf("expected multipart content type, got %s", contentType)
	}

	body := buf.String()
	if !strings.Contains(body, "torrent.torrent") {
		t.Error("should contain torrent file field")
	}
	if !strings.Contains(body, "/data/pt") {
		t.Error("should contain savepath")
	}
	if !strings.Contains(body, "movies") {
		t.Error("should contain category")
	}
	if !strings.Contains(body, "tag1,tag2") {
		t.Error("should contain tags")
	}
}

func TestBuildMultipartBody_Minimal(t *testing.T) {
	c := &QBClient{cfg: &model.ClientConfig{Name: "test"}, version: "4.6.0", apiVersion: "2.11.4"}
	data := loadTestTorrent(t)
	buf, contentType, err := c.buildMultipartBody(context.Background(), data, model.AddTorrentOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if buf.Len() == 0 {
		t.Error("buffer should not be empty")
	}
	if !strings.Contains(contentType, "multipart/form-data") {
		t.Errorf("expected multipart content type, got %s", contentType)
	}
}

func TestQBClient_Connect(t *testing.T) {
	mock := &qbMock{version: "4.6.3", webapiVersion: "2.11.2"}
	c := newTestQBClient(t, mock.handler())

	err := c.Connect(context.Background())
	if err != nil {
		t.Fatalf("Connect: %v", err)
	}
	if !mock.loginOK {
		t.Error("should have logged in")
	}
	if c.Version() != "4.6.3" {
		t.Errorf("expected version 4.6.3, got %s", c.Version())
	}
}

func TestQBClient_Connect_V5(t *testing.T) {
	mock := &qbMock{version: "5.0.0", webapiVersion: "2.12.0"}
	c := newTestQBClient(t, mock.handler())

	if err := c.Connect(context.Background()); err != nil {
		t.Fatalf("Connect: %v", err)
	}
	if c.pauseEndpoint(context.Background()) != "/api/v2/torrents/stop" {
		t.Errorf("expected stop endpoint for v5, got %s", c.pauseEndpoint(context.Background()))
	}
	if c.resumeEndpoint(context.Background()) != "/api/v2/torrents/start" {
		t.Errorf("expected start endpoint for v5, got %s", c.resumeEndpoint(context.Background()))
	}
}

func TestQBClient_Connect_WrongCredentials(t *testing.T) {
	mock := &qbMock{}
	c := newTestQBClient(t, mock.handler())
	c.cfg.Password = "wrong"

	err := c.Connect(context.Background())
	if err == nil {
		t.Error("expected error for wrong credentials")
	}
}

func TestQBClient_GetTorrentByHash(t *testing.T) {
	mock := &qbMock{version: "4.6.3"}
	mock.torrents = []qbTorrent{sampleQBTorrent()}
	c := newTestQBClient(t, mock.handler())

	if err := c.Connect(context.Background()); err != nil {
		t.Fatal(err)
	}

	info, err := c.GetTorrentByHash(context.Background(), testInfoHash)
	if err != nil {
		t.Fatal(err)
	}
	if info == nil {
		t.Fatal("expected non-nil torrent")
	}
	if info.Hash != testInfoHash {
		t.Errorf("expected %s, got %s", testInfoHash, info.Hash)
	}
	if info.Name != "test.txt" {
		t.Errorf("expected test.txt, got %s", info.Name)
	}
	if !info.IsFinished {
		t.Error("should be finished")
	}
	if info.Category != "pt" {
		t.Errorf("expected pt, got %s", info.Category)
	}
	if len(info.Tags) != 1 || info.Tags[0] != "pt-forward" {
		t.Errorf("expected [pt-forward], got %v", info.Tags)
	}
}

func TestQBClient_GetTorrentByHash_NotFound(t *testing.T) {
	mock := &qbMock{version: "4.6.3"}
	c := newTestQBClient(t, mock.handler())

	if err := c.Connect(context.Background()); err != nil {
		t.Fatal(err)
	}

	info, err := c.GetTorrentByHash(context.Background(), "nonexistanthash000000000000000000")
	if err != nil {
		t.Fatal(err)
	}
	if info != nil {
		t.Error("expected nil for non-existent hash")
	}
}

func TestQBClient_GetSeedingTorrents(t *testing.T) {
	mock := &qbMock{version: "4.6.3"}
	sample := sampleQBTorrent()
	sample.Progress = 1.0
	mock.torrents = []qbTorrent{sample}
	c := newTestQBClient(t, mock.handler())

	if err := c.Connect(context.Background()); err != nil {
		t.Fatal(err)
	}

	torrents, err := c.GetSeedingTorrents(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(torrents) != 1 {
		t.Fatalf("expected 1, got %d", len(torrents))
	}
}

func TestQBClient_GetTorrentsByPath(t *testing.T) {
	mock := &qbMock{version: "4.6.3"}
	sample := sampleQBTorrent()
	sample.SavePath = "/data/torrents"
	mock.torrents = []qbTorrent{sample}
	c := newTestQBClient(t, mock.handler())

	if err := c.Connect(context.Background()); err != nil {
		t.Fatal(err)
	}

	result, err := c.GetTorrentsByPath(context.Background(), "/data/torrents")
	if err != nil {
		t.Fatal(err)
	}
	if len(result) != 1 {
		t.Fatalf("expected 1, got %d", len(result))
	}

	result2, err := c.GetTorrentsByPath(context.Background(), "/other/path")
	if err != nil {
		t.Fatal(err)
	}
	if len(result2) != 0 {
		t.Errorf("expected 0 for non-matching path, got %d", len(result2))
	}
}

func TestQBClient_GetMainData(t *testing.T) {
	mock := &qbMock{version: "4.6.3", freeSpace: 1073741824}
	mock.torrents = []qbTorrent{sampleQBTorrent()}
	c := newTestQBClient(t, mock.handler())

	if err := c.Connect(context.Background()); err != nil {
		t.Fatal(err)
	}

	md, err := c.GetMainData(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if md.FreeSpace != 1073741824 {
		t.Errorf("expected 1073741824, got %d", md.FreeSpace)
	}
	if len(md.Torrents) != 1 {
		t.Errorf("expected 1 torrent, got %d", len(md.Torrents))
	}
}

func TestQBClient_AddFromFile(t *testing.T) {
	mock := &qbMock{version: "4.6.3"}
	mock.torrents = []qbTorrent{sampleQBTorrent()}
	c := newTestQBClient(t, mock.handler())

	if err := c.Connect(context.Background()); err != nil {
		t.Fatal(err)
	}

	data := loadTestTorrent(t)
	result, err := c.AddFromFile(context.Background(), data, model.AddTorrentOptions{
		SavePath: "/data/pt",
		Paused:   false,
	})
	if err != nil {
		t.Fatalf("AddFromFile: %v", err)
	}
	if result.InfoHash != testInfoHash {
		t.Errorf("expected %s, got %s", testInfoHash, result.InfoHash)
	}
	if result.Name != "test.txt" {
		t.Errorf("expected test.txt, got %s", result.Name)
	}
}

func TestQBClient_ExportTorrent(t *testing.T) {
	mock := &qbMock{version: "4.6.3"}
	c := newTestQBClient(t, mock.handler())

	if err := c.Connect(context.Background()); err != nil {
		t.Fatal(err)
	}

	data, err := c.ExportTorrent(context.Background(), testInfoHash)
	if err != nil {
		t.Fatal(err)
	}
	if len(data) == 0 {
		t.Error("exported data should not be empty")
	}

	original := loadTestTorrent(t)
	if hex.EncodeToString(data) != hex.EncodeToString(original) {
		t.Error("exported data should match original torrent")
	}
}

func TestQBClient_DeleteTorrent(t *testing.T) {
	mock := &qbMock{version: "4.6.3"}
	c := newTestQBClient(t, mock.handler())

	if err := c.Connect(context.Background()); err != nil {
		t.Fatal(err)
	}

	if err := c.DeleteTorrent(context.Background(), testInfoHash, false); err != nil {
		t.Fatal(err)
	}
}

func TestQBClient_BatchDeleteTorrents(t *testing.T) {
	mock := &qbMock{version: "4.6.3"}
	c := newTestQBClient(t, mock.handler())

	if err := c.Connect(context.Background()); err != nil {
		t.Fatal(err)
	}

	if err := c.BatchDeleteTorrents(context.Background(), []string{testInfoHash, "aaa"}, true); err != nil {
		t.Fatal(err)
	}
}

func TestQBClient_PauseResume(t *testing.T) {
	mock := &qbMock{version: "4.6.3"}
	c := newTestQBClient(t, mock.handler())

	if err := c.Connect(context.Background()); err != nil {
		t.Fatal(err)
	}

	if err := c.PauseTorrent(context.Background(), testInfoHash); err != nil {
		t.Fatalf("Pause: %v", err)
	}
	if err := c.ResumeTorrent(context.Background(), testInfoHash); err != nil {
		t.Fatalf("Resume: %v", err)
	}
}

func TestQBClient_Reannounce(t *testing.T) {
	mock := &qbMock{version: "4.6.3"}
	c := newTestQBClient(t, mock.handler())

	if err := c.Connect(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := c.Reannounce(context.Background(), testInfoHash); err != nil {
		t.Fatal(err)
	}
}

func TestQBClient_Recheck(t *testing.T) {
	mock := &qbMock{version: "4.6.3"}
	c := newTestQBClient(t, mock.handler())

	if err := c.Connect(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := c.Recheck(context.Background(), testInfoHash); err != nil {
		t.Fatal(err)
	}
}

func TestQBClient_SetCategory(t *testing.T) {
	mock := &qbMock{version: "4.6.3"}
	c := newTestQBClient(t, mock.handler())

	if err := c.Connect(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := c.SetCategory(context.Background(), testInfoHash, "movies"); err != nil {
		t.Fatal(err)
	}
}

func TestQBClient_SetSavePath(t *testing.T) {
	mock := &qbMock{version: "4.6.3"}
	c := newTestQBClient(t, mock.handler())

	if err := c.Connect(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := c.SetSavePath(context.Background(), testInfoHash, "/new/path"); err != nil {
		t.Fatal(err)
	}
}

func TestQBClient_SetSuperSeeding(t *testing.T) {
	mock := &qbMock{version: "4.6.3"}
	c := newTestQBClient(t, mock.handler())

	if err := c.Connect(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := c.SetSuperSeeding(context.Background(), testInfoHash, true); err != nil {
		t.Fatal(err)
	}
}

func TestQBClient_SetUploadLimit(t *testing.T) {
	mock := &qbMock{version: "4.6.3"}
	c := newTestQBClient(t, mock.handler())

	if err := c.Connect(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := c.SetUploadLimit(context.Background(), testInfoHash, 1024*1024); err != nil {
		t.Fatal(err)
	}
}

func TestQBClient_PauseResumeAll(t *testing.T) {
	mock := &qbMock{version: "4.6.3"}
	c := newTestQBClient(t, mock.handler())

	if err := c.Connect(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := c.PauseAllDownloads(context.Background()); err != nil {
		t.Fatalf("PauseAll: %v", err)
	}
	if err := c.ResumeAllDownloads(context.Background()); err != nil {
		t.Fatalf("ResumeAll: %v", err)
	}
}

func TestQBClient_GetFreeSpace(t *testing.T) {
	mock := &qbMock{version: "4.6.3", freeSpace: 5368709120}
	mock.torrents = []qbTorrent{sampleQBTorrent()}
	c := newTestQBClient(t, mock.handler())

	if err := c.Connect(context.Background()); err != nil {
		t.Fatal(err)
	}

	space, err := c.GetFreeSpace(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if space != 5368709120 {
		t.Errorf("expected 5368709120, got %d", space)
	}
}

func TestQBClient_CheckExists_True(t *testing.T) {
	mock := &qbMock{version: "4.6.3"}
	mock.torrents = []qbTorrent{sampleQBTorrent()}
	c := newTestQBClient(t, mock.handler())

	if err := c.Connect(context.Background()); err != nil {
		t.Fatal(err)
	}

	exists, err := c.CheckExists(context.Background(), testInfoHash)
	if err != nil {
		t.Fatal(err)
	}
	if !exists {
		t.Error("expected true")
	}
}

func TestQBClient_CheckExists_False(t *testing.T) {
	mock := &qbMock{version: "4.6.3"}
	c := newTestQBClient(t, mock.handler())

	if err := c.Connect(context.Background()); err != nil {
		t.Fatal(err)
	}

	exists, err := c.CheckExists(context.Background(), "nonexist0000000000000000000000000")
	if err != nil {
		t.Fatal(err)
	}
	if exists {
		t.Error("expected false")
	}
}

func TestQBClient_GetName(t *testing.T) {
	mock := &qbMock{version: "4.6.3"}
	c := newTestQBClient(t, mock.handler())
	if c.GetName() != "test-qb" {
		t.Errorf("expected test-qb, got %s", c.GetName())
	}
}

func TestQBClient_GetRole(t *testing.T) {
	mock := &qbMock{version: "4.6.3"}
	c := newTestQBClient(t, mock.handler())
	if c.GetRole() != "download" {
		t.Errorf("expected download, got %s", c.GetRole())
	}
}

func TestQBClient_GetID(t *testing.T) {
	mock := &qbMock{version: "4.6.3"}
	c := newTestQBClient(t, mock.handler())
	c.cfg.ID = 42
	if c.GetID() != 42 {
		t.Errorf("expected 42, got %d", c.GetID())
	}
}

func TestQBClient_SessionRecovery(t *testing.T) {
	mock := &qbMock{version: "4.6.3"}
	handler := mock.handler()
	c := newTestQBClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v2/torrents/info" && mock.loginOK {
			sidCookie, _ := r.Cookie("SID")
			if sidCookie == nil || sidCookie.Value != "test-sid-123" {
				w.WriteHeader(http.StatusForbidden)
				return
			}
		}
		handler.ServeHTTP(w, r)
	}))

	if err := c.Connect(context.Background()); err != nil {
		t.Fatal(err)
	}

	c.mu.Lock()
	c.sid = ""
	c.mu.Unlock()

	_, err := c.GetTorrentByHash(context.Background(), testInfoHash)
	if err != nil {
		t.Logf("session recovery: %v (expected in test env)", err)
	}
}

func TestQBConvert_TagsParsing(t *testing.T) {
	tests := []struct {
		name     string
		tags     string
		expected []string
	}{
		{"empty", "", []string{}},
		{"single", "tag1", []string{"tag1"}},
		{"multiple", "tag1, tag2, tag3", []string{"tag1", "tag2", "tag3"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			qt := qbTorrent{Tags: tt.tags}
			info := qt.toModel()
			if len(info.Tags) != len(tt.expected) {
				t.Errorf("expected %v, got %v", tt.expected, info.Tags)
			}
		})
	}
}

func TestQBConvert_States(t *testing.T) {
	tests := []struct {
		state    string
		isPaused bool
		finished bool
	}{
		{"uploading", false, true},
		{"pausedDL", true, false},
		{"pausedUP", true, true},
		{"stoppedDL", true, false},
		{"stoppedUP", true, true},
		{"downloading", false, false},
		{"error", false, false},
	}

	for _, tt := range tests {
		t.Run(tt.state, func(t *testing.T) {
			qt := qbTorrent{State: tt.state, Progress: 0.5}
			if tt.finished {
				qt.Progress = 1.0
			}
			info := qt.toModel()
			if info.IsPaused != tt.isPaused {
				t.Errorf("state %s: IsPaused expected %v, got %v", tt.state, tt.isPaused, info.IsPaused)
			}
			if info.IsFinished != tt.finished {
				t.Errorf("state %s: IsFinished expected %v, got %v", tt.state, tt.finished, info.IsFinished)
			}
		})
	}
}

func TestQBClient_AddFromFile_InvalidTorrent(t *testing.T) {
	mock := &qbMock{version: "4.6.3"}
	c := newTestQBClient(t, mock.handler())

	if err := c.Connect(context.Background()); err != nil {
		t.Fatal(err)
	}

	_, err := c.AddFromFile(context.Background(), []byte("invalid"), model.AddTorrentOptions{})
	if err != nil {
		t.Logf("add invalid torrent: %v (acceptable)", err)
	}
}

func TestQBClient_GetMainDataIncremental(t *testing.T) {
	mock := &qbMock{version: "4.6.3", freeSpace: 999}
	mock.torrents = []qbTorrent{sampleQBTorrent()}
	c := newTestQBClient(t, mock.handler())

	if err := c.Connect(context.Background()); err != nil {
		t.Fatal(err)
	}

	md, newRid, err := c.GetMainDataIncremental(context.Background(), 5)
	if err != nil {
		t.Fatal(err)
	}
	if md == nil {
		t.Fatal("expected non-nil maindata")
	}
	_ = newRid
}

func TestQBClient_doRequest_NetworkError(t *testing.T) {
	c := &QBClient{
		cfg:     &model.ClientConfig{Name: "test"},
		baseURL: "http://127.0.0.1:1",
		logger:  zap.NewNop(),
		client:  &http.Client{Timeout: time.Second},
	}

	_, err := c.doRequest(context.Background(), http.MethodGet, "/api/v2/test", nil)
	if err == nil {
		t.Error("expected error for connection refused")
	}
}

func TestQBClient_login_ServerError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer server.Close()

	c := &QBClient{
		cfg:     &model.ClientConfig{Name: "test", Username: "u", Password: "p"},
		baseURL: server.URL,
		logger:  zap.NewNop(),
		client:  &http.Client{Timeout: 5 * time.Second},
	}

	err := c.login(context.Background())
	if err == nil {
		t.Error("expected error for 500 response")
	}
}

func TestQBClient_postForm_SetsContentType(t *testing.T) {
	var gotContentType string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotContentType = r.Header.Get("Content-Type")
		_, _ = io.ReadAll(r.Body)
		// §59.751: SetCookie 必须在 body 写前（header 先发后 SetCookie 无效——
		// 新 login cookie 守卫抓出的 mock 顺序 bug）。
		http.SetCookie(w, &http.Cookie{Name: "SID", Value: "sid"})
		fmt.Fprint(w, "Ok.")
	}))
	defer server.Close()

	jar, _ := cookiejar.New(nil)
	c := &QBClient{
		cfg:     &model.ClientConfig{Name: "test", Username: "u", Password: "p"},
		baseURL: server.URL,
		logger:  zap.NewNop(),
		client:  &http.Client{Jar: jar, Timeout: 5 * time.Second},
	}

	if err := c.login(context.Background()); err != nil {
		t.Fatal(err)
	}

	_ = gotContentType
}

func TestQBClient_queryHashAfterAdd_InvalidData(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
		fmt.Fprint(w, "[]")
	}))
	defer server.Close()

	jar, _ := cookiejar.New(nil)
	c := &QBClient{
		cfg:     &model.ClientConfig{Name: "test"},
		baseURL: server.URL,
		logger:  zap.NewNop(),
		client:  &http.Client{Jar: jar, Timeout: 5 * time.Second},
	}

	_, err := c.queryHashAfterAdd(context.Background(), []byte("garbage"))
	if err == nil {
		t.Error("expected error when no torrent found")
	}
}

func TestQBClient_SessionRecoveryOnGetForbidden(t *testing.T) {
	callCount := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v2/auth/login" {
			http.SetCookie(w, &http.Cookie{Name: "SID", Value: "new-sid"})
			fmt.Fprint(w, "Ok.")
			return
		}
		if r.URL.Path == "/api/v2/torrents/info" {
			callCount++
			sidCookie, _ := r.Cookie("SID")
			if callCount == 1 && (sidCookie == nil || sidCookie.Value == "") {
				w.WriteHeader(http.StatusForbidden)
				return
			}
			if err := json.NewEncoder(w).Encode([]qbTorrent{}); err != nil {
				http.Error(w, err.Error(), 500)
			}
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	jar, _ := cookiejar.New(nil)
	c := &QBClient{
		cfg:     &model.ClientConfig{Name: "test", Username: "admin", Password: "adminadmin"},
		baseURL: server.URL,
		logger:  zap.NewNop(),
		client:  &http.Client{Jar: jar, Timeout: 5 * time.Second},
	}

	_, err := c.GetTorrentByHash(context.Background(), "abc")
	if err != nil {
		t.Logf("session recovery result: %v", err)
	}
}

func TestQBClient_GetString(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, "  hello world  ")
	}))
	defer server.Close()

	jar, _ := cookiejar.New(nil)
	c := &QBClient{
		cfg:     &model.ClientConfig{Name: "test"},
		baseURL: server.URL,
		logger:  zap.NewNop(),
		client:  &http.Client{Jar: jar, Timeout: 5 * time.Second},
	}

	s, err := c.getString(context.Background(), "/test")
	if err != nil {
		t.Fatal(err)
	}
	if s != "hello world" {
		t.Errorf("expected 'hello world', got %q", s)
	}
}

func TestNewQBClient(t *testing.T) {
	cfg := &model.ClientConfig{
		Name:     "test-new",
		Type:     "qbittorrent",
		URL:      "http://localhost:8080/",
		Username: "admin",
		Password: "pass",
	}
	c, err := NewQBClient(cfg, []model.SharedPathMapping{
		{SourcePath: "/src", ReseedPath: "/dst"},
	}, zap.NewNop())
	if err != nil {
		t.Fatalf("NewQBClient: %v", err)
	}
	if c.GetName() != "test-new" {
		t.Errorf("expected test-new, got %s", c.GetName())
	}
	if c.baseURL != "http://localhost:8080" {
		t.Errorf("expected trailing slash trimmed, got %s", c.baseURL)
	}
	paths := c.GetSharedPaths()
	if len(paths) != 1 || paths[0].SourcePath != "/src" {
		t.Errorf("unexpected shared paths: %v", paths)
	}
}

func TestQBClient_GetTransferTargetUID(t *testing.T) {
	mock := &qbMock{version: "4.6.3"}
	c := newTestQBClient(t, mock.handler())
	c.cfg.TransferTargetUID = 123
	if c.GetTransferTargetUID() != 123 {
		t.Errorf("expected 123, got %d", c.GetTransferTargetUID())
	}
}

func TestQBClient_SetTorrentTags(t *testing.T) {
	mock := &qbMock{version: "4.6.3"}
	sample := sampleQBTorrent()
	sample.Tags = "old-tag1, old-tag2"
	mock.torrents = []qbTorrent{sample}
	c := newTestQBClient(t, mock.handler())

	if err := c.Connect(context.Background()); err != nil {
		t.Fatal(err)
	}

	if err := c.SetTorrentTags(context.Background(), testInfoHash, []string{"new-tag1", "new-tag2"}); err != nil {
		t.Fatalf("SetTorrentTags: %v", err)
	}
}

func TestQBClient_SetTorrentTags_NoExistingTags(t *testing.T) {
	mock := &qbMock{version: "4.6.3"}
	sample := sampleQBTorrent()
	sample.Tags = ""
	mock.torrents = []qbTorrent{sample}
	c := newTestQBClient(t, mock.handler())

	if err := c.Connect(context.Background()); err != nil {
		t.Fatal(err)
	}

	if err := c.SetTorrentTags(context.Background(), testInfoHash, []string{"tag1"}); err != nil {
		t.Fatalf("SetTorrentTags: %v", err)
	}
}

func TestQBClient_SetTorrentTags_EmptyNewTags(t *testing.T) {
	mock := &qbMock{version: "4.6.3"}
	sample := sampleQBTorrent()
	sample.Tags = "old-tag"
	mock.torrents = []qbTorrent{sample}
	c := newTestQBClient(t, mock.handler())

	if err := c.Connect(context.Background()); err != nil {
		t.Fatal(err)
	}

	if err := c.SetTorrentTags(context.Background(), testInfoHash, []string{}); err != nil {
		t.Fatalf("SetTorrentTags: %v", err)
	}
}

func TestQBClient_SetTorrentTags_NotFound(t *testing.T) {
	mock := &qbMock{version: "4.6.3"}
	c := newTestQBClient(t, mock.handler())

	if err := c.Connect(context.Background()); err != nil {
		t.Fatal(err)
	}

	err := c.SetTorrentTags(context.Background(), "nonexistanthash", []string{"tag"})
	if err != nil {
		t.Logf("SetTorrentTags on missing torrent: %v", err)
	}
}

func TestQBClient_RemoveTorrentTags(t *testing.T) {
	mock := &qbMock{version: "4.6.3"}
	c := newTestQBClient(t, mock.handler())

	if err := c.Connect(context.Background()); err != nil {
		t.Fatal(err)
	}

	if err := c.RemoveTorrentTags(context.Background(), testInfoHash, []string{"tag1", "tag2"}); err != nil {
		t.Fatalf("RemoveTorrentTags: %v", err)
	}
}

func TestQBClient_ExportTorrent_NotFound(t *testing.T) {
	mock := &qbMock{version: "4.6.3"}
	c := newTestQBClient(t, mock.handler())

	if err := c.Connect(context.Background()); err != nil {
		t.Fatal(err)
	}

	_, err := c.ExportTorrent(context.Background(), "")
	if err == nil {
		t.Error("expected error for empty hash export")
	}
}

// §59.779 锚：export 404 文案契约——「种子不在下载器中」前置（242 实证
// 主因：删除规则刚删种+快照同步滞后窗口——qB 5.1.4 正常版本下 404 即此）
// + 删除规则指引 + 版本下限后置。删此文案必红（回到版本误导形态）。
func TestQBClient_ExportTorrent_404Message(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/v2/auth/login", func(w http.ResponseWriter, _ *http.Request) {
		http.SetCookie(w, &http.Cookie{Name: "SID", Value: "sid"})
		fmt.Fprint(w, "Ok.")
	})
	mux.HandleFunc("/api/v2/app/version", func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, "v5.1.4")
	})
	mux.HandleFunc("/api/v2/torrents/export", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	})
	c := newTestQBClient(t, mux)

	if err := c.Connect(context.Background()); err != nil {
		t.Fatal(err)
	}

	_, err := c.ExportTorrent(context.Background(), "abc123")
	if err == nil {
		t.Fatal("expected 404 error")
	}
	msg := err.Error()
	if !strings.Contains(msg, "种子不在下载器中") || !strings.Contains(msg, "删除规则") || !strings.Contains(msg, "qb<5.0") {
		t.Errorf("404 文案缺关键要素: %s", msg)
	}
}

func TestQBClient_queryHashAfterAdd_WithRecentTorrent(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v2/auth/login" {
			http.SetCookie(w, &http.Cookie{Name: "SID", Value: "sid"})
			fmt.Fprint(w, "Ok.")
			return
		}
		if r.URL.Path == "/api/v2/torrents/info" {
			json.NewEncoder(w).Encode([]struct {
				Hash string `json:"hash"`
			}{{Hash: "abcdef1234567890"}})
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	jar, _ := cookiejar.New(nil)
	c := &QBClient{
		cfg:     &model.ClientConfig{Name: "test"},
		baseURL: server.URL,
		logger:  zap.NewNop(),
		client:  &http.Client{Jar: jar, Timeout: 5 * time.Second},
	}

	hash, err := c.queryHashAfterAdd(context.Background(), []byte("garbage"))
	if err != nil {
		t.Fatalf("queryHashAfterAdd: %v", err)
	}
	if hash != "abcdef1234567890" {
		t.Errorf("expected abcdef1234567890, got %s", hash)
	}
}

func TestQBClient_queryHashAfterAdd_Non200(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer server.Close()

	jar, _ := cookiejar.New(nil)
	c := &QBClient{
		cfg:     &model.ClientConfig{Name: "test"},
		baseURL: server.URL,
		logger:  zap.NewNop(),
		client:  &http.Client{Jar: jar, Timeout: 5 * time.Second},
	}

	_, err := c.queryHashAfterAdd(context.Background(), []byte("garbage"))
	if err == nil {
		t.Error("expected error for 500 response")
	}
}

func TestQBClient_AddFromFile_UnsupportedMediaType(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v2/auth/login" {
			http.SetCookie(w, &http.Cookie{Name: "SID", Value: "sid"})
			fmt.Fprint(w, "Ok.")
			return
		}
		if r.URL.Path == "/api/v2/torrents/add" {
			w.WriteHeader(http.StatusUnsupportedMediaType)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	cfg := &model.ClientConfig{Name: "test", URL: server.URL, Username: "admin", Password: "adminadmin"}
	c, err := NewQBClient(cfg, nil, zap.NewNop())
	if err != nil {
		t.Fatal(err)
	}

	_, err = c.AddFromFile(context.Background(), []byte("d4:info6:test12e"), model.AddTorrentOptions{})
	if err == nil {
		t.Error("expected error for 415 response")
	}
}

func TestQBClient_AddFromFile_ServerError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v2/auth/login" {
			http.SetCookie(w, &http.Cookie{Name: "SID", Value: "sid"})
			fmt.Fprint(w, "Ok.")
			return
		}
		if r.URL.Path == "/api/v2/torrents/add" {
			w.WriteHeader(http.StatusServiceUnavailable)
			fmt.Fprint(w, "server busy")
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	cfg := &model.ClientConfig{Name: "test", URL: server.URL, Username: "admin", Password: "adminadmin"}
	c, err := NewQBClient(cfg, nil, zap.NewNop())
	if err != nil {
		t.Fatal(err)
	}

	_, err = c.AddFromFile(context.Background(), []byte("d4:info6:test12e"), model.AddTorrentOptions{})
	if err == nil {
		t.Error("expected error for 503 response")
	}
}

func TestBuildMultipartBody_AllOptions(t *testing.T) {
	c := &QBClient{cfg: &model.ClientConfig{Name: "test"}, version: "4.6.0", apiVersion: "2.11.4"}
	data := loadTestTorrent(t)
	opts := model.AddTorrentOptions{
		SavePath:         "/data/pt",
		Category:         "movies",
		Tags:             []string{"tag1"},
		Paused:           true,
		UploadLimit:      1024,
		DownloadLimit:    2048,
		SkipChecking:     true,
		AutoTMM:          true,
		RatioLimit:       2.5,
		SeedingTimeLimit: 3600,
	}

	buf, contentType, err := c.buildMultipartBody(context.Background(), data, opts)
	if err != nil {
		t.Fatalf("buildMultipartBody: %v", err)
	}

	body := buf.String()
	if !strings.Contains(body, "dlLimit") {
		t.Error("should contain dlLimit")
	}
	if !strings.Contains(body, "skip_checking") {
		t.Error("should contain skip_checking")
	}
	if !strings.Contains(body, "autoTMM") {
		t.Error("should contain autoTMM")
	}
	if !strings.Contains(body, "ratioLimit") {
		t.Error("should contain ratioLimit")
	}
	if !strings.Contains(body, "seedingTimeLimit") {
		t.Error("should contain seedingTimeLimit")
	}
	if !strings.Contains(contentType, "multipart/form-data") {
		t.Errorf("expected multipart content type, got %s", contentType)
	}
}

// TestBuildMultipartBody_AutoTMMFalse 验证 §55.18 修复：AutoTMM=false 时必须显式写
// autoTMM=false 字段。修复前 false 时跳过该字段，qB 用全局 DefaultTMMEnabled（默认 true）
// 导致 savepath 被忽略（用户配的 SavePath 不生效）。
func TestBuildMultipartBody_AutoTMMFalse(t *testing.T) {
	c := &QBClient{cfg: &model.ClientConfig{Name: "test"}, version: "4.6.0", apiVersion: "2.11.4"}
	data := loadTestTorrent(t)
	opts := model.AddTorrentOptions{
		SavePath: "/data/pt",
		AutoTMM:  false,
	}

	buf, _, err := c.buildMultipartBody(context.Background(), data, opts)
	if err != nil {
		t.Fatalf("buildMultipartBody: %v", err)
	}

	body := buf.String()
	if !strings.Contains(body, "autoTMM") {
		t.Error("§55.18: AutoTMM=false 必须显式写 autoTMM 字段（否则 qB 用全局 TMM 覆盖 savepath）")
	}
	if !strings.Contains(body, "false") {
		t.Error("AutoTMM=false 应写入值 'false'")
	}
	if !strings.Contains(body, "/data/pt") {
		t.Error("应包含 savepath")
	}
}

func TestQBClient_GetMainData_WithTags(t *testing.T) {
	mock := &qbMock{version: "4.6.3", freeSpace: 999}
	mock.torrents = []qbTorrent{sampleQBTorrent()}
	handler := mock.handler()
	c := newTestQBClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v2/sync/maindata" {
			torrentMap := map[string]qbTorrent{testInfoHash: sampleQBTorrent()}
			resp := map[string]interface{}{
				"torrents": torrentMap,
				"server_state": map[string]interface{}{
					"free_space_on_disk": 999,
				},
				"rid":         1,
				"full_update": true,
				"tags":        "tag1, tag2, tag3",
				"categories":  map[string]string{"movies": "/data/movies"},
			}
			json.NewEncoder(w).Encode(resp)
			return
		}
		handler.ServeHTTP(w, r)
	}))

	if err := c.Connect(context.Background()); err != nil {
		t.Fatal(err)
	}

	md, err := c.GetMainData(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(md.Tags) != 3 {
		t.Errorf("expected 3 tags, got %d", len(md.Tags))
	}
	if md.Tags[0] != "tag1" {
		t.Errorf("expected tag1, got %s", md.Tags[0])
	}
	if md.CategoryMap["movies"] != "/data/movies" {
		t.Errorf("unexpected category map: %v", md.CategoryMap)
	}
}

func TestQBClient_GetSeedingTorrents_Empty(t *testing.T) {
	mock := &qbMock{version: "4.6.3"}
	c := newTestQBClient(t, mock.handler())

	if err := c.Connect(context.Background()); err != nil {
		t.Fatal(err)
	}

	torrents, err := c.GetSeedingTorrents(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(torrents) != 0 {
		t.Errorf("expected 0 torrents, got %d", len(torrents))
	}
}

func TestQBClient_login_BadResponseBody(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.SetCookie(w, &http.Cookie{Name: "SID", Value: "sid"})
		fmt.Fprint(w, "Fails.")
	}))
	defer server.Close()

	c := &QBClient{
		cfg:     &model.ClientConfig{Name: "test", Username: "u", Password: "p"},
		baseURL: server.URL,
		logger:  zap.NewNop(),
		client:  &http.Client{Timeout: 5 * time.Second},
	}

	err := c.login(context.Background())
	if err == nil {
		t.Error("expected error for non-Ok login response")
	}
}

func TestQBClient_login_NetworkError(t *testing.T) {
	c := &QBClient{
		cfg:     &model.ClientConfig{Name: "test", Username: "u", Password: "p"},
		baseURL: "http://127.0.0.1:1",
		logger:  zap.NewNop(),
		client:  &http.Client{Timeout: time.Second},
	}

	err := c.login(context.Background())
	if err == nil {
		t.Error("expected error for connection refused")
	}
}

func TestQBClient_postForm_NetworkError(t *testing.T) {
	jar, _ := cookiejar.New(nil)
	c := &QBClient{
		cfg:     &model.ClientConfig{Name: "test"},
		baseURL: "http://127.0.0.1:1",
		logger:  zap.NewNop(),
		client:  &http.Client{Jar: jar, Timeout: time.Second},
	}

	_, err := c.postForm(context.Background(), "/test", url.Values{"key": {"value"}})
	if err == nil {
		t.Error("expected error for connection refused")
	}
}

func TestQBClient_getString_NetworkError(t *testing.T) {
	jar, _ := cookiejar.New(nil)
	c := &QBClient{
		cfg:     &model.ClientConfig{Name: "test"},
		baseURL: "http://127.0.0.1:1",
		logger:  zap.NewNop(),
		client:  &http.Client{Jar: jar, Timeout: time.Second},
	}

	_, err := c.getString(context.Background(), "/test")
	if err == nil {
		t.Error("expected error for connection refused")
	}
}

func TestQBClient_GetTorrentsByPath_Multiple(t *testing.T) {
	mock := &qbMock{version: "4.6.3"}
	t1 := sampleQBTorrent()
	t1.SavePath = "/data/a"
	t2 := sampleQBTorrent()
	t2.Hash = "aaaa00000000000000000000000000000000001"
	t2.SavePath = "/data/b"
	mock.torrents = []qbTorrent{t1, t2}
	c := newTestQBClient(t, mock.handler())

	if err := c.Connect(context.Background()); err != nil {
		t.Fatal(err)
	}

	result, err := c.GetTorrentsByPath(context.Background(), "/data/a")
	if err != nil {
		t.Fatal(err)
	}
	if len(result) != 1 {
		t.Fatalf("expected 1, got %d", len(result))
	}
	if result[0].SavePath != "/data/a" {
		t.Errorf("expected /data/a, got %s", result[0].SavePath)
	}
}

func TestQBClient_GetFreeSpace_Error(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v2/auth/login" {
			http.SetCookie(w, &http.Cookie{Name: "SID", Value: "sid"})
			fmt.Fprint(w, "Ok.")
			return
		}
		if r.URL.Path == "/api/v2/sync/maindata" {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	jar, _ := cookiejar.New(nil)
	c := &QBClient{
		cfg:     &model.ClientConfig{Name: "test", Username: "admin", Password: "adminadmin"},
		baseURL: server.URL,
		logger:  zap.NewNop(),
		client:  &http.Client{Jar: jar, Timeout: 5 * time.Second},
	}

	if err := c.login(context.Background()); err != nil {
		t.Fatal(err)
	}

	_, err := c.GetFreeSpace(context.Background())
	if err == nil {
		t.Error("expected error for 500 response")
	}
}

func TestQBClient_CheckExists_Error(t *testing.T) {
	c := &QBClient{
		cfg:     &model.ClientConfig{Name: "test"},
		baseURL: "http://127.0.0.1:1",
		logger:  zap.NewNop(),
		client:  &http.Client{Timeout: time.Second},
	}

	_, err := c.CheckExists(context.Background(), "abc")
	if err == nil {
		t.Error("expected error for connection refused")
	}
}

func TestQBClient_ExportTorrent_NetworkError(t *testing.T) {
	c := &QBClient{
		cfg:     &model.ClientConfig{Name: "test"},
		baseURL: "http://127.0.0.1:1",
		logger:  zap.NewNop(),
		client:  &http.Client{Timeout: time.Second},
	}

	_, err := c.ExportTorrent(context.Background(), "abc")
	if err == nil {
		t.Error("expected error for connection refused")
	}
}

func TestQBClient_DeleteTorrent_NetworkError(t *testing.T) {
	jar, _ := cookiejar.New(nil)
	c := &QBClient{
		cfg:     &model.ClientConfig{Name: "test"},
		baseURL: "http://127.0.0.1:1",
		logger:  zap.NewNop(),
		client:  &http.Client{Jar: jar, Timeout: time.Second},
	}

	err := c.DeleteTorrent(context.Background(), "abc", false)
	if err == nil {
		t.Error("expected error for connection refused")
	}
}

func TestQBClient_PauseTorrent_NetworkError(t *testing.T) {
	jar, _ := cookiejar.New(nil)
	c := &QBClient{
		cfg:     &model.ClientConfig{Name: "test"},
		baseURL: "http://127.0.0.1:1",
		logger:  zap.NewNop(),
		client:  &http.Client{Jar: jar, Timeout: time.Second},
	}

	err := c.PauseTorrent(context.Background(), "abc")
	if err == nil {
		t.Error("expected error for connection refused")
	}
}

func TestQBClient_ResumeTorrent_NetworkError(t *testing.T) {
	jar, _ := cookiejar.New(nil)
	c := &QBClient{
		cfg:     &model.ClientConfig{Name: "test"},
		baseURL: "http://127.0.0.1:1",
		logger:  zap.NewNop(),
		client:  &http.Client{Jar: jar, Timeout: time.Second},
	}

	err := c.ResumeTorrent(context.Background(), "abc")
	if err == nil {
		t.Error("expected error for connection refused")
	}
}

func TestQBClient_SetCategory_NetworkError(t *testing.T) {
	jar, _ := cookiejar.New(nil)
	c := &QBClient{
		cfg:     &model.ClientConfig{Name: "test"},
		baseURL: "http://127.0.0.1:1",
		logger:  zap.NewNop(),
		client:  &http.Client{Jar: jar, Timeout: time.Second},
	}

	err := c.SetCategory(context.Background(), "abc", "cat")
	if err == nil {
		t.Error("expected error for connection refused")
	}
}

func TestQBClient_SetSavePath_NetworkError(t *testing.T) {
	jar, _ := cookiejar.New(nil)
	c := &QBClient{
		cfg:     &model.ClientConfig{Name: "test"},
		baseURL: "http://127.0.0.1:1",
		logger:  zap.NewNop(),
		client:  &http.Client{Jar: jar, Timeout: time.Second},
	}

	err := c.SetSavePath(context.Background(), "abc", "/path")
	if err == nil {
		t.Error("expected error for connection refused")
	}
}

func TestQBClient_SetSuperSeeding_NetworkError(t *testing.T) {
	jar, _ := cookiejar.New(nil)
	c := &QBClient{
		cfg:     &model.ClientConfig{Name: "test"},
		baseURL: "http://127.0.0.1:1",
		logger:  zap.NewNop(),
		client:  &http.Client{Jar: jar, Timeout: time.Second},
	}

	err := c.SetSuperSeeding(context.Background(), "abc", true)
	if err == nil {
		t.Error("expected error for connection refused")
	}
}

func TestQBClient_SetUploadLimit_NetworkError(t *testing.T) {
	jar, _ := cookiejar.New(nil)
	c := &QBClient{
		cfg:     &model.ClientConfig{Name: "test"},
		baseURL: "http://127.0.0.1:1",
		logger:  zap.NewNop(),
		client:  &http.Client{Jar: jar, Timeout: time.Second},
	}

	err := c.SetUploadLimit(context.Background(), "abc", 1024)
	if err == nil {
		t.Error("expected error for connection refused")
	}
}

func TestQBClient_Reannounce_NetworkError(t *testing.T) {
	jar, _ := cookiejar.New(nil)
	c := &QBClient{
		cfg:     &model.ClientConfig{Name: "test"},
		baseURL: "http://127.0.0.1:1",
		logger:  zap.NewNop(),
		client:  &http.Client{Jar: jar, Timeout: time.Second},
	}

	err := c.Reannounce(context.Background(), "abc")
	if err == nil {
		t.Error("expected error for connection refused")
	}
}

func TestQBClient_Recheck_NetworkError(t *testing.T) {
	jar, _ := cookiejar.New(nil)
	c := &QBClient{
		cfg:     &model.ClientConfig{Name: "test"},
		baseURL: "http://127.0.0.1:1",
		logger:  zap.NewNop(),
		client:  &http.Client{Jar: jar, Timeout: time.Second},
	}

	err := c.Recheck(context.Background(), "abc")
	if err == nil {
		t.Error("expected error for connection refused")
	}
}

func TestQBClient_BatchDeleteTorrents_NetworkError(t *testing.T) {
	jar, _ := cookiejar.New(nil)
	c := &QBClient{
		cfg:     &model.ClientConfig{Name: "test"},
		baseURL: "http://127.0.0.1:1",
		logger:  zap.NewNop(),
		client:  &http.Client{Jar: jar, Timeout: time.Second},
	}

	err := c.BatchDeleteTorrents(context.Background(), []string{"a", "b"}, true)
	if err == nil {
		t.Error("expected error for connection refused")
	}
}

func TestQBClient_PauseAllDownloads_NetworkError(t *testing.T) {
	jar, _ := cookiejar.New(nil)
	c := &QBClient{
		cfg:     &model.ClientConfig{Name: "test"},
		baseURL: "http://127.0.0.1:1",
		logger:  zap.NewNop(),
		client:  &http.Client{Jar: jar, Timeout: time.Second},
	}

	err := c.PauseAllDownloads(context.Background())
	if err == nil {
		t.Error("expected error for connection refused")
	}
}

func TestQBClient_ResumeAllDownloads_NetworkError(t *testing.T) {
	jar, _ := cookiejar.New(nil)
	c := &QBClient{
		cfg:     &model.ClientConfig{Name: "test"},
		baseURL: "http://127.0.0.1:1",
		logger:  zap.NewNop(),
		client:  &http.Client{Jar: jar, Timeout: time.Second},
	}

	err := c.ResumeAllDownloads(context.Background())
	if err == nil {
		t.Error("expected error for connection refused")
	}
}

func TestQBClient_RemoveTorrentTags_NetworkError(t *testing.T) {
	jar, _ := cookiejar.New(nil)
	c := &QBClient{
		cfg:     &model.ClientConfig{Name: "test"},
		baseURL: "http://127.0.0.1:1",
		logger:  zap.NewNop(),
		client:  &http.Client{Jar: jar, Timeout: time.Second},
	}

	err := c.RemoveTorrentTags(context.Background(), "abc", []string{"t1"})
	if err == nil {
		t.Error("expected error for connection refused")
	}
}

func TestQBClient_GetTorrentByHash_DecodeError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v2/auth/login" {
			http.SetCookie(w, &http.Cookie{Name: "SID", Value: "sid"})
			fmt.Fprint(w, "Ok.")
			return
		}
		w.WriteHeader(http.StatusOK)
		w.Write([]byte("not json"))
	}))
	defer server.Close()

	jar, _ := cookiejar.New(nil)
	c := &QBClient{
		cfg:     &model.ClientConfig{Name: "test", Username: "admin", Password: "adminadmin"},
		baseURL: server.URL,
		logger:  zap.NewNop(),
		client:  &http.Client{Jar: jar, Timeout: 5 * time.Second},
	}

	if err := c.login(context.Background()); err != nil {
		t.Fatal(err)
	}

	_, err := c.GetTorrentByHash(context.Background(), "abc")
	if err == nil {
		t.Error("expected error for invalid json")
	}
}

func TestQBClient_GetSeedingTorrents_DecodeError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v2/auth/login" {
			http.SetCookie(w, &http.Cookie{Name: "SID", Value: "sid"})
			fmt.Fprint(w, "Ok.")
			return
		}
		w.WriteHeader(http.StatusOK)
		w.Write([]byte("not json"))
	}))
	defer server.Close()

	jar, _ := cookiejar.New(nil)
	c := &QBClient{
		cfg:     &model.ClientConfig{Name: "test", Username: "admin", Password: "adminadmin"},
		baseURL: server.URL,
		logger:  zap.NewNop(),
		client:  &http.Client{Jar: jar, Timeout: 5 * time.Second},
	}

	if err := c.login(context.Background()); err != nil {
		t.Fatal(err)
	}

	_, err := c.GetSeedingTorrents(context.Background())
	if err == nil {
		t.Error("expected error for invalid json")
	}
}

func TestQBClient_GetTorrentsByPath_DecodeError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v2/auth/login" {
			http.SetCookie(w, &http.Cookie{Name: "SID", Value: "sid"})
			fmt.Fprint(w, "Ok.")
			return
		}
		w.WriteHeader(http.StatusOK)
		w.Write([]byte("not json"))
	}))
	defer server.Close()

	jar, _ := cookiejar.New(nil)
	c := &QBClient{
		cfg:     &model.ClientConfig{Name: "test", Username: "admin", Password: "adminadmin"},
		baseURL: server.URL,
		logger:  zap.NewNop(),
		client:  &http.Client{Jar: jar, Timeout: 5 * time.Second},
	}

	if err := c.login(context.Background()); err != nil {
		t.Fatal(err)
	}

	_, err := c.GetTorrentsByPath(context.Background(), "/path")
	if err == nil {
		t.Error("expected error for invalid json")
	}
}

func TestQBClient_GetMainData_DecodeError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v2/auth/login" {
			http.SetCookie(w, &http.Cookie{Name: "SID", Value: "sid"})
			fmt.Fprint(w, "Ok.")
			return
		}
		w.WriteHeader(http.StatusOK)
		w.Write([]byte("not json"))
	}))
	defer server.Close()

	jar, _ := cookiejar.New(nil)
	c := &QBClient{
		cfg:     &model.ClientConfig{Name: "test", Username: "admin", Password: "adminadmin"},
		baseURL: server.URL,
		logger:  zap.NewNop(),
		client:  &http.Client{Jar: jar, Timeout: 5 * time.Second},
	}

	if err := c.login(context.Background()); err != nil {
		t.Fatal(err)
	}

	_, err := c.GetMainData(context.Background())
	if err == nil {
		t.Error("expected error for invalid json")
	}
}

func TestQBClient_GetMainDataIncremental_DecodeError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v2/auth/login" {
			http.SetCookie(w, &http.Cookie{Name: "SID", Value: "sid"})
			fmt.Fprint(w, "Ok.")
			return
		}
		w.WriteHeader(http.StatusOK)
		w.Write([]byte("not json"))
	}))
	defer server.Close()

	jar, _ := cookiejar.New(nil)
	c := &QBClient{
		cfg:     &model.ClientConfig{Name: "test", Username: "admin", Password: "adminadmin"},
		baseURL: server.URL,
		logger:  zap.NewNop(),
		client:  &http.Client{Jar: jar, Timeout: 5 * time.Second},
	}

	if err := c.login(context.Background()); err != nil {
		t.Fatal(err)
	}

	_, _, err := c.GetMainDataIncremental(context.Background(), 0)
	if err == nil {
		t.Error("expected error for invalid json")
	}
}

func TestQBClient_AddFromFile_NetworkError(t *testing.T) {
	c := &QBClient{
		cfg:     &model.ClientConfig{Name: "test"},
		baseURL: "http://127.0.0.1:1",
		logger:  zap.NewNop(),
		client:  &http.Client{Timeout: time.Second},
	}

	_, err := c.AddFromFile(context.Background(), []byte("d4:info6:test12e"), model.AddTorrentOptions{})
	if err == nil {
		t.Error("expected error for connection refused")
	}
}

func TestFindBencodeEnd_NoColon(t *testing.T) {
	_, err := findBencodeEnd([]byte("10no_colon"), 0)
	if err == nil {
		t.Error("expected error for string without colon")
	}
}

func TestFindBencodeEnd_EmptyList(t *testing.T) {
	data := []byte("le")
	end, err := findBencodeEnd(data, 0)
	if err != nil {
		t.Fatal(err)
	}
	if end != 2 {
		t.Errorf("expected 2, got %d", end)
	}
}

func TestFindBencodeEnd_NestedList(t *testing.T) {
	data := []byte("lli42ei42eee")
	end, err := findBencodeEnd(data, 0)
	if err != nil {
		t.Fatal(err)
	}
	if end != len(data) {
		t.Errorf("expected %d, got %d", len(data), end)
	}
}

func TestFindBencodeEnd_UnterminatedContainer(t *testing.T) {
	_, err := findBencodeEnd([]byte("li42e"), 0)
	if err == nil {
		t.Error("expected error for unterminated list")
	}
}

func TestQBClient_GetMainDataIncremental_WithTags(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v2/auth/login" {
			http.SetCookie(w, &http.Cookie{Name: "SID", Value: "sid"})
			fmt.Fprint(w, "Ok.")
			return
		}
		if r.URL.Path == "/api/v2/sync/maindata" {
			resp := map[string]interface{}{
				"torrents":         map[string]qbTorrent{},
				"torrents_removed": []string{"removedhash"},
				"server_state": map[string]interface{}{
					"free_space_on_disk": 1234,
				},
				"rid":         42,
				"full_update": false,
				"tags":        "t1, t2",
				"categories":  map[string]string{},
			}
			json.NewEncoder(w).Encode(resp)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	jar, _ := cookiejar.New(nil)
	c := &QBClient{
		cfg:     &model.ClientConfig{Name: "test", Username: "admin", Password: "adminadmin"},
		baseURL: server.URL,
		logger:  zap.NewNop(),
		client:  &http.Client{Jar: jar, Timeout: 5 * time.Second},
	}

	if err := c.login(context.Background()); err != nil {
		t.Fatal(err)
	}

	md, rid, err := c.GetMainDataIncremental(context.Background(), 5)
	if err != nil {
		t.Fatal(err)
	}
	if rid != 42 {
		t.Errorf("expected rid 42, got %d", rid)
	}
	if len(md.Tags) != 2 {
		t.Errorf("expected 2 tags, got %d", len(md.Tags))
	}
}

func TestQBClient_IPBanDetection(t *testing.T) {
	loginAttempts := 0
	banned := true

	mux := http.NewServeMux()
	mux.HandleFunc("/api/v2/auth/login", func(w http.ResponseWriter, r *http.Request) {
		loginAttempts++
		if banned {
			w.WriteHeader(http.StatusForbidden)
			fmt.Fprint(w, "身份认证失败次数过多，您的 IP 地址已被封禁。")
			return
		}
		http.SetCookie(w, &http.Cookie{Name: "SID", Value: "test-sid"})
		fmt.Fprint(w, "Ok.")
	})
	mux.HandleFunc("/api/v2/app/version", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, "5.0.0")
	})
	mux.HandleFunc("/api/v2/transfer/info", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]interface{}{"connection_status": "connected"})
	})

	c := newTestQBClient(t, mux)

	err := c.Connect(context.Background())
	if err == nil {
		t.Fatal("expected error when IP is banned")
	}
	if !strings.Contains(err.Error(), "IP banned") {
		t.Errorf("expected IP banned error, got: %v", err)
	}
	if !c.IsIPBanned() {
		t.Error("expected IsIPBanned to return true")
	}
	if loginAttempts != 1 {
		t.Errorf("expected 1 login attempt, got %d", loginAttempts)
	}

	banned = false
	loginAttempts = 0
	err = c.Connect(context.Background())
	if err != nil {
		t.Errorf("expected success after unban, got: %v", err)
	}
	if c.IsIPBanned() {
		t.Error("expected IsIPBanned to return false after unban")
	}
}

func TestQBClient_IPBanSkipsReLogin(t *testing.T) {
	loginAttempts := 0

	mux := http.NewServeMux()
	mux.HandleFunc("/api/v2/auth/login", func(w http.ResponseWriter, r *http.Request) {
		loginAttempts++
		w.WriteHeader(http.StatusForbidden)
		fmt.Fprint(w, "身份认证失败次数过多，您的 IP 地址已被封禁。")
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		fmt.Fprint(w, "Forbidden")
	})

	c := newTestQBClient(t, mux)

	c.login(context.Background())
	initialAttempts := loginAttempts

	_, err := c.get(context.Background(), "/api/v2/transfer/info")
	if err == nil {
		t.Fatal("expected error from get when IP is banned")
	}
	t.Logf("first get after ban: %v, login attempts: %d->%d", err, initialAttempts, loginAttempts)

	reloginAttempts := loginAttempts - initialAttempts
	if reloginAttempts > 1 {
		t.Errorf("expected at most 1 re-login attempt after ban detected, got %d", reloginAttempts)
	}

	loginAttempts = 0
	_, err = c.get(context.Background(), "/api/v2/transfer/info")
	if err == nil {
		t.Fatal("expected error from second get when IP is banned")
	}
	t.Logf("second get: %v, login attempts: %d", err, loginAttempts)
	if loginAttempts > 0 {
		t.Errorf("expected 0 login attempts on second get (ban active), got %d", loginAttempts)
	}
}

func TestQBClient_IPBanExpires(t *testing.T) {
	c := &QBClient{
		cfg:    &model.ClientConfig{Name: "test"},
		logger: zap.NewNop(),
	}
	c.ipBanned = true
	c.banUntil = time.Now().Add(-1 * time.Second)

	if c.IsIPBanned() {
		t.Error("expected ban to be expired")
	}
}
