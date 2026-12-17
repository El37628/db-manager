package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/db-manager/db-manager/internal/app"
	"github.com/db-manager/db-manager/internal/config"
	"github.com/db-manager/db-manager/internal/observability"
	"github.com/db-manager/db-manager/web"
)

var buildVersion string

func main() {
	if err := run(); err != nil {
		fmt.Fprintf(os.Stderr, "db-manager error: %v\n", err)
		os.Exit(1)
	}
}

func run() error {
	cfg, err := config.LoadFromEnvWithVersion(buildVersion)
	if err != nil {
		return fmt.Errorf("load configuration: %w", err)
	}

	logger := observability.NewLogger(cfg.LogLevel, cfg.LogFormat, os.Stdout)

	distFS, err := web.DistFS()
	if err != nil {
		return fmt.Errorf("load embedded frontend assets: %w", err)
	}

	bootCtx, cancelBoot := context.WithTimeout(context.Background(), cfg.ShutdownTimeout)
	defer cancelBoot()

	application, err := app.New(bootCtx, cfg, logger, distFS)
	if err != nil {
		return err
	}

	sigCtx, stopSignals := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stopSignals()

	errCh := make(chan error, 1)
	go func() {
		errCh <- application.Start()
	}()

	select {
	case serveErr := <-errCh:
		shutdownCtx, cancelShutdown := context.WithTimeout(context.Background(), cfg.ShutdownTimeout)
		defer cancelShutdown()
		_ = application.Shutdown(shutdownCtx)
		return serveErr
	case <-sigCtx.Done():
		shutdownCtx, cancelShutdown := context.WithTimeout(context.Background(), cfg.ShutdownTimeout)
		defer cancelShutdown()
		if err := application.Shutdown(shutdownCtx); err != nil {
			return err
		}
		if serveErr := <-errCh; serveErr != nil && !errors.Is(serveErr, context.Canceled) {
			return serveErr
		}
		return nil
	}
}
