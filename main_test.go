package main

import (
	"bytes"
	"context"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"

	"github.com/cwebb612/we-up/internal/config"
	"github.com/cwebb612/we-up/internal/db"
)

func freePort(t *testing.T) int {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	return listener.Addr().(*net.TCPAddr).Port
}

func TestServeStartsAndStopsCleanly(t *testing.T) {
	dir := t.TempDir()
	port := freePort(t)
	cfg, err := config.Load(func(key string) string {
		return map[string]string{
			"WEUP_PORT":     strconv.Itoa(port),
			"WEUP_DATA_DIR": dir,
		}[key]
	})
	if err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- serve(ctx, cfg, io.Discard) }()

	deadline := time.Now().Add(5 * time.Second)
	for {
		if err := healthcheck(cfg.Port); err == nil {
			break
		} else if time.Now().After(deadline) {
			cancel()
			t.Fatalf("server never became healthy: %v", err)
		}
		time.Sleep(20 * time.Millisecond)
	}

	if _, err := os.Stat(filepath.Join(dir, db.FileName)); err != nil {
		t.Errorf("database file not created: %v", err)
	}

	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("serve returned %v, want nil after shutdown", err)
		}
	case <-time.After(shutdownTimeout + time.Second):
		t.Fatal("serve did not return after cancel")
	}
}

func TestServeFailsOnBusyPort(t *testing.T) {
	listener, err := net.Listen("tcp", ":0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	cfg := config.Config{Port: listener.Addr().(*net.TCPAddr).Port, DataDir: t.TempDir(), RetentionDays: 90}

	err = serve(context.Background(), cfg, io.Discard)
	if err == nil || !strings.Contains(err.Error(), "listen") {
		t.Fatalf("err = %v, want listen error", err)
	}
}

func TestRunCommands(t *testing.T) {
	noEnv := func(string) string { return "" }

	var out bytes.Buffer
	badLevel := func(key string) string {
		if key == "WEUP_LOG_LEVEL" {
			return "loud"
		}
		return ""
	}
	if err := run([]string{"version"}, badLevel, &out, io.Discard); err != nil {
		t.Fatalf("version: %v", err)
	}
	if !strings.HasPrefix(out.String(), "we-up ") {
		t.Errorf("version output %q", out.String())
	}

	if err := run([]string{"bogus"}, noEnv, io.Discard, io.Discard); err == nil {
		t.Error("unknown command: want error")
	}

	badEnv := func(key string) string {
		if key == "WEUP_PORT" {
			return "nope"
		}
		return ""
	}
	if err := run(nil, badEnv, io.Discard, io.Discard); err == nil || !strings.Contains(err.Error(), "WEUP_PORT") {
		t.Errorf("bad config: err = %v, want WEUP_PORT error", err)
	}

	port := strconv.Itoa(freePort(t))
	portEnv := func(key string) string {
		if key == "WEUP_PORT" {
			return port
		}
		return ""
	}
	if err := run([]string{"healthcheck"}, portEnv, io.Discard, io.Discard); err == nil {
		t.Error("healthcheck with no server: want error")
	}
}

func TestResetPassword(t *testing.T) {
	dir := t.TempDir()
	env := func(key string) string {
		if key == "WEUP_DATA_DIR" {
			return dir
		}
		return ""
	}

	err := run([]string{"reset-password"}, env, io.Discard, io.Discard)
	if err == nil || !strings.Contains(err.Error(), "no admin account") {
		t.Fatalf("no user: err = %v, want no admin account error", err)
	}

	database, err := db.Open(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := database.CreateFirstUser(context.Background(), "admin", "old-hash"); err != nil {
		t.Fatal(err)
	}
	database.Close()

	var out bytes.Buffer
	if err := run([]string{"reset-password"}, env, &out, io.Discard); err != nil {
		t.Fatal(err)
	}
	_, rest, found := strings.Cut(out.String(), "New password for admin: ")
	password, _, _ := strings.Cut(rest, "\n")
	if !found || len(password) < 20 {
		t.Fatalf("output %q has no new password", out.String())
	}

	database, err = db.Open(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	user, err := database.UserByName(context.Background(), "admin")
	if err != nil {
		t.Fatal(err)
	}
	if bcrypt.CompareHashAndPassword([]byte(user.PasswordHash), []byte(password)) != nil {
		t.Error("the printed password does not match the stored hash")
	}
}
