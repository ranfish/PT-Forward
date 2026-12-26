package ptgen

// §59.815 锚：豆影 IMDb 查询 &douban=1 强制中文模式。
// isIMDbQuery 检测矩阵 + queryDoubanInfo 构造的 URL 含/不含 douban 参数。

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"go.uber.org/zap"
)

// 锚①：isIMDbQuery 检测矩阵
func TestIsIMDbQuery(t *testing.T) {
	cases := []struct {
		query string
		want  bool
		desc  string
	}{
		{"tt9603208", true, "IMDb ID (tt prefix)"},
		{"tt12345", true, "IMDb short ID"},
		{"https://www.imdb.com/title/tt9603208/", true, "IMDb full URL"},
		{"https://imdb.com/title/tt12345/", true, "IMDb URL (no www)"},
		{"https://movie.douban.com/subject/30433456/", false, "Douban URL"},
		{"30433456", false, "Douban ID (numeric)"},
		{"https://www.themoviedb.org/movie/575265", false, "TMDB URL"},
		{"movie575265", false, "TMDB ID"},
		{"碟中谍 2025", false, "Title search"},
		{"Mission Impossible", false, "English title search"},
		{"", false, "Empty"},
	}
	for _, c := range cases {
		if got := isIMDbQuery(c.query); got != c.want {
			t.Errorf("isIMDbQuery(%q) = %v, want %v (%s)", c.query, got, c.want, c.desc)
		}
	}
}

// 锚②：IMDb query → 请求 URL 含 douban=1；Douban query → 不含
func TestQueryDoubanInfo_DoubanParam(t *testing.T) {
	tests := []struct {
		query       string
		wantDouban  bool
		desc        string
	}{
		{"tt9603208", true, "IMDb ID → &douban=1"},
		{"https://www.imdb.com/title/tt9603208/", true, "IMDb URL → &douban=1"},
		{"https://movie.douban.com/subject/30433456/", false, "Douban URL → no &douban"},
		{"30433456", false, "Douban ID → no &douban"},
	}

	for _, tt := range tests {
		t.Run(tt.desc, func(t *testing.T) {
			var gotURL string
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				gotURL = r.URL.String()
				// 返回最小合法响应（success=true + format BBCode）
				resp := map[string]any{
					"success":      true,
					"site":         "douban",
					"sid":          "30433456",
					"chinese_title": "测试",
					"format":       "◎片　　名　测试",
				}
				json.NewEncoder(w).Encode(resp)
			}))
			defer srv.Close()

			p := &Provider{
				client: srv.Client(),
				logger: zap.NewNop(),
			}
			_, err := p.queryDoubanInfo(context.Background(), srv.URL, "", tt.query)
			if err != nil {
				t.Fatalf("queryDoubanInfo: %v", err)
			}

			hasDouban := containsParam(gotURL, "douban")
			if hasDouban != tt.wantDouban {
				t.Errorf("URL %q: douban param present=%v, want %v", gotURL, hasDouban, tt.wantDouban)
			}
		})
	}
}

// containsParam: 检查 URL query string 中是否含指定参数
func containsParam(rawURL, param string) bool {
	return len(rawURL) > 0 && (
		containsSubstring(rawURL, param+"=") ||
		containsSubstring(rawURL, "&"+param) ||
		containsSubstring(rawURL, "?"+param))
}

func containsSubstring(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}
