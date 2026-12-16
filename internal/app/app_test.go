package app

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"testing"
	"testing/fstest"
	"time"

	"github.com/db-manager/db-manager/internal/config"
	"github.com/db-manager/db-manager/internal/observability"
)

func TestAppLifecycleStartAndGracefulShutdown(t *testing.T) {
	ctx := context.Background()
	cfg := config.Config{
		ListenAddr:        "127.0.0.1:0",
		DataDir:           t.TempDir(),
		LogLevel:          "error",
		LogFormat:         "json",
		MaxBodyBytes:      1048576,
		ShutdownTimeout:   5 * time.Second,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       5 * time.Second,
		WriteTimeout:      5 * time.Second,
		IdleTimeout:       5 * time.Second,
		Version:           "0.1.0-test",
	}

	staticFS := fstest.MapFS{
		"index.html": {Data: []byte(`<!doctype html><title>DB Manager</title>`)},
	}
	logger := observability.NewLogger("error", "json", io.Discard)

	application, err := New(ctx, cfg, logger, staticFS)
	if err != nil {
		t.Fatalf("app.New failed: %v", err)
	}

	ln, err := application.Listen()
	if err != nil {
		t.Fatalf("app.Listen failed: %v", err)
	}

	serveErrCh := make(chan error, 1)
	go func() {
		serveErrCh <- application.Serve(ln)
	}()

	baseURL := fmt.Sprintf("http://%s", application.ListenAddress())
	resp, err := http.Get(baseURL + "/api/v1/ready")
	if err != nil {
		t.Fatalf("GET /api/v1/ready failed: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/v1/ready status = %d, want 200", resp.StatusCode)
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := application.Shutdown(shutdownCtx); err != nil {
		t.Fatalf("Shutdown failed: %v", err)
	}
	if serveErr := <-serveErrCh; serveErr != nil {
		t.Fatalf("Serve returned unexpected error: %v", serveErr)
	}
}
