// Command we-up is a small self-hosted uptime monitor. See PLAN.md.
//
// Usage:
//
//	we-up              start the server
//	we-up healthcheck  exit 0 if the local server answers /healthz (for Docker)
//	we-up version      print the version
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/cwebb612/we-up/internal/api"
	"github.com/cwebb612/we-up/internal/check"
	"github.com/cwebb612/we-up/internal/config"
	"github.com/cwebb612/we-up/internal/db"
	"github.com/cwebb612/we-up/ui"
)

// version is set at build time: -ldflags "-X main.version=v1.2.3".
var version = "dev"

const shutdownTimeout = 10 * time.Second

func main() {
	if err := run(os.Args[1:], os.Getenv, os.Stdout, os.Stderr); err != nil {
		fmt.Fprintln(os.Stderr, "we-up:", err)
		os.Exit(1)
	}
}

func run(args []string, getenv func(string) string, stdout, stderr io.Writer) error {
	cfg, err := config.Load(getenv)
	if err != nil {
		return fmt.Errorf("invalid configuration:\n%w", err)
	}

	cmd := ""
	if len(args) > 0 {
		cmd = args[0]
	}
	switch cmd {
	case "":
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		return serve(ctx, cfg, stderr)
	case "healthcheck":
		return healthcheck(cfg)
	case "version", "-v", "--version":
		fmt.Fprintln(stdout, "we-up", version)
		return nil
	default:
		return fmt.Errorf("unknown command %q (commands: healthcheck, version)", cmd)
	}
}

// serve runs the server until ctx is cancelled, then shuts down cleanly.
func serve(ctx context.Context, cfg config.Config, logOut io.Writer) error {
	log := slog.New(slog.NewTextHandler(logOut, &slog.HandlerOptions{Level: cfg.LogLevel}))
	slog.SetDefault(log)

	log.Info("starting we-up",
		"version", version,
		"data_dir", cfg.DataDir,
		"retention_days", cfg.RetentionDays,
		"schema_version", db.SchemaVersion(),
	)

	database, err := db.Open(ctx, cfg.DataDir)
	if err != nil {
		return err
	}
	defer func() {
		if err := database.Close(); err != nil {
			log.Error("close database", "err", err)
		}
	}()

	scheduler := check.New(database, check.Options{
		Logger:    log,
		UserAgent: "we-up/" + version,
	})
	if err := scheduler.Start(ctx); err != nil {
		scheduler.Stop()
		return fmt.Errorf("start scheduler: %w", err)
	}
	defer scheduler.Stop() // runs before database.Close

	retentionCtx, stopRetention := context.WithCancel(ctx)
	retentionDone := make(chan struct{})
	go func() {
		defer close(retentionDone)
		database.RunRetention(retentionCtx, cfg.RetentionDays, log)
	}()
	defer func() { stopRetention(); <-retentionDone }() // runs before database.Close

	// Listen before logging "listening", so a busy port fails loudly here.
	ln, err := net.Listen("tcp", cfg.Addr())
	if err != nil {
		return fmt.Errorf("listen on %s: %w", cfg.Addr(), err)
	}

	srv := &http.Server{
		Handler:           api.New(api.Options{DB: database, UI: ui.Dist(), Logger: log}),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       120 * time.Second,
		MaxHeaderBytes:    64 << 10,
		ErrorLog:          slog.NewLogLogger(log.Handler(), slog.LevelWarn),
	}

	serveErr := make(chan error, 1)
	go func() { serveErr <- srv.Serve(ln) }()
	log.Info("listening", "addr", ln.Addr().String())

	select {
	case err := <-serveErr:
		return fmt.Errorf("http server: %w", err)
	case <-ctx.Done():
	}

	log.Info("shutting down")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		return fmt.Errorf("http shutdown: %w", err)
	}
	if err := <-serveErr; !errors.Is(err, http.ErrServerClosed) {
		return fmt.Errorf("http server: %w", err)
	}
	log.Info("stopped")
	return nil
}

// healthcheck calls the local /healthz. The Docker image has no shell or
// curl, so the binary checks itself.
func healthcheck(cfg config.Config) error {
	client := &http.Client{Timeout: 3 * time.Second}
	url := fmt.Sprintf("http://127.0.0.1:%d/healthz", cfg.Port)
	resp, err := client.Get(url)
	if err != nil {
		return fmt.Errorf("healthcheck: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("healthcheck: %s returned %s", url, resp.Status)
	}
	return nil
}
