package config

import (
	"log/slog"
	"strings"
	"testing"
)

func env(values map[string]string) func(string) string {
	return func(key string) string { return values[key] }
}

func TestLoadDefaults(t *testing.T) {
	cfg, err := Load(env(nil))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	want := Config{Port: 3001, DataDir: "./data", RetentionDays: 90, LogLevel: slog.LevelInfo}
	if cfg != want {
		t.Fatalf("got %+v, want %+v", cfg, want)
	}
	if cfg.Addr() != ":3001" {
		t.Fatalf("Addr() = %q", cfg.Addr())
	}
}

func TestLoadValues(t *testing.T) {
	cfg, err := Load(env(map[string]string{
		"WEUP_PORT":           " 8080 ",
		"WEUP_DATA_DIR":       "/data",
		"WEUP_RETENTION_DAYS": "30",
		"WEUP_LOG_LEVEL":      "DEBUG",
	}))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	want := Config{Port: 8080, DataDir: "/data", RetentionDays: 30, LogLevel: slog.LevelDebug}
	if cfg != want {
		t.Fatalf("got %+v, want %+v", cfg, want)
	}
}

func TestLoadReportsAllErrors(t *testing.T) {
	_, err := Load(env(map[string]string{
		"WEUP_PORT":           "70000",
		"WEUP_RETENTION_DAYS": "0",
		"WEUP_LOG_LEVEL":      "loud",
	}))
	if err == nil {
		t.Fatal("expected an error")
	}
	for _, name := range []string{"WEUP_PORT", "WEUP_RETENTION_DAYS", "WEUP_LOG_LEVEL"} {
		if !strings.Contains(err.Error(), name) {
			t.Errorf("error does not mention %s: %v", name, err)
		}
	}
}

func TestLoadRejectsNonNumbers(t *testing.T) {
	for _, test := range []struct{ key, val string }{
		{"WEUP_PORT", "abc"},
		{"WEUP_PORT", "0"},
		{"WEUP_RETENTION_DAYS", "-5"},
		{"WEUP_RETENTION_DAYS", "1.5"},
	} {
		if _, err := Load(env(map[string]string{test.key: test.val})); err == nil {
			t.Errorf("%s=%q: expected an error", test.key, test.val)
		}
	}
}
