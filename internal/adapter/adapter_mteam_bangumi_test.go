package adapter

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/ranfish/pt-forward/internal/model"
	"go.uber.org/zap"
)

// TestMTeamUploadBangumiField §59.806: 馒头 API 上传 bangumi 字段投递——
// 动画类（BangumiLink 非空）写入 multipart 字段；列空不写（数据面已门控
// 只有动画种子有值——空值不投天然安全）。
func TestMTeamUploadBangumiField(t *testing.T) {
	newReq := func(bangumi string) *model.PublishRequest {
		return &model.PublishRequest{
			TorrentData: []byte("d6:led6:lengthi5e4:pathld4:name3:abcld4:fileeed4:infod4:name3:abcbee"),
			Title:       "Some.Anime.2016",
			FormFields:  map[string]string{"category": "405"},
			IMDbLink:    "https://www.imdb.com/title/tt1",
			DoubanLink:  "https://movie.douban.com/subject/1",
			BangumiLink: bangumi,
		}
	}

	t.Run("bangumi_written", func(t *testing.T) {
		var gotForm map[string]string
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_ = r.ParseMultipartForm(1 << 20)
			gotForm = map[string]string{}
			for k, vs := range r.MultipartForm.Value {
				if len(vs) > 0 {
					gotForm[k] = vs[0]
				}
			}
			_, _ = io.WriteString(w, `{"code":"0","message":"success","data":{"id":"12345"}}`)
		}))
		defer srv.Close()

		doer := &HTTPDoer{Client: srv.Client()}
		a := NewMTeamAdapter(doer, zap.NewNop())
		config := &model.SiteConfig{Domain: srv.URL, APIKey: "test-key"}
		resp, err := a.UploadTorrent(context.Background(), config, newReq("https://bgm.tv/subject/160209"))
		if err != nil {
			t.Fatalf("upload: %v", err)
		}
		if !resp.Success || resp.TorrentID != "12345" {
			t.Fatalf("resp=%+v", resp)
		}
		if gotForm["bangumi"] != "https://bgm.tv/subject/160209" {
			t.Fatalf("bangumi field=%q want 投递（imdb/douban 同构白名单）", gotForm["bangumi"])
		}
		if gotForm["imdb"] != "https://www.imdb.com/title/tt1" || gotForm["douban"] != "https://movie.douban.com/subject/1" {
			t.Fatalf("imdb/douban 通道回归: %v", gotForm)
		}
	})

	t.Run("empty_not_written", func(t *testing.T) {
		var gotForm map[string]string
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_ = r.ParseMultipartForm(1 << 20)
			gotForm = map[string]string{}
			for k, vs := range r.MultipartForm.Value {
				if len(vs) > 0 {
					gotForm[k] = vs[0]
				}
			}
			_, _ = io.WriteString(w, `{"code":"0","message":"success","data":{"id":"12346"}}`)
		}))
		defer srv.Close()

		doer := &HTTPDoer{Client: srv.Client()}
		a := NewMTeamAdapter(doer, zap.NewNop())
		config := &model.SiteConfig{Domain: srv.URL, APIKey: "test-key"}
		if _, err := a.UploadTorrent(context.Background(), config, newReq("")); err != nil {
			t.Fatalf("upload: %v", err)
		}
		if v, ok := gotForm["bangumi"]; ok && v != "" {
			t.Fatalf("空 bangumi 不应投递, got %q", v)
		}
	})
}
