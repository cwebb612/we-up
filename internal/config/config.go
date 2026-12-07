// Package config reads We Up settings from environment variables.
package config

import (
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
)

// Config holds the runtime settings. Everything else (monitors, webhooks,
// API keys) lives in the database.
type Config struct {
	Port          int
	DataDir       string
	RetentionDays int
	LogLevel      slog.Level
}

// Defaults used when a variable is unset or empty.
const (
	DefaultPort          = 3001
	DefaultDataDir       = "./data"
	DefaultRetentionDays = 90
)

// Load builds a Config from getenv (normally os.Getenv). It reports every
// invalid variable at once, so a bad deploy shows all problems in one run.
func Load(getenv func(string) string) (Config, error) {
	cfg := Config{
		Port:          DefaultPort,
		DataDir:       DefaultDataDir,
		RetentionDays: DefaultRetentionDays,
		LogLevel:      slog.LevelInfo,
	}
	var errs []error

	if v := strings.TrimSpace(getenv("WEUP_PORT")); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > 65535 {
			errs = append(errs, fmt.Errorf("WEUP_PORT: %q is not a port number (1-65535)", v))
		} else {
			cfg.Port = n
		}
	}

	if v := strings.TrimSpace(getenv("WEUP_DATA_DIR")); v != "" {
		cfg.DataDir = v
	}

	if v := strings.TrimSpace(getenv("WEUP_RETENTION_DAYS")); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 {
			errs = append(errs, fmt.Errorf("WEUP_RETENTION_DAYS: %q is not a whole number of days >= 1", v))
		} else {
			cfg.RetentionDays = n
		}
	}

	if v := strings.TrimSpace(getenv("WEUP_LOG_LEVEL")); v != "" {
		var lvl slog.Level
		if err := lvl.UnmarshalText([]byte(v)); err != nil {
			errs = append(errs, fmt.Errorf("WEUP_LOG_LEVEL: %q is not one of debug, info, warn, error", v))
		} else {
			cfg.LogLevel = lvl
		}
	}

	return cfg, errors.Join(errs...)
}

// Addr is the listen address for the HTTP server.
func (c Config) Addr() string {
	return ":" + strconv.Itoa(c.Port)
}
