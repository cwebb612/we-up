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

	"github.com/cwebb612/we-up/internal/alert"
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
	cmd := ""
	if len(args) > 0 {
		cmd = args[0]
	}
	if cmd == "version" {
		fmt.Fprintln(stdout, "we-up", version)
		return nil
	}

	cfg, err := config.Load(getenv)
	if err != nil {
		return fmt.Errorf("invalid configuration:\n%w", err)
	}

	switch cmd {
	case "":
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		// After the first signal, restore the default handling, so a second
		// Ctrl-C ends the process at once if shutdown hangs.
		context.AfterFunc(ctx, stop)
		return serve(ctx, cfg, stderr)
	case "healthcheck":
		return healthcheck(cfg.Port)
	default:
		return fmt.Errorf("unknown command %q (commands: healthcheck, version)", cmd)
	}
}

// serve runs We Up until ctx is cancelled, then shuts down in order:
// HTTP server, then checks, then alerts, then the database.
func serve(ctx context.Context, cfg config.Config, logOut io.Writer) error {
	log := slog.New(slog.NewTextHandler(logOut, &slog.HandlerOptions{Level: cfg.LogLevel}))
	slog.SetDefault(log)
	log.Info("starting we-up", "version", version, "data_dir", cfg.DataDir)

	database, err := db.Open(ctx, cfg.DataDir)
	if err != nil {
		return err
	}
	defer database.Close()

	userAgent := "we-up/" + version
	alerts := alert.New(database, alert.Options{Logger: log, UserAgent: userAgent})
	alerts.Start(ctx)
	defer alerts.Stop() // after the scheduler stops, so no new alerts arrive

	scheduler := check.New(database, check.Options{
		Logger:        log,
		UserAgent:     userAgent,
		RetentionDays: cfg.RetentionDays,
		OnEvent:       alerts.Notify,
	})
	defer scheduler.Stop() // waits for running checks, before the database closes
	if err := scheduler.Start(ctx); err != nil {
		return fmt.Errorf("start checks: %w", err)
	}

	// Listen before logging "listening", so a busy port fails loudly here.
	ln, err := net.Listen("tcp", cfg.Addr())
	if err != nil {
		return fmt.Errorf("listen on %s: %w", cfg.Addr(), err)
	}
	srv := &http.Server{
		Handler:           api.New(api.Options{DB: database, Checks: scheduler, Alerts: alerts, UI: ui.Dist(), Logger: log}),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       120 * time.Second,
		ErrorLog:          slog.NewLogLogger(log.Handler(), slog.LevelError),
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
	return nil
}

// healthcheck calls the local /healthz. The Docker image has no shell or
// curl, so the binary checks itself.
func healthcheck(port int) error {
	client := &http.Client{Timeout: 3 * time.Second}
	url := fmt.Sprintf("http://127.0.0.1:%d/healthz", port)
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
