package config

import (
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
)

type Config struct {
	Port          int
	DataDir       string
	RetentionDays int
	LogLevel      slog.Level
}

const (
	DefaultPort          = 3001
	DefaultDataDir       = "./data"
	DefaultRetentionDays = 90
)

func Load(getenv func(string) string) (Config, error) {
	cfg := Config{
		Port:          DefaultPort,
		DataDir:       DefaultDataDir,
		RetentionDays: DefaultRetentionDays,
		LogLevel:      slog.LevelInfo,
	}
	var problems []error

	if value := strings.TrimSpace(getenv("WEUP_PORT")); value != "" {
		port, err := strconv.Atoi(value)
		if err != nil || port < 1 || port > 65535 {
			problems = append(problems, fmt.Errorf("WEUP_PORT: %q is not a port number (1-65535)", value))
		} else {
			cfg.Port = port
		}
	}

	if value := strings.TrimSpace(getenv("WEUP_DATA_DIR")); value != "" {
		cfg.DataDir = value
	}

	if value := strings.TrimSpace(getenv("WEUP_RETENTION_DAYS")); value != "" {
		days, err := strconv.Atoi(value)
		if err != nil || days < 1 {
			problems = append(problems, fmt.Errorf("WEUP_RETENTION_DAYS: %q is not a whole number of days >= 1", value))
		} else {
			cfg.RetentionDays = days
		}
	}

	if value := strings.TrimSpace(getenv("WEUP_LOG_LEVEL")); value != "" {
		var level slog.Level
		if err := level.UnmarshalText([]byte(value)); err != nil {
			problems = append(problems, fmt.Errorf("WEUP_LOG_LEVEL: %q is not one of debug, info, warn, error", value))
		} else {
			cfg.LogLevel = level
		}
	}

	return cfg, errors.Join(problems...)
}

func (cfg Config) Addr() string {
	return ":" + strconv.Itoa(cfg.Port)
}
