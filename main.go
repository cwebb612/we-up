package main

import (
	"context"
	"crypto/rand"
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

	"golang.org/x/crypto/bcrypt"

	"github.com/cwebb612/we-up/internal/alert"
	"github.com/cwebb612/we-up/internal/api"
	"github.com/cwebb612/we-up/internal/check"
	"github.com/cwebb612/we-up/internal/config"
	"github.com/cwebb612/we-up/internal/db"
	"github.com/cwebb612/we-up/ui"
)

var version = "dev"

const shutdownTimeout = 10 * time.Second

func main() {
	if err := run(os.Args[1:], os.Getenv, os.Stdout, os.Stderr); err != nil {
		fmt.Fprintln(os.Stderr, "we-up:", err)
		os.Exit(1)
	}
}

func run(args []string, getenv func(string) string, stdout, stderr io.Writer) error {
	command := ""
	if len(args) > 0 {
		command = args[0]
	}
	if command == "version" {
		fmt.Fprintln(stdout, "we-up", version)
		return nil
	}

	cfg, err := config.Load(getenv)
	if err != nil {
		return fmt.Errorf("invalid configuration:\n%w", err)
	}

	switch command {
	case "":
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()

		// After the first signal, restore the default handling, so a second
		// Ctrl-C ends the process at once if shutdown hangs.
		context.AfterFunc(ctx, stop)
		return serve(ctx, cfg, stderr)
	case "healthcheck":
		return healthcheck(cfg.Port)
	case "reset-password":
		return resetPassword(context.Background(), cfg.DataDir, stdout)
	default:
		return fmt.Errorf("unknown command %q (commands: healthcheck, reset-password, version)", command)
	}
}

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
	defer alerts.Stop() // deferred calls run in reverse: HTTP, checks, alerts, database

	scheduler := check.New(database, check.Options{
		Logger:        log,
		UserAgent:     userAgent,
		RetentionDays: cfg.RetentionDays,
		OnEvent:       alerts.Notify,
	})
	defer scheduler.Stop()
	if err := scheduler.Start(ctx); err != nil {
		return fmt.Errorf("start checks: %w", err)
	}

	listener, err := net.Listen("tcp", cfg.Addr())
	if err != nil {
		return fmt.Errorf("listen on %s: %w", cfg.Addr(), err)
	}
	httpServer := &http.Server{
		Handler:           api.New(api.Options{DB: database, Checks: scheduler, Alerts: alerts, UI: ui.Dist(), Logger: log}),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       120 * time.Second,
		ErrorLog:          slog.NewLogLogger(log.Handler(), slog.LevelError),
	}
	serveErr := make(chan error, 1)
	go func() { serveErr <- httpServer.Serve(listener) }()
	log.Info("listening", "addr", listener.Addr().String())

	select {
	case err := <-serveErr:
		return fmt.Errorf("http server: %w", err)
	case <-ctx.Done():
	}

	log.Info("shutting down")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()
	if err := httpServer.Shutdown(shutdownCtx); err != nil {
		return fmt.Errorf("http shutdown: %w", err)
	}
	if err := <-serveErr; !errors.Is(err, http.ErrServerClosed) {
		return fmt.Errorf("http server: %w", err)
	}
	return nil
}

func healthcheck(port int) error {
	client := &http.Client{Timeout: 3 * time.Second}
	url := fmt.Sprintf("http://127.0.0.1:%d/healthz", port)
	response, err := client.Get(url)
	if err != nil {
		return fmt.Errorf("healthcheck: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return fmt.Errorf("healthcheck: %s returned %s", url, response.Status)
	}
	return nil
}

func resetPassword(ctx context.Context, dataDir string, stdout io.Writer) error {
	database, err := db.Open(ctx, dataDir)
	if err != nil {
		return err
	}
	defer database.Close()

	password := rand.Text()
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return fmt.Errorf("reset password: %w", err)
	}
	username, err := database.ResetPassword(ctx, string(hash))
	if errors.Is(err, db.ErrNotFound) {
		return errors.New("there is no admin account yet: open the web UI to create one")
	}
	if err != nil {
		return err
	}
	fmt.Fprintf(stdout, "New password for %s: %s\nEvery browser is logged out. Save the password now: it is not shown again.\n", username, password)
	return nil
}
