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

	"github.com/cwebb612/we-up/internal/config"
	"github.com/cwebb612/we-up/internal/db"
)

func freePort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	return ln.Addr().(*net.TCPAddr).Port
}

func TestServeStartsAndStopsCleanly(t *testing.T) {
	dir := t.TempDir()
	port := freePort(t)
	cfg, err := config.Load(func(k string) string {
		return map[string]string{
			"WEUP_PORT":     strconv.Itoa(port),
			"WEUP_DATA_DIR": dir,
		}[k]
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
	ln, err := net.Listen("tcp", ":0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	cfg := config.Config{Port: ln.Addr().(*net.TCPAddr).Port, DataDir: t.TempDir(), RetentionDays: 90}

	err = serve(context.Background(), cfg, io.Discard)
	if err == nil || !strings.Contains(err.Error(), "listen") {
		t.Fatalf("err = %v, want listen error", err)
	}
}

func TestRunCommands(t *testing.T) {
	noEnv := func(string) string { return "" }

	var out bytes.Buffer
	badLevel := func(k string) string {
		if k == "WEUP_LOG_LEVEL" {
			return "loud"
		}
		return ""
	}
	if err := run([]string{"version"}, badLevel, &out, io.Discard); err != nil { // needs no config
		t.Fatalf("version: %v", err)
	}
	if !strings.HasPrefix(out.String(), "we-up ") {
		t.Errorf("version output %q", out.String())
	}

	if err := run([]string{"bogus"}, noEnv, io.Discard, io.Discard); err == nil {
		t.Error("unknown command: want error")
	}

	badEnv := func(k string) string {
		if k == "WEUP_PORT" {
			return "nope"
		}
		return ""
	}
	if err := run(nil, badEnv, io.Discard, io.Discard); err == nil || !strings.Contains(err.Error(), "WEUP_PORT") {
		t.Errorf("bad config: err = %v, want WEUP_PORT error", err)
	}

	// Nothing listens on this port, so healthcheck must fail.
	port := strconv.Itoa(freePort(t))
	portEnv := func(k string) string {
		if k == "WEUP_PORT" {
			return port
		}
		return ""
	}
	if err := run([]string{"healthcheck"}, portEnv, io.Discard, io.Discard); err == nil {
		t.Error("healthcheck with no server: want error")
	}
}
