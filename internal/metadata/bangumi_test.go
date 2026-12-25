package metadata

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"go.uber.org/zap"
)

// TestSearchBangumiSubject §59.806: v0 搜索 client 行为锚——
// 首条命中+URL id 构造、air_date 年份过滤请求体断言、年份 0 结果回退
// 宽匹配、空 results 无结果（nil,nil 非错误）、HTTP 错误显式 error、
// UA 官方规范形态、空关键词跳过。
func TestSearchBangumiSubject(t *testing.T) {
	origBase := bangumiAPIBase
	defer func() { bangumiAPIBase = origBase }()

	t.Run("first_hit_with_year_filter", func(t *testing.T) {
		var gotUA string
		var gotBody bangumiSearchRequest
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			gotUA = r.Header.Get("User-Agent")
			raw, _ := io.ReadAll(r.Body)
			_ = json.Unmarshal(raw, &gotBody)
			// 年份过滤在身 → 只回年份内的结果
			_ = json.NewEncoder(w).Encode(map[string]any{
				"total": 1,
				"data": []map[string]any{
					{"id": 160209, "name": "君の名は。", "name_cn": "你的名字。", "date": "2016-08-26"},
				},
			})
		}))
		defer srv.Close()
		bangumiAPIBase = srv.URL

		subj, err := SearchBangumiSubject(context.Background(), nil, zap.NewNop(), "你的名字", "2016")
		if err != nil {
			t.Fatalf("search: %v", err)
		}
		if subj == nil || subj.URL != "https://bgm.tv/subject/160209" {
			t.Fatalf("first hit should build URL from id, got %+v", subj)
		}
		if subj.NameCN != "你的名字。" || subj.Date != "2016-08-26" {
			t.Errorf("name_cn/date=%q/%q", subj.NameCN, subj.Date)
		}
		// 请求断言：v0 端点（复数）+ POST body + type=2 + air_date 年份门
		if r := gotBody; r.Keyword != "你的名字" {
			t.Errorf("keyword=%q", r.Keyword)
		}
		if len(gotBody.Filter.Type) != 1 || gotBody.Filter.Type[0] != 2 {
			t.Errorf("filter.type=%v want [2]（动画）", gotBody.Filter.Type)
		}
		if len(gotBody.Filter.AirDate) != 2 ||
			gotBody.Filter.AirDate[0] != ">=2016-01-01" || gotBody.Filter.AirDate[1] != "<=2016-12-31" {
			t.Errorf("filter.air_date=%v want 年份门", gotBody.Filter.AirDate)
		}
		if gotUA != "ranfish/pt-forward (https://github.com/ranfish/PT-Forward)" {
			t.Errorf("UA=%q want 官方规范形态（开发者 ID+应用名+项目主页）", gotUA)
		}
	})

	t.Run("year_filter_empty_retry_wide", func(t *testing.T) {
		var calls int
		var gotBodies []bangumiSearchRequest
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			calls++
			raw, _ := io.ReadAll(r.Body)
			var b bangumiSearchRequest
			_ = json.Unmarshal(raw, &b)
			gotBodies = append(gotBodies, b)
			if calls == 1 {
				// 年份内 0 结果（跨年偏差形态）
				_ = json.NewEncoder(w).Encode(map[string]any{"total": 0, "data": []map[string]any{}})
				return
			}
			// 宽匹配命中
			_ = json.NewEncoder(w).Encode(map[string]any{
				"total": 1,
				"data":  []map[string]any{{"id": 12, "name": "ちょびっツ", "name_cn": "人形电脑天使心", "date": "2002-04-02"}},
			})
		}))
		defer srv.Close()
		bangumiAPIBase = srv.URL

		subj, err := SearchBangumiSubject(context.Background(), nil, zap.NewNop(), "Chobits", "2020")
		if err != nil {
			t.Fatalf("search: %v", err)
		}
		if subj == nil || subj.URL != "https://bgm.tv/subject/12" {
			t.Fatalf("wide retry should hit, got %+v", subj)
		}
		if calls != 2 {
			t.Fatalf("calls=%d want 2（年份空 → 去过滤重搜）", calls)
		}
		if len(gotBodies) != 2 || len(gotBodies[1].Filter.AirDate) != 0 {
			t.Errorf("second call should drop air_date, bodies=%+v", gotBodies)
		}
	})

	t.Run("no_result_nil_not_error", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_ = json.NewEncoder(w).Encode(map[string]any{"total": 0, "data": []map[string]any{}})
		}))
		defer srv.Close()
		bangumiAPIBase = srv.URL

		subj, err := SearchBangumiSubject(context.Background(), nil, zap.NewNop(), "不存在的条目xyz", "")
		if err != nil || subj != nil {
			t.Fatalf("no result should (nil,nil), got subj=%v err=%v", subj, err)
		}
	})

	t.Run("http_error_explicit", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusForbidden)
		}))
		defer srv.Close()
		bangumiAPIBase = srv.URL

		if _, err := SearchBangumiSubject(context.Background(), nil, zap.NewNop(), "kw", ""); err == nil {
			t.Fatal("HTTP error should return explicit error")
		}
	})

	t.Run("empty_keyword_skip", func(t *testing.T) {
		subj, err := SearchBangumiSubject(context.Background(), nil, zap.NewNop(), "  ", "2016")
		if err != nil || subj != nil {
			t.Fatalf("empty keyword should skip, got %v %v", subj, err)
		}
	})
}
