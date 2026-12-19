package adapter

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/ranfish/pt-forward/internal/model"
	"go.uber.org/zap"
)

// §59.752/V-1961-01 锚：DetectHRAndDiscount 非 API 分支 404 → notFound
// （原 404 HTML 解析为 HasHR=false+DiscountNone+nil 假成功）。
func TestDetectHRAndDiscount_404NotFound(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	}))
	defer srv.Close()
	cfg := &model.SiteConfig{
		Domain:             srv.URL,
		DetailsURLTemplate: "/details.php?id={id}",
	}
	a := NewNexusPHPAdapter(NewHTTPDoer(), zap.NewNop())
	_, _, err := a.DetectHRAndDiscount(context.Background(), cfg, "123")
	if err == nil {
		t.Fatal("404 应返回 notFound 错误（V-1961-01 假成功）")
	}
	appErr, ok := err.(*model.AppError)
	if !ok || appErr.Code != 31006 {
		t.Errorf("应为 31006 notFound: got %v", err)
	}
}
