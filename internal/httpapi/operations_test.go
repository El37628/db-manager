package httpapi

import (
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/db-manager/db-manager/internal/observability"
	"github.com/gin-gonic/gin"
)

func TestAdmissionKeepsCancellationAvailableDuringStreamLoad(t *testing.T) {
	admission := NewAdmission(1, 1, 1)
	router := gin.New()
	entered, release := make(chan struct{}), make(chan struct{})
	router.Use(SecurityHeadersMiddleware(), admission.Middleware())
	router.GET("/api/v1/queries/:id/stream", func(c *gin.Context) {
		close(entered)
		<-release
		c.Status(http.StatusOK)
	})
	router.POST("/api/v1/queries/:id/cancel", func(c *gin.Context) { c.Status(http.StatusOK) })

	call := func(method, path string) *httptest.ResponseRecorder {
		response := httptest.NewRecorder()
		router.ServeHTTP(response, httptest.NewRequest(method, path, nil))
		return response
	}
	var wg sync.WaitGroup
	wg.Go(func() { call(http.MethodGet, "/api/v1/queries/first/stream") })
	defer wg.Wait()
	<-entered
	defer close(release)
	rejected := call(http.MethodGet, "/api/v1/queries/second/stream")
	if rejected.Code != http.StatusServiceUnavailable || rejected.Header().Get("Retry-After") != "1" {
		t.Fatalf("unexpected admission response: %d, %v", rejected.Code, rejected.Header())
	}
	if cancel := call(http.MethodPost, "/api/v1/queries/first/cancel"); cancel.Code != http.StatusOK {
		t.Fatalf("reserved cancellation slot returned %d", cancel.Code)
	}
	if stats := admission.Stats()["streams"]; stats.InUse != 1 || stats.Rejected != 1 {
		t.Fatalf("unexpected stream stats: %+v", stats)
	}
}

func TestMetricsKeepParameterizedAndUnmatchedRoutesLowCardinality(t *testing.T) {
	metrics := observability.NewHTTPMetrics()
	router := gin.New()
	router.Use(metricsMiddleware(metrics))
	router.GET("/api/v1/jobs/:id", func(c *gin.Context) { c.Status(429) })
	for _, url := range []string{"/api/v1/jobs/alpha", "/api/v1/jobs/beta", "/api/v1/missing/gamma"} {
		r := httptest.NewRecorder()
		router.ServeHTTP(r, httptest.NewRequest(http.MethodGet, url, nil))
	}
	stats := metrics.Snapshot()
	if len(stats.Series) != 2 || stats.Series[0].Route != "/api/v1/jobs/:id" || stats.Series[0].RateLimited != 2 ||
		stats.Series[1].Route != "unmatched" || stats.Series[1].ClientErrors != 1 {
		t.Fatalf("unexpected request series: %+v", stats.Series)
	}
}
